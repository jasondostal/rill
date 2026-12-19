//go:build integration

package memory

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestLateReportPreservesNewDirectMatch(t *testing.T) {
	ctx := t.Context()
	s := NewFreeform(newTestStore(t).db, nil)
	write := func(text string) string {
		t.Helper()
		out, err := s.Capture(ctx, text)
		if err != nil {
			t.Fatal(err)
		}
		return out.MemoryID
	}
	// Keep the topic distinctive in the full-text index.
	write("Lock the gallery at closing time.")
	write("The archive is upstairs.")
	write("Lunch starts at noon.")
	write("Buy paper for the art class.")
	first := write("The newsletter goes out on Tuesdays after the entire team checks the supplied text and artwork.")
	p, err := s.PrepareDream(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	latest := write("Newsletter schedule. Newsletter publication on Fridays.")
	q := RecallQuery{Query: "newsletter", K: 1, Explain: true}
	direct, err := s.Recall(ctx, q)
	if err != nil || len(direct.Memories) != 1 || direct.Memories[0].ID != latest {
		t.Fatalf("expected a newer direct match, got %+v %v", direct, err)
	}
	f := Finding{Kind: "report", Section: "current_events", Scope: q.Query, Text: "The bulletin runs on Tuesdays.", Sources: []string{first}}
	if _, err := s.SubmitDream(ctx, p.ID, DreamOutput{Model: "fixture", Findings: []Finding{f}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PublishDream(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	for _, k := range []int{1, 5} {
		q.K = k
		res, err := s.Recall(ctx, q)
		if err != nil || len(res.Findings) != 1 || len(res.Memories) != min(2, k) || res.Memories[0].ID != latest {
			t.Fatalf("late review displaced the direct match, got %+v %v", res, err)
		}
		report := res.Findings[0]
		if !slices.Equal(report.Sources, []string{first}) || report.DirectMatch != latest || report.PossibleUpdate != "" ||
			!slices.Equal(report.NewerEvidence, []string{latest}) || res.Trace.Candidates["evidence"] != 0 {
			t.Fatalf("the search should show both accounts and avoid inferring a change: %+v", res)
		}
	}
}

func TestRecallReviewedChangeByBothCitations(t *testing.T) {
	ctx := t.Context()
	s := NewFreeform(newTestStore(t).db, nil)
	var ids []string
	for _, body := range []string{"The museum shuttle departs at nine.", "The museum shuttle will depart at eight."} {
		r, err := s.Capture(ctx, body)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, r.MemoryID)
	}
	p, err := s.PrepareDream(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	f := Finding{Kind: "change", Section: "current_events", Scope: "Museum shuttle", Text: "Departure moved up an hour.", Sources: ids[1:], Earlier: ids[:1]}
	if _, err := s.SubmitDream(ctx, p.ID, DreamOutput{Model: "fixture", Findings: []Finding{f}}); err != nil {
		t.Fatal(err)
	}
	q := RecallQuery{Query: "What time does the museum shuttle leave?", Explain: true}
	original, err := s.Recall(ctx, q)
	if err != nil || len(original.Memories) != 2 || len(original.Findings) > 0 {
		t.Fatalf("expected two independent hits, got %+v %v", original, err)
	}
	if _, err := s.PublishDream(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	want := CitationMatch{Source: ids[1], Related: ids[0], Role: "earlier"}
	for query, show := range map[string]bool{"": true, "museum shuttle": true, "renew our garden lease": false} {
		brief, err := s.Orient(ctx, OrientQuery{Task: query})
		if err != nil || strings.Contains(brief.Rendered, f.Text) != show {
			t.Fatalf("unexpected current events for %q: %+v %v", query, brief, err)
		}
	}
	for _, k := range []int{1, 5} {
		q.K = k
		res, err := s.Recall(ctx, q)
		if err != nil || len(res.Findings) != 1 || res.Findings[0].Via == nil || *res.Findings[0].Via != want {
			t.Fatalf("missing review %+v %v", res, err)
		}
		if res.Trace.Candidates["evidence"] != 0 || len(res.Memories) != min(2, k) {
			t.Fatalf("citation changed votes %+v", res)
		}
		for n, hit := range res.Memories {
			prev := original.Memories[n]
			if hit.ID != prev.ID || hit.Score != prev.Score || !slices.Equal(hit.Signals, prev.Signals) {
				t.Fatalf("unexpected supporting vote %+v", hit)
			}
		}
	}
	if err := s.Forget(ctx, ids[0]); err != nil {
		t.Fatal(err)
	}
	if res, err := s.Recall(ctx, q); err != nil || len(res.Findings) > 0 {
		t.Fatalf("forgotten citation leaked: %+v %v", res, err)
	}
}

func TestRecallCorroborationKeepsDirectOrder(t *testing.T) {
	ctx := t.Context()
	s := NewFreeform(newTestStore(t).db, nil)
	var ids []string
	for _, note := range []string{"The beacon was amber.", "I ordered amber glass for the beacon.", "The beacon is now violet."} {
		record, err := s.Capture(ctx, note)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, record.MemoryID)
	}
	q := RecallQuery{Query: "beacon", Explain: true}
	before, err := s.Recall(ctx, q)
	if err != nil || len(before.Memories) != 3 {
		t.Fatalf("missing direct sources: %+v %v", before, err)
	}
	packet, err := s.PrepareDream(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	report := Finding{Kind: "report", Section: "current_events", Scope: "Glass", Text: "Amber glass was ordered.", Sources: ids[:2]}
	if _, err := s.SubmitDream(ctx, packet.ID, DreamOutput{Model: "fixture", Findings: []Finding{report}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PublishDream(ctx, packet.ID); err != nil {
		t.Fatal(err)
	}
	after, err := s.Recall(ctx, q)
	if err != nil || len(after.Findings) != 1 || after.Trace.Candidates["evidence"] != 0 || len(after.Memories) != 3 {
		t.Fatalf("expected a comparison without duplicate votes: %+v %v", after, err)
	}
	via := after.Findings[0].Via
	if via == nil || via.Role != "support" || via.Source == via.Related ||
		!slices.Contains(report.Sources, via.Source) || !slices.Contains(report.Sources, via.Related) {
		t.Fatalf("missing supporting sources: %+v", via)
	}
	for i, hit := range after.Memories {
		old := before.Memories[i]
		if hit.ID != old.ID || hit.Score != old.Score || !slices.Equal(hit.Signals, old.Signals) {
			t.Fatalf("unexpected vote on direct source: %+v", hit)
		}
	}
	direct, err := s.Recall(ctx, RecallQuery{Query: "glass", Explain: true})
	if err != nil || len(direct.Findings) != 1 || direct.Findings[0].Via != nil || direct.Trace.Candidates["evidence"] != 2 {
		t.Fatalf("lost a text match: %+v %v", direct, err)
	}
	if err := s.Forget(ctx, ids[1]); err != nil {
		t.Fatal(err)
	}
	if res, err := s.Recall(ctx, q); err != nil || len(res.Findings) != 0 || len(res.Memories) != 2 {
		t.Fatalf("forgotten support still visible: %+v %v", res, err)
	}
}

func TestDreamRetrieval(t *testing.T) {
	ctx := t.Context()
	s := NewFreeform(newTestStore(t).db, nil)
	write := func(project, body string) string {
		t.Helper()
		r, err := s.Capture(WithSource(ctx, Source{Channel: "mcp", Project: project}), body)
		if err != nil {
			t.Fatal(err)
		}
		return r.MemoryID
	}
	general := write("", "General source")
	a := write("alpha", "Database upgrade")
	b := write("alpha", "One exception")
	write("beta", "Private beta work")
	prepare := func(project string) *DreamPacket {
		t.Helper()
		p, err := s.PrepareDream(ctx, project)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	submit := func(p *DreamPacket, findings ...Finding) {
		t.Helper()
		if _, err := s.SubmitDream(ctx, p.ID, DreamOutput{Model: "fixture", Findings: findings}); err != nil {
			t.Fatal(err)
		}
	}
	publish := func(p *DreamPacket) {
		t.Helper()
		if _, err := s.PublishDream(ctx, p.ID); err != nil {
			t.Fatal(err)
		}
	}
	brief := func(project string) string {
		t.Helper()
		result, err := s.Orient(ctx, OrientQuery{Project: project})
		if err != nil {
			t.Fatal(err)
		}
		return result.Rendered
	}
	check := func(body string, want bool, parts ...string) {
		t.Helper()
		for _, part := range parts {
			if strings.Contains(body, part) != want {
				t.Errorf("want %q present=%t in %s", part, want, body)
			}
		}
	}
	g := prepare("")
	p := prepare("alpha")
	if len(g.Notes) != 1 || len(p.Notes) != 2 {
		t.Fatalf("unexpected evidence scope: %d %d", len(g.Notes), len(p.Notes))
	}
	submit(g, Finding{Kind: "report", Scope: "trial", Section: "working_relationship", Text: "Prefers candor", Sources: []string{general}},
		Finding{Kind: "report", Scope: "trial", Section: "current_events", Text: "General news", Sources: []string{general}})
	publish(g)
	// This arrives after the snapshot but before the agent finishes.
	fresh := write("alpha", "Fresh evidence")
	for _, id := range []string{general, fresh} {
		_, err := s.SubmitDream(ctx, p.ID, DreamOutput{Model: "fixture", Findings: []Finding{{Kind: "report", Scope: "trial", Section: "project_state", Text: "bad", Sources: []string{id}}}})
		if !errors.Is(err, ErrInvalidPayload) {
			t.Fatalf("accepted non-input: %v", err)
		}
	}
	submit(p, Finding{Kind: "conflict", Scope: "trial", Section: "project_state", Text: "Migrationmarker complete", Sources: []string{a}, Contrary: []string{b}},
		Finding{Kind: "report", Scope: "trial", Section: "questions", Text: "Check compatibility", Sources: []string{b}})
	check(brief("alpha"), false, "Migrationmarker")
	publish(p)
	// Re-open the Store. No in-process caches or model calls are needed.
	s = NewFreeform(s.db, nil)
	out := brief("alpha")
	check(out, true, "outside this review")
	check(brief("beta"), false, "outside this review")
	check(out, true, "General news", "Prefers candor", "Migrationmarker", "Fresh evidence", a, b, "Check compatibility")
	check(out, false, "Private beta work", "General source", "Database upgrade", "One exception")
	check(brief(""), false, "Migrationmarker", "Private beta work", "Fresh evidence")
	check(brief("beta"), true, "General news", "Private beta work")
	check(brief("beta"), false, "Migrationmarker", "Fresh evidence")
	focused, err := s.Orient(ctx, OrientQuery{Project: "alpha", Task: "Garden hours"})
	if err != nil {
		t.Fatal(err)
	}
	check(focused.Rendered, true, "Prefers candor", "Migrationmarker", "Check compatibility")
	check(focused.Rendered, false, "General news", "Private beta work")
	recall := func(query, project string) *RecallResult {
		t.Helper()
		result, err := s.Recall(ctx, RecallQuery{Query: query, Project: project})
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	result := recall("migrationmarker", "alpha")
	if len(result.Findings) != 1 || result.Findings[0].RunID != p.ID || result.Findings[0].Contrary[0] != b ||
		len(result.Memories) != 2 || result.Memories[0].ID != a || result.Memories[1].ID != b {
		t.Fatalf("untargeted: %+v", result)
	}
	if len(recall("migrationmarker", "beta").Findings) != 0 || len(recall("database", "alpha").Memories) != 1 {
		t.Fatal("raw or scoped search failed")
	}
	// Publication replaces rather than accumulating previous conclusions.
	newer := prepare("alpha")
	submit(newer, Finding{Kind: "conflict", Scope: "trial", Section: "decisions", Text: "Replacementmarker", Sources: []string{a}, Contrary: []string{b}})
	publish(newer)
	if len(recall("migrationmarker", "").Findings) != 0 {
		t.Fatal("old publication still searchable")
	}
	revised := "Corrected exception"
	if _, err := s.EditMemory(ctx, b, EditMemoryPatch{Memory: &revised}); err != nil {
		t.Fatal(err)
	}
	check(brief("alpha"), true, revised)
	check(brief("alpha"), false, "Replacementmarker")
	if len(recall("replacementmarker", "alpha").Findings) != 0 {
		t.Fatal("obsolete interpretation resurfaced")
	}
	if _, err := s.PublishDream(ctx, p.ID); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale publication: %v", err)
	}
	if err := s.Forget(ctx, general); err != nil {
		t.Fatal(err)
	}
	check(brief("alpha"), false, "Prefers candor", "General news")
	if len(recall("candor", "").Findings) != 0 {
		t.Fatal("forgotten finding resurfaced")
	}
	if _, err := s.InspectDream(ctx, g.ID); !errors.Is(err, ErrConflict) {
		t.Fatalf("forgotten draft: %v", err)
	}
}

func TestDreamAbstentionAndIntent(t *testing.T) {
	ctx := t.Context()
	s := NewFreeform(newTestStore(t).db, nil)
	var ids []string
	for _, text := range []string{"A pinned reminder", "An open task", "A mundane observation", "A snoozed note"} {
		r, err := s.Capture(ctx, text)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, r.MemoryID)
	}
	yes := true
	later := "2099-01-01"
	for index, patch := range map[int]EditMemoryPatch{0: {Pinned: &yes}, 1: {Open: &yes}, 3: {Due: &later}} {
		if _, err := s.EditMemory(ctx, ids[index], patch); err != nil {
			t.Fatal(err)
		}
	}
	p, err := s.PrepareDream(ctx, "")
	if err != nil || len(p.Notes) != 3 {
		t.Fatalf("packet: %+v %v", p, err)
	}
	if _, err := s.PublishDream(ctx, p.ID); !errors.Is(err, ErrConflict) {
		t.Fatalf("published before submission: %v", err)
	}
	draft := DreamOutput{Model: "fixture", Findings: []Finding{{Kind: "report", Scope: "trial", Section: "current_events", Text: "New information", Sources: []string{ids[2]}}}}
	if _, err := s.SubmitDream(ctx, p.ID, draft); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SubmitDream(ctx, p.ID, draft); err == nil {
		t.Error("draft overwritten")
	}
	if _, err := s.PublishDream(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	brief, err := s.Orient(ctx, OrientQuery{})
	if err != nil || !strings.Contains(brief.Rendered, "New information") || strings.Contains(brief.Rendered, "A pinned reminder") || strings.Contains(brief.Rendered, "An open task") || strings.Contains(brief.Rendered, "snoozed note") || strings.Contains(brief.Rendered, "mundane observation") {
		t.Fatalf("deliberate state %+v %v", brief, err)
	}
	p, err = s.PrepareDream(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SubmitDream(ctx, p.ID, DreamOutput{Model: "fixture", Findings: []Finding{}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PublishDream(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	brief, err = s.Orient(ctx, OrientQuery{})
	if err != nil || strings.Contains(brief.Rendered, "New information") || strings.Contains(brief.Rendered, "mundane observation") {
		t.Fatalf("abstention: %+v %v", brief, err)
	}
	for _, subject := range []string{"pinned reminder", "open task", "mundane observation"} {
		brief, err = s.Orient(ctx, OrientQuery{Task: subject})
		if err != nil || !strings.Contains(brief.Rendered, subject) {
			t.Errorf("missing deliberate lookup: %v %+v", err, brief)
		}
	}
}

func TestDreamRepeatedNotes(t *testing.T) {
	ctx := t.Context()
	s := NewFreeform(newTestStore(t).db, nil)
	var ids []string
	for range 2 {
		c, err := s.Capture(ctx, "I guessed this would be their favorite.")
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, c.MemoryID)
	}
	p, err := s.PrepareDream(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Notes) != 1 || len(p.Inputs) != 2 || p.Inputs[1].SameTextAs != ids[0] {
		t.Fatalf("lost lineage or double-counted evidence: %+v", p.Inputs)
	}
	out := DreamOutput{Model: "fixture", Findings: []Finding{{
		Kind: "pattern", Section: "preferences", Scope: "test", Text: "Unsupported.", Sources: ids,
	}}}
	if _, err := s.SubmitDream(ctx, p.ID, out); !errors.Is(err, ErrInvalidPayload) {
		t.Fatalf("counted a duplicate toward a pattern: %v", err)
	}
	if _, err := s.SubmitDream(ctx, p.ID, DreamOutput{Model: "fixture", Findings: []Finding{}}); err != nil {
		t.Fatal(err)
	}
	if err := s.Forget(ctx, ids[1]); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PublishDream(ctx, p.ID); !errors.Is(err, ErrConflict) {
		t.Fatalf("lost invalidation for duplicate input: %v", err)
	}
}
