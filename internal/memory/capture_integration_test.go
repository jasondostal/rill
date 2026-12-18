//go:build integration

package memory

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jasondostal/rill/internal/auth"
)

type captureEmbedder struct {
	fakeEmbedder
	text string
}

func (f *captureEmbedder) Embed(ctx context.Context, text string) ([]float64, error) {
	f.text = text
	return f.fakeEmbedder.Embed(ctx, text)
}

func TestCaptureRoundTrip(t *testing.T) {
	db := newTestStore(t).db
	emb := &captureEmbedder{fakeEmbedder: fakeEmbedder{err: errors.New("offline")}}
	s := NewFreeform(db, emb)
	ctx := auth.WithIdentity(t.Context(), auth.Identity{Type: "bearer", Name: "trial-token"})
	ctx = WithSource(ctx, Source{Channel: "mcp", Project: "alpha", Harness: "trial-client"})
	text := "  Updated the dev database today.\r\n" + strings.Repeat("⚙️ a\t", 250) + "tailmarker <&> \"abc\" \\n  \n"
	res, err := s.Capture(ctx, text)
	if err != nil {
		t.Fatal(err)
	}
	if emb.text != text {
		t.Fatal("embedder did not receive the entire note")
	}
	m, err := s.GetMemory(ctx, res.MemoryID)
	if err != nil || m == nil {
		t.Fatalf("get: %v %+v", err, m)
	}
	if m.Original != text || m.Memory != text || m.Summary != "" || m.Kind != "note" || m.Author != "" || m.Source != "mcp" || m.Project != "alpha" || m.ValidFrom != nil || m.CreatedAt.IsZero() || len(m.MentionedEntities) != 0 {
		t.Fatalf("capture: %+v", m)
	}
	var events []struct{ Caller, Harness string }
	if err := db.First(ctx, "SELECT caller, harness FROM memory_event;", &events); err != nil || len(events) != 1 || events[0].Caller != "bearer/trial-token" || events[0].Harness != "trial-client" {
		t.Fatalf("provenance: %v %+v", err, events)
	}
	hits, err := s.Recall(ctx, RecallQuery{Query: "tailmarker", Project: "alpha"})
	if err != nil || len(hits.Memories) != 1 || hits.Memories[0].Memory != text || hits.Memories[0].ValidFrom != nil || hits.Memories[0].Source != "mcp" || len(hits.Entities) != 0 {
		t.Fatalf("recall: %v %+v", err, hits)
	}
	other, err := s.Recall(ctx, RecallQuery{Query: "tailmarker", Project: "beta"})
	if err != nil || len(other.Memories) != 0 {
		t.Fatalf("cross-project recall: %v %+v", err, other)
	}

	checkBrief := func(project string, present bool) {
		t.Helper()
		brief, err := s.Orient(ctx, OrientQuery{Project: project})
		if err != nil || strings.Contains(brief.Rendered, "Updated the dev database") != present || strings.Contains(brief.Rendered, "declare it") {
			t.Fatalf("brief: %v %+v", err, brief)
		}
	}
	checkBrief("alpha", true)
	checkBrief("alpha", true)
	checkBrief("beta", false)
	checkBrief("", false) // General orientation no longer dumps project activity.

	revised := "Correction: the upgrade was on the laptop."
	yes := true
	edited, err := s.EditMemory(ctx, res.MemoryID, EditMemoryPatch{Memory: &revised, Pinned: &yes})
	if err != nil || edited.Original != text || edited.Memory != revised || !edited.Pinned {
		t.Fatalf("edit: %v %+v", err, edited)
	}
	checkBrief("alpha", false)
	if err := s.Forget(ctx, res.MemoryID); err != nil {
		t.Fatal(err)
	}
	if m, err := s.GetMemory(ctx, res.MemoryID); err != nil || m != nil {
		t.Fatalf("forgotten original exposed: %v %+v", err, m)
	}
	if hits, err := s.Recall(ctx, RecallQuery{Query: "laptop"}); err != nil || len(hits.Memories) > 0 {
		t.Fatalf("forgotten recall: %v %+v", err, hits)
	}
	if brief, err := s.Orient(ctx, OrientQuery{Project: "alpha"}); err != nil || strings.Contains(brief.Rendered, "laptop") {
		t.Fatalf("forgotten brief: %v %+v", err, brief)
	}
	var history []struct{ Action, Body, Patch string }
	if err := db.First(ctx, "SELECT action, body, patch, recorded_at FROM memory_event ORDER BY recorded_at;", &history); err != nil || len(history) != 3 || history[0].Body != text || history[1].Action != "edit" || !strings.Contains(history[1].Patch, revised) || history[2].Action != "forget" {
		t.Fatalf("history: %v %+v", err, history)
	}
	if _, err := db.SQL(ctx, "UPDATE memory_event SET body = 'changed' WHERE action = 'capture';", true); err == nil {
		t.Fatal("original text was mutable")
	}
}

func TestCaptureTemporalRecall(t *testing.T) {
	s := NewFreeform(newTestStore(t).db, nil)
	ctx := WithSource(t.Context(), Source{Channel: "rest", Model: "example-model"})
	res, err := s.Capture(ctx, "Installed the update.")
	if err != nil {
		t.Fatal(err)
	}
	m, err := s.GetMemory(ctx, res.MemoryID)
	if err != nil || m.Author != "example-model" || m.Project != "" || m.Source != "rest" {
		t.Fatalf("source: %v %+v", err, m)
	}
	start := time.Date(2025, 6, 2, 0, 0, 0, 0, time.UTC)
	end := start.Add(time.Hour)
	_, err = s.Remember(ctx, RememberPayload{Kind: KindDecision, Summary: "Tested backdatedfixture", Author: "fixture", ValidFrom: &start, ValidUntil: &end})
	if err != nil {
		t.Fatal(err)
	}
	hits, err := s.Recall(ctx, RecallQuery{Query: "backdatedfixture"})
	if err != nil || len(hits.Memories) != 1 {
		t.Fatalf("recall: %v %+v", err, hits)
	}
	hit := hits.Memories[0]
	if hit.ValidFrom == nil || !hit.ValidFrom.Equal(start) || hit.ValidUntil == nil || !hit.ValidUntil.Equal(end) || hit.CreatedAt == "" || hit.Source != "" {
		t.Fatalf("times: %+v", hit)
	}
}

func TestCaptureVector(t *testing.T) {
	vec := make([]float64, 1536)
	vec[0] = 1
	s := NewFreeform(newTestStore(t).db, &fakeEmbedder{vec: vec})
	ctx := WithSource(t.Context(), Source{Channel: "mcp"})
	res, err := s.Capture(ctx, "A small upgrade.")
	if err != nil {
		t.Fatal(err)
	}
	hits, err := s.Recall(ctx, RecallQuery{Query: "unrelatedword"})
	if err != nil || len(hits.Memories) != 1 || hits.Memories[0].ID != res.MemoryID || hits.Memories[0].Distance == nil || hits.Memories[0].Source != "mcp" {
		t.Fatalf("vector recall: %v %+v", err, hits)
	}
}

func TestBriefDeliberateState(t *testing.T) {
	s := NewFreeform(newTestStore(t).db, nil)
	ctx := t.Context()
	for _, p := range []RememberPayload{
		{Kind: KindRule, Summary: "Global rule"},
		{Kind: KindRule, Summary: "Other project rule", Project: "beta"},
		{Kind: KindIdea, Summary: "Today task", Project: "alpha", Due: FlexDate{Time: now().Add(-time.Hour)}},
		{Kind: KindIdea, Summary: "Snoozed task", Project: "alpha", Due: FlexDate{Time: now().Add(time.Hour)}},
		{Kind: KindIdea, Summary: "Other project task", Project: "beta", Open: true},
		{Kind: KindDecision, Summary: "Open item", Project: "alpha", Open: true},
	} {
		p.Author = "test"
		if _, err := s.Remember(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Capture(ctx, "Unscoped item"); err != nil {
		t.Fatal(err)
	}
	brief, err := s.Orient(ctx, OrientQuery{Project: "alpha"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Global rule", "Today task", "Open item"} {
		if strings.Count(brief.Rendered, want) != 1 {
			t.Errorf("want %q once in %s", want, brief.Rendered)
		}
	}
	for _, unwanted := range []string{"Snoozed", "Other project", "Unscoped", "Entities", "Since last orient"} {
		if strings.Contains(brief.Rendered, unwanted) {
			t.Errorf("unexpected %q in %s", unwanted, brief.Rendered)
		}
	}
}

func TestCaptureAtomicity(t *testing.T) {
	s := NewFreeform(newTestStore(t).db, nil)
	ctx := t.Context()
	ts := now()
	id := newMemoryID(ts)
	_, event := eventInsert(ctx, id, "capture", ts, "test", "")
	if err := s.commitEvent(ctx, event, "CREATE "+id+" SET summary = '';"); err == nil {
		t.Fatal("invalid projection accepted")
	}
	var rows []struct{ ID string }
	if err := s.db.First(ctx, "SELECT id FROM memory_event;", &rows); err != nil || len(rows) != 0 {
		t.Fatalf("orphaned source: %v %v", err, rows)
	}
}
