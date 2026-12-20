package memory

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jasondostal/rill/internal/dream"
)

func topicTerms(query string) map[string]bool {
	terms := entityTokens(query, nil)
	for _, word := range strings.Fields("are be by can did do does for from had has have how in is it me on or our should that this to was we were what when where which who why will with would you") {
		delete(terms, word)
	}
	return terms
}

// publishedEvidence is shared by targeted recall and the briefing. Only an
// explicit briefing request expands the scope or includes unrelated findings.
type publishedEvidence struct {
	findings []RecallFinding
	runs     map[string]*DreamRun
	outside  map[string]map[string]time.Time // run ID -> omitted eligible ID -> revision
}

// Database rows carry only published claims. Attach retrieval metadata
// to a fresh copy so it cannot come from the review author.
func directFindings(rows []Finding) []RecallFinding {
	results := make([]RecallFinding, len(rows))
	for i, f := range rows {
		results[i].Finding = f
	}
	return results
}

func (s *Store) publishedEvidence(ctx context.Context, project, query string, seeds ...MemoryHit) (publishedEvidence, error) {
	result := publishedEvidence{runs: make(map[string]*DreamRun), outside: make(map[string]map[string]time.Time)}
	filter := ""
	if query == "" {
		filter = " WHERE project IN ['', " + EscapeStr(project) + "]"
	} else if project != "" {
		filter = " WHERE project = " + EscapeStr(project)
	}
	// Find individual interpretations, never all siblings in a matching run.
	// A more general question can reach a finding through two independently
	// matched source notes even if the wording differs.
	active := "run_id IN (SELECT VALUE run_id FROM dream_head" + filter + ")"
	stmt := "SELECT * FROM dream_finding WHERE " + active + " ORDER BY ordinal ASC;"
	if project == "" && asksAboutWork(query) {
		stmt = "SELECT * FROM dream_finding WHERE project = '' AND section = 'working_relationship' AND " + active + " ORDER BY ordinal ASC;"
	} else if query != "" {
		stmt = fmt.Sprintf(`SELECT *, (search::score(1) + search::score(2)) AS relevance FROM dream_finding
			WHERE (text @1@ %[1]s OR scope @2@ %[1]s) AND %[2]s ORDER BY relevance DESC, ordinal ASC, run_id ASC;`, EscapeStr(query), active)
	}
	var rows []Finding
	if err := s.db.First(ctx, stmt, &rows); err != nil {
		return result, fmt.Errorf("retrieve dream findings: %w", err)
	}
	matches := directFindings(rows)
	if len(matches) == 0 && query != "" {
		var err error
		matches, err = s.citedFindings(ctx, active, query, seeds)
		if err != nil {
			return result, err
		}
	}
	checked := map[string]bool{}
	for _, f := range matches {
		valid, ok := checked[f.RunID]
		if !ok {
			r, err := s.loadRun(ctx, f.RunID)
			if err != nil {
				return result, err
			}
			var outside map[string]time.Time
			outside, valid, err = s.reviewInputs(ctx, r)
			if err != nil {
				return result, err
			}
			checked[f.RunID] = valid
			if valid {
				result.runs[r.Project] = r
				result.outside[r.ID] = outside
			}
		}
		if valid {
			result.findings = append(result.findings, f)
		}
	}
	return result, nil
}

// RecallFinding preserves the published interpretation and its original
// citations. The extra fields describe this read and never enter a draft.
type RecallFinding struct {
	ID         string        `json:"id,omitempty"` // stable activity link for explained results
	Historical bool          `json:"historical,omitempty"`
	Relation   *Relation     `json:"relation,omitempty"`
	Quotes     []dream.Quote `json:"quotes,omitempty"`
	Finding
	EvidenceThrough time.Time      `json:"evidence_through"`
	NewerEvidence   []string       `json:"newer_evidence,omitempty"`
	PossibleUpdate  string         `json:"possible_update,omitempty"`
	DirectMatch     string         `json:"direct_match,omitempty"`
	Via             *CitationMatch `json:"via,omitempty"`
}

// A report can point to a source missed by direct search. If the source
// already has a direct vote and the report never saw the stronger new match,
// do not count the same account twice. Keep both available for comparison.
// A later filing alone says nothing about whether the earlier choice changed.
func (e publishedEvidence) compareDirect(direct []MemoryHit, checkEarlier []string) ([]RecallFinding, []Finding) {
	var reports []RecallFinding
	var voters []Finding
	anchors := direct[:min(defaultRecallK, len(direct))]
	seen := make(map[string]bool, len(direct))
	for _, hit := range direct {
		seen[hit.ID] = true
	}
	for _, r := range e.findings {
		f := r.Finding
		run := e.runs[f.Project]
		r.EvidenceThrough = run.Cutoff
		for _, h := range anchors {
			at, ok := e.outside[run.ID][h.ID]
			if !ok || h.Project != f.Project {
				continue
			}
			revision, err := time.Parse(time.RFC3339Nano, h.UpdatedAt)
			if err != nil || !at.Equal(revision) {
				continue
			}
			filed, err := time.Parse(time.RFC3339Nano, h.CreatedAt)
			if err == nil && filed.After(run.Cutoff) {
				r.NewerEvidence = append(r.NewerEvidence, h.ID)
			}
		}
		if len(r.NewerEvidence) > 0 && r.NewerEvidence[0] == anchors[0].ID && !anchors[0].Historical &&
			f.Kind == "report" && len(f.Sources) == 1 && !f.hasComparison() {
			switch {
			case slices.Contains(checkEarlier, f.Sources[0]):
				r.PossibleUpdate = anchors[0].ID
			case seen[f.Sources[0]]:
				r.DirectMatch = anchors[0].ID
			}
		}
		reports = append(reports, r)
		if r.PossibleUpdate != "" || r.DirectMatch != "" {
			continue
		}
		if r.Via != nil {
			// Two sides of a comparison explain it without voting for either.
			if r.Via.Role != "support" {
				continue
			}
			// Pure corroboration found solely through the direct results
			// cannot send votes back to them. Keep additional sources and
			// leave the reader's copy of every citation intact. A review
			// that also distinguishes earlier or exceptional cases still
			// contributes its assessment of which sources apply.
			if !f.hasComparison() {
				f.Sources = slices.DeleteFunc(slices.Clone(f.Sources), func(id string) bool { return seen[id] })
			}
		}
		if len(f.Sources) != 0 {
			voters = append(voters, f)
		}
	}
	return reports, voters
}

var sectionTitles = map[string]string{
	"identity": "Identity", "working_relationship": "Working together",
	"preferences": "Preferences", "current_events": "Current events",
	"project_state": "Project state", "decisions": "Decisions",
	"questions": "Open questions", "recent_developments": "Recent developments",
}

// Only filter transient updates. Identity, preferences and standing project
// decisions can guide a task without sharing any of its wording. The ordinary
// session briefing still shows the entire review.
func (e publishedEvidence) forTask(query string, hits []MemoryHit) publishedEvidence {
	if len(e.findings) == 0 {
		return e
	}
	primary := make(map[string]bool, taskPrimary)
	for _, hit := range hits[:min(len(hits), taskPrimary)] {
		primary[hit.ID] = true
	}
	terms := topicTerms(query)
	var relevant []RecallFinding
	for _, f := range e.findings {
		transient := f.Section == "current_events" || f.Section == "recent_developments"
		if transient && !f.matchesTask(terms, primary) {
			continue
		}
		relevant = append(relevant, f)
	}
	e.findings = relevant
	return e
}

func (f Finding) matchesTask(terms, primary map[string]bool) bool {
	// The earlier choice or an exception can be the reason this review
	// matters. A weak lead in the extra previews cannot bring it back.
	cited := func(id string) bool { return primary[id] }
	if !slices.ContainsFunc(f.Sources, cited) && !slices.ContainsFunc(f.Earlier, cited) &&
		!slices.ContainsFunc(f.Contrary, cited) && !slices.ContainsFunc(f.Exceptions, cited) {
		return false
	}
	scope := entityPhrase(f.Scope)
	if terms[scope] && !isAllDigits(scope) {
		return true
	}
	return reviewTopic(terms, topicTerms(f.Scope+" "+f.Text))
}

func (e publishedEvidence) render(b *strings.Builder) {
	for _, sections := range [][]string{globalSections, projectSections} {
		heading := false
		for _, section := range sections {
			first := true
			for _, f := range e.findings {
				if f.Section != section {
					continue
				}
				if !heading {
					label := "General understanding"
					if f.Project != "" {
						label = "Project understanding"
					}
					fmt.Fprintf(b, "## %s (interpretation)\n_Evidence through %s · %s_\n", label, e.runs[f.Project].Cutoff.Format(time.RFC3339), f.RunID)
					if len(e.outside[f.RunID]) > 0 {
						b.WriteString("_Some notes in this scope fall outside this review. Check them for changes before relying on it._\n")
					}
					b.WriteByte('\n')
					heading = true
				}
				if first {
					fmt.Fprintf(b, "### %s\n", sectionTitles[section])
					first = false
				}
				fmt.Fprintf(b, "- [%s · %s] %s (%s)", f.Kind, oneLiner(f.Scope), oneLiner(f.Text), strings.Join(f.Sources, ", "))
				if len(f.Earlier) > 0 {
					fmt.Fprintf(b, " [earlier %s]", strings.Join(f.Earlier, ", "))
				}
				if len(f.Exceptions) > 0 {
					fmt.Fprintf(b, " [exceptions %s]", strings.Join(f.Exceptions, ", "))
				}
				if len(f.Contrary) > 0 {
					fmt.Fprintf(b, " [contrary evidence %s]", strings.Join(f.Contrary, ", "))
				}
				b.WriteString("\n")
			}
			if !first {
				b.WriteString("\n")
			}
		}
	}
}
