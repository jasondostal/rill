//go:build integration

package memory

import (
	"errors"
	"testing"
)

func TestReplayJournalIsolation(t *testing.T) {
	ctx := t.Context()
	s := NewFreeform(newTestStore(t).db, nil)
	first, err := s.Capture(WithSource(ctx, Source{Project: "alpha", Model: "writer"}), "draft")
	if err != nil {
		t.Fatal(err)
	}
	project, wording := "beta", "corrected"
	edited, err := s.EditMemory(WithSource(ctx, Source{Model: "editor"}), first.MemoryID, EditMemoryPatch{Memory: &wording, Project: &project})
	if err != nil {
		t.Fatal(err)
	}
	q := ReplayQuery{Before: edited.UpdatedAt, Projects: []string{"alpha"}}
	earlier, err := s.ReplayDream(ctx, q)
	if err != nil || len(earlier.Notes) != 1 || earlier.Notes[0].Memory != "draft" || earlier.Notes[0].Author != "writer" {
		t.Fatalf("earlier: %+v %v", earlier, err)
	}
	q = ReplayQuery{Before: now(), Projects: []string{"beta"}}
	p, err := s.ReplayDream(ctx, q)
	if err != nil || len(p.Notes) != 1 || p.Notes[0].Memory != wording || p.Notes[0].Author != "editor" || len(p.Inputs[0].Events) != 2 {
		t.Fatalf("edited: %+v %v", p, err)
	}
	if _, err := s.PublishDream(ctx, p.ID); !errors.Is(err, ErrInvalidPayload) {
		t.Fatalf("publication accepted: %v", err)
	}
	if _, err := s.SubmitDream(ctx, p.ID, DreamOutput{Model: "fixture", Findings: []Finding{}}); !errors.Is(err, ErrInvalidPayload) {
		t.Fatalf("live submission accepted: %v", err)
	}
	var runs []string
	if err := s.db.First(ctx, "SELECT VALUE id FROM dream_run;", &runs); err != nil || len(runs) != 0 {
		t.Fatal("replay created a live run", err)
	}
	if err := s.Forget(ctx, first.MemoryID); err != nil {
		t.Fatal(err)
	}
	if p, err := s.ReplayDream(ctx, q); err != nil || len(p.Notes) > 0 {
		t.Fatal("forget did not veto historical access", err)
	}
}
