package memory

import (
	"cmp"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/jasondostal/rill/internal/dream"
)

// Use the same vocabulary on a question and the fields of a relation.
// Account for a plural without reducing a short name or a version number.
func insightTerms(text string) map[string]bool {
	out := map[string]bool{}
	for w := range entityTokens(text, nil) {
		if keywordStop[w] {
			continue
		}
		switch w {
		case "may", "could", "please", "tell", "use", "using", "now", "current", "currently", "still", "about", "again", "know", "used", "anymore", "latest", "really", "supposed", "okay", "own", "new":
			continue
		case "remember", "remembering", "remembered", "captured", "capturing", "capture", "recording":
			w = "capture"
		case "note", "notes", "memory", "memories":
			w = "note"
		case "assumed", "assuming", "assumes":
			w = "assume"
		case "compiled", "compiling", "compiles":
			w = "compile"
		case "applied", "applying", "applies":
			w = "apply"
		case "approval", "approved", "approves":
			w = "approve"
		}
		switch {
		case len(w) > 5 && strings.HasSuffix(w, "ies"):
			w = strings.TrimSuffix(w, "ies") + "y"
		case len(w) > 4 && strings.HasSuffix(w, "s") && !strings.HasSuffix(w, "ss") && !strings.HasSuffix(w, "us") && !strings.HasSuffix(w, "is"):
			w = strings.TrimSuffix(w, "s")
		}
		out[w] = true
	}
	return out
}

type insightIndex struct {
	focus, content, quote map[string]bool
}

func indexInsight(v insight) insightIndex {
	name := v.Relation
	focus := insightTerms(v.Scope + " " + name.Subject + " " + name.Object)
	content := insightTerms(v.Text + " " + name.Predicate)
	// Information omitted by a summary can complete a match. Never let
	// broad context replace the topic of the interpretation itself.
	quote := map[string]bool{}
	for _, ref := range v.Quotes {
		for word := range insightTerms(ref.Text) {
			quote[word] = true
		}
	}
	for k := range focus {
		content[k] = true
	}
	return insightIndex{focus, content, quote}
}

// An independent source match is a tiebreaker. Shared project or owner
// names carry little information inside that project. Give more weight
// to the specific subject and object than to incidental words in prose.
func (v insight) relevance(phrase string, terms, primary map[string]bool, index insightIndex, df map[string]int, size int) float64 {
	names := []string{v.Relation.Subject, v.Relation.Object, v.Scope}
	for _, n := range names {
		if len(phrase) > 2 && entityPhrase(n) == phrase {
			return 100
		}
	}
	direct := slices.ContainsFunc(v.Quotes, func(q dream.Quote) bool { return primary[q.ID] })
	clues, topics, named, strong := 0, 0, 0, false
	score := 0.
	for k := range terms {
		if !index.content[k] {
			if index.quote[k] && !isAllDigits(k) {
				clues++
				score += 0.7
			}
			continue
		}
		clues++
		if size > 4 && df[k]*4 >= size*3 {
			continue
		}
		topics++
		if !isAllDigits(k) && len(k) > 2 {
			strong = true
		}
		weight := 1 + math.Log(float64(size+1)/float64(1+df[k]))
		if index.focus[k] {
			weight *= 1.4
			named++
		}
		score += weight
	}
	if !strong {
		return 0
	}
	if topics == 1 && clues > 1 && named > 0 && len(terms) <= 3 {
		return score
	}
	if topics < 2 {
		if !direct && (clues < 2 || named == 0) {
			return 0
		}
		if clues == 1 && len(terms) > 1 {
			for _, name := range names {
				val := entityPhrase(name)
				if len(val) >= 4 && strings.Contains(" "+phrase+" ", " "+val+" ") {
					return score
				}
			}
			return 0
		}
	}
	if !direct && (clues < 2 || clues*3 < len(terms)) {
		return 0
	}
	if direct {
		score *= 1.12
	}
	if v.Kind == "conflict" || v.hasComparison() {
		score *= 1.18
	}
	return score
}

func (a insight) overlaps(b insight) bool {
	if a.Project != b.Project {
		return false
	}
	if a.Kind == "conflict" != (b.Kind == "conflict") {
		return false
	}
	if !slices.ContainsFunc(a.Sources, func(id string) bool { return slices.Contains(b.Sources, id) }) {
		return false
	}
	if entityPhrase(a.Text) == entityPhrase(b.Text) {
		return true
	}
	if a.RunID != b.RunID && entityPhrase(a.Scope) == entityPhrase(b.Scope) {
		return true
	}
	x, y := insightTerms(a.Text), insightTerms(b.Text)
	same := 0
	for word := range x {
		if y[word] {
			same++
		}
	}
	if same >= 3 && same*2 >= min(len(x), len(y)) {
		return true
	}
	// A handoff may combine a release condition and a corrected quantity.
	// Avoid filling every slot with isolated reports of the same passage.
	return same >= 3 && (a.overview || b.overview) && same*3 >= min(len(x), len(y)) && slices.ContainsFunc(a.Quotes, func(q dream.Quote) bool {
		return slices.ContainsFunc(b.Quotes, func(r dream.Quote) bool { return q.ID == r.ID && sameExcerpt(q.Text, r.Text) })
	})
}

func relevantInsights(query string, rows []insight, hits []MemoryHit, limit int) []insight {
	if len(rows) == 0 || limit <= 0 {
		return nil
	}
	names := requiredSubjects(query, rows)
	collaboration := asksAboutWork(query)
	primary := map[string]bool{}
	originals := map[string]string{}
	for _, h := range hits[:min(len(hits), taskPrimary)] {
		primary[h.ID] = true
		if len(names) > 0 {
			originals[h.ID] = " " + entityPhrase(sourceBody(h)) + " "
		}
	}
	terms := insightTerms(query)
	phrase := entityPhrase(query)
	df := map[string]int{}
	index := make([]insightIndex, len(rows))
	for i, r := range rows {
		index[i] = indexInsight(r)
		for term := range index[i].content {
			df[term]++
		}
	}
	type candidate struct {
		i     int
		score float64
	}
	var ranked []candidate
	var latest time.Time
	for i, r := range rows {
		if !r.coversNames(names, originals) {
			continue
		}
		if collaboration && r.Section != "collaboration" && r.Section != "preference" {
			continue
		}
		score := r.relevance(phrase, terms, primary, index[i], df, len(rows))
		if score == 0 && permissionQuestion.MatchString(query) && !pastQuestion.MatchString(query) && len(names) > 0 && explicitAuthority.MatchString(r.Text) {
			// A short authorization can use a provider's name or the
			// word "allowed" while the question describes the operation.
			for term := range terms {
				if len(term) > 3 && index[i].content[term] && !strings.Contains(strings.Join(names, " "), " "+term+" ") && !isAllDigits(term) {
					score = 3
					break
				}
			}
		}
		if collaboration {
			if r.Project != "" || (r.Section != "collaboration" && !index[i].content["collaboration"] && !index[i].content["communication"]) {
				continue
			}
			score += 10
		}
		if score > 0 && (terms["prefer"] || terms["preference"] || terms["assume"]) && r.level == "standing" {
			score *= 1.5
		}
		if score > 0 && terms["assume"] && index[i].content["assume"] {
			score *= 1.5
		}
		if score > 0 {
			if r.EvidenceThrough.After(latest) {
				latest = r.EvidenceThrough
			}
			ranked = append(ranked, candidate{i, score})
		}
	}
	history := pastQuestion.MatchString(query)
	permission := !history && permissionQuestion.MatchString(query)
	choice := !history && asksChoice.MatchString(query)
	var released time.Time
	if !history && asksLiveVersion(query, names) {
		for _, c := range ranked {
			r := rows[c.i]
			if r.releaseReport() && r.EvidenceThrough.After(released) {
				released = r.EvidenceThrough
			}
		}
	}
	current := !history && (permission || choice || !released.IsZero() || statusQuestion.MatchString(query))
	for i, c := range ranked {
		r := rows[c.i]
		if !history && r.Historical {
			ranked[i].score *= 0.6
		}
		if current {
			if r.EvidenceThrough.Equal(latest) {
				ranked[i].score *= 1.55
			}
			if r.Section == "state" || r.Section == "outcome" {
				ranked[i].score *= 1.25
				if !permission && verifiedOutcome.MatchString(r.Text) {
					ranked[i].score *= 1.4
				}
			}
			// Preserve a pending choice as the answer to "did we choose?".
			// A general preference is weaker than a decision on this issue.
			if choice && (r.Section == "open" || r.Section == "decision" || r.Kind == "conflict" || choiceEvidence.MatchString(r.Text)) {
				ranked[i].score *= 3
			} else if provisional.MatchString(r.Text) && r.Kind != "conflict" {
				ranked[i].score *= .58
			}
		}
		if !released.IsZero() && r.Kind != "conflict" {
			if r.releaseReport() && r.EvidenceThrough.Equal(released) {
				ranked[i].score *= 3
			} else if r.EvidenceThrough.Before(released.UTC().Truncate(24 * time.Hour)) {
				ranked[i].score *= .35
			}
		}
		if permission && explicitAuthority.MatchString(r.Text) {
			ranked[i].score *= 2
			if explicitAuthority.MatchString(r.Relation.Predicate) {
				ranked[i].score *= 1.4
			}
			if r.Section == "constraint" || r.Section == "decision" || r.Kind == "conflict" || r.hasComparison() {
				ranked[i].score *= 1.35
			}
		}
	}
	slices.SortStableFunc(ranked, func(a, b candidate) int { return cmp.Compare(b.score, a.score) })
	var out []insight
	for _, c := range ranked {
		if len(out) >= limit || c.score < ranked[0].score*.48 {
			break
		}
		item := rows[c.i]
		if slices.ContainsFunc(out, item.overlaps) {
			continue
		}
		if current && item.Historical && len(out) > 0 && !out[0].Historical && item.Kind != "conflict" {
			continue
		}
		out = append(out, item)
	}
	return out
}

// Make the leading interpretation checkable without counting an original
// twice. Reserve one result on the first page for its best current source.
// Do not displace the leading direct result or rerank a one-hit lookup.
func includeSupport(hits []MemoryHit, claim RecallFinding, k int) string {
	if k < 2 || claim.Relation == nil || claim.Historical || claim.Kind == "conflict" {
		return ""
	}
	slots := min(k, 3)
	for i, h := range hits {
		if h.Historical || !slices.Contains(claim.Sources, h.ID) {
			continue
		}
		if i < slots {
			return ""
		}
		copy(hits[slots:i+1], hits[slots-1:i])
		hits[slots-1] = h
		return h.ID
	}
	return ""
}
