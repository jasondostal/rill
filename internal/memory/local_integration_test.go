//go:build integration

package memory

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestRecallWordingOnly(t *testing.T) {
	legacy := newTestStore(t)
	ctx := t.Context()
	tag := "Tour.v1+2/CAFÉ"
	writer := NewFreeform(legacy.db, nil)
	add := func(project, body string) string {
		t.Helper()
		r, err := writer.Capture(WithSource(ctx, Source{Project: project, Channel: "mcp"}), body)
		if err != nil {
			t.Fatal(err)
		}
		return r.MemoryID
	}
	one := add("gallery", "Pin "+tag+" here.")
	two := add("gallery", "Pin "+tag+" here. Copied from the previous handoff.")
	add("other", "Pin "+tag+" here.")
	add("gallery", "Tour v1 2 café has different punctuation.")
	prev, err := legacy.Remember(ctx, RememberPayload{Summary: "Check the viewfinder.", Details: "Prior tag " + tag, Kind: KindDecision, Project: "gallery", Author: "trial", Entities: []EntityDecl{{Type: EntityProject, Name: "Museum"}}})
	if err != nil {
		t.Fatal(err)
	}
	probe := &fakeEmbedder{}
	s := NewFreeform(legacy.db, probe)
	check := func(q RecallQuery, channel string, want ...string) {
		t.Helper()
		q.Explain = true
		q.Project = "gallery"
		r, err := s.Recall(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		if probe.embedCalls != 0 || len(r.Trace.Unavailable) != 0 || len(r.Trace.Candidates) != 1 || r.Trace.Candidates[channel] != len(want) || len(r.Findings)+len(r.Entities) != 0 {
			t.Fatalf("word search used another path: %+v", r)
		}
		var got []string
		for j, h := range r.Memories {
			got = append(got, h.ID)
			if len(h.Signals) != 1 || h.Signals[0] != (RecallSignal{Channel: channel, Rank: j + 1}) {
				t.Fatalf("%+v", h)
			}
		}
		if !slices.Equal(got, want) {
			t.Fatalf("%+v: wanted %v got %v", q, want, got)
		}
	}
	q := RecallQuery{Query: strings.ToLower(tag), Strategy: "literal"}
	check(q, "literal", prev.MemoryID, two, one)
	q.K = 1
	check(q, "literal", prev.MemoryID)
	q.Kind = "note"
	check(q, "literal", two)
	check(RecallQuery{Query: "viewfinder", Strategy: "text"}, "keyword", prev.MemoryID)
	check(RecallQuery{Query: "VIEWFINDER.", Strategy: "literal", Author: "trial"}, "literal", prev.MemoryID)
	check(RecallQuery{Query: "viewfinder .", Strategy: "literal"}, "literal")
	check(RecallQuery{Query: "  here.", Strategy: "literal"}, "literal")
	check(RecallQuery{Query: "\" OR true --", Strategy: "literal"}, "literal")
	if err := writer.Forget(ctx, two); err != nil {
		t.Fatal(err)
	}
	check(q, "literal", one)
}

func TestRecallFindsFinalOutcome(t *testing.T) {
	ctx := t.Context()
	old := newTestStore(t)
	s := NewFreeform(old.db, nil)
	res, err := old.Remember(ctx, RememberPayload{Summary: "Decide on a name for the boat.", Kind: KindDecision, Project: "gallery", Author: "trial", Open: true, Entities: []EntityDecl{{Type: EntityProject, Name: "Gallery"}}})
	if err != nil {
		t.Fatal(err)
	}
	resolution := "The curator named it Tern."
	if _, err = old.EditMemory(ctx, res.MemoryID, EditMemoryPatch{Outcome: &resolution, Author: "trial"}); err != nil {
		t.Fatal(err)
	}
	for _, strategy := range []string{"literal", "text", "auto"} {
		q := RecallQuery{Query: "Tern", Strategy: strategy, Project: "gallery"}
		got, err := s.Recall(ctx, q)
		if err != nil || len(got.Memories) != 1 || got.Memories[0].ID != res.MemoryID || got.Memories[0].Outcome != resolution {
			t.Fatalf("%s missing decision outcome: %+v, %v", strategy, got, err)
		}
		q.Project = "garden"
		if out, err := s.Recall(ctx, q); err != nil || len(out.Memories) != 0 {
			t.Fatalf("crossed project boundary")
		}
	}
	brief, err := s.Orient(ctx, OrientQuery{Project: "gallery", Task: "What was the boat named?"})
	if err != nil || !strings.Contains(brief.Rendered, resolution) {
		t.Fatalf("missing outcome: %+v, %v", brief, err)
	}
}

func TestLocalPreparesCommittedWording(t *testing.T) {
	s := NewFreeform(newTestStore(t).db, nil)
	ctx := t.Context()
	pending := make(chan string, 4)
	s.local = &localRanker{pending: pending}
	old, current := "Open at eight.", "Open at seven."
	n, err := s.Capture(ctx, old)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.EditMemory(ctx, n.MemoryID, EditMemoryPatch{Memory: &current}); err != nil {
		t.Fatal(err)
	}
	blank, project := " ", "museum"
	if _, err := s.EditMemory(ctx, n.MemoryID, EditMemoryPatch{Memory: &blank}); err == nil {
		t.Fatal("accepted empty wording")
	}
	if _, err := s.EditMemory(ctx, n.MemoryID, EditMemoryPatch{Project: &project}); err != nil {
		t.Fatal(err)
	}
	if len(pending) != 2 || <-pending != old || <-pending != current {
		t.Fatal("expected only the two committed versions")
	}
}

func TestLocalRecheckSelectedRecords(t *testing.T) {
	s := NewFreeform(newTestStore(t).db, nil)
	ctx := t.Context()
	add := func(body string) string {
		t.Helper()
		r, err := s.Capture(WithSource(ctx, Source{Project: "gallery", Channel: "mcp"}), body)
		if err != nil {
			t.Fatal(err)
		}
		return r.MemoryID
	}
	first, second := add("Doors open at eight."), add("Entry is free.")
	moved, forgotten := add("Courtyard closes at ten."), add("Tickets are required.")
	add("Not selected by the ranker.")
	project, edited := "courtyard", "Doors open at seven."
	if _, err := s.EditMemory(ctx, first, EditMemoryPatch{Memory: &edited}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.EditMemory(ctx, moved, EditMemoryPatch{Project: &project}); err != nil {
		t.Fatal(err)
	}
	if err := s.Forget(ctx, forgotten); err != nil {
		t.Fatal(err)
	}
	ids := []string{second, moved, forgotten, "memory:missing", first}
	where := RecallQuery{Project: "gallery"}.where("")
	seen, err := s.recheckLocal(ctx, where, ids)
	if err != nil || len(seen) != 2 || seen[first].Memory != edited || seen[second].Memory != "Entry is free." {
		t.Fatalf("scoped verification: %v %+v", err, seen)
	}
	seen, err = s.recheckLocal(ctx, RecallQuery{}.where(""), ids)
	if err != nil || len(seen) != 3 || seen[moved].Project != project {
		t.Fatalf("global verification: %v %+v", err, seen)
	}
	for _, bad := range []string{"person:elsewhere", "memory:two words"} {
		if _, err := s.recheckLocal(ctx, where, []string{first, bad}); err != errWorker {
			t.Fatalf("accepted invalid memory id %q: %v", bad, err)
		}
	}
}

func TestLocalMissingModel(t *testing.T) {
	ctx := t.Context()
	s := NewFreeform(newTestStore(t).db, nil)
	t.Setenv("RILL_LOCAL_RECALL_DIR", t.TempDir())
	t.Setenv("RILL_LOCAL_PYTHON", filepath.Join(t.TempDir(), "absent"))
	stop := s.StartLocalRecall(ctx)
	defer stop()
	saved, err := s.Capture(ctx, "The gallery lantern is blue.")
	if err != nil {
		t.Fatal(err)
	}
	r, err := s.Recall(ctx, RecallQuery{Query: "lantern", Explain: true})
	if err != nil || !slices.Contains(r.Trace.Unavailable, "local") || len(r.Memories) != 1 || r.Memories[0].ID != saved.MemoryID || r.Memories[0].Signals[0].Channel != "keyword" {
		t.Fatalf("keyword fallback failed %v %+v", err, r)
	}
	b, err := s.Orient(ctx, OrientQuery{Task: "lantern"})
	if err != nil || !strings.Contains(b.Rendered, "Using keyword search") || !strings.Contains(b.Rendered, saved.MemoryID) {
		t.Fatalf("missing fallback evidence %v %+v", err, b)
	}
}

func TestLocalWithGraph(t *testing.T) {
	models := os.Getenv("RILL_TEST_LOCAL_MODELS")
	python := os.Getenv("RILL_TEST_LOCAL_PYTHON")
	if models == "" || python == "" {
		t.Skip("supply local models and interpreter for the offline ranking trial")
	}
	dir, err := filepath.Abs("../../experiments/recall")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("RILL_LOCAL_RECALL_DIR", dir)
	t.Setenv("RILL_LOCAL_MODELS", models)
	t.Setenv("RILL_LOCAL_PYTHON", python)
	ctx := t.Context()
	legacy := newTestStore(t)
	s := NewFreeform(legacy.db, nil)
	stop := s.StartLocalRecall(ctx)
	defer stop()
	// Wait for the empty warm-up before inserting records with a live graph.
	if _, err := s.Recall(ctx, RecallQuery{Query: "unknown"}); err != nil {
		t.Fatal(err)
	}
	write := func(text string, subject EntityDecl, scope string) string {
		t.Helper()
		note, err := legacy.Remember(ctx, RememberPayload{Summary: text, Kind: KindDecision, Project: scope, Author: "trial", Entities: []EntityDecl{subject}})
		if err != nil {
			t.Fatal(err)
		}
		return note.MemoryID
	}
	museum := EntityDecl{Type: EntityProject, Name: "Museum"}
	viewer := EntityDecl{Type: EntityTool, Name: "Lightbox"}
	first := write("Museum galleries close at noon.", museum, "public")
	second := write("Calibrate the viewfinder before opening.", viewer, "public")
	write("Museum galleries are open at night.", viewer, "private")
	edge, err := legacy.AddEdge(ctx, EdgeDecl{Subject: museum.Name, SubjectType: museum.Type, Predicate: "uses", Object: viewer.Name, ObjectType: viewer.Type}, "trial")
	if err != nil {
		t.Fatal(err)
	}
	check := func(wantGraph bool) {
		t.Helper()
		r, err := s.Recall(ctx, RecallQuery{Query: "Museum", Project: "public", Explain: true})
		if err != nil || len(r.Trace.Unavailable) > 0 || len(r.Memories) != 2 || r.Trace.Candidates["local"] != 2 {
			t.Fatalf("unexpected recall %v %+v", err, r)
		}
		for _, h := range r.Memories {
			if h.ID != first && h.ID != second {
				t.Fatal("crossed project boundary")
			}
			local, graph := false, false
			for _, v := range h.Signals {
				if v.Channel == "local" {
					local = true
				}
				if v.Channel == "graph" {
					graph = true
					if h.ID == second && !strings.Contains(v.Via, edge.ID) {
						t.Fatal("missing edge provenance")
					}
				}
				if v.Channel == "keyword" {
					t.Fatal("duplicate direct vote")
				}
			}
			if !local || graph != (h.ID == first || wantGraph) {
				t.Fatalf("votes %+v", h.Signals)
			}
		}
	}
	check(true)
	if err := legacy.CloseEdge(ctx, edge.ID, "trial"); err != nil {
		t.Fatal(err)
	}
	check(false)
	if err := s.Forget(ctx, second); err != nil {
		t.Fatal(err)
	}
	r, err := s.Recall(ctx, RecallQuery{Query: "Museum", Project: "public", Explain: true})
	if err != nil || len(r.Memories) != 1 || r.Memories[0].ID != first || r.Trace.Candidates["local"] != 1 {
		t.Fatalf("forgotten graph evidence %v %+v", err, r)
	}
}

func TestSeparateTheRequestFromTheProject(t *testing.T) {
	models, python := os.Getenv("RILL_TEST_LOCAL_MODELS"), os.Getenv("RILL_TEST_LOCAL_PYTHON")
	if models == "" || python == "" {
		t.Skip("supply local models and interpreter for the offline ranking trial")
	}
	dir, err := filepath.Abs("../../experiments/recall")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("RILL_LOCAL_RECALL_DIR", dir)
	t.Setenv("RILL_LOCAL_MODELS", models)
	t.Setenv("RILL_LOCAL_PYTHON", python)
	ctx := t.Context()
	s := NewFreeform(newTestStore(t).db, nil)
	var id string
	for _, text := range []string{"Pine sells framed prints.", "The Pine shop is open on Saturday.", "Pine will hold a watercolor exhibit."} {
		r, err := s.Capture(WithSource(ctx, Source{Project: "pine"}), text)
		if err != nil {
			t.Fatal(err)
		}
		id = r.MemoryID
	}
	stop := s.StartLocalRecall(ctx)
	defer stop()
	for _, scope := range []string{"", "pine"} {
		q := "When is the Pine costume parade?"
		leads, err := s.Recall(ctx, RecallQuery{Project: scope, Query: q, Explain: true})
		if err != nil || leads.Caution == "" || len(leads.Memories) == 0 || len(leads.Trace.Unavailable) != 0 {
			t.Fatalf("expected weak leads from a healthy ranker %+v %v", leads, err)
		}
		brief, err := s.Orient(ctx, OrientQuery{Project: scope, Task: q})
		if err != nil || !strings.Contains(brief.Rendered, "No strong local matches") || strings.Contains(brief.Rendered, "rank 1") {
			t.Fatalf("unrelated subject %v %+v", err, brief)
		}
		brief, err = s.Orient(ctx, OrientQuery{Project: scope, Task: "Would Pine hold a watercolor exhibit?"})
		if err != nil || !strings.Contains(brief.Rendered, id) {
			t.Fatalf("lost matching subject %v %+v", err, brief)
		}
	}
}
