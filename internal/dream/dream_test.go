package dream

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

const personal = `{"since":"2026-01-01T00:00:00Z","personal_senders":["auth_token:fixture"],"personal":{"gallery":".*museum.*"},"exclude":"restricted|corporate","daily_cents":5}`

func policy(t *testing.T) *Policy {
	t.Helper()
	p, err := ReadPolicy(strings.NewReader(personal))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func fixture(id, text string) Note {
	day := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	return Note{ID: id, Sender: "auth_token:fixture", Text: text, Project: "gallery", Kind: "note", Created: day, Updated: day}
}
func TestOnlyEligibleContent(t *testing.T) {
	p := policy(t)
	ok := fixture("note1", "The museum is open today.")
	if !p.Allows(ok) {
		t.Fatal("missed agreement")
	}
	for _, unsafe := range []string{"The museum needs CREDIT UNION approval", "museum crEdIt-union", "museum CoRPorate", "mus\u200beum", "museum a@b.example", "museum 192.0.2.4", "museum BEARER", "example unrelated", "museum\nRestricted", "museum https://example.org/"} {
		n := fixture("not-ok", unsafe)
		if p.Allows(n) {
			t.Errorf("allowed %q", unsafe)
		}
		if _, err := Review(Batch{Notes: []Note{ok, n}, Targets: 1}, p, nil); !errors.Is(err, ErrPolicy) {
			t.Errorf("allowed context: %v", err)
		}
	}
	other := ok
	other.Sender = "auth_token:other"
	if p.Allows(other) {
		t.Fatal("untrusted writer impersonated a project")
	}
	other = ok
	other.Updated = other.Created.Add(time.Second)
	if p.Allows(other) {
		t.Fatal("editor inherited the writer's permission")
	}
	other = ok
	other.Project = "other"
	if p.Allows(other) {
		t.Error("untrusted scope")
	}
	n := ok
	n.Created = time.Time{}
	if p.Allows(n) {
		t.Fatal("old record")
	}
	p.allow[n.Fingerprint()] = true
	if !p.Allows(n) {
		t.Fatal("specific approval")
	}
	n.Updated = n.Updated.Add(time.Second)
	if p.Allows(n) {
		t.Fatal("recycled permission")
	}
	n = ok
	n.Outcome = "Copied to another file"
	if p.Allows(n) {
		t.Fatal("new outcome")
	}
	n = ok
	n.Kind = "rule"
	if p.Allows(n) {
		t.Error("rule sent")
	}
	for _, bad := range []string{`{}`, personal + " {}", strings.Replace(personal, ".*museum.*", ".*", 1), strings.Replace(personal, "since", "after", 1)} {
		if _, err := ReadPolicy(strings.NewReader(bad)); err == nil {
			t.Error("unsafe policy accepted")
		}
	}
}

func TestComparePreviousEvidence(t *testing.T) {
	notes := []Note{fixture("changed", "Museum roof tiles are now slate."), fixture("older", "The museum roof tiles were clay.")}
	done := map[string]bool{"older": true}
	for _, id := range strings.Fields("one two three four five six seven eight") {
		x := fixture(id, "Museum label design "+id)
		x.Updated = x.Updated.Add(time.Hour)
		notes = append(notes, x)
		done[id] = true
	}
	b := Next(notes, nil, done)
	if b.Targets != 1 || len(b.Notes) < 2 || b.Notes[1].ID != "older" {
		t.Fatalf("missing precedent: %+v", b)
	}
	live := map[string]time.Time{}
	for _, n := range notes {
		live[n.ID] = n.Updated
	}
	p := b.Page()
	if !p.Current(live) {
		t.Fatal("fresh page rejected")
	}
	delete(live, "older")
	if p.Current(live) {
		t.Fatal("withdrawn evidence survived")
	}
}

func TestOnlyLiteralAndReviewed(t *testing.T) {
	a, b := fixture("hidden-one", "Museum now opens at seven."), fixture("hidden-two", "Museum used to open at nine.")
	batch := Batch{Notes: []Note{a, b}, Targets: 1}
	f := draft{Relation: relation{"Museum", "opens at", "seven"}, Fact: Fact{Scope: "Museum time", Category: "state", Kind: "change", Subject: "Museum", Predicate: "opens at", Object: "seven", Text: "Museum opening moved from nine to seven.", Salience: "handoff"}, Quotes: []citation{{"n1", "support", "p1"}, {"n2", "earlier", "p001"}}}
	policy := policy(t)
	called := 0
	out, err := Review(batch, policy, func(_ string, data any, name string, format obj, _ int) (json.RawMessage, int64, error) {
		called++
		wire, _ := json.Marshal(data)
		if strings.Contains(string(wire), "hidden") || strings.Contains(string(wire), "gallery") {
			t.Fatal("record metadata sent")
		}
		if name == "facts" {
			missing := f
			missing.Quotes = missing.Quotes[:1]
			wrong := f
			wrong.Quotes = slices.Clone(f.Quotes)
			wrong.Quotes[1].Passage = "There is no such agreement."
			duplicate := f
			duplicate.Quotes = slices.Clone(f.Quotes)
			duplicate.Quotes[1] = citation{"n1", "earlier", "p001"}
			raw, _ := json.Marshal(obj{"facts": []draft{f, wrong, missing, duplicate, f}})
			return raw, 30, nil
		}
		return []byte(`{"reviews":{"f1":{"statement":"supported","link":"supported"},"f5":{"statement":"supported","link":"withhold"}}}`), 20, nil
	})
	if err != nil || called != 2 || out.Rejected != 4 || len(out.Facts) != 1 || out.CostMicros != 50 || out.Facts[0].Quotes[1].ID != b.ID {
		t.Fatalf("unverified or missing: %+v %v", out, err)
	}
}

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestPrivateRouteAndCost(t *testing.T) {
	var spent int64
	allow := false
	r := NewRouter("test", func(_ context.Context, n int64) (func(int64) error, error) {
		if !allow {
			return nil, ErrBudget
		}
		spent += n
		return func(k int64) error { spent += k - n; return nil }, nil
	})
	calls := 0
	r.client.Transport = transport(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.URL.String() != endpoint || spent < 1000 {
			t.Fatal("wrong endpoint or missing reservation")
		}
		var body obj
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		p := body["provider"].(obj)
		if body["model"] != Model || p["zdr"] != true || p["data_collection"] != "deny" || p["allow_fallbacks"] != false || p["require_parameters"] != true || len(p["only"].([]any)) != 1 || p["only"].([]any)[0] != Provider || p["max_price"] == nil {
			t.Fatal("provider limits missing")
		}
		result := obj{"model": Model, "provider": "DeepInfra", "usage": obj{"cost": 0.00001}, "choices": []obj{{"finish_reason": "stop", "message": obj{"content": "{}"}}}}
		switch calls {
		case 2:
			delete(result, "usage")
		case 3:
			result["provider"] = "Other"
		case 4:
			result["choices"] = []obj{{"finish_reason": "length"}}
		}
		b, _ := json.Marshal(result)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(b)))}, nil
	})
	call := func() error { _, _, err := r.For(t.Context())("prompt", obj{}, "test", obj{}, 4000); return err }
	if !errors.Is(call(), ErrBudget) || calls != 0 {
		t.Fatal("budget bypass")
	}
	allow = true
	if err := call(); err != nil || spent != 10 {
		t.Fatalf("bill %v %d", err, spent)
	}
	if !errors.Is(call(), ErrBilling) || spent < 1000 {
		t.Fatal("lost reservation")
	}
	if !errors.Is(call(), ErrPolicy) {
		t.Fatal("wrong provider accepted")
	}
	if !errors.Is(call(), ErrResponse) {
		t.Fatal("partial response accepted")
	}
}

func TestPassagesDoNotBecomeIndependentVotes(t *testing.T) {
	note := fixture("museum", "The catalog ships Thursday. The educator edition has a later release.")
	batch := Batch{Notes: []Note{note, note}, Targets: 1}
	labels := map[string]int{"n1": 0, "n2": 1}
	f := Fact{Scope: "catalog", Category: "decision", Kind: "report", Subject: "Museum", Predicate: "ships", Object: "catalog", Text: note.Text, Salience: "handoff",
		Quotes: []Quote{{"n1", "support", "The catalog ships Thursday."}, {"n1", "support", "The educator edition has a later release."}}}
	if !validate(f, batch, labels) {
		t.Fatal("second passage lost")
	}
	f.Kind = "pattern"
	if validate(f, batch, labels) {
		t.Fatal("one source treated as corroboration")
	}
	f.Quotes[1].ID = "n2"
	if validate(f, batch, labels) {
		t.Fatal("duplicate filing treated as corroboration")
	}
	f.Quotes[1].ID = "n1"
	f.Kind = "conflict"
	f.Quotes[1].Role = "contrary"
	if validate(f, batch, labels) {
		t.Fatal("ambiguous source presented as two conflicting accounts")
	}
	f.Kind = "report"
	f.Quotes[1] = f.Quotes[0]
	if validate(f, batch, labels) {
		t.Fatal("duplicate excerpt accepted")
	}
	f.Quotes = f.Quotes[:1]
	f.Object = f.Subject
	if validate(f, batch, labels) {
		t.Fatal("self link accepted")
	}
}

func TestAutomaticApprovalNeedsTheWholeNote(t *testing.T) {
	p, err := ReadPolicy(strings.NewReader(strings.Replace(personal, ".*museum.*", "museum|museum tours", 1)))
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"Museum", "Museum tours"} {
		if !p.Allows(fixture("ok", text)) {
			t.Errorf("missed complete match %q", text)
		}
	}
	for _, text := range []string{"a museum", "museum tours today", "museum tours\nOther material.", "Museum. Unrelated note.", "Museums"} {
		if p.Allows(fixture("extra", text)) {
			t.Errorf("substring authorized %q", text)
		}
	}
}

func TestAutomaticExclusionAndRevisionApproval(t *testing.T) {
	cfg := strings.Replace(personal, `"daily_cents"`, `"personal_exclude":"tentative|awaiting.review","daily_cents"`, 1)
	p, err := ReadPolicy(strings.NewReader(cfg))
	if err != nil {
		t.Fatal(err)
	}
	older := fixture("past", "Museum hours are TENTATIVE.")
	recent := fixture("today", "Museum tours start on Monday.")
	if p.Allows(older) || !p.Allows(recent) {
		t.Fatal("wrong automatic source selection")
	}
	if _, err := Review(Batch{Notes: []Note{recent, older}, Targets: 1}, p, nil); !errors.Is(err, ErrPolicy) {
		t.Fatalf("prior evidence bypassed automatic exclusion: %v", err)
	}
	p.allow[older.Fingerprint()] = true
	if !p.Allows(older) {
		t.Fatal("specific operator approval lost")
	}
	older.Text += " Restricted."
	p.allow[older.Fingerprint()] = true
	if p.Allows(older) {
		t.Fatal("global exclusion overridden by operator")
	}
	for _, pattern := range []string{"[", ".*", "  "} {
		if _, err := ReadPolicy(strings.NewReader(strings.Replace(cfg, "tentative|awaiting.review", pattern, 1))); err == nil {
			t.Error("accepted invalid automatic exclusion")
		}
	}
}
