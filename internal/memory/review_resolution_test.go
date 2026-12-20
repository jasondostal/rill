package memory

import (
	"strings"
	"testing"
	"time"

	"github.com/jasondostal/rill/internal/dream"
)

func TestCorrectionKeepsOtherDecisionsInTheSamePassage(t *testing.T) {
	const paragraph = "The museum postponed the tour. The catalog will be free. The curator proposed an index."
	recorded := time.Date(2026, 4, 8, 12, 0, 0, 0, time.UTC)
	previous := dream.Page{Project: "archive", ID: "first", Inputs: []dream.Ref{{ID: "a", Revision: recorded}}}
	for i, name := range []string{"tour opening", "catalog price", "index idea"} {
		previous.Facts = append(previous.Facts, dream.Fact{Kind: "report", Scope: name, Text: strings.Split(paragraph, ". ")[i], Quotes: []dream.Quote{{ID: "a", Text: paragraph, Role: "support"}}})
	}
	changed := dream.Page{Project: "archive", ID: "second", Inputs: []dream.Ref{{ID: "a", Revision: recorded}, {ID: "b", Revision: recorded.Add(time.Hour)}},
		Facts: []dream.Fact{{Kind: "change", Scope: "catalog price", Text: "The catalog now costs five dollars.", Quotes: []dream.Quote{
			{ID: "b", Text: "The catalog now costs five dollars.", Role: "support"}, {ID: "a", Text: paragraph, Role: "earlier"},
		}}}}
	get := func() map[string]string {
		r := &reviews{valid: []dream.Page{previous, changed}}
		out := map[string]string{}
		for _, row := range r.resolve() {
			out[row.Text] = row.Kind
		}
		return out
	}
	got := get()
	if len(got) != 3 || got[previous.Facts[0].Text] != "report" || got[previous.Facts[2].Text] != "report" || got[changed.Facts[0].Text] != "change" {
		t.Fatalf("one citation crossed decision boundaries: %+v", got)
	}
	// A different project can use the same phrase without changing this one.
	changed.Project = "garden"
	if len(get()) != 4 {
		t.Error("unrelated update displaced the original")
	}
}

func TestClosedTaskRetainsOutcomeWhenClipped(t *testing.T) {
	h := MemoryHit{ID: "memory:1", Summary: "Decide on a name.", Details: strings.Repeat("Long planning notes. ", 30), Outcome: "Named the boat Tern."}
	var b strings.Builder
	writeTaskHits(&b, []MemoryHit{h}, 120)
	if got := b.String(); !strings.Contains(got, h.Outcome) || !strings.Contains(got, h.Summary) || !strings.Contains(got, h.ID) || strings.Contains(got, h.Details) {
		t.Fatalf("lost the resolution in a clipped task: %s", got)
	}
	// The labelled text used in search must never enter fingerprinting or appear as part of a stored note.
	row := MemoryRow{ID: h.ID, Summary: h.Summary, Details: h.Details, Outcome: h.Outcome}
	n := row.ReviewNote("")
	if n.Text != strings.TrimSpace(h.Summary+"\n\n"+h.Details) || n.Outcome != h.Outcome {
		t.Fatal("changed source")
	}
}
