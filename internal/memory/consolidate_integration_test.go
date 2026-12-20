//go:build integration

package memory

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/jasondostal/rill/internal/auth"
	"github.com/jasondostal/rill/internal/dream"
)

func autoStore(t *testing.T) (*Store, *Store) {
	t.Helper()
	db := newTestStore(t).db
	p, err := dream.ReadPolicy(strings.NewReader(`{"daily_cents":3,"since":"2020-01-01T00:00:00Z","personal_senders":["auth_token:fixture"],"personal":{"studio":".*Gallery.*","archive":".*Gallery.*","":".*collaboration.*"},"exclude":"confidential","personal_exclude":"awaiting review","show_projects":["studio"]}`))
	if err != nil {
		t.Fatal(err)
	}
	s := NewFreeform(db, nil)
	s.auto = &consolidation{policy: p, wake: make(chan struct{}, 1)}
	return s, NewFreeform(db, nil)
}

func TestReviewEligibilityDoesNotLimitArchive(t *testing.T) {
	s, _ := autoStore(t)
	ctx := WithSource(verifiedWriter(t.Context()), Source{Channel: "mcp", Project: "studio"})
	note, err := s.Capture(ctx, "Confidential Gallery plan. The skylight opens at dawn.")
	if err != nil {
		t.Fatal(err)
	}
	revised := "Confidential Gallery plan. The skylight opens at sunset."
	if _, err = s.EditMemory(ctx, note.MemoryID, EditMemoryPatch{Memory: &revised}); err != nil {
		t.Fatal(err)
	}
	if m, err := s.GetMemory(ctx, note.MemoryID); err != nil || m == nil || m.Memory != revised {
		t.Fatalf("edited original: %+v %v", m, err)
	}
	original, err := s.Remember(ctx, RememberPayload{
		Kind: KindFact, Author: "fixture", Project: "workshop", Summary: "Check the bulb.",
		Entities: []EntityDecl{{Name: "Museum", Type: EntityProject, Aliases: []string{"Greenhouse"}}, {Name: "Torch", Type: EntityTool}},
		Edges:    []EdgeDecl{{Subject: "Museum", SubjectType: EntityProject, Predicate: "uses", Object: "Torch", ObjectType: EntityTool}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if did, err := s.consolidateOnce(ctx); err != nil || did || s.DreamStatus().Local != 2 {
		t.Fatalf("expected two local originals: %+v %v", s.DreamStatus(), err)
	}
	reasons := s.DreamStatus().LocalReasons
	if len(reasons) != 2 || reasons["edited"] != 1 || reasons["structured"] != 1 {
		t.Fatalf("expected one reason per original: %v", reasons)
	}
	delete(reasons, "edited")
	if s.DreamStatus().LocalReasons["edited"] != 1 {
		t.Fatal("caller mutated published counts")
	}
	if brief, err := s.Orient(ctx, OrientQuery{Task: "skylight"}); err != nil || !strings.Contains(brief.Rendered, "sunset") {
		t.Fatalf("task evidence: %+v %v", brief, err)
	}
	for query, id := range map[string]string{"skylight": note.MemoryID, "Greenhouse": original.MemoryID} {
		r, err := s.Recall(ctx, RecallQuery{Query: query, Explain: true})
		if err != nil || len(r.Memories) != 1 || r.Memories[0].ID != id || len(r.Findings) != 0 {
			t.Fatalf("%s: %+v %v", query, r, err)
		}
		if query == "Greenhouse" && r.Trace.Candidates["graph"] != 1 {
			t.Fatal("alias did not reach the original through the graph")
		}
	}
	if entity, err := s.GetEntity(ctx, "Museum", EntityProject); err != nil || entity == nil || len(entity.Edges) != 1 || entity.Edges[0].Predicate != "uses" {
		t.Fatalf("graph: %+v %v", entity, err)
	}
}

func TestAutomaticReconciliation(t *testing.T) {
	s, writer := autoStore(t)
	ctx := t.Context()
	scope := WithSource(verifiedWriter(ctx), Source{Channel: "mcp", Project: "studio"})
	first := "The Gallery newsletter goes out Tuesday."
	second := "The Gallery newsletter has moved to Friday."
	initial, err := writer.Capture(scope, first)
	if err != nil {
		t.Fatal(err)
	}
	for _, held := range []string{
		"Confidential Gallery rumor.",
		"The Gallery roof rumor is awaiting review.",
		"The Gallery painted its roof.\nOther material about this rumor.",
	} {
		if _, err = writer.Capture(scope, held); err != nil {
			t.Fatal(err)
		}
	}
	calls := 0
	s.auto.complete = func(context.Context) dream.Complete {
		return func(_ string, data any, name string, _ map[string]any, _ int) (json.RawMessage, int64, error) {
			calls++
			if name == "checks" {
				return []byte(`{"reviews":{"f1":{"statement":"supported","link":"supported"}}}`), 1, nil
			}
			packet, _ := json.Marshal(data)
			if strings.Contains(string(packet), "rumor") {
				t.Fatal("restricted context leak")
			}
			f := dream.Fact{Subject: "Gallery", Predicate: "publishes", Object: "newsletter", Scope: "Newsletter schedule", Category: "decision", Kind: "report", Salience: "handoff", Text: "The newsletter comes out Tuesday.", Quotes: []dream.Quote{{ID: "n1", Role: "support", Text: "p1"}}}
			if strings.Contains(string(packet), "Friday") {
				if !strings.Contains(string(packet), "Tuesday") {
					t.Fatal("no comparison with prior source")
				}
				f.Kind = "change"
				f.Text = "The newsletter now comes out Friday."
				f.Quotes = []dream.Quote{{ID: "n1", Role: "support", Text: "p1"}, {ID: "n2", Role: "earlier", Text: "p1"}}
			}
			return automaticDraft(f), 1, nil
		}
	}
	cycle := func(want bool) {
		t.Helper()
		did, err := s.consolidateOnce(ctx)
		if did != want || err != nil {
			t.Fatalf("cycle=%t err=%v want %t", did, err, want)
		}
	}
	cycle(true)
	cycle(false)
	status := s.DreamStatus()
	if calls != 2 || status.Pending != 0 || status.Reviewed != 1 || status.Local != 3 || status.Facts != 1 {
		t.Fatalf("unexpected status %+v calls=%d", status, calls)
	}
	// Filtering the model input must not make an original unsearchable.
	held, err := s.Recall(ctx, RecallQuery{Project: "studio", Query: "rumor"})
	if err != nil || len(held.Memories) != 3 || len(held.Findings) != 0 {
		t.Fatalf("held originals missing or interpreted: %+v %v", held, err)
	}
	// Reconstruct from the durable output after a process restart.
	restart := NewFreeform(s.db, nil)
	restart.auto = &consolidation{policy: s.auto.policy, complete: s.auto.complete}
	s = restart
	cycle(false)
	next, err := writer.Capture(scope, second)
	if err != nil {
		t.Fatal(err)
	}
	cycle(true)
	cycle(false)
	if calls != 4 {
		t.Fatal("repeated a completed call")
	}
	q := RecallQuery{Project: "studio", Query: "newsletter schedule", Explain: true}
	got, err := s.Recall(ctx, q)
	if err != nil || len(got.Findings) != 1 || got.Findings[0].Kind != "change" || got.Findings[0].Earlier[0] != initial.MemoryID || got.Findings[0].Sources[0] != next.MemoryID || len(got.Memories) == 0 || got.Memories[0].ID != next.MemoryID {
		t.Fatalf("missing update %+v %v", got, err)
	}
	if got.Findings[0].Relation == nil || got.Findings[0].Relation.Predicate != "publishes" {
		t.Fatal("missing relationship")
	}
	for _, tc := range []struct {
		q    OrientQuery
		want bool
	}{
		{OrientQuery{}, false}, {OrientQuery{Project: "studio"}, true}, {OrientQuery{Project: "archive"}, false},
		{OrientQuery{Task: "newsletter schedule"}, true}, {OrientQuery{Task: "Unrelated dinner plans"}, false},
	} {
		brief, err := s.Orient(ctx, tc.q)
		if err != nil || strings.Contains(brief.Rendered, "newsletter now") != tc.want || strings.Contains(brief.Rendered, "newsletter comes out Tuesday") {
			t.Fatalf("task leak or missing change: %+v %v", brief, err)
		}
	}
	// Even without a local model, the project and newsletter alone
	// cannot supply the missing decision about an auction.
	missing := "What date was set for the Studio newsletter auction?"
	leads, err := s.Recall(ctx, RecallQuery{Query: missing, Project: "studio"})
	if err != nil || leads.Caution == "" || len(leads.Memories) == 0 || len(leads.Findings) != 0 {
		t.Fatalf("weak lead presented as a conclusion: %v %+v", err, leads)
	}
	brief, err := s.Orient(ctx, OrientQuery{Task: missing, Project: "studio"})
	if err != nil || strings.Contains(brief.Rendered, next.MemoryID) || strings.Contains(brief.Rendered, "newsletter now") {
		t.Fatalf("unrelated interpretation in briefing: %v %+v", err, brief)
	}
	id := got.Findings[0].RunID
	activity := func() []DreamEntry {
		t.Helper()
		list, err := s.DreamActivity(ctx, next.MemoryID)
		if err != nil {
			t.Fatal(err)
		}
		if (len(list.Entries) > 0 && list.Coverage != "reviewed") || (len(list.Entries) == 0 && list.Coverage != "pending") {
			t.Fatalf("inconsistent review coverage: %+v", list)
		}
		return list.Entries
	}
	entries := activity()
	if len(entries) != 2 || entries[0].ID != id || len(entries[0].Findings) != 1 || len(entries[1].Findings) != 0 {
		t.Fatalf("activity should preserve the receipt without repeating superseded claims: %+v", entries)
	}
	point := entries[0].Findings[0]
	if point.ID == "" || point.ID != got.Findings[0].ID || point.Kind != "change" || point.Salience != "handoff" || point.Relation.Predicate != "publishes" ||
		len(point.Quotes) != 2 || point.Earlier[0] != initial.MemoryID || len(entries[0].Inputs) != 2 || entries[0].Targets != 1 {
		t.Fatalf("missing evidence: %+v", entries[0])
	}
	for _, hidden := range []bool{true, false} {
		if err = s.SetReviewHidden(ctx, id, hidden); err != nil {
			t.Fatal(err)
		}
		cycle(false)
		visible := activity()
		if hidden {
			for _, e := range visible {
				if e.ID == id {
					t.Fatal("hidden page returned in activity")
				}
			}
		} else if len(visible) != 2 || len(visible[0].Findings) != 1 || visible[0].Findings[0].ID != point.ID {
			t.Fatal("restoring a page broke its link")
		}
		v, err := s.Recall(ctx, q)
		if err != nil || len(v.Memories) == 0 || v.Memories[0].ID == "" {
			t.Fatal("withdrawal changed source")
		}
		for _, f := range v.Findings {
			if f.RunID == id && hidden {
				t.Fatal("hidden page returned")
			}
		}
		if !hidden && len(v.Findings) != 1 {
			t.Fatal("review not restored")
		}
	}
	if err = writer.Forget(ctx, initial.MemoryID); err != nil {
		t.Fatal(err)
	}
	if list := activity(); len(list) != 0 || calls != 4 {
		t.Fatalf("reads exposed stale results or ran inference: %+v calls=%d", list, calls)
	}
	// "schedule" exists only in the interpretation. Neither that bridge
	// nor the old claim can survive deletion of its source.
	if result, err := s.Recall(ctx, q); err != nil || len(result.Findings) != 0 || len(result.Memories) != 0 {
		t.Fatalf("stale bridge survived %v %+v", err, result)
	}
	q.Query = "newsletter"
	got, err = s.Recall(ctx, q)
	if err != nil || len(got.Findings) != 0 || len(got.Memories) != 1 || got.Memories[0].ID != next.MemoryID {
		t.Fatalf("withdrawn evidence survived %+v %v", got, err)
	}
}

func TestEditDuringAutomaticReview(t *testing.T) {
	s, w := autoStore(t)
	ctx := WithSource(verifiedWriter(t.Context()), Source{Project: "studio"})
	note, err := w.Capture(ctx, "The Gallery newsletter goes out Tuesday.")
	if err != nil {
		t.Fatal(err)
	}
	s.auto.complete = func(context.Context) dream.Complete {
		return func(_ string, _ any, step string, _ map[string]any, _ int) (json.RawMessage, int64, error) {
			if step != "facts" {
				t.Fatal("sent an edited note to verification")
			}
			if _, err = w.EditMemory(ctx, note.MemoryID, EditMemoryPatch{Memory: new("Confidential Gallery update.")}); err != nil {
				t.Fatal(err)
			}
			return []byte(`{"facts":[{"scope":"Gallery","category":"state","salience":"handoff","kind":"report","subject":"Gallery","predicate":"issues","object":"newsletter","text":"Tuesday.","quotes":[{"id":"n1","role":"support","passage":"p001"}]}]}`), 1, nil
		}
	}
	if _, err := s.consolidateOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if did, err := s.consolidateOnce(ctx); err != nil || did || s.DreamStatus().Reviewed != 0 {
		t.Fatalf("changed source considered done %t %v", did, err)
	}
	if rows, err := s.pages(ctx, "true"); err != nil || len(rows) != 0 {
		t.Fatal("stale review published")
	}
	if err = s.SetReviewHidden(ctx, "memory:wrong", true); !errors.Is(err, ErrInvalidPayload) {
		t.Fatalf("bad ID %v", err)
	}
}

func TestHandoffRequiresCurrentEvidenceAndApproval(t *testing.T) {
	s, w := autoStore(t)
	ctx := WithSource(verifiedWriter(t.Context()), Source{Project: "studio"})
	primary := "Gallery catalog shipping is currently being considered."
	records := []string{primary, "Gallery hours remain unchanged.", "Gallery owner declined catalog shipping."}
	for _, text := range records {
		if _, err := w.Capture(ctx, text); err != nil {
			t.Fatal(err)
		}
	}
	cycle := func(want bool) {
		t.Helper()
		if got, err := s.consolidateOnce(ctx); err != nil || got != want {
			t.Fatalf("cycle=%t err=%v", got, err)
		}
	}
	s.auto.complete = func(context.Context) dream.Complete {
		return func(prompt string, _ any, name string, _ map[string]any, _ int) (json.RawMessage, int64, error) {
			if name == "checks" {
				return []byte(`{"reviews":{"f1":{"statement":"supported","link":"supported"}},"updates":{"old1":"f1"}}`), 1, nil
			}
			f := dream.Fact{Scope: "Catalog mailing", Category: "open", Kind: "report", Salience: "handoff", Subject: "Gallery", Predicate: "is considering", Object: "shipping", Text: "Shipping undecided.", Quotes: []dream.Quote{{ID: "n1", Role: "support", Text: "p1"}}}
			if strings.Contains(prompt, "second pass") {
				f.Category = "decision"
				f.Predicate = "declined"
				f.Text = "Shipping declined."
				f.Quotes[0].ID = "n3"
			}
			return automaticDraft(f), 1, nil
		}
	}
	cycle(true)
	cycle(true)
	cycle(false)
	if d := s.DreamStatus(); d.State != "ready" || d.Reviewed != 3 || d.Facts != 1 {
		t.Fatalf("miscounted %+v", d)
	}
	check := func(want string) {
		t.Helper()
		claims, err := s.insights(ctx, "studio", false)
		if err != nil || want == "" && len(claims.rows) > 0 || want != "" && (len(claims.rows) != 1 || claims.rows[0].Text != want) {
			t.Fatalf("wanted %q, got %#v %v", want, claims, err)
		}
	}
	check("Shipping declined.")
	r, err := s.readReviews(ctx, "studio", false)
	if err != nil || len(r.valid) != 2 || !r.valid[0].Overview {
		t.Fatalf("no overview: %v", err)
	}
	page := "dream_page:p" + r.valid[1].ID
	if err := s.SetReviewHidden(ctx, page, true); err != nil {
		t.Fatal(err)
	}
	check("")
	cycle(false)
	if err := s.SetReviewHidden(ctx, page, false); err != nil {
		t.Fatal(err)
	}
	check("Shipping declined.")
	// Reopening with a more restrictive operator policy revokes all the
	// affected claims without requiring the background worker to run.
	original := s.auto.policy
	s.auto.policy, err = dream.ReadPolicy(strings.NewReader(`{"daily_cents":1,"exclude":"unrelated"}`))
	if err != nil {
		t.Fatal(err)
	}
	check("")
	s.auto.policy = original
	if _, err := w.Capture(ctx, "Gallery owner just filed another application."); err != nil {
		t.Fatal(err)
	}
	r, err = s.readReviews(ctx, "studio", false)
	if err != nil || len(r.valid) != 1 || r.valid[0].Overview {
		t.Fatal("new evidence did not invalidate old handoff")
	}
	check("")
}

func TestReviewFailureIsDurableAndOtherScopesProgress(t *testing.T) {
	s, w := autoStore(t)
	ctx := t.Context()
	for _, project := range []string{"archive", "studio"} {
		if _, err := w.Capture(WithSource(verifiedWriter(ctx), Source{Project: project}), "Gallery "+project+" decision."); err != nil {
			t.Fatal(err)
		}
	}
	calls := 0
	s.auto.complete = func(context.Context) dream.Complete {
		return func(_ string, data any, _ string, _ map[string]any, _ int) (json.RawMessage, int64, error) {
			calls++
			if calls == 1 {
				return nil, 0, dream.ErrResponse
			}
			body, _ := json.Marshal(data)
			if calls == 2 && !strings.Contains(string(body), "archive") {
				t.Fatal("retried before timeout")
			}
			return []byte(`{"facts":[]}`), 0, nil
		}
	}
	for i := 0; i < 3; i++ {
		if _, err := s.consolidateOnce(ctx); err != nil {
			t.Fatal(err)
		}
		s = &Store{db: s.db, freeform: true, auto: &consolidation{policy: s.auto.policy, complete: s.auto.complete}}
	}
	if did, err := s.consolidateOnce(ctx); err != nil || did {
		t.Fatalf("failure state lost %v %v", did, err)
	}
	if d := s.DreamStatus(); calls != 2 || d.State != "blocked" || d.RetryAt == nil || d.Reviewed != 1 || d.Pending != 1 {
		t.Fatalf("unexpected %+v calls=%d", d, calls)
	}
	if err := s.RetryReviews(ctx); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if _, err := s.consolidateOnce(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if d := s.DreamStatus(); d.State != "ready" || d.Reviewed != 2 || calls != 3 {
		t.Fatalf("manual retry %+v %d", d, calls)
	}
	if _, err := w.Capture(WithSource(verifiedWriter(ctx), Source{Project: "studio"}), "Gallery provider outage."); err != nil {
		t.Fatal(err)
	}
	s.auto.complete = func(context.Context) dream.Complete {
		return func(string, any, string, map[string]any, int) (json.RawMessage, int64, error) {
			calls++
			if calls == 4 {
				return nil, 0, dream.ErrProvider
			}
			return []byte(`{"facts":[]}`), 0, nil
		}
	}
	if _, err := s.consolidateOnce(ctx); !errors.Is(err, dream.ErrProvider) {
		t.Fatal("provider error lost", err)
	}
	if err := s.RetryReviews(ctx); err != nil {
		t.Fatal(err)
	}
	if did, err := s.consolidateOnce(ctx); err != nil || did || calls != 4 || s.DreamStatus().Issue != "provider" {
		t.Fatalf("provider cooldown bypassed %v %v", did, err)
	}
	if _, err := s.db.SQL(ctx, "UPDATE dream_retry:provider SET retry_at=time::now()-1m;", true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.consolidateOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if failures, err := s.deferredReviews(ctx); err != nil || len(failures) > 0 {
		t.Fatalf("cooldown not cleared %v %v", failures, err)
	}
}

func automaticDraft(f dream.Fact) json.RawMessage {
	refs := make([]map[string]string, 0, len(f.Quotes))
	for _, v := range f.Quotes {
		refs = append(refs, map[string]string{"id": v.ID, "passage": v.Text, "role": v.Role})
	}
	body, _ := json.Marshal(map[string]any{"facts": []any{map[string]any{
		"category": f.Category, "scope": f.Scope, "kind": f.Kind, "salience": f.Salience,
		"text": f.Text, "quotes": refs,
		"relation": map[string]string{"from": f.Subject, "predicate": f.Predicate, "to": f.Object},
	}}})
	return body
}

func verifiedWriter(ctx context.Context) context.Context {
	return auth.WithIdentity(ctx, auth.Identity{Type: "bearer", Name: "fixture", TokenID: "auth_token:fixture"})
}

func TestProjectOrTextAloneIsInsufficient(t *testing.T) {
	s, w := autoStore(t)
	ctx := t.Context()
	note := "The Gallery selected a new typeface."
	for _, writer := range []context.Context{
		ctx, auth.WithIdentity(ctx, auth.Identity{Name: "fixture", Type: "bearer", TokenID: "auth_token:another"}),
		auth.WithIdentity(ctx, auth.Identity{Name: "fixture", Type: "session", TokenID: "auth_token:fixture"}),
	} {
		if _, err := w.Capture(WithSource(writer, Source{Model: "fixture", Project: "studio", Harness: "fixture"}), note); err != nil {
			t.Fatal(err)
		}
	}
	id, err := w.Capture(WithSource(verifiedWriter(ctx), Source{Project: "studio"}), note)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.EditMemory(ctx, id.MemoryID, EditMemoryPatch{Memory: new("The Gallery selected a different typeface.")}); err != nil {
		t.Fatal(err)
	}
	s.auto.complete = func(context.Context) dream.Complete { t.Fatal("untrusted writer"); return nil }
	if run, err := s.consolidateOnce(ctx); err != nil || run || s.DreamStatus().Local != 4 {
		t.Fatalf("eligible source error: %+v %v", s.DreamStatus(), err)
	}
}

func TestWithdrawnWhileReviewingRelatedEvidence(t *testing.T) {
	s, w := autoStore(t)
	ctx := WithSource(verifiedWriter(t.Context()), Source{Project: "studio"})
	hide := ""
	s.auto.complete = func(context.Context) dream.Complete {
		return func(_ string, evidence any, step string, _ map[string]any, _ int) (json.RawMessage, int64, error) {
			if step == "checks" {
				if hide != "" {
					t.Fatal("withdrew the context before the check request")
				}
				return []byte(`{"reviews":{"f1":{"statement":"supported","link":"supported"}}}`), 1, nil
			}
			if hide != "" {
				body, _ := json.Marshal(evidence)
				if !strings.Contains(string(body), "old typeface") {
					t.Fatal("missing previous evidence")
				}
				if err := s.SetReviewHidden(ctx, hide, true); err != nil {
					t.Fatal(err)
				}
			}
			return automaticDraft(dream.Fact{Subject: "Gallery", Predicate: "chose", Object: "a typeface", Scope: "Typography", Category: "decision", Kind: "report", Salience: "handoff", Text: "The gallery chose a typeface.", Quotes: []dream.Quote{{ID: "n1", Role: "support", Text: "p001"}}}), 1, nil
		}
	}
	for _, note := range []string{"The Gallery chose the old typeface.", "The Gallery chose a new typeface."} {
		if _, err := w.Capture(ctx, note); err != nil {
			t.Fatal(err)
		}
		if ok, err := s.consolidateOnce(ctx); err != nil || !ok {
			t.Fatalf("missing cycle: %v", err)
		}
		pages, err := s.Reviews(ctx, "studio")
		if err != nil || len(pages) != 1 || pages[0].Hidden != (hide != "") {
			t.Fatalf("unexpected reviews %#v %v", pages, err)
		}
		hide = pages[0].ID
	}
}

func TestCorrectingEitherSideOfADispute(t *testing.T) {
	s, w := autoStore(t)
	ctx := WithSource(verifiedWriter(t.Context()), Source{Project: "studio"})
	for _, body := range []string{"The Gallery poster order is 500 copies per the printer.", "The Gallery poster order is 200 copies per the manager. The discrepancy is unresolved."} {
		if _, err := w.Capture(ctx, body); err != nil {
			t.Fatal(err)
		}
	}
	s.auto.complete = func(context.Context) dream.Complete {
		return func(prompt string, data any, mode string, _ map[string]any, _ int) (json.RawMessage, int64, error) {
			if mode == "checks" {
				return []byte(`{"reviews":{"f1":{"statement":"supported","link":"supported"}}}`), 1, nil
			}
			if strings.Contains(prompt, "second pass") {
				return []byte(`{"facts":[]}`), 1, nil
			}
			d, _ := json.Marshal(data)
			f := dream.Fact{Kind: "report", Category: "state", Scope: "Gallery poster count", Subject: "Gallery", Predicate: "has disputed", Object: "print quantity", Salience: "handoff", Text: "The Gallery poster order is disputed. The manager says 200 copies and the printer says 500.", Quotes: []dream.Quote{{ID: "n2", Role: "support", Text: "p1"}}}
			if strings.Contains(string(d), "mistaken") {
				var packet struct {
					Records []struct {
						ID       string
						Passages map[string]string
					}
				}
				if json.Unmarshal(d, &packet) != nil {
					t.Fatal("invalid test data")
				}
				for _, o := range packet.Records {
					if strings.Contains(o.Passages["p001"], "per the printer") {
						f.Kind = "correction"
						f.Text = "The Gallery confirms 200 copies. The printer was mistaken."
						f.Predicate = "confirmed"
						f.Object = "200 copies"
						f.Quotes = []dream.Quote{{ID: "n1", Role: "support", Text: "p1"}, {ID: o.ID, Role: "earlier", Text: "p1"}}
					}
				}
				if f.Kind != "correction" {
					t.Fatal("missing earlier disputed account")
				}
			}
			return automaticDraft(f), 1, nil
		}
	}
	run := func() {
		t.Helper()
		for range 5 {
			again, err := s.consolidateOnce(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if !again {
				return
			}
		}
		t.Fatal("did not catch up")
	}
	run()
	v, err := s.insights(ctx, "studio", false)
	if err != nil || len(v.rows) != 1 || v.rows[0].Kind != "conflict" || len(v.rows[0].Contrary) != 1 || s.DreamStatus().Conflicts != 1 {
		t.Fatalf("not flagged: %+v %v", v, err)
	}
	if _, ok := v.rows[0].vote(nil); ok {
		t.Fatal("conflict preferred one account")
	}
	// No overview or successful new comparison has arrived yet.
	if _, err = w.Capture(ctx, "The Gallery confirms 200 copies. The printer was mistaken."); err != nil {
		t.Fatal(err)
	}
	brief, err := s.Orient(ctx, OrientQuery{Project: "studio"})
	if err != nil || !strings.Contains(brief.Rendered, "Newer original evidence") || strings.Index(brief.Rendered, "mistaken") > strings.Index(brief.Rendered, "[conflict") {
		t.Fatalf("later original lost: %v %+v", err, brief)
	}
	run()
	v, err = s.insights(ctx, "studio", false)
	if err != nil || len(v.rows) != 1 || v.rows[0].Kind != "correction" || s.DreamStatus().Conflicts != 0 {
		t.Fatalf("correction not applied: %+v %v", v, err)
	}
}

// A writer need not wait for a review, or even be eligible for one, to
// correct older guidance. The only comparison here can happen locally.
func TestLocalCorrectionAfterReview(t *testing.T) {
	s, w := autoStore(t)
	ctx := WithSource(verifiedWriter(t.Context()), Source{Channel: "mcp", Project: "studio"})
	prior, err := w.Capture(ctx, "The Gallery approved printing the summer guide today.")
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	s.auto.complete = func(context.Context) dream.Complete {
		return func(_ string, data any, name string, _ map[string]any, _ int) (json.RawMessage, int64, error) {
			calls++
			if name == "checks" {
				return []byte(`{"reviews":{"f1":{"statement":"supported","link":"supported"}}}`), 1, nil
			}
			return automaticDraft(dream.Fact{Subject: "Gallery", Predicate: "approved printing", Object: "summer guide", Scope: "Summer guide", Category: "decision", Kind: "report", Salience: "handoff", Text: "The Gallery approved printing the summer guide.", Quotes: []dream.Quote{{ID: "n1", Role: "support", Text: "p1"}}}), 1, nil
		}
	}
	if did, err := s.consolidateOnce(ctx); err != nil || !did {
		t.Fatalf("review failed %v", err)
	}
	q := RecallQuery{Project: "studio", Query: "Can we print the summer guide?", K: 3}
	check := func(want string) {
		t.Helper()
		v, err := s.Recall(ctx, q)
		if err != nil || len(v.Findings) != 1 {
			t.Fatalf("review missing %v %+v", err, v)
		}
		f := v.Findings[0]
		if f.PossibleUpdate != want || (want == "") != (len(f.NewerEvidence) == 0) {
			t.Errorf("later note not distinguished, got %+v, want %q", f, want)
		}
		if want != "" && (len(v.Memories) == 0 || v.Memories[0].ID != want || v.Caution == "" || len(f.NewerEvidence) != 1 || f.NewerEvidence[0] != want) {
			t.Errorf("later direct evidence missing: %+v", v)
		}
		if f.Sources[0] != prior.MemoryID {
			t.Error("review was edited by unreviewed text")
		}
		b, err := s.Orient(ctx, OrientQuery{Project: "studio", Task: q.Query})
		if err != nil {
			t.Fatal(err)
		}
		lead, old := strings.Index(b.Rendered, "Newer original evidence"), strings.Index(b.Rendered, "approved printing")
		if old < 0 || want == "" && lead != -1 || want != "" && (lead < 0 || lead > old || !strings.Contains(b.Rendered[:old], "withdrawn")) {
			t.Errorf("wrong order or stale decision for %q: %s", want, b.Rendered)
		}
	}
	check("")
	if _, err = w.Capture(ctx, "Confidential. The Gallery has withdrawn the winter poster."); err != nil {
		t.Fatal(err)
	}
	check("")
	id, err := w.Capture(ctx, "Confidential. Permission to print the summer guide was withdrawn. Wait for a new proof.")
	if err != nil {
		t.Fatal(err)
	}
	if did, err := s.consolidateOnce(ctx); err != nil || did || calls != 2 {
		t.Fatalf("private text sent to reviewer %v %d", err, calls)
	}
	check(id.MemoryID)
	if err = w.Forget(ctx, id.MemoryID); err != nil {
		t.Fatal(err)
	}
	check("")
}
