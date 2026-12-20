package dream

import (
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

var (
	// Require an explicit unresolved discrepancy. A historical mention
	// ("the dispute is resolved") must not reopen it.
	disagreement = regexp.MustCompile(`(?i)\b(?:unresolved (?:conflict|dispute|discrepancy|disagreement|contradiction)|(?:the )?(?:conflict|dispute|discrepancy|disagreement|contradiction) (?:is|remains) unresolved|(?:is|remain[s]?) disputed|conflicting (?:accounts|reports|figures)|unclear which (?:account|report|figure|version)|(?:no one knows|unknown) which)\b`)
	figure       = regexp.MustCompile(`\b[0-9]+(?:\.[0-9]+)*\b`)
	proposal     = regexp.MustCompile(`(?i)\b(?:idea|suggestion|proposal|proposed|suggested|considering|hypothetical|not yet|not implemented|not (?:yet )?approved|unconfirmed)\b`)
	completed    = regexp.MustCompile(`(?i)\b(?:added|built|implemented|shipped|released|deployed|finished|approved|published|completed|authorized|enabled|installed|launched|confirmed)\b`)
	tentative    = regexp.MustCompile(`(?i)\b(?:not|never|no|may|could|would|might|must|should|wants?|wanted|plans?|planned|pending|without|unverified|awaiting|if|once|until|didn['’]t|hasn['’]t|wasn['’]t|isn['’]t|haven['’]t)\b`)
	clauseBreak  = regexp.MustCompile(`(?i)[,;.!?]\s+|\s+(?:but|while|whereas)\s+`)
	mayDate      = regexp.MustCompile(`\bMay +[0-9]`)
	sourceWord   = regexp.MustCompile(`[\p{L}\p{N}]+`)
	packetLabel  = regexp.MustCompile(`\b(?:n[0-9]+|p[0-9]{3})\b`)
	placeholder  = regexp.MustCompile(`(?i)^(?:(?:the|this) )?(?:n[0-9]+|p[0-9]{3}|note|source|record|passage|user|it|he|she|they|this|that)$`)
	undecided    = regexp.MustCompile(`(?i)^(?:(?:has|had|is|was|are|were) )?(?:propos(?:es?|ed|ing)|suggest(?:s|ed|ing)?|float(?:s|ed|ing)?|recommend(?:s|ed|ing)?|wants?|wanted|hopes?|hoped|plans?|planned|considering|thinks?|claims?|claimed|might|a candidate|not (?:yet )?decided)\b`)
	choiceBy     = regexp.MustCompile(`(?i)^(?:(?:has|had|also|explicitly|personally) )*(?:agreed|approved|authori[sz]ed|chose|decided|denied|forbade|granted|insisted|ordered|permitted|refused|rejected|requested|revoked|vetoed)\b`)
	joke         = regexp.MustCompile(`(?i)\b(?:joked|jokingly|in jest|quipped)\b`)
)

// A sentence can borrow a clause from a different passage of the same
// record. Look for a four-word sequence with two distinct substantive
// words missing from the citations. Only offer the original passage to
// the verifier if the match is unique within already cited support.
// Never add a record, change a role or infer agreement from repetition.
func completeSupport(f *Fact, spans map[string]map[string]string) bool {
	words := func(s string) []string { return sourceWord.FindAllString(strings.ToLower(s), -1) }
	quoted := map[string]bool{}
	allowed := map[string]bool{}
	for _, q := range f.Quotes {
		for _, word := range words(q.Text) {
			quoted[word] = true
		}
		if q.Role == "support" {
			allowed[q.ID] = true
		}
	}
	var missing []string
	claim := words(f.Text)
	for i := 4; i <= len(claim); i++ {
		phrase := claim[i-4 : i]
		first := ""
		for _, word := range phrase {
			if quoted[word] || utf8.RuneCountInString(word) < 4 || word == first {
				continue
			}
			if first != "" {
				missing = append(missing, " "+strings.Join(phrase, " ")+" ")
				break
			}
			first = word
		}
	}
	if len(missing) == 0 {
		return true
	}
	var match Quote
	for id := range allowed {
		for _, text := range spans[id] {
			span := " " + strings.Join(words(text), " ") + " "
			if !slices.ContainsFunc(missing, func(p string) bool { return strings.Contains(span, p) }) {
				continue
			}
			if match.ID != "" || len(f.Quotes) >= 8 || !safeText(text, 480) {
				return false
			}
			match = Quote{ID: id, Role: "support", Text: text}
		}
	}
	if match.ID != "" {
		f.Quotes = append(f.Quotes, match)
	}
	return true
}

func wordPhrase(s string) string {
	return " " + strings.Join(sourceWord.FindAllString(strings.ToLower(s), -1), " ") + " "
}

// A passage starting with a pronoun can leave the reviewer without a
// name. Show a unique exact mention from the same supporting record.
// The verifier still has to decide whether this is the right actor.
func completeSubject(f *Fact, spans map[string]map[string]string) {
	if len(f.Quotes) >= 8 || placeholder.MatchString(f.Subject) {
		return
	}
	subject := wordPhrase(f.Subject)
	if strings.TrimSpace(subject) == "" {
		return
	}
	allowed := map[string]bool{}
	for _, q := range f.Quotes {
		if q.Role == "support" && strings.Contains(wordPhrase(q.Text), subject) {
			return
		}
		if q.Role == "support" {
			allowed[q.ID] = true
		}
	}
	var match Quote
	for id := range allowed {
		for _, part := range spans[id] {
			if !strings.Contains(wordPhrase(part), subject) {
				continue
			}
			if match.ID != "" || !safeText(part, 480) || utf8.RuneCountInString(part) < 12 {
				return
			}
			match = Quote{ID: id, Role: "support", Text: part}
		}
	}
	if match.ID != "" {
		f.Quotes = append(f.Quotes, match)
	}
}

// A link can be read on its own. Reject clear mismatches even when the
// model marked both parts as supported. A proposal for a feature does
// not establish that the feature shipped.
func groundedRelation(f Fact) bool {
	link := strings.Join([]string{f.Subject, f.Predicate, f.Object}, " ")
	if placeholder.MatchString(clean(f.Subject)) || packetLabel.MatchString(link+" "+f.Text+" "+f.Scope) {
		return false
	}
	if f.Category == "decision" && undecided.MatchString(f.Predicate) {
		return false
	}
	if (f.Category == "preference" || f.Category == "decision") && joke.MatchString(f.Predicate) {
		return false
	}
	// A person named only in an old decision or an opposing view
	// cannot authorize a newer one. Require the actor in the cited
	// support, including the full name if the link supplies one.
	if choiceBy.MatchString(f.Predicate) {
		actor := strings.TrimPrefix(strings.TrimSpace(wordPhrase(f.Subject)), "the ")
		if actor == "" || !slices.ContainsFunc(f.Quotes, func(q Quote) bool {
			return q.Role == "support" && strings.Contains(wordPhrase(q.Text), " "+actor+" ")
		}) {
			return false
		}
	}
	// "The order was sent to the print shop / the print shop" repeats
	// the entire object. Match whole words so "inside / side" is safe.
	pred, object := strings.ToLower(clean(f.Predicate)), strings.ToLower(clean(f.Object))
	if object != "" && strings.HasSuffix(" "+pred, " "+object) {
		return false
	}
	numbers := f
	numbers.Text = link
	if len(missingFigures(numbers)) != 0 {
		return false
	}
	verb := completed.FindString(f.Predicate)
	if verb == "" || proposal.MatchString(link) || tentative.MatchString(link) {
		return true
	}
	// A release can be followed by a proposal for a different feature.
	// Look for the same verb in an affirmative clause before treating
	// the qualification as applying to the entire claim.
	statement := mayDate.ReplaceAllString(f.Text, "date")
	if !proposal.MatchString(statement) && !tentative.MatchString(statement) {
		return true
	}
	for _, clause := range clauseBreak.Split(statement, -1) {
		if proposal.MatchString(clause) || tentative.MatchString(clause) {
			continue
		}
		for _, action := range completed.FindAllString(clause, -1) {
			if strings.EqualFold(action, verb) {
				return true
			}
		}
	}
	return false
}

func figures(s string) []string {
	return figure.FindAllString(strings.ReplaceAll(s, ",", ""), -1)
}

// A reviewer can see the whole packet, but the next agent must be able
// to check the stated quantities and versions in the actual citations.
func missingFigures(f Fact) []string {
	var need []string
	for _, n := range figures(f.Text) {
		if len(n) < 2 || slices.Contains(need, n) {
			continue
		}
		if !slices.ContainsFunc(f.Quotes, func(q Quote) bool { return slices.Contains(figures(q.Text), n) }) {
			need = append(need, n)
		}
	}
	return need
}

// A model sometimes describes an unresolved discrepancy as a report and
// cites one side. Propose a missing passage for the independent check only
// if a unique, related passage establishes the missing figure. Ambiguous
// matches are withheld. Never silently choose a winner or fabricate text.
func checkDisagreement(f *Fact, spans map[string]map[string]string) {
	if f.Kind != "report" && f.Kind != "conflict" || !disagreement.MatchString(f.Text) {
		return
	}
	f.Kind = "conflict"
	missing := missingFigures(*f)
	if len(missing) != 1 || len(f.Quotes) == 0 {
		return
	}
	wanted := terms(f.Text)
	var match Quote
	for id, passages := range spans {
		if slices.ContainsFunc(f.Quotes, func(q Quote) bool { return q.ID == id }) {
			continue
		}
		for _, s := range passages {
			if !slices.Contains(figures(s), missing[0]) {
				continue
			}
			common := 0
			for k := range terms(s) {
				if wanted[k] && !figure.MatchString(k) {
					common++
				}
			}
			if common < 3 {
				continue
			}
			if match.ID != "" {
				return
			}
			match = Quote{ID: id, Role: "contrary", Text: s}
		}
	}
	if match.ID != "" {
		f.Quotes = append(f.Quotes, match)
	}
}
