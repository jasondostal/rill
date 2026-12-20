//go:build integration

package memory

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/jasondostal/rill/internal/dream"
)

func TestScopedRulesDoNotReturnAsGlobalGuidance(t *testing.T) {
	ctx := t.Context()
	s := NewFreeform(newTestStore(t).db, nil)
	add := func(kind Kind, project, summary string) string {
		t.Helper()
		r, err := s.Remember(ctx, RememberPayload{Kind: kind, Author: "fixture", Summary: summary, Project: project})
		if err != nil {
			t.Fatal(err)
		}
		return r.MemoryID
	}
	global := add(KindRule, "", "Gallery guides use the new printshop.")
	local := add(KindRule, "previous", "Gallery guides use the old printshop.")
	note := add(KindFact, "previous", "Gallery guides used a local printer in March.")
	check := func(q RecallQuery, want ...string) {
		t.Helper()
		q.Query = "Gallery guides"
		got, err := s.Recall(ctx, q)
		if err != nil || len(got.Memories) != len(want) {
			t.Fatalf("query %+v got %+v %v", q, got, err)
		}
		for _, v := range got.Memories {
			if !slices.Contains(want, v.ID) {
				t.Fatalf("unexpected record %s", v.ID)
			}
		}
	}
	check(RecallQuery{}, global, note)
	check(RecallQuery{Project: "previous"}, local, note)
	check(RecallQuery{Kind: KindRule}, global, local)
	check(RecallQuery{Strategy: "literal"}, global, local, note)
	check(RecallQuery{Strategy: "text"}, global, local, note)
}

func TestUnconfirmedAmountKeepsSearchAndWithholdsConclusion(t *testing.T) {
	s := NewFreeform(newTestStore(t).db, nil)
	ctx := t.Context()
	const note = "Museum ticket printer returned HTTP 200 on Monday."
	if _, err := s.Capture(ctx, note); err != nil {
		t.Fatal(err)
	}
	const query = "Did the museum ticket printer cost $200?"
	r, err := s.Recall(ctx, RecallQuery{Query: query})
	if err != nil || len(r.Memories) != 1 || !strings.Contains(r.Caution, "amount") {
		t.Fatalf("missing raw lead or caution: %v %+v", err, r)
	}
	b, err := s.Orient(ctx, OrientQuery{Task: query})
	if err != nil || strings.Contains(b.Rendered, note) {
		t.Fatalf("status code as a price: %v %+v", err, b)
	}
}

func TestBareStartUsesPublishedIntroductionWithoutAutomaticExtras(t *testing.T) {
	s, writer := autoStore(t)
	ctx := verifiedWriter(t.Context())
	profile, err := writer.Capture(ctx, "Rowan operates the gallery.")
	if err != nil {
		t.Fatal(err)
	}
	const detail = "Rowan leads the evening collaboration group."
	if _, err := writer.Capture(ctx, detail); err != nil {
		t.Fatal(err)
	}
	s.auto.complete = func(context.Context) dream.Complete {
		return func(_ string, _ any, name string, _ map[string]any, _ int) (json.RawMessage, int64, error) {
			if name == "checks" {
				return []byte(`{"reviews":{"f1":{"statement":"supported","link":"supported"}}}`), 1, nil
			}
			return automaticDraft(dream.Fact{
				Category: "identity", Kind: "report", Scope: "Gallery", Salience: "standing",
				Subject: "Rowan", Predicate: "leads", Object: "the evening collaboration group",
				Text: detail, Quotes: []dream.Quote{{ID: "n1", Role: "support", Text: "p1"}},
			}), 1, nil
		}
	}
	if worked, err := s.consolidateOnce(ctx); err != nil || !worked {
		t.Fatalf("automatic finding %v", err)
	}
	if r, err := s.Orient(ctx, OrientQuery{}); err != nil || !strings.Contains(r.Rendered, detail) {
		t.Fatal("no automatic introduction in absence of a published one")
	}
	p, err := s.PrepareSelectedDream(ctx, "", []string{profile.MemoryID})
	if err != nil {
		t.Fatal(err)
	}
	d := DreamOutput{Model: "reviewer", Findings: []Finding{{
		Section: "identity", Kind: "report", Scope: "Gallery", Text: "Rowan operates the gallery.", Sources: []string{profile.MemoryID},
	}}}
	if _, err = s.SubmitDream(ctx, p.ID, d); err != nil {
		t.Fatal(err)
	}
	if _, err = s.PublishDream(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	for _, task := range []string{"", "Can you orient?", "What are we working on right now?", "Where did we leave off?"} {
		r, err := s.Orient(ctx, OrientQuery{Task: task})
		if err != nil || !strings.Contains(r.Rendered, d.Findings[0].Text) || strings.Contains(r.Rendered, detail) {
			t.Fatal("expected only the selected introduction")
		}
	}
	if r, err := s.Recall(ctx, RecallQuery{Query: "evening collaboration group"}); err != nil || len(r.Memories) == 0 || len(r.Findings) == 0 {
		t.Fatal("topic search lost relevant personal evidence")
	}
}

func TestArchiveCoverageAndSeparateCharges(t *testing.T) {
	s, writer := autoStore(t)
	ctx := WithSource(t.Context(), Source{Channel: "mcp", Project: "studio"})
	for _, text := range []string{"The gallery booked its first exhibit.", "The gallery cancelled its first exhibit."} {
		if _, err := writer.Capture(ctx, text); err != nil {
			t.Fatal(err)
		}
	}
	check := func(more bool) DreamStatus {
		t.Helper()
		ok, err := s.consolidateOnce(ctx)
		if err != nil || ok != more {
			t.Fatalf("work=%v, want %v, err=%v", ok, more, err)
		}
		d := s.DreamStatus()
		if d.Active != 2 || d.Active != d.Reviewed+d.Unreviewed || d.Unreviewed != d.Local+d.Pending {
			t.Fatalf("coverage %+v", d)
		}
		return d
	}
	if d := check(false); d.AllSources || d.Unreviewed != 2 || d.Pending != 0 || d.BackfillSpend != nil {
		t.Fatalf("missed unreviewed sources %+v", d)
	}
	if err := s.db.First(ctx, "CREATE dream_meter:backfill SET day='2025-01-01', used=800000, total=800000, calls=100 RETURN NONE;", nil); err != nil {
		t.Fatal(err)
	}
	p, err := dream.ReadPolicy(strings.NewReader(`{"daily_cents":1,"all_sources":true}`))
	if err != nil {
		t.Fatal(err)
	}
	s.auto.policy = p
	calls := 0
	s.auto.complete = func(context.Context) dream.Complete {
		return func(_ string, data any, name string, _ map[string]any, _ int) (json.RawMessage, int64, error) {
			body, _ := json.Marshal(data)
			if strings.Count(string(body), `"new":true`) != 1 || !strings.Contains(string(body), `"new":false`) || name != "facts" {
				t.Fatal("expected one target and one comparison")
			}
			calls++
			return []byte(`{"facts":[]}`), 0, nil
		}
	}
	for i := 0; i <= 2; i++ {
		d := check(i < 2)
		if !d.AllSources || d.Local != 0 || d.Reviewed != i || d.Facts != 0 || d.Approved != 0 {
			t.Fatalf("unexpected credit %+v", d)
		}
		if d.BackfillSpend == nil || d.BackfillSpend.Total != 800000 || d.Spend.Total != 0 || d.DailyCents != 1 {
			t.Fatalf("wrong ledger %+v", d)
		}
		d.BackfillSpend.Total = 0
		if s.DreamStatus().BackfillSpend.Total != 800000 {
			t.Fatal("mutable status")
		}
	}
	if calls != 2 {
		t.Fatalf("calls %d", calls)
	}
}
