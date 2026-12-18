//go:build integration

package memory

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func TestFreeformQuestionRecall(t *testing.T) {
	ctx := t.Context()
	structured := newTestStore(t)
	s := NewFreeform(structured.db, nil)
	capture := func(p, text string) string {
		t.Helper()
		r, err := s.Capture(WithSource(ctx, Source{Project: p, Model: "writer"}), text)
		if err != nil {
			t.Fatal(err)
		}
		return r.MemoryID
	}
	one := capture("garden", "A copper lantern belongs near the gate.")
	cutoff := now()
	two := capture("garden", "The lantern now uses a blue bulb.")
	capture("outside", "A blue copper lantern belongs by the other gate.")
	gone := capture("garden", "A blue copper lantern.")
	if err := s.Forget(ctx, gone); err != nil {
		t.Fatal(err)
	}
	q := RecallQuery{Project: "garden", Query: "What did we decide about the copper lantern and the blue bulb?", Explain: true}
	check := func(q RecallQuery, want ...string) {
		t.Helper()
		r, err := s.Recall(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		if slices.Contains(r.Trace.Unavailable, "keyword") || len(r.Memories) != len(want) {
			t.Fatalf("query %q, got %+v wanted %v", q.Query, r, want)
		}
		for _, hit := range r.Memories {
			if !slices.Contains(want, hit.ID) || hit.Project != q.Project || len(hit.Signals) != 1 || hit.Signals[0].Channel != "keyword" || hit.Distance != nil {
				t.Fatalf("wrong match %+v", hit)
			}
		}
	}
	check(q, one, two)
	q.Before = &FlexDate{Time: cutoff}
	check(q, one)
	q.Before = nil
	q.Author = "unknown"
	check(q)
	q.Author = ""
	q.Since = &FlexDate{Time: now().Add(time.Hour)}
	check(q)
	q.Since = nil
	q.Query = "copper lantern"
	check(q, one)
	q.Query = "the or a"
	check(q)
	q.Query = "What did we decide on the blue bulb?"
	base, err := structured.Recall(ctx, q)
	if err != nil || len(base.Memories) != 0 {
		t.Fatalf("structured query changed: %v, %v", base, err)
	}
}

func TestTaskEvidenceVisibility(t *testing.T) {
	ctx := t.Context()
	db := newTestStore(t).db
	writes := NewFreeform(db, nil)
	capture := func(project, text string) string {
		t.Helper()
		r, err := writes.Capture(WithSource(ctx, Source{Project: project}), text)
		if err != nil {
			t.Fatal(err)
		}
		return r.MemoryID
	}
	visible := capture("porch", "Use a bronze fixture near the door.")
	other := capture("shed", "The door there needs an iron fixture.")
	snoozed := capture("porch", "Find another fixture after the holiday.")
	future := now().Add(48 * time.Hour).Format(time.RFC3339)
	if _, err := writes.EditMemory(ctx, snoozed, EditMemoryPatch{Due: &future}); err != nil {
		t.Fatal(err)
	}
	embedder := &fakeEmbedder{}
	reader := NewFreeform(db, embedder)
	read := func(q OrientQuery) string {
		t.Helper()
		r, err := reader.Orient(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		if embedder.embedCalls != 0 || embedder.batchCalls != 0 {
			t.Fatal("task leaked to an embedding service")
		}
		return r.Rendered
	}
	q := OrientQuery{Task: "What did we decide about the fixture for the door?"}
	all := read(q)
	if !strings.Contains(all, visible) || !strings.Contains(all, other) || strings.Contains(all, snoozed) || strings.Contains(all, "0001-01-01") {
		t.Fatalf("global task %s", all)
	}
	q.Project = "porch"
	if s := read(q); !strings.Contains(s, visible) || strings.Contains(s, other) || strings.Contains(s, snoozed) {
		t.Fatal(s)
	}
	if s := read(OrientQuery{Project: q.Project}); strings.Contains(s, "## Task evidence") || !strings.Contains(s, visible) {
		t.Fatal(s)
	}
	if err := writes.Forget(ctx, visible); err != nil {
		t.Fatal(err)
	}
	if s := read(q); strings.Contains(s, visible) || !strings.Contains(s, "No strong keyword matches") {
		t.Fatal(s)
	}
}
