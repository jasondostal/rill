package memory

import (
	"cmp"
	"maps"
	"math"
	"regexp"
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
		case "may", "could", "please", "tell", "use", "using", "now", "current", "currently", "still", "about", "again", "know", "used", "anymore", "latest", "really", "make", "more", "whole", "supposed", "okay", "own", "new":
			continue
		case "remember", "remembering", "remembered", "captured", "capturing", "capture", "recording":
			w = "capture"
		case "note", "notes", "memory", "memories":
			w = "note"
		case "assumed", "assuming", "assumes":
			w = "assume"
		case "compares", "compared", "comparing", "comparison", "comparisons":
			w = "compare"
		case "compiled", "compiling", "compiles":
			w = "compile"
		case "applied", "applying", "applies":
			w = "apply"
		case "automatically":
			w = "automatic"
		case "authorizes", "authorized", "authorization":
			w = "authorize"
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
	names                 [3]string
	text, description     string
	excerpts              []string
}

func indexInsight(v insight) insightIndex {
	name := v.Relation
	focus := insightTerms(v.Scope + " " + name.Subject + " " + name.Object)
	content := insightTerms(v.Text + " " + name.Predicate)
	// Information omitted by a summary can complete a match. Never let
	// broad context replace the topic of the interpretation itself.
	quote := map[string]bool{}
	excerpts := make([]string, len(v.Quotes))
	for i, ref := range v.Quotes {
		excerpts[i] = " " + entityPhrase(ref.Text) + " "
		for word := range insightTerms(ref.Text) {
			quote[word] = true
		}
	}
	for k := range focus {
		content[k] = true
	}
	return insightIndex{
		focus: focus, content: content, quote: quote,
		names:       [3]string{entityPhrase(name.Subject), entityPhrase(name.Object), entityPhrase(v.Scope)},
		text:        " " + entityPhrase(v.Text) + " ",
		description: " " + entityPhrase(v.Project+" "+v.Text+" "+v.Scope+" "+name.Subject+" "+name.Object) + " ",
		excerpts:    excerpts,
	}
}

// An independent source match is a tiebreaker. Shared project or owner
// names carry little information inside that project. Give more weight
// to the specific subject and object than to incidental words in prose.
func (v insight) relevance(phrase string, terms []string, primary map[string]bool, index insightIndex, df map[string]int, size int) float64 {
	names := index.names
	for _, n := range names {
		if len(phrase) > 2 && n == phrase {
			return 100
		}
	}
	direct := slices.ContainsFunc(v.Quotes, func(q dream.Quote) bool { return primary[q.ID] })
	clues, topics, named, strong := 0, 0, 0, false
	score := 0.
	for _, k := range terms {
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
	// Detailed historical questions often match a different release
	// or milestone of the same product. Require more than its name.
	if len(terms) >= 6 && topics*3 <= len(terms) && pastQuestion.MatchString(phrase) {
		return 0
	}
	// A passage can support several unrelated claims. For a detailed
	// question, require a second term in the claim or its relation.
	// Leave the full original available even if no claim qualifies.
	if !strong || topics < 2 && (len(terms) >= 4 || len(primary) == 0 && len(terms) > 1) {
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
			for _, val := range names {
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

// A two-word detail present in the question and a direct source can
// distinguish two decisions about the same product. Do not substitute
// a finding that has neither word, even in its cited passages.
func directDetails(phrase string, names []string, hits []MemoryHit) []map[string]bool {
	if len(hits) == 0 {
		return nil
	}
	var text strings.Builder
	for _, h := range hits {
		text.WriteString(" " + entityPhrase(sourceBody(h)) + " \n")
	}
	var details []map[string]bool
	words := strings.Fields(phrase)
	for i := 1; i < len(words); i++ {
		a, b := words[i-1], words[i]
		if len(a) < 3 || len(b) < 3 || keywordStop[a] || keywordStop[b] {
			continue
		}
		pair := a + " " + b
		// coversNames already requires evidence for aliases and renames.
		if slices.ContainsFunc(names, func(name string) bool { return strings.Contains(name, " "+pair+" ") }) {
			continue
		}
		if strings.Contains(text.String(), " "+pair+" ") {
			if keys := insightTerms(pair); len(keys) == 2 {
				details = append(details, keys)
			}
		}
	}
	return details
}

func (v insightIndex) missesDetail(details []map[string]bool) bool {
	for _, pair := range details {
		found := false
		for w := range pair {
			found = found || v.content[w] || v.quote[w]
		}
		if !found {
			return true
		}
	}
	return false
}

// Compare the first few original passages before a reviewed statement
// can lead the answer. One first-place source or two other strong sources
// count equally. Multiple quotes from one passage count just once.
func (v insight) directSupport(hits []MemoryHit) int {
	n := 0
	for i, h := range hits[:min(len(hits), 3)] {
		if slices.Contains(v.Sources, h.ID) {
			if i == 0 {
				return 2
			}
			n++
		}
	}
	return n
}

var conditionClause = regexp.MustCompile(`(?i)\b(?:if|unless|whenever|when)\s+([^?.,!;]+)`)

// In "what if ...?" the condition can be the only difference between
// two decisions. Count words in supporting excerpts from one original.
// Never join fragments across records or borrow the rest of a long note.
func (v insight) conditionMatch(words, primary map[string]bool) int {
	if len(words) < 2 {
		return 0
	}
	matches := map[string]map[string]bool{}
	best := 0
	for _, q := range v.Quotes {
		if q.Role != "support" || !primary[q.ID] {
			continue
		}
		if matches[q.ID] == nil {
			matches[q.ID] = map[string]bool{}
		}
		for w := range insightTerms(q.Text) {
			if words[w] && len(w) > 2 && !isAllDigits(w) {
				matches[q.ID][w] = true
			}
		}
		best = max(best, len(matches[q.ID]))
	}
	return best
}

func (view *insightView) relevant(query string, hits []MemoryHit, limit int) []insight {
	if view == nil || len(view.rows) == 0 || limit <= 0 {
		return nil
	}
	view.prepareSearch()
	rows, index, df := view.rows, view.index, view.df
	names := view.requiredSubjects(query)
	collaboration := asksAboutWork(query)
	leading := hits[:min(len(hits), taskPrimary)]
	primary := map[string]bool{}
	originals := map[string]string{}
	for _, h := range leading {
		primary[h.ID] = true
		if len(names) > 0 {
			originals[h.ID] = " " + entityPhrase(sourceBody(h)) + " "
		}
	}
	terms := insightTerms(query)
	// Accumulate floating point weights in a stable order, including ties.
	ordered := slices.Sorted(maps.Keys(terms))
	phrase := entityPhrase(query)
	details := directDetails(phrase, names, leading)
	titles := titlesInEvidence(phrase, leading)
	type candidate struct {
		i        int
		score    float64
		coverage int
	}
	var ranked []candidate
	var latest time.Time
	for i, r := range rows {
		if !r.coversNames(index[i], names, originals) || index[i].missesDetail(details) || !r.coversTitles(titles, leading) {
			continue
		}
		if collaboration && r.Section != "collaboration" && r.Section != "preference" {
			continue
		}
		score := r.relevance(phrase, ordered, primary, index[i], df, len(rows))
		// The title in a question can appear deep in the original for a
		// different finding. Prefer a finding about that title directly.
		if score > 0 && slices.ContainsFunc(names, func(name string) bool {
			return strings.Contains(strings.TrimSpace(name), " ") && strings.Contains(index[i].description, name)
		}) {
			score *= 1.5
		}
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
			ranked = append(ranked, candidate{i: i, score: score})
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
	// Retrieval order alone cannot resolve a change in permission or a
	// disputed choice. Preserve the decision and chronology checks there.
	disputed := slices.ContainsFunc(ranked, func(c candidate) bool { return rows[c.i].Kind == "conflict" })
	authorityEvidence := permission && slices.ContainsFunc(ranked, func(c candidate) bool {
		return explicitAuthority.MatchString(rows[c.i].Text)
	})
	useSupport := !choice && released.IsZero() && !authorityEvidence && !disputed
	bestCoverage := 0
	if clause := conditionClause.FindStringSubmatch(query); useSupport && !current && clause != nil {
		condition := insightTerms(clause[1])
		for i, c := range ranked {
			ranked[i].coverage = rows[c.i].conditionMatch(condition, primary)
			bestCoverage = max(bestCoverage, ranked[i].coverage)
		}
	}
	// A past event can be relevant even if a newer status replaced it.
	// Keep the current state first on a request about permission or a decision.
	preferCurrent := !history && (current || !earlierPeriod.MatchString(query))
	for i, c := range ranked {
		r := rows[c.i]
		if useSupport && (bestCoverage < 2 || c.coverage == bestCoverage) {
			support := r.directSupport(leading)
			if bestCoverage >= 2 {
				support = max(1, support)
			}
			ranked[i].score *= 1 + float64(support)
		}
		if preferCurrent && r.Historical {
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
	// Avoid padding the answer with distant runners-up, but retain
	// competing interpretations when the evidence itself is in conflict.
	minimum := 2.0 / 3
	if disputed {
		minimum = .48
	}
	if len(ranked) == 0 {
		return nil
	}
	cutoff := ranked[0].score * minimum
	// A question about current behavior often uses the exact words of
	// the old workaround. Prefer a later change from the same project if
	// both would make the cut. Do not widen the set of possible answers.
	if current && !disputed && len(ranked) > 1 && rows[ranked[0].i].Historical {
		old := rows[ranked[0].i]
		for j, c := range ranked[1:] {
			v := rows[c.i]
			if c.score < cutoff {
				break
			}
			if !v.Historical && v.Project == old.Project && v.EvidenceThrough.After(old.EvidenceThrough) &&
				(v.Kind == "correction" || v.Kind == "change") {
				ranked[0], ranked[j+1] = c, ranked[0]
				break
			}
		}
	}
	var out []insight
	for _, c := range ranked {
		if len(out) >= limit || c.score < cutoff {
			break
		}
		item := rows[c.i]
		if slices.ContainsFunc(out, item.overlaps) {
			continue
		}
		if current && item.Historical && len(out) > 0 && !out[0].Historical && item.Kind != "conflict" {
			continue
		}
		if !history {
			item.checkLater(query, leading)
		}
		out = append(out, item)
	}
	return out
}

var changeLanguage = regexp.MustCompile(`(?i)\b(?:withdrawn?|withdrew|lifted|approved|went live|shipped|rescinded|released|revok(?:e|ed)|cancel(?:led|ed)?|correction|corrected|mistaken|replac(?:e|ed)|instead|changed|change of plans?|(?:please|agreed to|decided to) change|moved|supersed(?:e[sd]?|ing)|no longer|do not|don't|hold off|on hold|hold remains|from now on|actually|now)\b`)

var explicitCorrection = regexp.MustCompile(`(?i)\b(?:correction|corrected|mistaken|supersed(?:e[sd]?|ing))\b`)

var reversalLanguage = regexp.MustCompile(`(?i)\b(?:lifted|cancelled|canceled|revok(?:e|ed)|rescinded|no longer|hold off|from now on|instead)\b`)

// A bare mention of "change" can be a label or a report of no change.
// Keep explicit directions such as "Change the meeting to Friday."
var changeRequest = regexp.MustCompile(`(?i)(?:^|[.!?]\s+)change\s+[^.!?]+\s+(?:to|from)\s+\S`)

// Show the same passage that triggered the warning. Scattered terms in
// unrelated parts of a long note cannot override a cited decision.
var updateBoundary = regexp.MustCompile(`[.!?]\s+`)
var updateContinuation = regexp.MustCompile(`(?i)^(?:it|this|that|these|those|they|he|she|we|now|instead|so|but|however)\b`)
var updatePreface = regexp.MustCompile(`(?i)^(?:correction|change of plans?|superseded|update|revised decision)$`)

func updatePassage(body string, topic map[string]bool) string {
	nearby := func(text string) bool {
		if !changeLanguage.MatchString(text) && !changeRequest.MatchString(text) {
			return false
		}
		words := insightTerms(text)
		matched := 0
		for w := range topic {
			if words[w] {
				matched++
			}
		}
		return matched >= min(2, len(topic))
	}
	// A single passage may contain unrelated status updates. Require
	// the action and topic in the same sentence, or an explicit follow-up.
	matches := func(text string) bool {
		if !nearby(text) {
			return false
		}
		parts := updateBoundary.Split(text, -1)
		for i, part := range parts {
			if nearby(part) {
				return true
			}
			if i > 0 && (updateContinuation.MatchString(part) || updatePreface.MatchString(parts[i-1])) && nearby(parts[i-1]+". "+part) {
				return true
			}
		}
		return false
	}
	parts := dream.SourcePassages(body)
	for _, part := range parts {
		if matches(part) {
			return part
		}
	}
	// Preserve a short follow-up such as "It was cancelled." when the
	// subject falls immediately before the passage break.
	for i := 1; i < len(parts); i++ {
		// A hard cut inside an unbroken token has no intervening space.
		if pair := parts[i-1] + " " + parts[i]; matches(pair) && strings.Contains(strings.Join(strings.Fields(body), " "), pair) {
			return pair
		}
	}
	return ""
}

// A report on another release can share the product and the feature.
// Limit this check to a question naming one version of the subject.
// Cross-version comparisons, permission and general changes stay visible.
func (r insight) otherRelease(query, body string) bool {
	if r.Kind != "report" || (r.Section != "state" && r.Section != "outcome") ||
		!r.releaseReport() || r.Relation == nil || permissionQuestion.MatchString(query) ||
		boundaryLanguage.MatchString(body) || explicitCorrection.MatchString(body) {
		return false
	}
	versions := decimalVersion.FindAllStringSubmatch(query, 2)
	subject := r.Relation.Subject
	pos := decimalVersion.FindStringSubmatchIndex(subject)
	if len(versions) != 1 || pos == nil || subject[pos[2]:pos[3]] != versions[0][1] {
		return false
	}
	name := entityPhrase(subject[:pos[0]])
	if name == "" {
		return false
	}
	// Require the product next to the other version. A decimal quantity
	// or the version of an unrelated dependency is not a different release.
	phrase := " " + entityPhrase(body) + " "
	other := false
	for _, v := range decimalVersion.FindAllStringSubmatch(body, -1) {
		if v[1] == versions[0][1] {
			return false
		}
		other = other || strings.Contains(phrase, " "+name+" "+entityPhrase(v[0])+" ")
	}
	return other
}

// A later source can have its own review without ever being compared
// with this claim. Only this page's inputs show what the reviewer saw.
// Flag a direct match for comparison. A project or owner's name alone
// is insufficient.
func (r *insight) checkLater(query string, hits []MemoryHit) {
	if r.Historical || r.EvidenceThrough.IsZero() || len(hits) == 0 {
		return
	}
	// A named feature can be narrower than the review scope. A changed
	// launch date says little about a proposal to include a particular
	// feature. A single owner or project name alone cannot identify it.
	terms := insightTerms(query)
	ignore := insightTerms(r.Project)
	subject := insightTerms(r.Relation.Subject)
	if len(subject) == 1 {
		for w := range subject {
			ignore[w] = true
		}
	}
	topic := map[string]bool{}
	for _, field := range []map[string]bool{subject, insightTerms(r.Scope), insightTerms(r.Relation.Object), insightTerms(r.Text)} {
		for w := range field {
			if terms[w] && !ignore[w] && len(w) > 2 && !isAllDigits(w) {
				topic[w] = true
			}
		}
		if len(topic) > 0 {
			break
		}
	}
	if len(topic) == 0 {
		return
	}
	latest := r.EvidenceThrough
	at := now()
	for _, h := range hits {
		if h.Historical || h.Project != r.Project || h.Kind == "rule" ||
			h.ValidFrom != nil && h.ValidFrom.After(at) || h.ValidUntil != nil && !h.ValidUntil.After(at) {
			continue
		}
		filed, err := time.Parse(time.RFC3339Nano, cmp.Or(h.UpdatedAt, h.CreatedAt))
		if err != nil || !filed.After(r.EvidenceThrough) || slices.ContainsFunc(r.inputs, func(ref dream.Ref) bool { return ref.ID == h.ID }) {
			continue
		}
		body := sourceBody(h)
		excerpt := updatePassage(body, topic)
		// A correction can address one clause of a compound statement.
		// Check the actual wording, even when its relationship only names
		// the other clause. Require overlap with the question as well.
		if excerpt == "" && explicitCorrection.MatchString(body) {
			claim := insightTerms(r.Text)
			for w := range ignore {
				delete(claim, w)
			}
			if part := updatePassage(body, claim); part != "" {
				common, asked := 0, 0
				for w := range insightTerms(body) {
					if claim[w] && !isAllDigits(w) && len(w) > 2 {
						common++
						if terms[w] {
							asked++
						}
					}
				}
				if common >= 4 && asked >= 2 {
					excerpt = part
				}
			}
		}
		if excerpt == "" || r.otherRelease(query, body) {
			continue
		}
		r.NewerEvidence = append(r.NewerEvidence, h.ID)
		if filed.After(latest) {
			latest = filed
			r.PossibleUpdate = h.ID
			r.updatePassage = excerpt
		}
	}
}

// Surface a possible local correction or a verified replacement before
// the obsolete account. Otherwise preserve the direct lead and reserve
// one place for the source of the first interpretation.
func includeSupport(hits []MemoryHit, claim RecallFinding, k int) string {
	preferred := claim.PossibleUpdate
	if preferred == "" && !claim.Historical && len(hits) > 0 && (claim.Kind == "correction" || claim.Kind == "change") && slices.Contains(claim.Earlier, hits[0].ID) {
		for _, h := range hits {
			if !h.Historical && slices.Contains(claim.Sources, h.ID) {
				preferred = h.ID
				break
			}
		}
	}
	if preferred != "" {
		for i, h := range hits {
			if h.ID == preferred && i > 0 {
				copy(hits[1:i+1], hits[:i])
				hits[0] = h
				return h.ID
			}
		}
		return ""
	}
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
