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

// Record comparisons require Surreal record literals, not strings. Every ID
// comes from a database result, including citations written by a dream agent.
func recallIDs(ids []string) (string, error) {
	for _, id := range ids {
		if err := safeRecordID(id); err != nil {
			return "", err
		}
	}
	return "[" + strings.Join(ids, ",") + "]", nil
}

// A path carries the first memory that exposed it. Walking back to that
// memory would let a search result supply its own independent graph vote.
type graphPath struct {
	root, target, seed, edge string
	priority                 int
	exact                    bool
}

func (p graphPath) explain() string {
	parts := []string{p.root}
	if p.seed != "" {
		parts = append([]string{p.seed}, parts...)
	}
	if p.edge != "" {
		parts = append(parts, p.edge, p.target)
	}
	return strings.Join(parts, " / ")
}

const (
	maxRoots          = 8
	maxPaths          = 32
	maxImplicitDegree = 32
)

func entityPhrase(s string) string {
	return strings.Join(strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}), " ")
}

func namesEntity(query string, row EntityRow) bool {
	q := entityPhrase(query)
	for _, name := range append(row.Aliases, row.Name) {
		n := entityPhrase(name)
		if n != "" && (q == n || (len(n) >= 3 && strings.Contains(" "+q+" ", " "+n+" "))) {
			return true
		}
	}
	return false
}

// Remove only a request for records. Leave the entire subject intact,
// including any qualifiers. An alias for a project cannot answer a more
// specific question about what the owner approved for that project.
var lookupPrefix = regexp.MustCompile(`(?i)^(?:(?:what|which|show(?: me)?|find|list) (?:(?:earlier|old|previous|past|saved|my|all) )?(?:notes|memories|records) (?:mention(?:ing)?|reference|about|on|for|refer to)|what (?:do|did) (?:we|you) (?:remember|know) about|tell me about)\s+`)

func lookupTarget(query string) string {
	text := strings.TrimSpace(query)
	target := lookupPrefix.ReplaceAllString(text, "")
	if target == text && (strings.Contains(text, "?") || len(strings.Fields(text)) > 5) {
		return ""
	}
	return strings.Trim(target, " \"?.")
}

// Match names even when the original note never named the entity. Explicit
// roots take precedence over inferred ones, especially for common hub nodes.
func (s *Store) recallRoots(ctx context.Context, query string, seeds []MemoryHit) ([]graphPath, error) {
	tables := make([]string, 0, len(ValidEntityTypes))
	for _, t := range ValidEntityTypes {
		tables = append(tables, string(t))
	}
	var named []EntityRow
	stmt := fmt.Sprintf(`LET $phrase = %s;
        SELECT id,name,aliases,mention_count FROM %s WHERE merged_into IS NONE AND
        (string::contains($phrase,string::lowercase(name)) OR
          array::any(aliases, |$a| string::contains($phrase,string::lowercase($a))))%s
        ORDER BY mention_count ASC, id ASC;`, EscapeStr(strings.ToLower(query)), strings.Join(tables, ","), s.filter.Entity(""))
	if err := s.db.First(ctx, stmt, &named); err != nil {
		return nil, err
	}
	phrase := entityPhrase(cmp.Or(lookupTarget(query), query))
	var roots []graphPath
	for _, n := range named {
		if namesEntity(query, n) {
			exact := entityPhrase(n.Name) == phrase || slices.ContainsFunc(n.Aliases, func(a string) bool { return entityPhrase(a) == phrase })
			roots = append(roots, graphPath{root: n.ID, target: n.ID, exact: exact})
		}
	}
	if slices.ContainsFunc(roots, func(p graphPath) bool { return p.exact }) {
		roots = slices.DeleteFunc(roots, func(p graphPath) bool { return !p.exact })
	}
	if len(roots) > 0 || len(seeds) == 0 {
		return roots[:min(maxRoots, len(roots))], nil
	}

	var ids []string
	rank := map[string]int{}
	for i, h := range seeds {
		ids = append(ids, h.ID)
		rank[h.ID] = i + 1
	}
	literals, err := recallIDs(ids)
	if err != nil {
		return nil, err
	}
	var rows []struct {
		Memory string `json:"memory_id"`
		Entity string `json:"entity_id"`
		Degree int    `json:"degree"`
	}
	if err := s.db.First(ctx, `SELECT in AS memory_id, out AS entity_id, out.mention_count AS degree
        FROM mentions WHERE in IN `+literals+` AND out.merged_into IS NONE`+s.filter.Entity("out.")+` ORDER BY degree ASC, entity_id ASC, memory_id ASC;`, &rows); err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, r := range rows {
		if r.Degree > maxImplicitDegree || seen[r.Entity] {
			continue
		}
		seen[r.Entity] = true
		roots = append(roots, graphPath{root: r.Entity, target: r.Entity, seed: r.Memory, priority: rank[r.Memory]})
		if len(roots) == maxRoots {
			break
		}
	}
	return roots, nil
}

// Traverse at most one live relationship in either direction. Edges carry
// provenance: a deleted or out-of-scope source cannot bridge a filtered query.
func (s *Store) expandRoots(ctx context.Context, q RecallQuery, roots []graphPath, at time.Time) ([]graphPath, error) {
	var ids []string
	direct := map[string]graphPath{}
	for _, p := range roots {
		ids = append(ids, p.root)
		direct[p.root] = p
	}
	literals, err := recallIDs(ids)
	if err != nil {
		return nil, err
	}
	var edges []struct{ ID, In, Out, Predicate string }
	source := "(source IS NONE OR (" + q.where("source.") + "))"
	if s.filter != nil {
		source = q.where("source.") + s.filter.Endpoints()
	}
	stmt := fmt.Sprintf(`SELECT id, in, out, weight, predicate FROM %s
        WHERE (in IN %[2]s OR out IN %[2]s)
          AND valid_from <= %[3]s AND (valid_until IS NONE OR valid_until > %[3]s)
          AND %[4]s
          AND in.merged_into IS NONE AND out.merged_into IS NONE
        ORDER BY weight DESC, id ASC LIMIT %[5]d;`,
		strings.Join(AllEdgeTables, ","), literals, EscapeDatetime(at), source, maxPaths*2)
	if err := s.db.First(ctx, stmt, &edges); err != nil {
		return nil, err
	}
	hopCost := len(roots) + 1
	for _, e := range edges {
		p, ok := direct[e.In]
		other := e.Out
		if !ok {
			p, ok = direct[e.Out]
			other = e.In
		}
		if _, exists := direct[other]; !ok || exists {
			continue
		}
		p.target = other
		p.edge = e.ID
		if e.Predicate != "" {
			p.edge += " (" + e.Predicate + ")"
		}
		if other == e.In {
			p.edge += " (reverse)"
		}
		p.priority += hopCost
		direct[other] = p
		roots = append(roots, p)
		if len(roots) == maxPaths {
			break
		}
	}
	return roots, nil
}

func (s *Store) graphCandidates(ctx context.Context, q RecallQuery, seeds []MemoryHit, at time.Time, k int) (rankedList, error) {
	list := rankedList{name: "graph", via: map[string]string{}}
	roots, err := s.recallRoots(ctx, q.Query, seeds)
	if err != nil || len(roots) == 0 {
		return list, err
	}
	list.exactEntity = slices.ContainsFunc(roots, func(p graphPath) bool { return p.exact })
	paths, err := s.expandRoots(ctx, q, roots, at)
	if err != nil {
		return list, err
	}
	byEntity := map[string]graphPath{}
	var ids []string
	for _, p := range paths {
		byEntity[p.target] = p
		ids = append(ids, p.target)
	}
	literals, err := recallIDs(ids)
	if err != nil {
		return list, err
	}
	type graphMatch struct {
		Memory   string    `json:"memory_id"`
		Entity   string    `json:"entity_id"`
		Recorded time.Time `json:"recorded"`
		Degree   int       `json:"degree"`
	}
	var matches []graphMatch
	stmt := fmt.Sprintf(`SELECT in AS memory_id, out AS entity_id, in.created_at AS recorded, out.mention_count AS degree
        FROM mentions WHERE out IN %s AND %s
        ORDER BY recorded DESC, memory_id ASC, entity_id ASC LIMIT %d;`, literals, q.where("in."), k*maxPaths)
	if err := s.db.First(ctx, stmt, &matches); err != nil {
		return list, err
	}
	// Prefer direct matches and specific entities. Newest breaks equal ties.
	slices.SortStableFunc(matches, func(a, b graphMatch) int {
		if c := cmp.Compare(byEntity[a.Entity].priority, byEntity[b.Entity].priority); c != 0 {
			return c
		}
		return cmp.Compare(a.Degree, b.Degree)
	})
	for _, m := range matches {
		p, ok := byEntity[m.Entity]
		if !ok || p.seed == m.Memory || (p.edge != "" && m.Degree > maxImplicitDegree) {
			continue
		}
		list.add(m.Memory, p.explain())
		if len(list.hits) >= k {
			break
		}
	}
	return list, nil
}

func (r *rankedList) add(id, via string) {
	if _, exists := r.via[id]; exists {
		return
	}
	r.hits = append(r.hits, MemoryHit{ID: id})
	r.via[id] = via
}

// Reviewed interpretations form a second graph for unstructured notes.
// Keep exceptions and disagreements adjacent. Earlier choices and retracted
// claims remain inspectable on the finding without a vote for current support.
func linkedEvidence(findings []Finding, k int) rankedList {
	list := rankedList{name: "evidence", via: map[string]string{}}
	for _, f := range findings {
		for i := range max(len(f.Sources), len(f.Contrary), len(f.Exceptions)) {
			if i < len(f.Sources) {
				list.add(f.Sources[i], f.RunID+" / source")
			}
			if i < len(f.Contrary) {
				list.add(f.Contrary[i], f.RunID+" / contrary")
			}
			if i < len(f.Exceptions) {
				list.add(f.Exceptions[i], f.RunID+" / exception")
			}
			if len(list.hits) >= k {
				list.hits = list.hits[:k]
				return list
			}
		}
	}
	return list
}

// A broad interpretation can cite exceptions from several contexts. When
// one shares a topic with both the question and the underlying evidence,
// only matching exceptions get a citation vote for this finding. Preserve
// every citation on the finding itself and every independent search hit.
func (r *rankedList) focusExceptions(query string, findings []Finding) {
	if !slices.ContainsFunc(findings, func(f Finding) bool { return len(f.Exceptions) > 1 }) {
		return
	}
	terms := topicTerms(query)
	overlap := map[string][]string{}
	for _, h := range r.hits {
		for t := range entityTokens(cmp.Or(h.Memory, h.Summary), nil) {
			if terms[t] {
				overlap[h.ID] = append(overlap[h.ID], t)
			}
		}
	}
	keep := map[string]bool{}
	for _, f := range findings {
		topics := map[string]bool{}
		for _, id := range f.Sources {
			keep[id] = true
			for _, t := range overlap[id] {
				topics[t] = true
			}
		}
		for _, id := range f.Contrary {
			keep[id] = true
		}
		matched := false
		for _, id := range f.Exceptions {
			for _, t := range overlap[id] {
				if topics[t] {
					keep[id], matched = true, true
					break
				}
			}
		}
		if !matched {
			for _, id := range f.Exceptions {
				keep[id] = true
			}
		}
	}
	r.hits = slices.DeleteFunc(r.hits, func(h MemoryHit) bool { return !keep[h.ID] })
}

func (s *Store) loadCandidates(ctx context.Context, q RecallQuery, lists ...*rankedList) error {
	var ids []string
	for _, list := range lists {
		for _, hit := range list.hits {
			ids = append(ids, hit.ID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	literals, err := recallIDs(ids)
	if err != nil {
		return err
	}
	var rows []MemoryHit
	if err := s.db.First(ctx, `SELECT `+recallFields+` FROM memory WHERE id IN `+literals+` AND `+q.where("")+";", &rows); err != nil {
		return err
	}
	byID := map[string]MemoryHit{}
	for _, row := range rows {
		byID[row.ID] = row
	}
	for _, list := range lists {
		hits := list.hits[:0]
		for _, ref := range list.hits {
			if row, ok := byID[ref.ID]; ok {
				hits = append(hits, row)
			}
		}
		list.hits = hits
	}
	return nil
}
