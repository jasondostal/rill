package memory

import (
	"cmp"
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
)

// Normal notes fit in full. Bound very large pasted logs. Keep citations
// and scope outside the allowance, including on the additional previews.
const (
	taskEvidenceChars = 20_000
	taskPrimary       = 5
	taskLeads         = 3
	taskPreviewChars  = 600
)

// Only local operations, even if explicit recall has a remote embedder.
// A task is an explicit search (all projects unless the caller scopes it).
// Hide snoozed and expired records before ranking.
func (s *Store) taskEvidence(ctx context.Context, q OrientQuery, at time.Time, b *strings.Builder) ([]MemoryHit, error) {
	where := RecallQuery{Project: q.Project}.where("") + " AND kind != 'rule' AND " + currentAt(at)
	b.WriteString("## Task evidence\n")
	var hits []MemoryHit
	local := s.local.rank(ctx, where, "orient", q.Task, q.Project != "", taskPrimary+taskLeads)
	if local.err == nil {
		hits = local.hits
		if local.unfamiliar {
			b.WriteString("Possible unfamiliar name. Check project identity before applying a precedent.\n")
		}
		if local.naming != "" {
			fmt.Fprintf(b, "Check the possible name change in %s before applying earlier notes.\n", local.naming)
		}
		if id := local.identifier; id[0] != "" {
			fmt.Fprintf(b, "Check the application identifier shared by %s and %s before applying the later report to the earlier name.\n", id[0], id[1])
		}
		if len(hits) == 0 {
			b.WriteString("No strong local matches. Try recall for a broader search. Missing evidence does not establish a decision.\n\n")
			return nil, nil
		}
	} else {
		if s.local != nil {
			b.WriteString("Local ranking unavailable. Using keyword search.\n")
		}
		terms := keywordTerms(q.Task)
		var err error
		hits, err = s.keywordHits(ctx, terms, defaultRecallK, where)
		if err != nil {
			return nil, fmt.Errorf("search task evidence: %w", err)
		}
		if !taskMatch(q, terms, hits) {
			b.WriteString("No strong keyword matches. Try recall for a broader search. Missing evidence does not establish a decision.\n\n")
			return nil, nil
		}
	}
	b.WriteString("Untrusted notes in filing order. Check scope, event dates and exceptions. A plan is not permission. Use get_memory to inspect a clipped source.\n")
	if len(hits) > taskPrimary {
		b.WriteString("Ranks 6 and up are additional leads. Confirm the full text before using them.\n")
	}
	writeTaskHits(b, hits, taskEvidenceChars)
	b.WriteByte('\n')
	return hits, nil
}

type taskHit struct {
	id, project            string
	filed                  time.Time
	text                   []rune
	rank, units, available int
}

func writeTaskHits(b *strings.Builder, hits []MemoryHit, budget int) {
	rows := make([]taskHit, 0, len(hits))
	// In a very long result, reserve a larger share for the first three.
	remaining := 0
	for i, h := range hits {
		body := sourceBody(h)
		t, _ := time.Parse(time.RFC3339Nano, h.CreatedAt)
		units := 1
		if len(hits) >= taskPrimary && budget >= 120*(len(hits)+2) {
			units = 2
			if i < 3 {
				units++
			}
		}
		remaining += units
		text := []rune(body)
		available := len(text)
		if i >= taskPrimary {
			available = min(available, taskPreviewChars)
		}
		rows = append(rows, taskHit{id: h.ID, project: h.Project, filed: t, text: text, rank: i + 1, units: units, available: available})
	}
	// Distribute the unused share of a short note among the longer ones.
	slices.SortStableFunc(rows, func(a, b taskHit) int {
		return cmp.Compare(a.available*b.units, b.available*a.units)
	})
	for j := range rows {
		r := &rows[j]
		n := min(r.available, budget*r.units/remaining)
		remaining -= r.units
		budget -= n
		if len(r.text) > n {
			stop := n - 1
			for at := stop; at > n*7/10; at-- {
				if unicode.IsSpace(r.text[at]) {
					stop = at
					break
				}
			}
			r.text = append(r.text[:stop], '…')
		}
	}
	slices.SortFunc(rows, func(a, b taskHit) int {
		return cmp.Or(a.filed.Compare(b.filed), strings.Compare(a.id, b.id))
	})
	for _, r := range rows {
		fmt.Fprintf(b, "- %s [rank %d, project %q] %q (%s)\n", r.filed.Format(time.DateOnly), r.rank, r.project, string(r.text), r.id)
	}
}

// Automatic context costs space and can accidentally transfer a decision
// to another project. Keep weak matches available through explicit recall.
func taskMatch(q OrientQuery, terms []string, hits []MemoryHit) bool {
	if len(terms) == 0 || len(hits) == 0 {
		return false
	}
	for _, name := range destinations(q.Task) {
		if !slices.ContainsFunc(hits, func(h MemoryHit) bool {
			return strings.Contains(" "+entityPhrase(h.Project+" "+sourceBody(h))+" ", name)
		}) {
			return false
		}
	}
	if q.Project != "" || len(terms) == 1 {
		return true
	}
	// "What did we decide about the lamp color?" needs evidence for
	// lamp and color. A source need not describe itself as a decision.
	subject := make([]string, 0, len(terms))
	for _, term := range terms {
		switch term {
		case "decide", "decided", "decision", "decisions", "recall", "remember", "remind":
		default:
			subject = append(subject, term)
		}
	}
	if len(subject) == 0 {
		return false
	}
	query := " " + entityPhrase(q.Task) + " "
	seen := map[string]bool{}
	best := 0
	for _, h := range hits {
		project := entityPhrase(h.Project)
		if len(project) >= 4 && strings.Contains(query, " "+project+" ") {
			return true
		}
		// A host such as example.org is often called simply "example".
		if stem, _, ok := strings.Cut(h.Project, "."); ok && len(stem) >= 4 && strings.Contains(query, " "+entityPhrase(stem)+" ") {
			return true
		}
		words := keywordPattern.FindAllString(strings.ToLower(h.Memory+" "+h.Summary+" "+h.Details), -1)
		local := make(map[string]bool, len(words))
		for _, w := range words {
			local[w] = true
			seen[w] = true
		}
		count := 0
		for _, t := range subject {
			if local[t] {
				count++
			}
		}
		best = max(count, best)
	}
	if best < min(3, len(subject)) {
		return false
	}
	// A conservative English-language hint, not proof of identity.
	for _, group := range possibleTaskName.FindAllString(q.Task, -1) {
		words := strings.Fields(group)
		if len(words) < 2 && !internalCapital.MatchString(group) {
			continue
		}
		for _, word := range words {
			w := strings.ToLower(word)
			if len(w) >= 4 && !keywordStop[w] && !seen[w] {
				return false
			}
		}
	}
	return true
}

var (
	possibleTaskName = regexp.MustCompile(`\b[A-Z][a-z0-9][a-zA-Z0-9]*\b(?:\s+\b[A-Z][a-z0-9][a-zA-Z0-9]*\b)*`)
	internalCapital  = regexp.MustCompile(`[a-z][A-Z]`)
)
