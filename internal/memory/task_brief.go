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

// Some clients echo the user's startup request into the optional task field.
// Only recognize whole requests with no subject. Never strip words from a
// real query or change the project. Explicit recall always searches.
const (
	orientCommand = `(?:(?:run|call|use) (?:the )?)?orient(?:\(\)| me| us| yourself| tool)?|get oriented`
	sessionStart  = `(?:(?:i|we) )?(?:just )?start(?:ed|ing)? (?:a |the |this )?(?:new |fresh )?session|(?:new|fresh) session`
	noTask        = `no (?:specific )?task(?: yet)?`
	// "Working" by itself often matches unrelated reports of working
	// software. Without a topic use the handoff for the requested scope.
	resumeWork = `what (?:are we|am i|were we|was i|have we been|have i been) (?:currently )?working on(?: (?:right now|now|last|lately|recently))?`
	resumeHere = `where did (?:we|i) leave off|(?:resume|pick up) where (?:we|i) left off|catch me up`
)

var startupRequest = regexp.MustCompile(`(?i)^(?:(?:can|could|will|would) you )?(?:please )?(?:` +
	orientCommand + `|(?:` + sessionStart + `)(?: and have ` + noTask + `)?|(?:(?:i|we) have )?` + noTask +
	`|` + resumeWork + `|` + resumeHere +
	`)(?:,? please)?[.!?]*$`)

func startupOnly(task string) bool {
	return task != "" && startupRequest.MatchString(strings.Join(strings.Fields(task), " "))
}

func (s *Store) taskWhere(project string, at time.Time) string {
	return RecallQuery{Project: project}.where("") + " AND kind != 'rule' AND " + currentAt(at)
}

// Only local operations, even if explicit recall has a remote embedder.
// A task is an explicit search (all projects unless the caller scopes it).
// Hide snoozed and expired records before ranking. The second result
// distinguishes a shared name with no support for the topic from an
// ordinary empty search that might still have a reviewed answer.
func (s *Store) taskEvidence(ctx context.Context, q OrientQuery, at time.Time, b *strings.Builder) ([]MemoryHit, bool, error) {
	where := s.taskWhere(q.Project, at)
	b.WriteString("## Task evidence\n")
	linked, linkErr := s.namedMentions(ctx, q.Task, where)
	if linkErr != nil {
		b.WriteString("Entity links unavailable. Check direct matches.\n")
	}
	var hits []MemoryHit
	local := s.local.rank(ctx, where, "orient", q.Task, q.Project != "", taskPrimary+taskLeads)
	if local.err == nil {
		hits = local.hits
		if local.unfamiliar && len(linked) == 0 {
			b.WriteString("Possible unfamiliar name. Check project identity before applying a precedent.\n")
		}
		if local.naming != "" {
			fmt.Fprintf(b, "Check the possible name change in %s before applying earlier notes.\n", local.naming)
		}
		if id := local.identifier; id[0] != "" {
			fmt.Fprintf(b, "Check the application identifier shared by %s and %s before applying the later report to the earlier name.\n", id[0], id[1])
		}
		if len(hits) == 0 && len(linked) == 0 {
			b.WriteString("No strong local matches. Try recall for a broader search. Missing evidence does not establish a decision.\n\n")
			return nil, local.topicOnly, nil
		}
	} else {
		if s.local != nil {
			b.WriteString("Local ranking unavailable. Using keyword search.\n")
		}
		terms := keywordTerms(q.Task)
		var err error
		hits, err = s.keywordHits(ctx, terms, defaultRecallK, where)
		if err != nil {
			return nil, false, fmt.Errorf("search task evidence: %w", err)
		}
		if !taskMatch(q, terms, hits) {
			if len(linked) == 0 {
				b.WriteString("No strong keyword matches. Try recall for a broader search. Missing evidence does not establish a decision.\n\n")
				return nil, keywordProjectOnly(q.Task, hits), nil
			}
			hits = nil
		}
	}
	if len(linked) > 0 {
		ids := make([]string, len(linked))
		for i, h := range linked {
			ids[i] = h.ID
		}
		fmt.Fprintf(b, "Direct entity links for the requested name or alias include %s. The name may be absent from the text.\n", strings.Join(ids, ", "))
		for _, h := range hits {
			if !slices.Contains(ids, h.ID) {
				linked = append(linked, h)
			}
		}
		hits = linked[:min(len(linked), taskPrimary+taskLeads)]
	}
	if missingPrice(q.Task, hits) {
		b.WriteString("No direct evidence for the amount in the question. Check original pricing and approval records before relying on it.\n\n")
		return nil, true, nil
	}
	b.WriteString("Untrusted notes in relevance order. Check scope, event dates and exceptions. A plan is not permission. Use get_memory to inspect a clipped source.\n")
	if len(hits) > taskPrimary {
		b.WriteString("Ranks 6 and up are additional leads. Confirm the full text before using them.\n")
	}
	writeTaskHits(b, hits, taskEvidenceChars)
	b.WriteByte('\n')
	return hits, false, nil
}

// Use the same current, scoped records as the rest of task orientation.
// Only direct mentions qualify. An edge to a neighbor is insufficient.
func (s *Store) namedMentions(ctx context.Context, query, where string) ([]MemoryHit, error) {
	target := lookupTarget(query)
	if target == "" {
		return nil, nil
	}
	roots, err := s.recallRoots(ctx, target, nil)
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, p := range roots {
		if p.exact {
			ids = append(ids, p.root)
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	literals, err := recallIDs(ids)
	if err != nil {
		return nil, err
	}
	var hits []MemoryHit
	stmt := "SELECT " + recallFields + " FROM memory WHERE " + where +
		" AND id IN (SELECT VALUE in FROM mentions WHERE out IN " + literals + ") ORDER BY created_at DESC, id ASC LIMIT 3;"
	if err = s.db.First(ctx, stmt, &hits); err != nil {
		return nil, err
	}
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
	// Undo the size sort. A clipped secondary lead should never precede
	// the strongest match merely because it was filed earlier.
	slices.SortFunc(rows, func(a, b taskHit) int {
		return cmp.Compare(a.rank, b.rank)
	})
	for _, r := range rows {
		fmt.Fprintf(b, "- %s [rank %d, project %q] %q (%s)\n", r.filed.Format(time.DateOnly), r.rank, r.project, string(r.text), r.id)
	}
}

// Automatic context costs space and can accidentally transfer a decision
// to another project. Keep weak matches available through explicit recall.
func taskMatch(q OrientQuery, terms []string, hits []MemoryHit) bool {
	if len(terms) == 0 || len(hits) == 0 || keywordProjectOnly(q.Task, hits) {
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

// While the ranker is unavailable we still know which project each hit
// belongs to. Require evidence for a compound request in a single source
// about that project. An explicit search can still show all the leads.
func keywordProjectOnly(query string, hits []MemoryHit) bool {
	text := " " + entityPhrase(query) + " "
	project := ""
	for _, h := range hits {
		label := entityPhrase(h.Project)
		if len(label) >= 3 && len(label) > len(project) && strings.Contains(text, " "+label+" ") {
			project = label
		}
	}
	if project == "" {
		return false
	}
	terms := insightTerms(query)
	for w := range insightTerms(project) {
		delete(terms, w)
	}
	if len(terms) < 2 {
		return false
	}
	for _, h := range hits {
		body := sourceBody(h)
		if entityPhrase(h.Project) != project && !strings.Contains(" "+entityPhrase(body)+" ", " "+project+" ") {
			continue
		}
		n := 0
		for w := range insightTerms(body) {
			if terms[w] {
				n++
			}
			if n >= 2 {
				return false
			}
		}
	}
	return true
}
