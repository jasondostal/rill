package memory

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jasondostal/rill/internal/dream"
)

// A relationship is a projection of a particular, citable interpretation.
// Do not overwrite hand-authored graph nodes with a model's guesses.
type Relation struct {
	Subject   string `json:"subject"`
	Predicate string `json:"predicate"`
	Object    string `json:"object"`
}

var pageID = regexp.MustCompile(`^dream_page:p[a-f0-9]{64}$`)

// Withdrawal is reversible. Keep the receipt so a suppressed batch cannot
// be quietly regenerated on the next poll.
func (s *Store) SetReviewHidden(ctx context.Context, id string, hidden bool) error {
	if !pageID.MatchString(id) {
		return errs("invalid automatic review ID")
	}
	var updated []struct{ ID string }
	if err := s.db.First(ctx, fmt.Sprintf("UPDATE %s SET hidden=%t RETURN id;", id, hidden), &updated); err != nil {
		return err
	}
	if len(updated) != 1 {
		return ErrNotFound
	}
	s.wakeDreams()
	return nil
}

type insight struct {
	RecallFinding
	level          string
	updatePassage  string // request-local words supporting PossibleUpdate
	preferOriginal bool   // the direct source answers this query better than its summary
	overview       bool
	inputs         []dream.Ref
}

func convertFact(p dream.Page, f dream.Fact) insight {
	item := insight{overview: p.Overview, level: f.Salience, inputs: p.Inputs}
	dates := map[string]time.Time{}
	item.Finding = Finding{RunID: "dream_page:p" + p.ID, Project: p.Project, Section: f.Category, Kind: f.Kind, Scope: f.Scope, Text: f.Text}
	item.Relation = &Relation{f.Subject, f.Predicate, f.Object}
	item.Quotes = f.Quotes
	for _, v := range p.Inputs {
		dates[v.ID] = v.Revision
	}
	seen := map[string]bool{}
	for _, q := range f.Quotes {
		if seen[q.ID] {
			continue
		}
		seen[q.ID] = true
		t := dates[q.ID]
		if t.After(item.EvidenceThrough) {
			item.EvidenceThrough = t
		}
		switch q.Role {
		case "support":
			item.Sources = append(item.Sources, q.ID)
		case "earlier":
			item.Earlier = append(item.Earlier, q.ID)
		case "exception":
			item.Exceptions = append(item.Exceptions, q.ID)
		case "contrary":
			item.Contrary = append(item.Contrary, q.ID)
		}
	}
	return item
}

func sameExcerpt(a, b string) bool {
	x, y := entityPhrase(a), entityPhrase(b)
	if x == "" || y == "" {
		return false
	}
	return x == y || min(len(x), len(y)) >= 24 && (strings.Contains(x, y) || strings.Contains(y, x))
}

// Retire only the point that was explicitly reconsidered. A source can
// simultaneously describe a changed decision and a still-valid preference.
func (a insight) replaces(old insight) bool {
	if a.Project != old.Project {
		return false
	}
	if entityPhrase(a.Text) == entityPhrase(old.Text) {
		return true
	}
	if old.Kind == "conflict" && a.Kind != "change" && a.Kind != "correction" && a.Kind != "conflict" {
		return false
	}
	for _, q := range a.Quotes {
		if q.Role != "earlier" && q.Role != "contrary" && q.Role != "exception" && a.Kind != "conflict" {
			continue
		}
		for _, prev := range old.Quotes {
			if q.ID != prev.ID || prev.Role != "support" && !(old.Kind == "conflict" && prev.Role == "contrary") {
				continue
			}
			// Passage labels are fixed-width chunks and can contain several
			// unrelated decisions. Only infer a replacement within the same
			// scope. Explicit claim-key revisions can still cross a rename.
			if scope := entityPhrase(a.Scope); scope != "" && scope == entityPhrase(old.Scope) {
				return true
			}
		}
	}
	return false
}

func (r *reviews) resolve() []insight {
	superseded := r.retired
	var all []insight
	for _, p := range r.valid {
		for _, f := range p.Facts {
			if len(superseded) != 0 && superseded[f.Key()] {
				continue
			}
			v := convertFact(p, f)

			// Date transient states from the evidence. A prior experimental
			// milestone cannot describe the current deployment by default.
			transient := !v.overview && (v.Section == "state" || v.Section == "outcome" || v.Section == "open")
			dated := v.Kind == "report" && (transient || datedInstruction.MatchString(v.Text)) && !boundaryLanguage.MatchString(v.Text)
			if group := r.groups[v.Project]; len(group) > 0 && dated {
				v.Historical = group[len(group)-1].Updated.UTC().Truncate(24 * time.Hour).After(v.EvidenceThrough)
			}
			all = append(all, v)
		}
	}
	slices.SortStableFunc(all, func(a, b insight) int {
		if c := b.EvidenceThrough.Compare(a.EvidenceThrough); c != 0 {
			return c
		}
		if a.hasComparison() != b.hasComparison() {
			if a.hasComparison() {
				return -1
			}
			return 1
		}
		if a.overview != b.overview {
			if a.overview {
				return -1
			}
			return 1
		}
		return cmp.Compare(len(b.Quotes), len(a.Quotes))
	})
	seen := map[string]bool{}
	changes := map[string][]insight{}
	var keep []insight
	for _, x := range all {
		key := x.Project + "\x00" + entityPhrase(x.Text)
		retire := seen[key]
		ids := x.Sources
		if x.Kind == "conflict" {
			ids = slices.Concat(ids, x.Contrary)
		}
		for _, id := range ids {
			if slices.ContainsFunc(changes[id], func(v insight) bool { return v.replaces(x) }) {
				retire = true
				break
			}
		}
		// Include an update that has itself been corrected, so the
		// entire chain stays retired even after multiple reversals.
		for _, q := range x.Quotes {
			if q.Role != "support" || x.Kind == "conflict" {
				changes[q.ID] = append(changes[q.ID], x)
			}
		}
		if !retire {
			seen[key] = true
			keep = append(keep, x)
		}
	}
	return keep
}

// An interpretation of a single direct hit has no independent vote.
// A relationship can bring in another original or a qualified exception.
func (r insight) vote(primary []MemoryHit) (Finding, bool) {
	f := r.Finding
	if r.Kind == "conflict" || r.PossibleUpdate != "" {
		return f, false
	}
	direct := map[string]bool{}
	for _, h := range primary {
		direct[h.ID] = true
	}
	if !f.hasComparison() {
		f.Sources = slices.DeleteFunc(slices.Clone(f.Sources), func(id string) bool { return direct[id] })
	}
	return f, len(f.Sources) > 0
}

// A global start may disclose only explicitly configured project names,
// never the contents of those projects. Use live note activity, not a
// graph edit or import timestamp. A busy project earns at most one slot.
func (s *Store) writeProjects(ctx context.Context, b *strings.Builder, at time.Time) error {
	if s.auto == nil || s.auto.policy == nil || len(s.auto.policy.Projects) == 0 {
		return nil
	}
	names, _ := json.Marshal(s.auto.policy.Projects)
	stmt := fmt.Sprintf(`SELECT project,time::max(created_at) AS latest FROM memory
        WHERE project IN %s AND kind != 'rule' AND created_at >= %s AND %s
        GROUP BY project ORDER BY latest DESC, project ASC LIMIT 4;`, names, EscapeDatetime(orientRecencyCutoff()), currentAt(at))
	var rows []struct {
		Project string
		Latest  time.Time
	}
	if err := s.db.First(ctx, stmt, &rows); err != nil {
		return err
	}
	var namesAndDates []string
	for _, r := range rows {
		if s.auto.policy.Show(r.Project) {
			namesAndDates = append(namesAndDates, fmt.Sprintf("%q (%s)", truncateForOrient(r.Project, 70), r.Latest.Format(time.DateOnly)))
		}
	}
	if len(namesAndDates) > 0 {
		fmt.Fprintf(b, "Recent projects by filing date: %s.\n\n", strings.Join(namesAndDates, ", "))
		b.WriteString("The agenda is open. Recent projects are for reference.\n")
	}
	return nil
}

var boundaryLanguage = regexp.MustCompile(`(?i)\b(?:on hold|hold remains|withdrew|withdrawn|must not|cannot|blocked|requires? .{0,25}(?:approval|sign.off)|awaiting .{0,25}(?:approval|confirmation)|until .{0,25}(?:approve[sd]?|confirm[sd]?))\b`)

func startInsights(rows []insight, project string, at time.Time) []insight {
	var candidates []insight
	var latest time.Time
	for _, r := range rows {
		if r.Project != project {
			continue
		}
		if project == "" {
			if r.overview || r.level != "standing" || r.Section != "collaboration" && r.Section != "identity" {
				continue
			}
		} else if r.Kind != "conflict" && (r.Historical || r.level == "reference" ||
			r.level != "standing" && r.EvidenceThrough.Before(at.AddDate(0, 0, -orientRecencyDays()))) {
			continue
		}
		if r.EvidenceThrough.After(latest) {
			latest = r.EvidenceThrough
		}
		candidates = append(candidates, r)
	}
	// Prefer a complete restriction with its release condition over a
	// shorter restatement. Keep explicit changes before isolated reports.
	priority := func(v insight) int {
		switch {
		case v.Kind == "conflict":
			return 0
		case v.overview && (v.Section == "constraint" || boundaryLanguage.MatchString(v.Text)):
			return 1
		case v.hasComparison() && v.EvidenceThrough.Equal(latest):
			return 2
		case v.overview && v.Section == "goal":
			return 3
		case v.overview:
			return 4
		case v.EvidenceThrough.Equal(latest) || v.hasComparison() || v.Section == "constraint":
			return 5
		}
		return 6
	}
	slices.SortStableFunc(candidates, func(a, b insight) int {
		return cmp.Or(cmp.Compare(priority(a), priority(b)), b.EvidenceThrough.Compare(a.EvidenceThrough), cmp.Compare(len(b.Sources), len(a.Sources)), cmp.Compare(len(b.Text), len(a.Text)))
	})
	hasBrief := project != "" && slices.ContainsFunc(candidates, func(v insight) bool { return v.overview })
	var out []insight
	for _, v := range candidates {
		if hasBrief && !v.overview && v.Kind != "conflict" && !v.hasComparison() && !(v.Section == "constraint" && boundaryLanguage.MatchString(v.Text)) {
			continue
		}
		if slices.ContainsFunc(out, func(prev insight) bool { return v.overlaps(prev) }) {
			continue
		}
		out = append(out, v)
		if len(out) >= 5 || project == "" && len(out) >= 3 {
			break
		}
	}
	return out
}

// Show the source and recording date. Preserve qualifications, even if
// they are at the end. Keep direct raw evidence a separate section.
func writeInsights(b *strings.Builder, rows []insight) map[string]bool {
	covered := map[string]bool{}
	if len(rows) == 0 {
		return covered
	}
	b.WriteString("## From the evidence\nThese are interpretations. A past plan does not grant permission.\n")
	for i, r := range rows {
		if r.overview {
			// The handoff has already considered this precise window.
			// Replaying an earlier, superseded original as an update can
			// reverse a correction. Direct lookup still returns every source.
			for _, v := range r.inputs {
				covered[v.ID] = true
			}
		}
		label := r.Section
		if r.PossibleUpdate != "" {
			// checkLater sets both fields from the same scoped original.
			// A later observation about a secondary topic belongs with
			// that finding. Keep the exact passage and a traceable ID.
			if i > 0 && r.updatePassage != "" && r.PossibleUpdate != rows[0].PossibleUpdate {
				fmt.Fprintf(b, "Check this later note before relying on the next interpretation.\nOriginal update (%s) %q\n", r.PossibleUpdate, oneLiner(r.updatePassage))
			}
			label = "check newer original " + r.PossibleUpdate + " · " + label
		} else if r.Historical {
			label = "earlier report · " + label
		}
		if r.Kind != "report" {
			label = r.Kind + " · " + label
		}
		fmt.Fprintf(b, "- %s [%s] %s", r.EvidenceThrough.Format(time.DateOnly), label, oneLiner(r.Text))
		for _, group := range []struct {
			title string
			ids   []string
		}{
			{"", r.Sources}, {"earlier ", r.Earlier}, {"exception ", r.Exceptions}, {"contrary ", r.Contrary},
		} {
			if len(group.ids) > 0 {
				fmt.Fprintf(b, " (%s%s)", group.title, strings.Join(group.ids, ", "))
			}
			for _, id := range group.ids {
				covered[id] = true
			}
		}
		b.WriteByte('\n')
	}
	b.WriteByte('\n')
	return covered
}

func writeMissingSupport(b *strings.Builder, r insight, hits []MemoryHit) {
	for _, q := range r.Quotes {
		if slices.ContainsFunc(hits[:min(len(hits), taskPrimary)], func(h MemoryHit) bool { return h.ID == q.ID }) {
			continue
		}
		fmt.Fprintf(b, "Original %s (%s) %q\n", q.Role, q.ID, oneLiner(q.Text))
	}
	b.WriteByte('\n')
}
