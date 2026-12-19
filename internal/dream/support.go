package dream

import (
	"regexp"
	"slices"
	"strings"
)

var (
	// Require an explicit unresolved discrepancy. A historical mention
	// ("the dispute is resolved") must not reopen it.
	disagreement = regexp.MustCompile(`(?i)\b(?:unresolved (?:conflict|dispute|discrepancy|disagreement|contradiction)|(?:the )?(?:conflict|dispute|discrepancy|disagreement|contradiction) (?:is|remains) unresolved|(?:is|remain[s]?) disputed|conflicting (?:accounts|reports|figures)|unclear which (?:account|report|figure|version)|(?:no one knows|unknown) which)\b`)
	figure       = regexp.MustCompile(`\b[0-9]+(?:\.[0-9]+)*\b`)
)

func figures(s string) []string {
	return figure.FindAllString(strings.ReplaceAll(s, ",", ""), -1)
}

// A reviewer can see the whole packet, but the next agent must be able
// to check the stated quantities and versions in the actual citations.
func missingFigures(f Fact) []string {
	var need []string
	for _, n := range figures(f.Text) {
		if len(n) < 2 || slices.Contains(need, n) {
			continue
		}
		if !slices.ContainsFunc(f.Quotes, func(q Quote) bool { return slices.Contains(figures(q.Text), n) }) {
			need = append(need, n)
		}
	}
	return need
}

// A model sometimes describes an unresolved discrepancy as a report and
// cites one side. Propose a missing passage for the independent check only
// if a unique, related passage establishes the missing figure. Ambiguous
// matches are withheld. Never silently choose a winner or fabricate text.
func checkDisagreement(f *Fact, spans map[string]map[string]string) {
	if f.Kind != "report" && f.Kind != "conflict" || !disagreement.MatchString(f.Text) {
		return
	}
	f.Kind = "conflict"
	missing := missingFigures(*f)
	if len(missing) != 1 || len(f.Quotes) == 0 {
		return
	}
	wanted := terms(f.Text)
	var match Quote
	for id, passages := range spans {
		if slices.ContainsFunc(f.Quotes, func(q Quote) bool { return q.ID == id }) {
			continue
		}
		for _, s := range passages {
			if !slices.Contains(figures(s), missing[0]) {
				continue
			}
			common := 0
			for k := range terms(s) {
				if wanted[k] && !figure.MatchString(k) {
					common++
				}
			}
			if common < 3 {
				continue
			}
			if match.ID != "" {
				return
			}
			match = Quote{ID: id, Role: "contrary", Text: s}
		}
	}
	if match.ID != "" {
		f.Quotes = append(f.Quotes, match)
	}
}
