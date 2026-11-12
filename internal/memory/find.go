package memory

import (
	"context"
	"sort"
	"strings"
)

// EntityMatch is one find_entity result.
type EntityMatch struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Type    string   `json:"type"`
	Aliases []string `json:"aliases,omitempty"`
	Summary string   `json:"summary,omitempty"`
	Score   float64  `json:"score"`
}

// FindEntity returns the entities whose name or aliases best match query,
// across every type (or one, if typ is set). It answers the question an agent
// has just before a remember(): "is this already in the graph, and under what
// name?" Matching is lexical and deliberately simple: an exact name or alias,
// then a name that contains the query (or the reverse), then shared tokens.
func (s *Store) FindEntity(ctx context.Context, query string, typ EntityType, limit int) ([]EntityMatch, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, errs("query is required")
	}
	if typ != "" && !validEntityType(typ) {
		return nil, errs("type %q is not in the allowed set: %v", typ, ValidEntityTypes)
	}
	if limit <= 0 {
		limit = 5
	}
	if limit > 25 {
		limit = 25
	}
	types := ValidEntityTypes
	if typ != "" {
		types = []EntityType{typ}
	}

	qSlug := safeID(query)
	qTokens := entityTokens(query, nil)
	var out []EntityMatch
	for _, t := range types {
		rows, err := s.listOneTable(ctx, t, nil, orderClause("mention_count"), 5000)
		if err != nil {
			continue // one unreadable table must not hide matches in the others
		}
		for _, r := range rows {
			if score := entityMatchScore(qSlug, qTokens, r.Name, r.Aliases); score > 0 {
				out = append(out, EntityMatch{ID: r.ID, Name: r.Name, Type: string(t),
					Aliases: otherAliases(r.Name, r.Aliases), Summary: firstSentence(r.Summary), Score: score})
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Score > out[j].Score })
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// entityMatchScore scores one entity against a query: 1.0 for an exact name or
// alias (by slug), 0.8 when one slug contains the other, otherwise the share
// of query tokens the entity's names contain (0 when none match).
func entityMatchScore(qSlug string, qTokens map[string]bool, name string, aliases []string) float64 {
	best := 0.0
	for _, n := range append([]string{name}, aliases...) {
		slug := safeID(n)
		if slug == qSlug {
			return 1.0
		}
		if len(qSlug) >= 3 && len(slug) >= 3 && (strings.Contains(slug, qSlug) || strings.Contains(qSlug, slug)) {
			best = 0.8
		}
	}
	if best > 0 || len(qTokens) == 0 {
		return best
	}
	have := entityTokens(name, aliases)
	shared := 0
	for t := range qTokens {
		if have[t] {
			shared++
		}
	}
	return 0.7 * float64(shared) / float64(len(qTokens))
}

// otherAliases returns aliases that differ from the canonical name.
func otherAliases(name string, aliases []string) []string {
	var out []string
	for _, a := range aliases {
		if !strings.EqualFold(a, name) {
			out = append(out, a)
		}
	}
	return out
}
