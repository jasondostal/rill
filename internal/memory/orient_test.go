package memory

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jasondostal/rill/internal/auth"
)

func TestCompactCardForOrient(t *testing.T) {
	longFact := strings.Repeat("alpha bravo charlie delta ", 20) // ~520 chars
	card := strings.Join([]string{
		"## Identity",
		"- " + longFact + " _(claude, 2026-06-18)_",
		"",
		"## Active edges",
		"- uses → **Claude Design** _(tool)_",
		"",
		"## Preferences",
		"- _(positive)_ **cave diving**",
		"",
		"## Facts",
		"- " + longFact + " _(claude, 2026-06-12)_",
		"- short fact stays whole _(claude, 2026-06-01)_",
		"",
		"## Decisions",
		"- " + longFact + " _(claude, 2026-06-15)_",
	}, "\n")

	got := compactCardForOrient(card, 200)

	// max <= 0 is a no-op.
	if compactCardForOrient(card, 0) != card {
		t.Fatalf("max=0 should return the card verbatim")
	}

	for _, line := range strings.Split(got, "\n") {
		if len([]rune(line)) > 260 {
			t.Errorf("line not truncated (%d runes): %q", len([]rune(line)), line)
		}
	}

	// Attribution survives truncation on the prose sections.
	for _, suffix := range []string{"_(claude, 2026-06-18)_", "_(claude, 2026-06-12)_", "_(claude, 2026-06-15)_"} {
		if !strings.Contains(got, suffix) {
			t.Errorf("attribution %q dropped after truncation", suffix)
		}
	}

	// Terse sections pass through untouched.
	for _, keep := range []string{
		"- uses → **Claude Design** _(tool)_",
		"- _(positive)_ **cave diving**",
		"- short fact stays whole _(claude, 2026-06-01)_",
		"## Identity", "## Active edges", "## Preferences", "## Facts", "## Decisions",
	} {
		if !strings.Contains(got, keep) {
			t.Errorf("expected untouched line/header missing: %q", keep)
		}
	}
}

func TestSpliceDelta(t *testing.T) {
	body := "# orient — global\n_generated 2026-08-02T00:00:00Z_\n\n## Rules\n- a rule\n"
	delta := "## Since last orient (2d ago)\n\n**New memories:** 0\n\n"

	got := spliceDelta(body, delta)
	if !strings.Contains(got, delta) {
		t.Fatalf("delta text not present verbatim in spliced body:\n%s", got)
	}
	if !strings.HasPrefix(got, "# orient — global\n_generated 2026-08-02T00:00:00Z_\n\n## Since last orient") {
		t.Errorf("expected delta spliced immediately after the header block, got:\n%s", got)
	}
	idxDelta := strings.Index(got, "## Since last orient")
	idxRules := strings.Index(got, "## Rules")
	if idxDelta < 0 || idxRules < 0 || idxDelta > idxRules {
		t.Errorf("expected delta to land before Rules, got:\n%s", got)
	}

	// An empty delta (soft-failed or otherwise skipped) is a pure no-op —
	// the cached body must come back byte-for-byte unchanged.
	if got := spliceDelta(body, ""); got != body {
		t.Errorf("empty delta should return body unchanged, got:\n%s", got)
	}
}

func TestCallerKeyFromContext(t *testing.T) {
	if got := callerKeyFromContext(context.Background()); got != "anonymous" {
		t.Errorf("expected \"anonymous\" for a context with no identity, got %q", got)
	}
	ctx := auth.WithIdentity(context.Background(), auth.Identity{Type: "bearer", Name: "alice-token"})
	if got := callerKeyFromContext(ctx); got != "bearer/alice-token" {
		t.Errorf("expected \"bearer/alice-token\", got %q", got)
	}
}

// bigOrientData builds a graph far larger than any real one: every list the
// global render shows is hundreds of rows of long text.
func bigOrientData() orientData {
	gen := time.Date(2026, 11, 11, 12, 0, 0, 0, time.UTC)
	long := strings.Repeat("A long sentence that keeps going and going with plenty of detail. ", 12)
	d := orientData{Generated: gen, RecencyDays: 30, DocTotal: 500,
		EntityCounts: map[string]int{"person": 400, "project": 600, "tool": 3000}}
	card := "## Identity\n"
	for i := 0; i < 40; i++ {
		card += fmt.Sprintf("- identity line %d %s _(claude, 2026-06-01)_\n", i, long)
	}
	card += "\n## Active edges\n"
	for i := 0; i < 900; i++ {
		card += fmt.Sprintf("- uses → **tool-%d** _(tool)_\n", i)
	}
	card += "\n## Preferences\n- _(positive)_ **duck hunting**\n- _(negative)_ **cute example content**\n"
	card += "\n## Facts\n"
	for i := 0; i < 200; i++ {
		card += fmt.Sprintf("- fact %d %s _(claude, 2026-06-01)_\n", i, long)
	}
	d.Owner = &promotedEntity{ID: "person:owner", Name: "Owner Person", Aliases: []string{"Owner Person", "Owner"}, DerivedCard: card}
	for i := 0; i < 60; i++ {
		d.Rules = append(d.Rules, ruleRow{Content: fmt.Sprintf("Rule %d headline. %s", i, long)})
	}
	for i := 0; i < 80; i++ {
		d.Pinned = append(d.Pinned, pinnedRow{Name: fmt.Sprintf("pinned-%d", i), Type: "tool", Hook: "a pinned thing"})
	}
	for i := 0; i < 600; i++ {
		d.Projects = append(d.Projects, orientProject{
			Name: fmt.Sprintf("project-number-%d", i), Summary: long,
			LastSeen: gen.AddDate(0, 0, -i/10)})
	}
	for i := 0; i < 20; i++ {
		d.Recent = append(d.Recent, recentMem{Summary: long, Kind: "fact", Author: "claude", CreatedAt: "2026-11-10T00:00:00Z"})
	}
	for i := 0; i < 100; i++ {
		d.Loops = append(d.Loops, openLoopRow{Summary: fmt.Sprintf("loop %d %s", i, long), Project: "rill", OpenedAt: "2026-11-01T00:00:00Z"})
	}
	return d
}

// The regression this guards: global orient grew with the graph until it
// overflowed client tool-output limits. No graph size may exceed the budget.
func TestFitOrientBudget_HoldsRegardlessOfGraphSize(t *testing.T) {
	d := bigOrientData()
	lim := orientLimits{RuleChars: 0, CardChars: 0, MemChars: 0, IdentityLines: 6,
		Pinned: 12, ActiveProjects: 10, Recent: 10, Loops: 10, OtherProjectChars: 1500}
	for _, budget := range []int{10000, 6000, 3000} {
		got := fitOrientBudget(d, lim, budget)
		if n := len([]rune(got)); n > budget {
			t.Errorf("budget %d: rendered %d chars", budget, n)
		}
		if !strings.HasPrefix(got, "# orient — global\n_generated ") {
			t.Errorf("budget %d: header shape spliceDelta relies on is gone", budget)
		}
	}
	// At the default budget every section still gets a seat.
	got := fitOrientBudget(d, lim, 10000)
	for _, want := range []string{"## Rules", "## Identity", "## Pinned", "## Active projects",
		"## Recent memories", "## Open loops", "## Map"} {
		if !strings.Contains(got, want) {
			t.Errorf("expected section %q at the default budget, got:\n%s", want, got)
		}
	}
	// Budget 0 disables fitting entirely.
	if unbounded := fitOrientBudget(d, lim, 0); len(unbounded) <= 10000 {
		t.Errorf("budget 0 should not constrain the render, got %d chars", len(unbounded))
	}
}

func TestRenderGlobalOrient_ShowsTopOfEachListAndCountsTheRest(t *testing.T) {
	d := bigOrientData()
	lim := orientLimits{RuleChars: 60, CardChars: 80, MemChars: 80, IdentityLines: 2,
		Pinned: 3, ActiveProjects: 4, Recent: 5, Loops: 5, OtherProjectChars: 60}
	got := renderGlobalOrient(d, lim)

	for _, want := range []string{
		"_headlines only — list_memories(kind=rule) for full text_",
		"### Owner Person _(Owner)_",
		"**Prefers:** duck hunting",
		"**Avoids:** cute example content",
		"38 more identity lines, 900 active edges, 200 facts → get_entity(\"Owner Person\")",
		"_+77 more pinned",
		"- project-number-0 — A long sentence",
		"_596 other projects: project-number-4, project-number-5, project-number-6, +593 more",
		"_+15 more → list_memories_",
		"## Open loops (100)",
		"_+95 more → list_memories(open=true)_",
		"Entities: person 400, project 600, tool 3000",
		"Documents: 500",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("expected %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "tool-5") || strings.Contains(got, "fact 3") {
		t.Errorf("owner edges and facts must not render into orient, got:\n%s", got)
	}
	if n := strings.Count(got, "- identity line"); n != 2 {
		t.Errorf("expected 2 identity lines, got %d", n)
	}
}

func TestWriteProjects_PinnedFirstThenRecentAndDormantByNameOnly(t *testing.T) {
	gen := time.Date(2026, 11, 11, 0, 0, 0, 0, time.UTC)
	d := orientData{Generated: gen, RecencyDays: 30, Projects: []orientProject{
		{Name: "fresh", Summary: "Touched yesterday.", LastSeen: gen.AddDate(0, 0, -1)},
		{Name: "stale", Summary: "Untouched for months.", LastSeen: gen.AddDate(0, -6, 0)},
		{Name: "pinned-old", Summary: "Old but pinned.", LastSeen: gen.AddDate(-1, 0, 0), Promoted: true},
	}}
	var b strings.Builder
	writeProjects(&b, d, orientLimits{ActiveProjects: 10, OtherProjectChars: 100})
	want := "## Active projects\n- pinned-old — Old but pinned.\n- fresh — Touched yesterday.\n" +
		"_1 other projects: stale → orient(project=…) or get_entity_\n\n"
	if b.String() != want {
		t.Errorf("got:\n%s\nwant:\n%s", b.String(), want)
	}
}

func TestWriteRules_FullTextHasNoHeadlineFooter(t *testing.T) {
	var b strings.Builder
	writeRules(&b, []ruleRow{{Content: "Short rule."}}, 180)
	if b.String() != "## Rules\n- Short rule.\n\n" {
		t.Errorf("unexpected render: %q", b.String())
	}
}

func TestRenderDeltaSection_CapsLongLists(t *testing.T) {
	d := &orientDelta{DaysAgo: 30, NewMemoryTotal: 40}
	for i := 0; i < 15; i++ {
		d.NewMemories = append(d.NewMemories, recentMem{Summary: "m", Kind: "fact", Author: "a", CreatedAt: "2026-11-10T00:00:00Z"})
	}
	for i := 0; i < 50; i++ {
		d.TouchedEntities = append(d.TouchedEntities, deltaEntityRow{Name: fmt.Sprintf("e%d", i), Type: "tool"})
		d.EdgesOpened = append(d.EdgesOpened, deltaEdgeRow{Predicate: "uses", Subject: "a", Object: fmt.Sprintf("o%d", i)})
	}
	got := renderDeltaSection(d)
	for _, want := range []string{"_+32 more → list_memories_", "+30 more", "**Edges opened:** 50", "_+42 more_"} {
		if !strings.Contains(got, want) {
			t.Errorf("expected %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "o9") {
		t.Errorf("edge lines past the cap should not render, got:\n%s", got)
	}
}

func TestEntityHook(t *testing.T) {
	if got := entityHook("", "Short summary."); got != "Short summary." {
		t.Errorf("expected summary-derived hook, got %q", got)
	}
	if got := entityHook("", "First sentence. Second sentence."); got != "First sentence." {
		t.Errorf("expected only the first sentence, got %q", got)
	}
	// A dot inside a domain or version is not a sentence end.
	if got := entityHook("", "Static ducktyping.dev toy at v0.4.2 today. More."); got != "Static ducktyping.dev toy at v0.4.2 today." {
		t.Errorf("expected dots inside tokens to be kept, got %q", got)
	}
	if got := entityHook("# Notes\n\n- Curated line. And more.\n", "Machine summary."); got != "Curated line." {
		t.Errorf("expected hand_notes to win over summary, got %q", got)
	}
	if got := entityHook("", ""); got != "" {
		t.Errorf("expected empty hook without notes or summary, got %q", got)
	}
}

func TestRenderFocusBody(t *testing.T) {
	lastEdited := time.Date(2026, 7, 20, 12, 0, 0, 0, time.UTC)
	detail := &EntityDetail{
		EntityRow: EntityRow{
			ID:           "project:rill",
			Name:         "rill",
			Aliases:      []string{"rill", "the memory server"},
			HandNotes:    "Rill is Jason's SurrealDB-backed memory server.\n",
			DerivedCard:  "## Facts\n- ships via docker compose _(claude, 2026-07-01)_\n",
			LastEditedBy: "claude",
			LastEditedAt: &lastEdited,
		},
		Edges: []EntityEdge{
			{Predicate: "uses", Direction: "out", OtherID: "tool:surrealdb", OtherName: "SurrealDB", OtherType: "tool", Active: true},
			{Predicate: "works_at", Direction: "in", OtherID: "person:jason", OtherName: "Jason", OtherType: "person", Active: false},
		},
	}
	summaries := map[string]string{
		"tool:surrealdb": "Embedded multi-model database.",
	}
	docs := []docTitleRow{{Title: "rill design spec", DocType: "primer"}}
	loops := []openLoopRow{{Summary: "finish the orient v2 rollout", OpenedAt: "2026-08-01T00:00:00Z"}}
	recent := []recentMem{{Summary: "shipped open loops", Kind: "decision", Author: "claude", CreatedAt: "2026-08-02T00:00:00Z"}}

	got := renderFocusBody(detail, summaries, docs, loops, recent, 200)

	if !strings.Contains(got, "## Focus: rill _(the memory server)_") {
		t.Errorf("expected Focus header with non-canonical alias, got:\n%s", got)
	}
	// Full card — hand_notes AND derived_card, untruncated.
	if !strings.Contains(got, "Rill is Jason's SurrealDB-backed memory server.") {
		t.Errorf("expected hand_notes in full card, got:\n%s", got)
	}
	if !strings.Contains(got, "## Facts\n- ships via docker compose") {
		t.Errorf("expected derived_card in full card, got:\n%s", got)
	}
	// 1-hop edges, both directions, with neighbor type + one-line summary + closed marker.
	if !strings.Contains(got, "- uses → **SurrealDB** _(tool)_: Embedded multi-model database.") {
		t.Errorf("expected active out-edge with neighbor summary, got:\n%s", got)
	}
	if !strings.Contains(got, "- works_at ← **Jason** _(person)_ _(closed)_") {
		t.Errorf("expected closed in-edge marked, got:\n%s", got)
	}
	// Scoped docs, open loops, recent memories.
	if !strings.Contains(got, "- rill design spec (primer)") {
		t.Errorf("expected scoped document title, got:\n%s", got)
	}
	if !strings.Contains(got, "finish the orient v2 rollout") || !strings.Contains(got, "opened 2026-08-01") {
		t.Errorf("expected scoped open loop, got:\n%s", got)
	}
	if !strings.Contains(got, "shipped open loops") {
		t.Errorf("expected scoped recent memory, got:\n%s", got)
	}

	// Focus mode never renders the promoted-entity dumps — renderFocusBody
	// structurally can't (it never writes these headers), which is the
	// guarantee that matters since Focus mode replaces them entirely.
	for _, absent := range []string{"## Active topics", "## Active tools", "## Active organizations", "## Active places", "## Active projects"} {
		if strings.Contains(got, absent) {
			t.Errorf("Focus render must omit promoted-entity dumps, found %q in:\n%s", absent, got)
		}
	}
}

func TestRenderFocusBody_NoCard(t *testing.T) {
	detail := &EntityDetail{EntityRow: EntityRow{ID: "project:ghost", Name: "ghost"}}
	got := renderFocusBody(detail, nil, nil, nil, nil, 200)
	if !strings.Contains(got, "## Focus: ghost") {
		t.Errorf("expected Focus header even with no card content, got:\n%s", got)
	}
}

func TestWriteLoops_DueFirstSnoozedHidden(t *testing.T) {
	at := time.Date(2026, 11, 12, 12, 0, 0, 0, time.UTC)
	loops := []openLoopRow{
		{Summary: "undated newest", OpenedAt: "2026-11-11T00:00:00Z"},
		{Summary: "due yesterday", Project: "sounder", OpenedAt: "2026-11-01T00:00:00Z", DueAt: "2026-11-11T00:00:00Z"},
		{Summary: "snoozed to friday", OpenedAt: "2026-11-02T00:00:00Z", DueAt: "2026-11-14T00:00:00Z"},
		{Summary: "long overdue", OpenedAt: "2026-10-01T00:00:00Z", DueAt: "2026-10-20T00:00:00Z"},
		{Summary: "undated older", OpenedAt: "2026-10-05T00:00:00Z"},
	}
	var b strings.Builder
	writeLoops(&b, loops, at, orientLimits{Loops: 3, MemChars: 160})
	got := b.String()

	if !strings.HasPrefix(got, "## Open loops (5, 2 due)\n") {
		t.Errorf("header should count loops and due items, got:\n%s", got)
	}
	overdue := strings.Index(got, "**DUE 2026-10-20** long overdue")
	yesterday := strings.Index(got, "**DUE 2026-11-11** [sounder] due yesterday")
	undated := strings.Index(got, "- undated newest")
	if overdue < 0 || yesterday < 0 || undated < 0 || !(overdue < yesterday && yesterday < undated) {
		t.Errorf("expected most-overdue, then due, then undated, got:\n%s", got)
	}
	if strings.Contains(got, "snoozed to friday") {
		t.Errorf("a loop whose due date has not arrived must not be listed, got:\n%s", got)
	}
	if !strings.Contains(got, "_+1 more, 1 snoozed until their due date → list_memories(open=true)_") {
		t.Errorf("expected the hidden and snoozed counts, got:\n%s", got)
	}

	b.Reset()
	writeLoops(&b, nil, at, orientLimits{Loops: 3})
	if b.Len() != 0 {
		t.Errorf("no loops should render nothing, got %q", b.String())
	}
}

func TestParseFlexDate(t *testing.T) {
	for in, want := range map[string]string{
		"2026-11-20":           "2026-11-20T00:00:00Z",
		"2026-11-20T15:30:00Z": "2026-11-20T15:30:00Z",
		" 2026-11-20 ":         "2026-11-20T00:00:00Z",
	} {
		got, err := ParseFlexDate(in)
		if err != nil || got.Format(time.RFC3339) != want {
			t.Errorf("ParseFlexDate(%q) = %v, %v; want %s", in, got, err, want)
		}
	}
	if got, err := ParseFlexDate(""); err != nil || !got.IsZero() {
		t.Errorf("empty input should be the zero date, got %v, %v", got, err)
	}
	if _, err := ParseFlexDate("next friday"); err == nil {
		t.Error("free text should not parse as a date")
	}
}
