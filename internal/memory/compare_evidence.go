package memory

import (
	"context"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// The lexical search can match a project in a citation even though
// the statement itself discusses a different feature. Compare the actual
// statements with the first original in one batch on the local reranker.
// Neither the query nor interpretations are added to a search index.
func (s *Store) compareEvidence(ctx context.Context, query string, findings []insight, hits []MemoryHit) []insight {
	if s.local == nil || s.local.warming.Load() || len(findings) == 0 ||
		utf8.RuneCountInString(query) > 2000 || len(insightTerms(query)) < 3 {
		return findings
	}
	// Cap the extra work at one inference batch. Broad recall requests
	// may also contain further leads, which retain their existing order.
	n := min(7, len(findings))
	// A later passage matching a single topic word can be about a
	// different issue. Score the issue and the proposed update together.
	update := findings[0].updatePassage
	if update != "" {
		n = min(n, 6)
	}
	passages := make([]string, 0, n+2)
	for _, v := range findings[:n] {
		passages = append(passages, v.Text)
	}
	if len(hits) > 0 {
		text := sourceBody(hits[0])
		if strings.TrimSpace(text) == "" {
			return findings
		}
		passages = append(passages, truncateForOrient(text, 4095))
	}
	if update != "" {
		passages = append(passages, truncateForOrient(update, 4095))
	}
	msg := localMessage{Mode: "compare", Query: query, Passages: passages}
	result := s.local.submit(ctx, "", msg, time.Second, 1250*time.Millisecond)
	if result.err != nil || len(result.scores) != len(passages) {
		// A busy ranker must not make a vetted correction disappear.
		return findings
	}
	scores := result.scores
	if update != "" {
		latest := scores[len(scores)-1]
		scores = scores[:len(scores)-1]
		findings = compareUpdate(query, findings, latest, slices.Max(scores))
	}
	return filterComparisons(query, findings, hits, scores, n)
}

// Keep the later record as a lead. Only preempt a good answer if the
// match is plausible. Always preserve corrections, disputes and holds.
func compareUpdate(query string, findings []insight, later, best float64) []insight {
	f := findings[0]
	if best < 0 || later >= best-5 || f.Kind == "conflict" ||
		permissionQuestion.MatchString(query) ||
		boundaryLanguage.MatchString(f.updatePassage) || explicitAuthority.MatchString(f.updatePassage) ||
		explicitCorrection.MatchString(f.updatePassage) || changeRequest.MatchString(f.updatePassage) ||
		reversalLanguage.MatchString(f.updatePassage) {
		return findings
	}
	out := slices.Clone(findings)
	out[0].PossibleUpdate = ""
	out[0].updatePassage = ""
	return out
}

// Scores are local cross-encoder logits, not probabilities. Apply the
// same five-point margin used for secondary leads in evidence/work.py
// only with a strong alternative. Preserve order, particularly for
// changes of mind, and never discard warnings on this basis.
func filterComparisons(query string, findings []insight, hits []MemoryHit, scores []float64, n int) []insight {
	best := slices.Max(scores)
	primary := hits[:min(len(hits), taskPrimary)]
	permission := permissionQuestion.MatchString(query)
	var keep []insight
	for i, v := range findings {
		if i < n && v.Kind != "conflict" && !boundaryLanguage.MatchString(v.Text) &&
			!(permission && (v.PossibleUpdate != "" || explicitAuthority.MatchString(v.Text))) {
			if best >= 0 && scores[i] < 0 && scores[i] < best-5 {
				continue
			}
			// A weak match with no direct witness is unsafe to present
			// as an answer based on shared topic words alone.
			if best < 0 && scores[i] < -2 && !v.hasComparison() && !slices.ContainsFunc(primary, func(h MemoryHit) bool {
				return slices.Contains(v.Sources, h.ID)
			}) {
				continue
			}
		}
		if i < n && len(hits) > 0 && len(scores) > n && scores[n] >= 0 && scores[n] > scores[i]+1 {
			v.preferOriginal = true
		}
		keep = append(keep, v)
	}
	return keep
}
