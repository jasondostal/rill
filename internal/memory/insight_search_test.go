package memory

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jasondostal/rill/internal/dream"
)

func TestInterpretationRequiresNamedSubject(t *testing.T) {
	page := dream.Page{Project: "gallery"}
	f := dream.Fact{Scope: "Gallery flight plan", Subject: "Garden Song", Predicate: "will ship on", Object: "TrialFlight", Text: "Garden Song will ship on TrialFlight.", Quotes: []dream.Quote{{ID: "m", Role: "support", Text: "Garden Song will ship on TrialFlight."}}}
	rows := []insight{convertFact(page, f)}
	hits := []MemoryHit{{ID: "m", Memory: "Garden Song will ship on TrialFlight. Moon Garden has no schedule."}}
	if got := relevantInsights("Will Moon Song ship on TrialFlight?", rows, hits, 1); len(got) != 0 {
		t.Fatal("wrong project applied")
	}
	if got := relevantInsights("Will Garden Song ship on TrialFlight?", rows, hits, 1); len(got) != 1 {
		t.Fatal("real project lost")
	}
	hits[0].Memory += " Green Apple became Garden Song."
	if got := relevantInsights("Will Green Apple ship on TrialFlight?", rows, hits, 1); len(got) != 1 {
		t.Fatal("source naming both projects lost")
	}
}

func TestQuestionsAboutWorkingTogether(t *testing.T) {
	for _, query := range []string{"How do we work together?", "How does Pat prefer to work with an agent?", "What does Pat expect from me?"} {
		if !asksAboutWork(query) {
			t.Errorf("missed %q", query)
		}
	}
	for _, query := range []string{"How do we work with Garden Song?", "How does the app work?", "Which assistant wrote it?"} {
		if asksAboutWork(query) {
			t.Errorf("misclassified %q", query)
		}
	}
}

func TestCurrentReleaseAcrossFilingLabels(t *testing.T) {
	create := func(project, stamp, text string) insight {
		when, _ := time.Parse(time.DateOnly, stamp)
		page := dream.Page{Project: project, ID: project, Inputs: []dream.Ref{{ID: project, Revision: when}}}
		return convertFact(page, dream.Fact{Scope: "Cloud Atlas release", Category: "state", Kind: "report", Subject: "Cloud Atlas", Predicate: "available", Object: "store", Text: text, Quotes: []dream.Quote{{ID: project, Role: "support", Text: text}}})
	}
	former := create("cloud", "2026-08-01", "Cloud Atlas 1.1 is the current live store version, as of today. Version 1.2 needs work.")
	current := create("atlas", "2026-08-15", "Cloud Atlas 1.2 is ready for sale. Hold 1.3 for a later decision.")
	noise := create("atlas", "2026-08-16", "Cloud Atlas 1.4 will need a new store listing for the next version.")
	rows := []insight{former, current, noise}
	found := relevantInsights("Which version of Cloud Atlas is live at the store right now?", rows, nil, 3)
	if len(found) == 0 || found[0].Text != current.Text {
		t.Fatalf("outdated release %+v", found)
	}
	earlier := relevantInsights("Which version of Cloud Atlas was live earlier, was it 1.1?", rows, nil, 3)
	if len(earlier) == 0 || earlier[0].Text != former.Text {
		t.Fatalf("lost dated account %+v", earlier)
	}
}

func TestProjectCannotStandInForNamedTarget(t *testing.T) {
	query := "Did Alex agree to translate Skylark into Dutch?"
	body := "Alex agreed to translate Skylark into Spanish."
	row := convertFact(dream.Page{Project: "skylark"}, dream.Fact{Scope: "Translation", Category: "decision", Kind: "report", Subject: "Alex", Predicate: "approved", Object: "Skylark translation", Text: body, Quotes: []dream.Quote{{ID: "m", Role: "support", Text: body}}})
	hits := []MemoryHit{{ID: "m", Project: "skylark", Memory: body}}
	for _, q := range []string{query, "Can we distribute Skylark via Greenhouse?"} {
		if len(relevantInsights(q, []insight{row}, hits, 2)) > 0 || taskMatch(OrientQuery{Task: q}, keywordTerms(q), hits) {
			t.Fatalf("assumed target for %s", q)
		}
	}
	q := "Did Alex agree to translate Skylark into Spanish?"
	if len(relevantInsights(q, []insight{row}, hits, 2)) != 1 || !taskMatch(OrientQuery{Task: q}, keywordTerms(q), hits) {
		t.Fatal("lost matched target")
	}
}

func relevantInsights(query string, rows []insight, hits []MemoryHit, limit int) []insight {
	return (&insightView{rows: rows}).relevant(query, hits, limit)
}

func TestCurrentQuestionPrefersReplacementOfOldProcedure(t *testing.T) {
	at := time.Date(2025, 12, 1, 0, 0, 0, 0, time.UTC)
	makeRow := func(id, kind, body string, date time.Time) insight {
		return convertFact(dream.Page{Project: "gallery", Inputs: []dream.Ref{{ID: id, Revision: date}}}, dream.Fact{
			Scope: "Gallery tickets", Subject: "Gallery tickets", Predicate: "require", Object: "manual stamping",
			Kind: kind, Category: "decision", Text: body, Quotes: []dream.Quote{{ID: id, Role: "support", Text: body}},
		})
	}
	old := makeRow("old", "report", "Gallery tickets require manual stamping at the gate.", at)
	old.Historical = true
	revised := makeRow("new", "change", "Gallery tickets no longer require manual stamping.", at.Add(time.Hour))
	hits := []MemoryHit{{ID: "old", Memory: old.Text}, {ID: "new", Memory: revised.Text}}
	get := func(q string) string {
		f := relevantInsights(q, []insight{old, revised}, hits, 1)
		if len(f) != 1 {
			t.Fatalf("no answer for %q", q)
		}
		return f[0].Text
	}
	if got := get("Do gallery tickets still require manual stamping at the gate?"); got != revised.Text {
		t.Fatal(got)
	}
	if got := get("Did gallery tickets originally require manual stamping at the gate?"); got != old.Text {
		t.Fatal(got)
	}
}

func TestConcurrentQueriesShareOnlyTheReviewIndex(t *testing.T) {
	entry := func(title string) insight {
		return convertFact(dream.Page{Project: "gallery"}, dream.Fact{
			Subject: title, Predicate: "will ship on", Object: "TrialFlight",
			Scope: "Gallery flight plan", Text: title + " will ship on TrialFlight.",
			Quotes: []dream.Quote{{ID: title, Role: "support", Text: title + " will ship on TrialFlight."}},
		})
	}
	view := &insightView{rows: []insight{entry("Green Apple"), entry("Garden Song")}}
	var wg sync.WaitGroup
	for i := range 24 {
		wg.Go(func() {
			title := view.rows[i%2].Relation.Subject
			got := view.relevant("Will "+title+" ship on TrialFlight?", nil, 1)
			if len(got) != 1 || got[0].Relation.Subject != title {
				t.Error("incorrect result sharing an index")
				return
			}
			got[0].PossibleUpdate = "only this request"
		})
	}
	wg.Wait()
	if len(view.index) != 2 || view.df["trialflight"] != 2 || view.rows[0].PossibleUpdate != "" || view.rows[1].PossibleUpdate != "" {
		t.Fatal("query state leaked into cached review index")
	}
}

func TestChoiceQuestionPrefersDecisionStatus(t *testing.T) {
	page := dream.Page{Project: "gallery"}
	idea := convertFact(page, dream.Fact{Scope: "Gallery swipe choices", Category: "preference", Subject: "Alex", Predicate: "likes", Object: "swipe actions", Text: "Alex likes to learn about Gallery swipe actions.", Quotes: []dream.Quote{{ID: "m", Role: "support", Text: "Alex likes to learn about Gallery swipe actions."}}})
	open := convertFact(page, dream.Fact{Scope: "Gallery gesture", Category: "open", Subject: "Gallery", Predicate: "awaits", Object: "approval", Text: "The Gallery gesture is only proposed. Swipe to open still awaits approval.", Quotes: []dream.Quote{{ID: "k", Role: "support", Text: "The Gallery gesture is only proposed. Swipe to open still awaits approval."}}})
	got := relevantInsights("Did Alex actually choose the swipe actions for Gallery?", []insight{idea, open}, nil, 3)
	if len(got) == 0 || got[0].Text != open.Text {
		t.Fatalf("missing approval state %+v", got)
	}
}

func TestSharedNameOrIncidentalWordingIsNotAnAnswer(t *testing.T) {
	theme := convertFact(dream.Page{Project: "lake"}, dream.Fact{Subject: "LakeLab", Predicate: "prefers", Object: "primary colors", Scope: "LakeLab colors", Text: "LakeLab prefers primary colors across the whole interface.", Quotes: []dream.Quote{{ID: "one", Role: "support", Text: "Edit the whole palette."}}})
	selection := convertFact(dream.Page{Project: "lake"}, dream.Fact{Subject: "LakeLab", Predicate: "released", Object: "the first tablet app", Scope: "LakeLab app", Text: "The LakeLab app shipped on Monday.", Quotes: []dream.Quote{{ID: "two", Role: "support", Text: "The original app shipped on Monday."}}})
	source := []MemoryHit{{ID: "two", Project: "lake", Memory: "The original app shipped on Monday."}, {ID: "relevant", Project: "lake", Memory: "The first LakeLab app used a large lock screen timer."}}
	for _, q := range []string{"How long does a LakeLab export take after an edit of the whole lake?", "Did the original LakeLab app include a lock screen timer?"} {
		if f := relevantInsights(q, []insight{theme, selection}, source, 3); len(f) != 0 {
			t.Errorf("off-topic interpretation for %q: %s", q, f[0].Text)
		}
	}
	if f := relevantInsights("Which colors does LakeLab prefer?", []insight{theme, selection}, source, 3); len(f) == 0 || f[0].Text != theme.Text {
		t.Fatal("lost the real preference")
	}
}

func TestCompareOnlyLaterEvidenceAboutThisDecision(t *testing.T) {
	at := time.Date(2025, 12, 1, 0, 0, 0, 0, time.UTC)
	claim := convertFact(dream.Page{Project: "gallery", Inputs: []dream.Ref{{ID: "original", Revision: at}}}, dream.Fact{Scope: "Summer guide", Subject: "Gallery", Object: "print order", Text: "Gallery approved the summer guide.", Quotes: []dream.Quote{{ID: "original", Role: "support"}}})
	claim.inputs = append(claim.inputs, dream.Ref{ID: "already-read", Revision: at.Add(time.Hour)})
	newer := at.Add(time.Hour).Format(time.RFC3339)
	old := at.Add(-time.Hour).Format(time.RFC3339)
	future := now().Add(time.Hour)
	for _, tc := range []struct {
		hit  MemoryHit
		want bool
	}{
		{MemoryHit{ID: "other", Project: "gallery", UpdatedAt: newer, Memory: "Approval for the winter guide was withdrawn."}, false},
		{MemoryHit{ID: "other-project", Project: "fair", UpdatedAt: newer, Memory: "Summer guide cancelled."}, false},
		{MemoryHit{ID: "future", Project: "gallery", UpdatedAt: newer, Memory: "Summer guide cancelled.", ValidFrom: &future}, false},
		{MemoryHit{ID: "old", Project: "gallery", UpdatedAt: old, Memory: "Summer guide cancelled."}, false},
		{MemoryHit{ID: "already-read", Project: "gallery", UpdatedAt: newer, Memory: "Summer guide cancelled."}, false},
		{MemoryHit{ID: "later", Project: "gallery", UpdatedAt: newer, Memory: "Summer guide cancelled."}, true},
	} {
		current := claim
		current.checkLater("Can I print the summer guide?", []MemoryHit{tc.hit})
		if (current.PossibleUpdate != "") != tc.want {
			t.Errorf("incorrect warning on %s", tc.hit.ID)
		}
	}
}

func TestSeparateReceiptDoesNotSilenceALaterCorrection(t *testing.T) {
	at := time.Date(2025, 12, 1, 0, 0, 0, 0, time.UTC)
	earlier := dream.Page{Project: "gallery", Inputs: []dream.Ref{{ID: "original", Revision: at}}, Facts: []dream.Fact{{
		Scope: "Summer guide", Subject: "Gallery", Object: "print order", Text: "Gallery approved the summer guide.",
		Quotes: []dream.Quote{{ID: "original", Role: "support"}},
	}}}
	later := dream.Page{Project: "gallery", Inputs: []dream.Ref{{ID: "later", Revision: at.Add(time.Hour)}}}
	view := reviews{valid: []dream.Page{earlier, later}, done: map[string]bool{"original": true, "later": true}}
	claim := view.resolve()[0]
	claim.checkLater("Can I print the summer guide?", []MemoryHit{{
		ID: "later", Project: "gallery", UpdatedAt: at.Add(time.Hour).Format(time.RFC3339), Memory: "Summer guide cancelled.",
	}})
	if claim.PossibleUpdate != "later" {
		t.Fatal("separate review of a cancellation hid it from an earlier approval")
	}
}

func TestAProjectChangeDoesNotReverseASpecificProposal(t *testing.T) {
	prior := time.Date(2025, 12, 1, 0, 0, 0, 0, time.UTC)
	claim := convertFact(dream.Page{Project: "gallery", Inputs: []dream.Ref{{ID: "original", Revision: prior}}}, dream.Fact{
		Scope: "Brochure launch", Subject: "the winter postcard", Object: "the printed brochure",
		Text: "A proposal would leave the winter postcard out of the printed brochure.", Quotes: []dream.Quote{{ID: "original", Role: "support"}},
	})
	update := MemoryHit{ID: "later", Project: "gallery", UpdatedAt: prior.Add(time.Hour).Format(time.RFC3339), Memory: "The brochure launch moved to Friday."}
	q := "Should the winter postcard be part of the brochure launch?"
	claim.checkLater(q, []MemoryHit{update})
	if claim.PossibleUpdate != "" {
		t.Error("a date change was mistaken for a content decision")
	}
	update.Memory = "The winter postcard was approved."
	claim.checkLater(q, []MemoryHit{update})
	if claim.PossibleUpdate != update.ID {
		t.Error("missed the actual decision about the postcard")
	}
}

func TestPossibleUpdateNeedsAnActionNearTheSubject(t *testing.T) {
	topic := insightTerms("summer guide")
	for _, text := range []string{
		"No change to the summer guide.",
		"Summer guide settings have a Change button.",
		"Who can change the summer guide?",
		"Summer guide status. The winter guide was cancelled.",
		"After printing the summer guide, we checked the lights. Correction: the lobby lights are now blue.",
		"Summer guide plans. " + strings.Repeat("Catalog the paintings. ", 60) + "Winter exhibit cancelled.",
	} {
		if got := updatePassage(text, topic); got != "" {
			t.Errorf("incidental wording displaced an existing decision: %q", got)
		}
	}
	for _, text := range []string{
		"Change the summer guide to a digital edition.",
		"Please change the summer guide.",
		"Change of plan. The summer guide will be digital.",
		"The summer guide deadline changed.",
		"We decided to change the summer guide.",
		"The summer guide can be printed for guests. This supersedes the earlier limit.",
		"The summer guide is on hold.",
		"Correction. The summer guide has been cancelled.",
		strings.Repeat("é", 390) + ". Summer guide status. It was cancelled.",
	} {
		if got := updatePassage(text, topic); got == "" || !strings.Contains(text, got) {
			t.Errorf("lost the original wording of an update: %q", got)
		}
	}
}

func TestCompoundRulingHasLaterEvidenceBeforeTheNextReview(t *testing.T) {
	earlier := time.Date(2025, 12, 1, 0, 0, 0, 0, time.UTC)
	entry := convertFact(dream.Page{Project: "gallery", Inputs: []dream.Ref{{ID: "old", Revision: earlier}}}, dream.Fact{
		Scope: "gallery improvements", Subject: "Alex", Predicate: "approved", Object: "the whole exhibit",
		Kind: "report", Category: "decision", Text: "Alex approved the whole exhibit. Mailing winter catalogs is restricted to members.",
		Quotes: []dream.Quote{{ID: "old", Role: "support"}},
	})
	hit := MemoryHit{ID: "new", Project: "gallery", UpdatedAt: earlier.Add(time.Hour).Format(time.RFC3339),
		Memory: "Alex approved mailing winter catalogs to all visitors. This supersedes the previous members-only restriction."}
	entry.checkLater("Can we mail the winter catalogs?", []MemoryHit{hit})
	if entry.PossibleUpdate != "new" {
		t.Fatal("missed the changed clause while waiting for review")
	}
}

func TestBriefQuotesTheCorrectionInALongOriginal(t *testing.T) {
	at := time.Date(2025, 12, 1, 0, 0, 0, 0, time.UTC)
	claim := convertFact(dream.Page{Project: "gallery", Inputs: []dream.Ref{{ID: "original", Revision: at}}}, dream.Fact{
		Scope: "Summer guide", Subject: "Gallery", Object: "print order", Text: "Gallery approved the summer guide.",
		Quotes: []dream.Quote{{ID: "original", Role: "support"}},
	})
	const correction = "Correction. The summer guide is on hold until Friday."
	hit := MemoryHit{
		ID: "memory:later", Project: "gallery", Kind: "note", UpdatedAt: at.Add(time.Hour).Format(time.RFC3339),
		Memory: "Unrelated preface. " + strings.Repeat("The façade is blue. ", 65) + correction,
	}
	noise := MemoryHit{ID: "memory:noise", Project: hit.Project, UpdatedAt: at.Add(2 * time.Hour).Format(time.RFC3339), Memory: "No change to the summer guide."}
	hits := []MemoryHit{hit, noise}
	claim.checkLater("Can I print the summer guide?", hits)
	if claim.PossibleUpdate != hit.ID || len(claim.NewerEvidence) != 1 {
		t.Fatalf("wrong priority: %+v", claim.NewerEvidence)
	}
	var b strings.Builder
	writeNewerMatches(&b, []insight{claim}, hits, at)
	got := b.String()
	if !strings.Contains(got, correction) || !strings.Contains(got, hit.ID) || !strings.Contains(got, "excerpt") ||
		strings.Contains(got, "Unrelated preface") || strings.Contains(got, noise.ID) {
		t.Fatalf("brief failed to show its evidence: %s", got)
	}
}

func TestAReleaseQuestionKeepsItsOwnVersion(t *testing.T) {
	t0 := time.Date(2025, 5, 2, 0, 0, 0, 0, time.UTC)
	original := "Catalog 3.2 shipped with five maps."
	page := dream.Page{Project: "catalog", Inputs: []dream.Ref{{ID: "original", Revision: t0}}}
	report := convertFact(page, dream.Fact{
		Kind: "report", Category: "state", Scope: "Store release", Subject: "Catalog 3.2", Object: "five maps",
		Text: original, Quotes: []dream.Quote{{ID: "original", Role: "support", Text: original}},
	})
	const q = "How many maps shipped with Catalog 3.2?"
	for _, tc := range []struct {
		question, later string
		warn            bool
	}{
		{q, "Catalog 3.20 shipped with six maps.", false},
		{q, "Catalog 3.2.1 shipped with six maps.", false},
		{q, "Catalog 3.2 actually shipped with six maps.", true},
		{q, "Five maps actually shipped, covering 6.5 acres.", true},
		{q, "The maps actually shipped using Atlas 3.3.", true},
		{q, "Catalog v3.2 shipped without maps. Catalog 3.3 restored the maps.", true},
		{q, "Correction. Six maps actually shipped.", true},
		{q, "Correction. It was Catalog 3.3 that shipped with five maps.", true},
		{"How many maps shipped with Catalog?", "Catalog 3.3 shipped with six maps.", true},
		{"Can we ship Catalog 3.2 maps?", "All maps are on hold for the Catalog 3.3 review.", true},
	} {
		hits := []MemoryHit{
			{ID: "original", Project: "catalog", Memory: original},
			{ID: "later", Project: "catalog", Memory: tc.later, UpdatedAt: t0.Add(time.Hour).Format(time.RFC3339)},
		}
		got := relevantInsights(tc.question, []insight{report}, hits, 1)
		if len(got) != 1 || (got[0].PossibleUpdate != "") != tc.warn {
			t.Errorf("for %q with %q expected an update = %t", tc.question, tc.later, tc.warn)
		}
	}
}

func TestTitleSupportedByOriginalBeatsOrdinaryPhrase(t *testing.T) {
	plain := convertFact(dream.Page{Project: "park"}, dream.Fact{
		Subject: "Museum", Predicate: "offers", Object: "a garden trail",
		Text:   "The garden trail is a short walk away.",
		Quotes: []dream.Quote{{ID: "b", Role: "support", Text: "The garden trail is a short walk away."}},
	})
	hits := []MemoryHit{
		{ID: "a", Memory: "Morgan enjoyed solving the colored puzzles in Walk Away."},
		{ID: "b", Memory: plain.Text},
	}
	for _, q := range []string{"What did Morgan like about Walk Away?", "what did morgan like about walk away?"} {
		if rows := relevantInsights(q, []insight{plain}, hits, 3); len(rows) > 0 {
			t.Errorf("used an ordinary phrase for a title in %q", q)
		}
	}
	same := convertFact(dream.Page{Project: "games"}, dream.Fact{
		Subject: "Morgan", Predicate: "likes", Object: "the colored puzzles",
		Text:   "Morgan likes the colored puzzles in walk away.",
		Quotes: []dream.Quote{{ID: "a", Role: "support", Text: "Morgan enjoyed solving the colored puzzles"}},
	})
	rows := relevantInsights("What did Morgan like about Walk Away?", []insight{plain, same}, hits, 3)
	if len(rows) != 1 || rows[0].Text != same.Text {
		t.Fatalf("lost the source or admitted an unrelated note: %+v", rows)
	}
}

func TestSharedQuoteDoesNotMakeEveryStatementRelevant(t *testing.T) {
	source := "Guests gave live captions as an example of why accessible tours matter. The gallery launched audio tours in June."
	claim := func(text string) insight {
		return convertFact(dream.Page{Project: "gallery"}, dream.Fact{
			Subject: "Gallery", Object: "tours", Text: text,
			Quotes: []dream.Quote{{ID: "a", Role: "support", Text: source}},
		})
	}
	launch := claim("The gallery launched audio tours in June.")
	captions := claim("Guests cited live captions as an example of accessible tours.")
	q := "Which example explains the importance of accessible tours?"
	hits := []MemoryHit{{ID: "a", Memory: source}}
	if got := relevantInsights(q, []insight{launch}, hits, 3); len(got) > 0 {
		t.Error("used a statement about the launch just because its quotation included the example")
	}
	got := relevantInsights(q, []insight{launch, captions}, hits, 3)
	if len(got) != 1 || got[0].Text != captions.Text {
		t.Fatalf("wanted just the cited example, got %+v", got)
	}
}

func TestPreferStatementSupportedByFirstOriginal(t *testing.T) {
	page := dream.Page{Project: "museum"}
	makeItem := func(id, text, scope string) insight {
		return convertFact(page, dream.Fact{
			Subject: "Museum", Predicate: "has", Object: "an exhibit", Scope: scope, Text: text,
			Quotes: []dream.Quote{{ID: id, Role: "support", Text: text}},
		})
	}
	outcome := makeItem("a", "The Museum fixed all five lighting defects by installing a new dimmer.", "exhibit maintenance")
	general := makeItem("b", "The Museum summer exhibit now includes a sign at the entrance.", "Museum summer exhibit")
	hits := []MemoryHit{{ID: "a", Memory: outcome.Text}, {ID: "b", Memory: general.Text}}
	rows := relevantInsights("Were the Museum lighting defects in the summer exhibit fixed?", []insight{general, outcome}, hits, 3)
	if len(rows) == 0 || rows[0].Text != outcome.Text {
		t.Errorf("secondary report stole the lead: %+v", rows)
	}
}

func TestShortFirstOriginalCanStandAlone(t *testing.T) {
	hits := []MemoryHit{{ID: "a", Memory: "The museum garden opened at noon. Tickets were free."}}
	row := convertFact(dream.Page{}, dream.Fact{
		Kind: "report", Category: "state", Text: "The museum garden opened at noon.",
		Quotes: []dream.Quote{{ID: "a", Role: "support"}},
	})
	if !repeatsFirstOriginal([]insight{row}, hits) {
		t.Fatal("a short original already includes the details omitted by its summary")
	}
	if repeatsFirstOriginal([]insight{row}, nil) || repeatsFirstOriginal([]insight{row, row}, hits) {
		t.Fatal("suppressed a report without the original or with competing interpretations")
	}
	for _, edit := range []func(*insight){
		func(r *insight) { r.Kind = "conflict" },
		func(r *insight) { r.Kind = "change" },
		func(r *insight) { r.Historical = true },
		func(r *insight) { r.Earlier = []string{"b"} },
		func(r *insight) { r.Exceptions = []string{"b"} },
		func(r *insight) { r.Contrary = []string{"b"} },
		func(r *insight) { r.Sources = []string{"a", "b"} },
		func(r *insight) { r.Sources = []string{"b"} },
		func(r *insight) { r.PossibleUpdate = "c" },
		func(r *insight) { r.Section = "constraint" },
		func(r *insight) { r.Section = "open" },
		func(r *insight) { r.Text = "The museum garden opening is on hold." },
	} {
		current := row
		edit(&current)
		if repeatsFirstOriginal([]insight{current}, hits) {
			t.Errorf("suppressed a distinct interpretation %+v", current)
		}
	}
	hits[0].Memory += strings.Repeat(" Further details.", 12)
	if repeatsFirstOriginal([]insight{row}, hits) {
		t.Fatal("lost the short explanation of a long note")
	}
}

func TestSupportDoesNotGrantPermission(t *testing.T) {
	makeItem := func(id, date, text string) insight {
		stamp, _ := time.Parse(time.DateOnly, date)
		page := dream.Page{Project: "museum", ID: id, Inputs: []dream.Ref{{ID: id, Revision: stamp}}}
		return convertFact(page, dream.Fact{Subject: "Museum", Object: "catalog printing", Scope: "Museum catalog", Category: "decision", Text: text, Quotes: []dream.Quote{{ID: id, Role: "support", Text: text}}})
	}
	draft := makeItem("draft", "2024-01-10", "Museum catalog printing will begin on Monday.")
	later := makeItem("later", "2024-01-11", "Museum catalog printing is on hold.")
	hits := []MemoryHit{{ID: "draft", Memory: draft.Text}}
	rows := relevantInsights("Can we start Museum catalog printing on Monday?", []insight{draft, later}, hits, 3)
	if len(rows) == 0 || rows[0].Text != later.Text {
		t.Fatalf("earlier plan displaced the hold: %+v", rows)
	}
}

func TestConditionNeedsEvidenceFromOneOriginal(t *testing.T) {
	makeItem := func(id, text string, extra ...dream.Quote) insight {
		return convertFact(dream.Page{Project: "park"}, dream.Fact{
			Subject: "Trail", Predicate: "has", Object: "a route map", Scope: "trail map", Text: text,
			Quotes: append([]dream.Quote{{ID: id, Role: "support", Text: text}}, extra...),
		})
	}
	normal := makeItem("a", "The trail map shows the route through the valley.")
	replacement := makeItem("d", "The trail map shows an alternate route to the ridge.",
		dream.Quote{ID: "d", Role: "support", Text: "Follow the ridge in longer delays."})
	hits := []MemoryHit{
		{ID: "a", Memory: normal.Text}, {ID: "b"}, {ID: "c"},
		{ID: "d", Memory: replacement.Text + " Follow the ridge in longer delays."},
	}
	task := "What if the trail route takes longer? Which map should I show?"
	rows := relevantInsights(task, []insight{normal, replacement}, hits, 2)
	if len(rows) != 1 || rows[0].Text != replacement.Text {
		t.Fatalf("a map without the condition displaced the alternate route: %+v", rows)
	}
	terms := insightTerms("trail route takes longer")
	primary := map[string]bool{"a": true, "b": true}
	mixed := makeItem("a", normal.Text,
		dream.Quote{ID: "b", Role: "support", Text: "Follow the ridge in longer delays."},
		dream.Quote{ID: "a", Role: "contrary", Text: "No longer possible."},
		dream.Quote{ID: "c", Role: "support", Text: "The trail route takes longer."})
	if score := mixed.conditionMatch(terms, primary); score != 2 {
		t.Errorf("pooled separate, contrary or unshown evidence, got %d words", score)
	}
}

func TestComparisonUsesTheSameTermAsTheQuestion(t *testing.T) {
	for _, wording := range []string{"compare", "compares", "compared", "comparing", "comparison", "comparisons"} {
		words := insightTerms(wording)
		if len(words) != 1 || !words["compare"] {
			t.Errorf("unexpected terms for %q: %v", wording, words)
		}
	}
	if insightTerms("comparable")["compare"] {
		t.Error("comparable alone does not describe a comparison")
	}
}

func TestEarlierEventReportCanOutrankUnrelatedCurrentStatus(t *testing.T) {
	claim := func(id, text, object string) insight {
		return convertFact(dream.Page{Project: "gallery"}, dream.Fact{Scope: "Gallery", Subject: "Gallery", Object: object, Text: text,
			Quotes: []dream.Quote{{ID: id, Role: "support", Text: text}}})
	}
	history := claim("a", "The Gallery leaks shared a single cause, a loose joint.", "the loose joint")
	history.Historical = true
	status := claim("b", "The Gallery summer exhibits have been moved into another hall.", "summer exhibits")
	hits := []MemoryHit{{ID: "a", Memory: history.Text}, {ID: "b", Memory: status.Text}}
	rows := relevantInsights("Were the leaks in the early Gallery exhibits related?", []insight{history, status}, hits, 3)
	if len(rows) == 0 || rows[0].Text != history.Text {
		t.Fatalf("missed the requested event: %+v", rows)
	}
}
