//go:build integration

package memory

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestGraphSnapshot(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	read := func(n int) *GraphSnapshot {
		t.Helper()
		g, err := s.Graph(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(g.Edges) != n || g.Nodes == nil || g.Sources == nil || g.Edges == nil {
			t.Fatalf("unexpected snapshot: %+v", g)
		}
		b, err := json.Marshal(g)
		if err != nil || bytes.Contains(b, []byte("body-canary")) {
			t.Fatalf("leaked a note: %s %v", b, err)
		}
		return g
	}
	read(0)
	uses := EdgeDecl{Subject: "Night Sky", SubjectType: EntityProject, Predicate: "uses", Object: "Scope", ObjectType: EntityTool}
	res, err := s.Remember(ctx, RememberPayload{
		Project: "garden", Author: "fixture", Kind: KindFact, Summary: "body-canary",
		Entities: []EntityDecl{{Name: "Night Sky", Type: EntityProject, Aliases: []string{"Stars"}}, {Name: "Scope", Type: EntityTool}},
		Edges:    []EdgeDecl{uses},
	})
	if err != nil {
		t.Fatal(err)
	}
	g := read(1)
	e := g.Edges[0]
	if len(g.Nodes) != 2 || !slices.Contains(g.Nodes[0].Aliases, "Stars") || e.Subject != g.Nodes[0].ID || e.Object != g.Nodes[1].ID ||
		e.Predicate != "uses" || !e.Active || e.Source == "" || g.Sources[e.Source].Project != "garden" {
		t.Fatalf("bad graph: %+v", g)
	}
	for _, node := range g.Nodes {
		if !slices.Equal(node.Mentions, []string{e.Source}) {
			t.Fatalf("missing mention: %+v", node)
		}
	}
	uses.Predicate = "calibrates"
	if _, err := s.AddEdge(ctx, uses, "fixture"); err != nil {
		t.Fatal(err)
	}
	if err := s.CloseEdge(ctx, e.ID, "fixture"); err != nil {
		t.Fatal(err)
	}
	closed := read(2)
	if !slices.ContainsFunc(closed.Edges, func(x GraphEdge) bool { return x.ID == e.ID && !x.Active && x.ValidUntil != nil }) {
		t.Fatalf("missing history: %+v", closed)
	}
	if err := s.Forget(ctx, res.MemoryID); err != nil {
		t.Fatal(err)
	}
	g = read(1)
	if len(g.Sources) != 0 || g.Edges[0].Predicate != "calibrates" || !g.Edges[0].Active || g.Edges[0].Source != "" ||
		slices.ContainsFunc(g.Nodes, func(n GraphNode) bool { return len(n.Mentions) > 0 }) {
		t.Fatalf("forgotten source or lost direct edge: %+v", g)
	}
}

func TestGraphVisibilityAcrossSurfaces(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	link := EdgeDecl{Subject: "Observatory", SubjectType: EntityProject, Predicate: "uses", Object: "Lens", ObjectType: EntityTool}
	res, err := s.Remember(ctx, RememberPayload{
		Summary: "The observatory uses a lens.", Author: "fixture", Kind: KindFact,
		Entities: []EntityDecl{{Name: "Observatory", Type: EntityProject}, {Name: "Lens", Type: EntityTool}, {Name: "Mirror", Type: EntityTool}},
		Edges:    []EdgeDecl{link},
	})
	if err != nil {
		t.Fatal(err)
	}
	link.Predicate = "calibrates"
	for _, name := range []string{"Lens", "Mirror"} {
		link.Object = name
		if _, err = s.AddEdge(ctx, link, "fixture"); err != nil {
			t.Fatal(err)
		}
	}
	// Legacy imports can leave open edges attached to retired entities.
	// A future end date also leaves an edge current until that date.
	if _, err = s.db.SQL(ctx, `UPDATE tool SET merged_into = `+entityRecID(EntityTool, "Lens")+` WHERE name = 'Mirror';
		UPDATE assertion SET valid_until = time::now() + 1d;`, true); err != nil {
		t.Fatal(err)
	}
	check := func(want int) {
		t.Helper()
		graph, err := s.Graph(ctx)
		if err != nil || len(graph.Edges) != want || slices.ContainsFunc(graph.Edges, func(e GraphEdge) bool { return !e.Active }) {
			t.Fatalf("graph: want %d current edges, got %+v, %v", want, graph, err)
		}
		stats, err := s.Stats(ctx, StatsQuery{Days: 1})
		if err != nil || stats.KPIs.Relations != want || stats.KPIs.Entities != len(graph.Nodes) {
			t.Errorf("dashboard: want %d current links on %d nodes, got %+v, %v", want, len(graph.Nodes), stats, err)
		}
		detail, err := s.GetEntity(ctx, "Observatory", EntityProject)
		if err != nil || detail == nil || len(detail.Edges) != want || slices.ContainsFunc(detail.Edges, func(e EntityEdge) bool { return !e.Active }) {
			t.Fatalf("entity: want %d current edges, got %+v, %v", want, detail, err)
		}
		if strings.Contains(detail.DerivedCard, "Mirror") || strings.Count(detail.DerivedCard, "**Lens**") != want {
			t.Errorf("stale relationship in the entity card: %s", detail.DerivedCard)
		}
		lens, err := s.GetEntity(ctx, "Lens", EntityTool)
		if err != nil || lens == nil || len(lens.Edges) != want || slices.ContainsFunc(lens.Edges, func(e EntityEdge) bool {
			return e.Direction != "in" || e.OtherID != detail.ID || e.OtherType != "project"
		}) {
			t.Errorf("incoming links: %+v, %v", lens, err)
		}
	}
	check(2)
	if err = s.Forget(ctx, res.MemoryID); err != nil {
		t.Fatal(err)
	}
	check(1)
}

func TestBriefingActivity(t *testing.T) {
	s := NewFreeform(newTestStore(t).db, nil)
	ctx := t.Context()
	check := func(want int) []DreamEntry {
		t.Helper()
		log, err := s.DreamActivity(ctx, "")
		if err != nil || log.Entries == nil || len(log.Entries) != want || log.Coverage != "" {
			t.Fatalf("activity: %+v %v", log, err)
		}
		return log.Entries
	}
	note, err := s.Capture(ctx, "I prefer a small telescope.")
	if err != nil {
		t.Fatal(err)
	}
	packet, err := s.PrepareDream(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	f := Finding{Kind: "report", Scope: "Equipment", Section: "preferences", Text: "Prefers compact telescopes.", Sources: []string{note.MemoryID}}
	output := DreamOutput{Model: "fixture", Settings: "private-setting", Findings: []Finding{f, f}}
	if _, err = s.SubmitDream(ctx, packet.ID, output); err != nil {
		t.Fatal(err)
	}
	check(0)
	if _, err = s.PublishDream(ctx, packet.ID); err != nil {
		t.Fatal(err)
	}
	b := check(1)[0]
	if b.Type != "briefing" || b.Model != "fixture" || b.CostUSD != nil || b.Published.IsZero() || len(b.Inputs) != 1 ||
		b.Inputs[0].ID != note.MemoryID || len(b.Findings) != 2 || b.Findings[0].RunID != b.ID || b.Findings[0].Text != f.Text ||
		b.Findings[0].ID == "" || b.Findings[0].ID == b.Findings[1].ID {
		t.Fatalf("incomplete briefing: %+v", b)
	}
	text := "I prefer larger telescopes now."
	if _, err = s.EditMemory(ctx, note.MemoryID, EditMemoryPatch{Memory: &text}); err != nil {
		t.Fatal(err)
	}
	check(0)
}

func TestSourceCoverageBeforeFirstReview(t *testing.T) {
	s, manual := autoStore(t)
	ctx := WithSource(verifiedWriter(t.Context()), Source{Channel: "mcp", Project: "studio"})
	note, err := s.Capture(ctx, "Gallery plans for the morning.")
	if err != nil {
		t.Fatal(err)
	}
	check := func(store *Store, source, want string) {
		t.Helper()
		got, err := store.DreamActivity(ctx, source)
		if err != nil || got.Coverage != want || len(got.Entries) != 0 {
			t.Fatalf("want %q, got %+v (%v)", want, got, err)
		}
		if want == "local" && got.LocalReason != "edited" || want != "local" && got.LocalReason != "" {
			t.Fatalf("unexpected reason for %q: %q", want, got.LocalReason)
		}
	}
	check(manual, note.MemoryID, "disabled")
	check(s, note.MemoryID, "pending")
	check(s, "memory:unknown", "unavailable")
	changed := "Confidential Gallery plans."
	if _, err = s.EditMemory(ctx, note.MemoryID, EditMemoryPatch{Memory: &changed}); err != nil {
		t.Fatal(err)
	}
	check(s, note.MemoryID, "local")
	if err := s.Forget(ctx, note.MemoryID); err != nil {
		t.Fatal(err)
	}
	check(s, note.MemoryID, "unavailable")
}
