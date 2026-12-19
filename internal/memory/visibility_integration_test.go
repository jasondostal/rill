//go:build integration

package memory

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jasondostal/rill/internal/visibility"
)

func studioFilter(t *testing.T) *visibility.Filter {
	t.Helper()
	f, err := visibility.New([]string{"private studio", "hr"})
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestRestrictedArchive(t *testing.T) {
	ctx := t.Context()
	base := NewFreeform(newTestStore(t).db, nil)
	add := func(project, body string) string {
		t.Helper()
		c, err := base.Capture(WithSource(ctx, Source{Project: project, Channel: "test"}), body)
		if err != nil {
			t.Fatal(err)
		}
		return c.MemoryID
	}
	first := add("public", "Indigo. Use the north entrance.")
	held := []string{add("PrivateStudio", "Indigo. Reserved 1"), add("public", "Indigo. Private_Studio. Reserved 2"), add("", "Indigo. HR. Reserved 3")}
	for _, i := range []int{0, 1} {
		// Both a project move and an edit can otherwise expose the original.
		if _, err := base.EditMemory(ctx, held[i], EditMemoryPatch{Project: new("public"), Memory: new("Indigo. Reserved at noon.")}); err != nil {
			t.Fatal(err)
		}
	}
	for _, v := range []RememberPayload{
		{Kind: KindFact, Project: "private-studio", Summary: "Indigo Reserved 4", Open: true},
		{Kind: KindDecision, Project: "public", Summary: "Indigo Reserved 5", Details: "Private.Studio"},
		{Kind: KindFact, Summary: "Indigo Reserved 6", Tags: []string{"HR"}},
		{Kind: KindRule, Summary: "Indigo Reserved 7 for Private Studio"},
	} {
		v.Author = "test"
		note, err := base.Remember(ctx, v)
		if err != nil {
			t.Fatal(err)
		}
		held = append(held, note.MemoryID)
	}
	prior, err := base.PrepareDream(ctx, "public")
	if err != nil {
		t.Fatal(err)
	}
	provider := &fakeEmbedder{}
	s := NewFreeform(base.db, provider).WithFilter(studioFilter(t))
	for _, id := range held {
		if m, e := s.GetMemory(ctx, id); e != nil || m != nil {
			t.Fatalf("held detail %+v %v", m, e)
		}
		if _, e := s.EditMemory(ctx, id, EditMemoryPatch{Pinned: new(true)}); e == nil {
			t.Fatal("edited a hidden source")
		}
		if e := s.Forget(ctx, id); e != nil {
			t.Fatal(e)
		}
		if m, e := base.GetMemory(ctx, id); e != nil || m == nil || m.Pinned {
			t.Fatal("filtered operation changed the archive", e)
		}
	}
	if _, err = s.Capture(ctx, "Private.Studio"); err == nil {
		t.Fatal("accepted hidden body")
	}
	if _, err = s.Capture(WithSource(ctx, Source{Project: "hr"}), "new"); err == nil {
		t.Fatal("accepted hidden project")
	}
	if _, err = s.EditMemory(ctx, first, EditMemoryPatch{Tags: []string{"hr"}}); err == nil {
		t.Fatal("accepted hidden tags")
	}
	if _, err = s.EditMemory(ctx, first, EditMemoryPatch{Outcome: new("HR review")}); err == nil {
		t.Fatal("accepted hidden outcome")
	}
	if m, err := s.ListMemories(ctx, ListMemoriesQuery{Limit: 1}); err != nil || len(m) != 1 || m[0].ID != first {
		t.Fatalf("limit applied before visibility: %+v %v", m, err)
	}
	if m, err := s.ListMemories(ctx, ListMemoriesQuery{Project: "private-studio"}); err != nil || len(m) != 0 {
		t.Fatal("requested hidden project", err)
	}
	for _, strat := range []string{"text", "literal", "auto"} {
		q := RecallQuery{Query: "indigo", Strategy: strat, Explain: true}
		r, e := s.Recall(ctx, q)
		var missing []string
		if strat == "auto" {
			missing = []string{"semantic"}
		}
		if e != nil || len(r.Memories) != 1 || r.Memories[0].ID != first || !slices.Equal(r.Trace.Unavailable, missing) {
			t.Fatalf("%s: %v %+v", strat, e, r)
		}
		q.Project = "private-studio"
		if v, e := s.Recall(ctx, q); e != nil || len(v.Memories) > 0 {
			t.Fatalf("scoped lookup %v %+v", e, v)
		}
	}
	for _, q := range []OrientQuery{{}, {Project: "public"}, {Task: "indigo"}} {
		r, e := s.Orient(ctx, q)
		if e != nil || strings.Contains(r.Rendered, "Reserved") || strings.Contains(r.Rendered, "Private Studio") || !strings.Contains(r.Rendered, "standing rule") {
			t.Fatalf("%v %+v", e, r)
		}
	}
	if _, err = s.Orient(ctx, OrientQuery{Project: "private_studio"}); err == nil {
		t.Fatal("explicit project crossed filter")
	}
	if p, e := s.PrepareDream(ctx, "public"); e != nil || len(p.Notes) != 1 || p.Notes[0].ID != first {
		t.Fatalf("prepare %+v %v", p, e)
	}
	if _, e := s.InspectDream(ctx, prior.ID); e == nil {
		t.Fatal("held review readable")
	}
	if _, e := s.PrepareSelectedDream(ctx, "public", held[:1]); e == nil {
		t.Fatal("selected hidden source")
	}
	if n, e := s.dreamSources(ctx, now()); e != nil || len(n) != 1 || n[0].ID != first {
		t.Fatalf("review input %+v %v", n, e)
	}
	if st, e := s.Stats(ctx, StatsQuery{}); e != nil || st.KPIs.Memories != 1 || len(st.ProjectBreakdown) != 1 || st.ProjectBreakdown[0].ID != "public" {
		t.Fatalf("dashboard %+v %v", st, e)
	}
	if _, err = s.Capture(ctx, "Noon entrance hours."); err != nil || provider.embedCalls > 0 {
		t.Fatal("unexpected provider or capture error", err)
	}
}

func TestRestrictedGraph(t *testing.T) {
	ctx := t.Context()
	base := newTestStore(t)
	museum := EntityDecl{Name: "Museum", Type: EntityProject, Aliases: []string{"Greenhouse"}}
	light := EntityDecl{Name: "Torch", Type: EntityTool}
	excluded := EntityDecl{Name: "Private Studio", Type: EntityTool}
	shelf := EntityDecl{Name: "Oak", Type: EntityTool}
	add := func(project, summary string, entities []EntityDecl, edges ...EdgeDecl) string {
		t.Helper()
		r, e := base.Remember(ctx, RememberPayload{Kind: KindFact, Author: "trial", Project: project, Summary: summary, Entities: entities, Edges: edges})
		if e != nil {
			t.Fatal(e)
		}
		return r.MemoryID
	}
	edge := func(target EntityDecl) EdgeDecl {
		return EdgeDecl{Subject: museum.Name, SubjectType: museum.Type, Predicate: "uses", Object: target.Name, ObjectType: target.Type}
	}
	public := add("public", "Check the foundations.", []EntityDecl{museum, light, excluded}, edge(light), edge(excluded))
	add("PrivateStudio", "Hidden work.", []EntityDecl{museum, shelf}, edge(shelf))
	add("public", "Joined the library.", []EntityDecl{shelf})
	add("hr", "Hidden work again.", []EntityDecl{{Name: "Cedar", Type: EntityTool}})
	if _, e := base.AddEdge(ctx, EdgeDecl{Subject: light.Name, SubjectType: light.Type, Predicate: "depends_on", Object: shelf.Name, ObjectType: shelf.Type}, "trial"); e != nil {
		t.Fatal(e)
	}
	s := NewFreeform(base.db, nil).WithFilter(studioFilter(t))
	m, e := s.GetMemory(ctx, public)
	if e != nil || len(m.MentionedEntities) != 2 {
		t.Fatalf("mentions %+v %v", m, e)
	}
	for _, name := range []string{"Cedar", "Private Studio"} {
		if item, e := s.GetEntity(ctx, name, EntityTool); e != nil || item != nil {
			t.Fatalf("held node %+v %v", item, e)
		}
	}
	v, e := s.ListEntities(ctx, ListEntitiesQuery{})
	if e != nil || len(v) != 3 {
		t.Fatalf("visible entities %+v %v", v, e)
	}
	for _, x := range v {
		if x.HandNotes != "" || x.Summary != "" || x.DerivedCard != "" {
			t.Fatal("unscoped card")
		}
	}
	for _, node := range []EntityDecl{museum, light} {
		g, e := s.GetEntity(ctx, node.Name, node.Type)
		if e != nil || g == nil || !g.ReadOnly || len(g.Mentions) != 1 || len(g.Edges) != 1 || g.Mentions[0].MemoryID != public || g.Edges[0].Predicate != "uses" {
			t.Fatalf("scoped graph %+v %v", g, e)
		}
	}
	r, err := s.Recall(ctx, RecallQuery{Query: "Greenhouse", Explain: true})
	if err != nil || r.Trace.Candidates["graph"] != 1 || !slices.Equal(r.Trace.Unavailable, []string{"semantic"}) || len(r.Memories) != 1 || r.Memories[0].ID != public {
		t.Fatalf("graph %+v %v", r, err)
	}
	data, _ := json.Marshal(r)
	if strings.Contains(string(data), "Hidden") || strings.Contains(string(data), "Private Studio") {
		t.Fatal("mixed result", string(data))
	}
	if st, e := s.Stats(ctx, StatsQuery{}); e != nil || st.KPIs.Memories != 2 || st.KPIs.Entities != 3 || st.KPIs.Relations != 1 {
		t.Fatalf("dashboard %+v %v", st, e)
	}
}

func TestRestrictedLocalWorker(t *testing.T) {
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
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	base := NewFreeform(newTestStore(t).db, nil)
	for _, project := range []string{"public", "private-studio", "hr"} {
		if _, e := base.Capture(WithSource(ctx, Source{Project: project}), "The blue lamp should be near the window in "+project+"."); e != nil {
			t.Fatal(e)
		}
	}
	s := NewFreeform(base.db, nil).WithFilter(studioFilter(t))
	stop := s.StartLocalRecall(ctx)
	defer stop()
	r, e := s.Recall(ctx, RecallQuery{Query: "blue lamp", Explain: true})
	if e != nil || len(r.Trace.Unavailable) > 0 || r.Trace.Candidates["local"] != 1 || len(r.Memories) != 1 || r.Memories[0].Project != "public" {
		t.Fatalf("%v %+v", e, r)
	}
}
