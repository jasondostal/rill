package memory

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
)

// CitationMatch explains how two independent search results led to one
// review. Its source and the other side need to be read together.
type CitationMatch struct {
	Source  string `json:"source"`
	Related string `json:"related"`
	Role    string `json:"role"` // support, earlier, exception or contrary
}

type citationPair struct {
	a, b   string
	lead   bool
	shared []string
}

// A nearest-neighbor search can return unrelated records. Require different
// wording and a term shared by both sources and the query. At most ten pairs
// on a default page, or one pair for semantic recall.
func citationPairs(query string, hits []MemoryHit) []citationPair {
	if len(hits) < 2 {
		return nil
	}
	terms := topicTerms(query)
	var pairs []citationPair
	texts := make([]string, len(hits))
	tokens := make([]map[string]bool, len(hits))
	for i, hit := range hits {
		texts[i] = cmp.Or(hit.Memory, hit.Summary)
		tokens[i] = entityTokens(texts[i], nil)
		for j := range i {
			if hit.ID == hits[j].ID || texts[i] == texts[j] {
				continue
			}
			pair := citationPair{a: hits[j].ID, b: hit.ID, lead: j < 2}
			for term := range terms {
				if tokens[i][term] && tokens[j][term] {
					pair.shared = append(pair.shared, term)
				}
			}
			if len(pair.shared) > 0 {
				pairs = append(pairs, pair)
			}
		}
	}
	return pairs
}

// Keep the full-text index scan separate from citation membership. Only
// consider active findings with a supporting source on the direct page.
func (s *Store) citedFindings(ctx context.Context, active, query string, hits []MemoryHit) ([]RecallFinding, error) {
	pairs := citationPairs(query, hits)
	if len(pairs) == 0 {
		return nil, nil
	}
	var where []string
	for _, hit := range hits {
		where = append(where, "sources CONTAINS "+EscapeStr(hit.ID))
	}
	stmt := "SELECT * FROM dream_finding WHERE " + active + " AND (" + strings.Join(where, " OR ") + ") ORDER BY ordinal ASC, run_id ASC;"
	var candidates []Finding
	if err := s.db.First(ctx, stmt, &candidates); err != nil {
		return nil, fmt.Errorf("find co-cited evidence: %w", err)
	}
	return selectCitations(query, pairs, candidates), nil
}

// Keep a separate path for each finding. A pair of direct hits can lead
// to several reviews, and each review may cite a different pair.
func selectCitations(query string, pairs []citationPair, candidates []Finding) []RecallFinding {
	var supported []RecallFinding
	for _, f := range candidates {
		for _, pair := range pairs {
			if slices.Contains(f.Sources, pair.a) && slices.Contains(f.Sources, pair.b) {
				via := &CitationMatch{Source: pair.a, Related: pair.b, Role: "support"}
				supported = append(supported, RecallFinding{Finding: f, Via: via})
				break
			}
		}
	}
	if len(supported) > 0 || len(candidates) == 0 {
		return supported
	}
	// Different roles can identify a comparison only when one review fits.
	var comparison []RecallFinding
	terms := topicTerms(query)
	for _, f := range candidates {
		if match := matchCitationRoles(terms, pairs, f); match != nil {
			if len(comparison) != 0 {
				return nil
			}
			comparison = []RecallFinding{{Finding: f, Via: match}}
		}
	}
	return comparison
}

func (f Finding) hasComparison() bool {
	return len(f.Earlier)+len(f.Exceptions)+len(f.Contrary) > 0
}

// A version number alone can supply two numeric tokens.
func reviewTopic(terms, words map[string]bool) bool {
	common := 0
	named := false
	for word := range terms {
		if words[word] {
			common++
			named = named || !isAllDigits(word)
		}
	}
	return named && common >= 2
}

// Require a leading result, a substantive word shared by the question,
// both notes and the review, and one more query term in the review.
func matchCitationRoles(terms map[string]bool, pairs []citationPair, f Finding) *CitationMatch {
	if !f.hasComparison() {
		return nil
	}
	words := topicTerms(f.Scope + " " + f.Text)
	if !reviewTopic(terms, words) {
		return nil
	}
	for _, pair := range pairs {
		if !pair.lead || !slices.ContainsFunc(pair.shared, func(t string) bool { return words[t] && !isAllDigits(t) }) {
			continue
		}
		source, related := pair.a, pair.b
		if !slices.Contains(f.Sources, source) {
			if !slices.Contains(f.Sources, related) {
				continue
			}
			source, related = related, source
		}
		switch {
		case slices.Contains(f.Earlier, related):
			return &CitationMatch{Source: source, Related: related, Role: "earlier"}
		case slices.Contains(f.Exceptions, related):
			return &CitationMatch{Source: source, Related: related, Role: "exception"}
		case slices.Contains(f.Contrary, related):
			return &CitationMatch{Source: source, Related: related, Role: "contrary"}
		}
	}
	return nil
}
