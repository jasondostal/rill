package dream

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func archivePolicy(t *testing.T) *Policy {
	t.Helper()
	p, err := ReadPolicy(strings.NewReader(`{"daily_cents":10,"all_sources":true}`))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestNoPacketLabelsInRelationships(t *testing.T) {
	for _, name := range []string{"n1", "N2", "The note", "the record", "it", "project in n3", "p004"} {
		if groundedRelation(Fact{Subject: name, Predicate: "tested", Object: "a new layout", Text: "The gallery tested a new layout."}) {
			t.Errorf("packet placeholder promoted as subject: %s", name)
		}
	}
}

func TestChoiceRequiresTheNamedActorInSupport(t *testing.T) {
	f := Fact{Subject: "Rae", Predicate: "approved", Object: "the brochure", Category: "decision",
		Text: "Rae approved the brochure.", Quotes: []Quote{
			{ID: "n1", Role: "support", Text: "The committee approved the brochure."},
			{ID: "n2", Role: "earlier", Text: "Rae requested more time."},
		}}
	if groundedRelation(f) {
		t.Fatal("borrowed an approver from earlier evidence")
	}
	f.Quotes[0].Text = "Raelle approved the brochure."
	if groundedRelation(f) {
		t.Fatal("matched a substring of a different name")
	}
	f.Quotes[0].Text = "The committee chaired by Rae approved the brochure."
	f.Subject = "The committee"
	if !groundedRelation(f) {
		t.Fatal("directly supported choice missing")
	}
	for _, verb := range []string{"recommended", "wants", "plans to use", "is considering", "claimed", "joked about"} {
		f.Predicate = verb
		if groundedRelation(f) {
			t.Errorf("treated %q as a decision", verb)
		}
	}
	f.Category = "preference"
	if groundedRelation(f) {
		t.Fatal("treated joke as a preference")
	}
	f.Category, f.Predicate = "goal", "plans to use"
	if !groundedRelation(f) {
		t.Fatal("lost an accurately labeled plan")
	}
}

func TestArchivePolicyNeedsExplicitUnambiguousOptIn(t *testing.T) {
	for _, fields := range []string{`"all_sources":false,"all_sources":true`, `"ALL_SOURCES":true`, `"all_sources":true,"exclude":""`, `"all_sources":true,"personal":{}`} {
		if _, err := ReadPolicy(strings.NewReader(`{"daily_cents":1,` + fields + "}")); err == nil {
			t.Errorf("accepted ambiguous key %s", fields)
		}
	}
	for _, fields := range []string{`"all_sources":false`, `"all_source":true`, `"all_sources":true,"exclude":"restricted"`, `"all_sources":true,"since":"2026-01-01T00:00:00Z"`, `"all_sources":true,"personal":{"area":"review"}`, `"all_sources":true,"approved_sha256":["hash"]`} {
		if _, err := ReadPolicy(strings.NewReader(`{"daily_cents":1,` + fields + "}")); err == nil {
			t.Errorf("accepted ambiguous route %s", fields)
		}
	}
	n := fixture("old", "The credit union approved SSH access on the build host. Read https://example.org/")
	n.Kind, n.Project, n.Sender = "decision", "", ""
	n.Updated = n.Updated.Add(time.Hour)
	n.Outcome = "Access was withdrawn."
	p := archivePolicy(t)
	if p.Classify(n) != ByArchive || !p.Allows(n) || policy(t).Allows(n) || (&Policy{AllSources: true}).Allows(n) {
		t.Fatal("wrong archive scope")
	}
	for _, kind := range []string{"rule", "note"} {
		bad := n
		bad.Kind = kind
		if kind == "note" {
			bad.Text = "bad\x00input"
		}
		if p.Allows(bad) {
			t.Fatal("allowed non-source")
		}
	}
}

func TestReviewChecksTheDisplayedRelationship(t *testing.T) {
	n := fixture("owner", "Rae asked for the blue brochure.")
	b := Batch{Notes: []Note{n}, Targets: 1}
	got, err := Review(b, archivePolicy(t), func(_ string, input any, name string, _ obj, _ int) (json.RawMessage, int64, error) {
		if name == "facts" {
			return []byte(`{"facts":[{"scope":"gallery","category":"preference","kind":"report","salience":"reference","relation":{"from":"Rae","predicate":"asked for","to":"the blue brochure"},"text":"Rae asked for the blue brochure.","quotes":[{"id":"n1","role":"support","passage":"p001"}]}]}`), 0, nil
		}
		if input.(obj)["links"].(obj)["f1"] != "Rae asked for the blue brochure" {
			t.Fatal("review missed the actual link")
		}
		return []byte(`{"reviews":{"f1":{"statement":"supported","link":"supported"}}}`), 0, nil
	})
	if err != nil || len(got.Facts) != 1 {
		t.Fatalf("intact relationship lost: %+v %v", got, err)
	}
	f := got.Facts[0]
	for _, bad := range []Fact{
		{Category: "decision", Subject: "Rae", Predicate: "suggested", Object: "a new sign"},
		{Category: "decision", Subject: "Rae", Predicate: "has not decided", Object: "the color"},
		{Subject: "The gallery", Predicate: "sent to the printer", Object: "the printer"},
		{Subject: "The user", Predicate: "approved", Object: "the brochure"},
	} {
		if groundedRelation(bad) {
			t.Errorf("accepted %+v", bad)
		}
	}
	f.Predicate, f.Object = "proposed", "a new exhibition"
	if !groundedRelation(f) {
		t.Fatal("accurately qualified proposal lost")
	}
}

func TestSubjectSupportRequiresOneMentionInCitedRecord(t *testing.T) {
	const (
		lead = "Rae is the gallery curator."
		body = "She prefers handmade paper."
	)
	for _, test := range []struct {
		name  string
		parts []string
		add   bool
	}{
		{"clear", []string{lead}, true},
		{"different word", []string{"Brae prefers a green cover."}, false},
		{"ambiguous", []string{lead, "The donor spoke with Rae."}, false},
		{"unsafe", []string{"Rae wrote password=hiddenfixture."}, false},
		{"context only", nil, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			spans := map[string]map[string]string{"n1": {"p001": body}, "n2": {"p001": lead}}
			for i, v := range test.parts {
				spans["n1"][string(rune('a'+i))] = v
			}
			f := Fact{Subject: "Rae", Quotes: []Quote{{"n1", "support", body}}}
			completeSubject(&f, spans)
			completeSubject(&f, spans)
			if test.add {
				if len(f.Quotes) != 2 || f.Quotes[1] != (Quote{"n1", "support", lead}) {
					t.Fatalf("missing direct support: %+v", f.Quotes)
				}
			} else if len(f.Quotes) != 1 {
				t.Fatal("invalid name imported")
			}
		})
	}
}

func TestReviewProtectsValuesAtBothCalls(t *testing.T) {
	secret := fixture("key", "  password="+strings.Repeat("X", 23)+"\n  token="+strings.Repeat("Z", 24))
	if archivePolicy(t).Classify(secret) != "redacted" {
		t.Fatal("credential-only input would block the worker")
	}
	secret.Outcome = "The gallery rotated its key."
	if !archivePolicy(t).Allows(secret) {
		t.Fatal("a real outcome should be reviewable")
	}
	n := fixture("old", strings.Repeat("inventory ", 41)+"password="+strings.Repeat("X", 23)+"\nThe archive uses an access key for backup.")
	n.Outcome = "The new schedule succeeded. https://example.org/?token=" + strings.Repeat("Z", 24)
	second := fixture("other", "-----BEGIN PRIVATE KEY-----\nHiddenFixture\n-----END PRIVATE KEY-----\nThe archive tests rotation.")
	p := archivePolicy(t)
	count := 0
	page, err := Review(Batch{Notes: []Note{n, second}, Targets: 1}, p, func(_ string, v any, name string, _ obj, _ int) (json.RawMessage, int64, error) {
		raw, _ := json.Marshal(v)
		for _, s := range []string{"XXXXX", "ZZZZZ", "HiddenFixture", "auth_token:fixture"} {
			if strings.Contains(string(raw), s) {
				t.Fatalf("exposed private value at %s", name)
			}
		}
		if !strings.Contains(string(raw), "The new schedule succeeded.") || !strings.Contains(string(raw), "The archive uses an access key for backup.") {
			t.Fatal("dropped unrelated text")
		}
		count++
		if name == "facts" {
			return []byte(`{"facts":[{"scope":"archive","category":"state","kind":"report","salience":"reference","relation":{"from":"The archive","predicate":"uses","to":"an access key for backup"},"text":"The archive uses an access key for backup.","quotes":[{"id":"n1","role":"support","passage":"p002"}]}]}`), 0, nil
		}
		return []byte(`{"reviews":{"f1":{"statement":"supported","link":"supported"}}}`), 0, nil
	})
	if err != nil || count != 2 || len(page.Facts) != 1 || page.Facts[0].Quotes[0].Text != "The archive uses an access key for backup." {
		t.Fatalf("expected two checks with one exact citation. calls=%d err=%v", count, err)
	}
}

func TestCredentialProseIsRemovedBeforeReview(t *testing.T) {
	for _, label := range []string{
		`admin account (Gallery7!Blue)`,
		`password — it might be the weak "Gallery7!Blue"`,
		`password is the temporary ‘Gallery7!Blue’`,
		`login credentials “Gallery7!Blue”`,
		`Test account created in local.db: curator/Gallery7!Blue`,
		`Test user: guide:Gallery7!Blue`,
		`login (curator / Gallery7!Blue)`,
		`Test account curator/Gallery7!Blue`,
		`username/password = rae@example.org/Gallery7!Blue`,
		"service account `Gallery7!Blue`",
	} {
		n := fixture("desk", strings.Repeat("gallery ", 50)+label+". Keep the exhibit notes.")
		n.Outcome = "Rotated the " + label + ". The exhibit opened."
		for _, overview := range []bool{false, true} {
			calls := 0
			b := Batch{Notes: []Note{n}, Targets: 1, Overview: overview}
			_, err := Review(b, archivePolicy(t), func(_ string, data any, _ string, _ obj, _ int) (json.RawMessage, int64, error) {
				calls++
				raw, err := json.Marshal(data)
				if err != nil || strings.Contains(string(raw), "Gallery7") || !strings.Contains(string(raw), "Keep the exhibit notes.") || !strings.Contains(string(raw), "The exhibit opened.") {
					t.Fatal("credential exposed or safe evidence missing")
				}
				return []byte(`{"facts":[]}`), 0, nil
			})
			if calls != 1 || err != nil {
				t.Fatalf("unexpected result after redaction: %d calls, %v", calls, err)
			}
		}
	}
	n := fixture("desk", "The owner fixed a password reset problem. The login page lives at frontend/login.")
	if !strings.Contains(passages(n)["p001"], "password reset problem") || !strings.Contains(passages(n)["p001"], "frontend/login") {
		t.Fatal("a discussion of login paths should remain available")
	}
}

func TestArchiveFocusDoesNotCountContextAsReview(t *testing.T) {
	n := fixture("target", "The museum skylight is pending.")
	later := fixture("newer", "The museum skylight opened.")
	later.Updated = later.Updated.Add(time.Hour)
	cross := fixture("elsewhere", "The museum skylight is closed.")
	cross.Project = "other"
	b := Focus(n, []Note{n, later, cross})
	if b.Targets != 1 || len(b.Notes) != 2 || b.Notes[1].ID != later.ID || b.Notes[0].ID != n.ID {
		t.Fatal("wrong target or context")
	}
	_, err := Review(b, archivePolicy(t), func(_ string, _ any, _ string, _ obj, _ int) (json.RawMessage, int64, error) {
		return []byte(`{"facts":[{"scope":"museum","category":"state","kind":"report","salience":"reference","relation":{"from":"The museum","predicate":"opened","to":"the skylight"},"text":"The museum skylight opened.","quotes":[{"id":"n2","role":"support","passage":"p001"}]}]}`), 0, nil
	})
	if err != ErrResponse {
		t.Fatal("gave credit for a context-only statement")
	}
}

func TestArchiveRetryNarrowsDraftWithoutChangingSources(t *testing.T) {
	b := Focus(fixture("old", "The gallery is open on Sundays."), nil)
	id := b.Page().ID
	prompts := map[string]bool{}
	for attempt, limit := range []int{3, 1, 1} {
		b.Attempts = attempt
		p, err := Review(b, archivePolicy(t), func(prompt string, _ any, _ string, schema obj, _ int) (json.RawMessage, int64, error) {
			facts := schema["properties"].(obj)["facts"].(obj)
			if prompts[prompt] || facts["maxItems"] != limit {
				t.Fatal("invalid output retry repeated the same request")
			}
			prompts[prompt] = true
			return []byte(`{"facts":[]}`), 1, nil
		})
		if err != nil || p.ID != id || p.Targets != 1 || p.CostMicros != 1 {
			t.Fatalf("attempt %d changed review coverage", attempt)
		}
	}
}
