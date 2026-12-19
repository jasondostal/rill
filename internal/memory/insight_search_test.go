package memory

import (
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

func TestChoiceQuestionPrefersDecisionStatus(t *testing.T) {
	page := dream.Page{Project: "gallery"}
	idea := convertFact(page, dream.Fact{Scope: "Gallery swipe choices", Category: "preference", Subject: "Alex", Predicate: "likes", Object: "swipe actions", Text: "Alex likes to learn about Gallery swipe actions.", Quotes: []dream.Quote{{ID: "m", Role: "support", Text: "Alex likes to learn about Gallery swipe actions."}}})
	open := convertFact(page, dream.Fact{Scope: "Gallery gesture", Category: "open", Subject: "Gallery", Predicate: "awaits", Object: "approval", Text: "The Gallery gesture is only proposed. Swipe to open still awaits approval.", Quotes: []dream.Quote{{ID: "k", Role: "support", Text: "The Gallery gesture is only proposed. Swipe to open still awaits approval."}}})
	got := relevantInsights("Did Alex actually choose the swipe actions for Gallery?", []insight{idea, open}, nil, 3)
	if len(got) == 0 || got[0].Text != open.Text {
		t.Fatalf("missing approval state %+v", got)
	}
}
