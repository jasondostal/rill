//go:build integration

package memory

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestRecallGraph(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	write := func(body, project string, entity EntityDecl) string {
		t.Helper()
		r, err := s.Remember(ctx, RememberPayload{Summary: body, Kind: KindDecision, Author: "test", Project: project, Entities: []EntityDecl{entity}})
		if err != nil {
			t.Fatal(err)
		}
		return r.MemoryID
	}
	a := EntityDecl{Type: EntityProject, Name: "Museum", Aliases: []string{"Curators Guild"}}
	b := EntityDecl{Type: EntityTool, Name: "Lightbox"}
	one := write("Calibrate the viewfinder", "demo", a)
	two := write("Check the prints at noon", "demo", b)
	write("Outside scope", "private", b)
	edge, err := s.AddEdge(ctx, EdgeDecl{Subject: "Museum", SubjectType: EntityProject, Predicate: "uses", Object: "Lightbox", ObjectType: EntityTool}, "test")
	if err != nil {
		t.Fatal(err)
	}
	query := func(q RecallQuery) *RecallResult {
		t.Helper()
		q.Explain = true
		q.Project = "demo"
		res, err := s.Recall(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range res.Trace.Unavailable {
			if name != "semantic" {
				t.Fatalf("degraded %s: %+v", name, res)
			}
		}
		return res
	}
	for _, q := range []string{"Museum", "Curators Guild", "What does the curators guild use?"} {
		res := query(RecallQuery{Query: q})
		if len(res.Memories) != 2 || res.Memories[0].ID != one || res.Memories[1].ID != two || !strings.Contains(res.Memories[1].Signals[0].Via, edge.ID) {
			t.Fatalf("%q: %+v", q, res)
		}
	}
	res := query(RecallQuery{Query: "viewfinder"})
	if len(res.Memories) != 2 || res.Memories[1].ID != two || len(res.Memories[0].Signals) != 1 {
		t.Fatalf("indirect %+v", res)
	}
	if res := query(RecallQuery{Query: "Lightbox"}); len(res.Memories) != 2 || res.Memories[1].ID != one {
		t.Fatalf("reverse %+v", res)
	}
	for _, q := range []RecallQuery{{Query: "Museum", Author: "other"}, {Query: "Museum", Kind: "fact"}, {Query: "Museum", Before: &FlexDate{Time: now().Add(-time.Hour)}}, {Query: "museumish"}} {
		if res := query(q); len(res.Memories) != 0 {
			t.Fatalf("filter %+v: %+v", q, res)
		}
	}
	if err := s.CloseEdge(ctx, edge.ID, "test"); err != nil {
		t.Fatal(err)
	}
	if res := query(RecallQuery{Query: "Museum"}); len(res.Memories) != 1 || res.Memories[0].ID != one {
		t.Fatalf("closed %+v", res)
	}
	if err := s.Forget(ctx, one); err != nil {
		t.Fatal(err)
	}
	if res := query(RecallQuery{Query: "Museum"}); len(res.Memories) != 0 {
		t.Fatalf("forgotten %+v", res)
	}
}

func TestRecallDreamEvidence(t *testing.T) {
	s := NewFreeform(newTestStore(t).db, nil)
	ctx := t.Context()
	first, err := s.Capture(ctx, "Owner picked the smaller one.")
	if err != nil {
		t.Fatal(err)
	}
	exception, err := s.Capture(ctx, "Keep a larger one for staff.")
	if err != nil {
		t.Fatal(err)
	}
	packet, err := s.PrepareDream(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	finding := Finding{Kind: "conflict", Scope: "trial", Section: "preferences", Text: "Compact layout for browsing", Sources: []string{first.MemoryID}, Contrary: []string{exception.MemoryID}}
	if _, err := s.SubmitDream(ctx, packet.ID, DreamOutput{Model: "test", Findings: []Finding{finding}}); err != nil {
		t.Fatal(err)
	}
	query := func(q RecallQuery) *RecallResult {
		t.Helper()
		q.Query = "browsing"
		q.Explain = true
		res, err := s.Recall(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	if len(query(RecallQuery{}).Memories) != 0 {
		t.Fatal("draft leaked")
	}
	if _, err := s.PublishDream(ctx, packet.ID); err != nil {
		t.Fatal(err)
	}
	res := query(RecallQuery{})
	if len(res.Memories) != 2 || res.Memories[0].ID != first.MemoryID || res.Memories[1].ID != exception.MemoryID || !strings.Contains(res.Memories[1].Signals[0].Via, "contrary") {
		t.Fatalf("missing citations: %+v", res)
	}
	for _, q := range []RecallQuery{{Project: "other"}, {Kind: "fact"}, {Author: "other"}, {Since: &FlexDate{Time: now()}}} {
		if res := query(q); len(res.Memories)+len(res.Findings) > 0 {
			t.Fatal("filters bypassed", q)
		}
	}
	if err := s.Forget(ctx, first.MemoryID); err != nil {
		t.Fatal(err)
	}
	if len(query(RecallQuery{}).Memories) != 0 {
		t.Fatal("stale evidence leaked")
	}
}

// The best semantic match has no connection to the named entity. A lower
// semantic match wins after graph fusion even with K=1.
func TestRecallRankingBeforeTruncation(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	write := func(body string, entities ...EntityDecl) string {
		t.Helper()
		r, err := s.Remember(ctx, RememberPayload{Kind: KindFact, Author: "test", Summary: body, Entities: entities})
		if err != nil {
			t.Fatal(err)
		}
		return r.MemoryID
	}
	a := EntityDecl{Name: "Archive", Type: EntityProject}
	b := EntityDecl{Name: "Scanner", Type: EntityTool}
	direct := write("Only the closest semantic match.")
	linked := write("Use a dust cover.", b)
	write("Digitize the old glass plates.", a)
	edge, err := s.AddEdge(ctx, EdgeDecl{Subject: a.Name, SubjectType: a.Type, Predicate: "requires", Object: b.Name, ObjectType: b.Type}, "test")
	if err != nil {
		t.Fatal(err)
	}
	vec := make([]float64, 1536)
	vec[0] = 1
	s.embedder = &fakeEmbedder{vec: vec}
	for i, id := range []string{direct, linked} {
		v := append([]float64{}, vec...)
		v[1] = float64(i) * 0.1
		data, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.db.SQL(ctx, "UPDATE "+id+" SET embedding = "+string(data)+";", true); err != nil {
			t.Fatal(err)
		}
	}
	q := RecallQuery{Query: "Archive", Explain: true, K: 1}
	res, err := s.Recall(ctx, q)
	if err != nil || len(res.Memories) != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	got := res.Memories[0]
	if got.ID != linked || got.Distance == nil || len(got.Signals) != 2 || got.Signals[0].Rank != 2 ||
		got.Signals[1].Channel != "graph" || !strings.Contains(got.Signals[1].Via, edge.ID) {
		t.Fatalf("graph did not change top 1: %+v %+v", got, res.Trace)
	}
	if err := s.CloseEdge(ctx, edge.ID, "test"); err != nil {
		t.Fatal(err)
	}
	res, err = s.Recall(ctx, q)
	if err != nil || len(res.Memories) != 1 || res.Memories[0].ID != direct {
		t.Fatalf("edge still affecting rank: %+v %v", res, err)
	}
}

func TestRecallEdgeSource(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	a := EntityDecl{Name: "Clay", Type: EntityProject}
	b := EntityDecl{Name: "Kiln", Type: EntityTool}
	create := func(p RememberPayload) string {
		t.Helper()
		p.Author = "test"
		p.Kind = KindFact
		r, err := s.Remember(ctx, p)
		if err != nil {
			t.Fatal(err)
		}
		return r.MemoryID
	}
	target := create(RememberPayload{Summary: "Wait before opening the door", Project: "public", Entities: []EntityDecl{b}})
	source := create(RememberPayload{Summary: "A private connection", Project: "private", Entities: []EntityDecl{a, b},
		Edges: []EdgeDecl{{Subject: a.Name, Predicate: "uses", Object: b.Name}}})
	hasTarget := func(scope string) bool {
		t.Helper()
		r, err := s.Recall(ctx, RecallQuery{Query: "Clay", Project: scope, Explain: true})
		if err != nil || len(r.Trace.Unavailable) != 1 {
			t.Fatalf("unexpected channel failure: %+v %v", r, err)
		}
		for _, hit := range r.Memories {
			if hit.ID == target {
				return true
			}
		}
		return false
	}
	if !hasTarget("") || hasTarget("public") {
		t.Fatal("source scope ignored")
	}
	if err := s.Forget(ctx, source); err != nil {
		t.Fatal(err)
	}
	if hasTarget("") {
		t.Fatal("forgotten source still connected the two entities")
	}
}

func TestRecallSharedEvidence(t *testing.T) {
	ctx := t.Context()
	s := NewFreeform(newTestStore(t).db, nil)
	var ids []string
	for _, note := range []string{
		"Bird guide changed to multiple files this year.", "Wildflower guide now ships separate pages.",
		"Exception for this guide only.", "Garden hours.", "Bird guide.", "Wildflower guide.",
	} {
		record, err := s.Capture(ctx, note)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, record.MemoryID)
	}
	p, err := s.PrepareDream(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	out := DreamOutput{Model: "fixture", Findings: []Finding{
		{Kind: "change", Scope: "Publishing", Section: "preferences", Text: "Prefer several files.", Sources: ids[:2], Earlier: ids[4:], Exceptions: ids[2:3]},
		{Kind: "report", Scope: "trial", Section: "current_events", Text: "Holiday schedule.", Sources: ids[3:4]},
	}}
	if _, err := s.SubmitDream(ctx, p.ID, out); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PublishDream(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	res, err := s.Recall(ctx, RecallQuery{Query: "guide", K: 3, Explain: true})
	if err != nil || len(res.Findings) != 1 || res.Findings[0].Text != out.Findings[0].Text || len(res.Memories) != 3 {
		t.Fatalf("expected just the linked finding and evidence: %+v %v", res, err)
	}
	for _, hit := range res.Memories {
		if hit.ID != ids[0] && hit.ID != ids[1] && hit.ID != ids[2] {
			t.Fatalf("a distractor displaced reviewed evidence: %+v", res)
		}
	}
	res, err = s.Recall(ctx, RecallQuery{Query: "publishing", Explain: true})
	if err != nil || len(res.Findings) != 1 || res.Findings[0].Kind != "change" ||
		len(res.Findings[0].Earlier) != 2 || len(res.Findings[0].Exceptions) != 1 ||
		len(res.Memories) != 3 || res.Memories[1].ID != ids[2] || !strings.Contains(res.Memories[1].Signals[0].Via, "exception") {
		t.Fatalf("scope search or evidence roles lost: %+v %v", res, err)
	}
	brief, err := s.Orient(ctx, OrientQuery{})
	if err != nil || !strings.Contains(brief.Rendered, "change · Publishing") ||
		!strings.Contains(brief.Rendered, "earlier "+ids[4]) || !strings.Contains(brief.Rendered, "exceptions "+ids[2]) {
		t.Fatalf("briefing lost change evidence: %+v %v", brief, err)
	}
	if res, err := s.Recall(ctx, RecallQuery{Query: "bird"}); err != nil || len(res.Findings) > 0 {
		t.Fatal("one shared note is insufficient")
	}
}

func TestTaskCanUseAnExactAlias(t *testing.T) {
	writer := newTestStore(t)
	s := NewFreeform(writer.db, nil)
	ctx := t.Context()
	next := now().Add(24 * time.Hour)
	write := func(text, project string, from *time.Time) string {
		t.Helper()
		r, err := writer.Remember(ctx, RememberPayload{Summary: text, Kind: KindDecision, Author: "test", Project: project, ValidFrom: from, Entities: []EntityDecl{{Type: EntityProject, Name: "Gallery", Aliases: []string{"Glass Castle"}}}})
		if err != nil {
			t.Fatal(err)
		}
		return r.MemoryID
	}
	id := write("Calibrate the viewfinder.", "museum", nil)
	write("Other project.", "elsewhere", nil)
	write("Scheduled exhibit.", "museum", &next)
	lookup := func(query string, want bool) {
		t.Helper()
		out, err := s.Orient(ctx, OrientQuery{Project: "museum", Task: query})
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(out.Rendered, id) != want || strings.Contains(out.Rendered, "Other project.") || strings.Contains(out.Rendered, "Scheduled exhibit.") {
			t.Errorf("unexpected lookup: %s", out.Rendered)
		}
	}
	for _, q := range []string{"Glass Castle", "Which earlier notes mention Glass Castle?", "What do we know about Glass Castle?"} {
		lookup(q, true)
	}
	lookup("Is shipping the Glass Castle poster approved?", false)
	lookup("Which earlier notes mention Glass Castle West?", false)
	if err := s.Forget(ctx, id); err != nil {
		t.Fatal(err)
	}
	lookup("Glass Castle", false)
}
