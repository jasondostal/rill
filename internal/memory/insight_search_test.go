package memory

import (
	"testing"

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
