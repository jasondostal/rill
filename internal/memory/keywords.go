package memory

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

// Each match needs one reference per indexed field. Bound the size of the
// query plan independently of the amount of prose in the caller's task.
const maxKeywordTerms = 16

var keywordPattern = regexp.MustCompile(`[\p{L}\p{N}]+(?:\.[0-9]+)*`)

var keywordStop = func() map[string]bool {
	ignore := map[string]bool{}
	for _, w := range strings.Fields(`a all am an and any are as at be been before by can did do does for from had has
have how i if in into is it its me my of on or other our should so such than that
the their then this to was we were what when where which who whose why will with
would you your up about just out there want`) {
		ignore[w] = true
	}
	return ignore
}()

// SurrealDB matches every token of one @ref@ operand in the same field.
// Keep focused keyword searches intact. For questions and proposed work,
// give each distinct content word its own score, even across fields.
func keywordTerms(query string) []string {
	words := strings.Fields(query)
	if len(words) == 0 || !keywordPattern.MatchString(query) {
		return nil
	}
	if len(words) <= 3 {
		// Preserve multi-word names, version qualifiers and literal negation.
		question := false
		for _, word := range words {
			if keywordStop[strings.Trim(strings.ToLower(word), ".,?!")] {
				question = true
				break
			}
		}
		if !question {
			return []string{query}
		}
	}
	seen := map[string]bool{}
	var out []string
	for _, word := range keywordPattern.FindAllString(strings.ToLower(query), -1) {
		if !seen[word] && !keywordStop[word] && utf8.RuneCountInString(word) > 1 {
			seen[word] = true
			out = append(out, word)
			if len(out) == maxKeywordTerms {
				break
			}
		}
	}
	return out
}

func keywordSQL(terms []string, k int, where string) string {
	var matches, scores []string
	for _, term := range terms {
		for _, field := range []string{"summary", "details", "body", "outcome"} {
			ref := len(matches) + 1
			matches = append(matches, fmt.Sprintf("%s @%d@ %s", field, ref, EscapeStr(term)))
			scores = append(scores, fmt.Sprintf("search::score(%d)", ref))
		}
	}
	// Keep field predicates inside the parentheses. Visibility filters apply
	// to the entire candidate set. A note supplies just one keyword vote.
	return fmt.Sprintf(`SELECT `+recallFields+`, (%s) AS fts_score
        FROM memory WHERE (%s) AND %s
        ORDER BY fts_score DESC, id ASC LIMIT %d;`,
		strings.Join(scores, " + "), strings.Join(matches, " OR "), where, k)
}

func (s *Store) keywordHits(ctx context.Context, terms []string, k int, where string) ([]MemoryHit, error) {
	if len(terms) == 0 {
		return nil, nil
	}
	var hits []MemoryHit
	if err := s.db.First(ctx, keywordSQL(terms, k, where), &hits); err != nil {
		return nil, err
	}
	return hits, nil
}

func (q RecallQuery) wordSearch() bool {
	return q.Strategy == "text" || q.Strategy == "literal"
}

// A deliberate text search reads only original records. Return all matching
// filings up to k, including copied text. No query is sent to an embedder.
func (s *Store) recallWords(ctx context.Context, q RecallQuery) (*RecallResult, error) {
	var hits []MemoryHit
	var err error
	channel := "keyword"
	if q.Strategy == "literal" {
		channel = "literal"
		// Case-insensitive substring scan, including punctuation, across
		// current free-form bodies, older structured text and resolutions.
		needle := "string::lowercase(" + EscapeStr(q.Query) + ")"
		var fields []string
		for _, field := range []string{"body", "summary", "details", "outcome"} {
			fields = append(fields, "string::contains(string::lowercase("+field+` ?? ""), `+needle+")")
		}
		stmt := fmt.Sprintf("SELECT "+recallFields+" FROM memory WHERE %s AND (%s) ORDER BY created_at DESC, id DESC LIMIT %d;",
			q.where(""), strings.Join(fields, " OR "), q.K)
		err = s.db.First(ctx, stmt, &hits)
	} else {
		hits, err = s.keywordHits(ctx, keywordTerms(q.Query), q.K, q.where(""))
	}
	if err != nil {
		return nil, fmt.Errorf("search memory wording: %w", err)
	}
	result := &RecallResult{Memories: rankLists([]rankedList{{name: channel, hits: hits}}, q, now())}
	if q.Explain {
		result.Trace = &RecallTrace{Candidates: map[string]int{channel: len(hits)}}
	}
	return result, nil
}
