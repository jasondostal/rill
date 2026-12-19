package memory

import (
	"regexp"
	"slices"
	"strings"

	"github.com/jasondostal/rill/internal/dream"
)

// A multi-word name must survive as a unit. Shared nouns like "release"
// cannot turn a different app's decision into a fact about an unknown app.
// An original can establish a rename even when a summary uses only one name.
func explicitNames(query string) []string {
	var out []string
	for _, group := range possibleTaskName.FindAllString(query, -1) {
		words := strings.Fields(strings.ToLower(group))
		for len(words) > 0 && keywordStop[words[0]] {
			words = words[1:]
		}
		if len(words) > 1 || len(words) == 1 && internalCapital.MatchString(group) {
			out = append(out, " "+strings.Join(words, " ")+" ")
		}
	}
	return out
}

func (v insight) coversNames(names []string, originals map[string]string) bool {
	if len(names) == 0 {
		return true
	}
	text := " " + entityPhrase(v.Project+" "+v.Text+" "+v.Scope+" "+v.Relation.Subject+" "+v.Relation.Object) + " "
	for _, name := range names {
		if strings.Contains(text, name) {
			continue
		}
		if !slices.ContainsFunc(v.Quotes, func(q dream.Quote) bool {
			return strings.Contains(" "+entityPhrase(q.Text)+" ", name) || strings.Contains(originals[q.ID], name)
		}) {
			return false
		}
	}
	return true
}

// A question about the working relationship is usually phrased as an
// instruction to the next agent. A general profile may use none of its words.
var collaborationQuery = regexp.MustCompile(`(?i)\b(?:working (?:relationship|agreement|style)|collaboration (?:style|preferences)|how (?:do|does|should|can) .{0,48}\b(?:work|working|collaborate|interact|communicate) (?:together|with (?:me|you|us|(?:an? |the )?(?:agent|assistant)s?))\b|(?:what|how) .{0,32}\b(?:want|expect|prefer) from (?:me|you|(?:an? |the )?(?:agent|assistant)s?))\b`)

func asksAboutWork(query string) bool {
	return collaborationQuery.MatchString(query) && len(explicitNames(query)) == 0
}

// Distinguish a request for permission from a question about a past
// experiment. These signals only reorder matching evidence. They never
// turn a proposal, a plan or an absence of evidence into permission.
var (
	permissionQuestion = regexp.MustCompile(`(?i)\b(?:can (?:i|you|we)|may (?:i|you|we)|permi(?:ssion|tted)|approv(?:al|ed)|cleared|allowed|okay (?:for|to)|authorized)\b`)
	pastQuestion       = regexp.MustCompile(`(?i)\b(?:original(?:ly)?|previous(?:ly)?|earlier|before then|history|back then|at first|used to|initial(?:ly)?|at the time)\b`)
	explicitAuthority  = regexp.MustCompile(`(?i)\b(?:approv(?:al|ed)|authori[sz](?:ed|ation)|permi(?:ssion|tted)|allow(?:ed|s)|withdrew|withdrawn|on hold|paused|suspended|go.ahead|cleared|forbids?|prohibited|must not|do not)\b`)
	provisional        = regexp.MustCompile(`(?i)\b(?:propos(?:al|ed)|unagreed|not (?:yet )?(?:agreed|chosen|confirmed)|considering|undecided|awaiting|still needs|has yet to|plans? to|asked to|before (?:further|starting|implementing))\b`)
	statusQuestion     = regexp.MustCompile(`(?i)\b(?:has|have|now|current(?:ly)?|still|latest|today|already|actually|yet|built|progress|completed)\b`)
	datedInstruction   = regexp.MustCompile(`(?i)\b(?:before (?:further|starting|implementing)|prior to (?:starting|building)|no .{0,90}(?:has been|is|was) (?:approv|authoriz)|(?:trial|experiment) .{0,60}(?:isolated|only|deploy))`)
	verifiedOutcome    = regexp.MustCompile(`(?i)\b(?:passed|approved|went live|completed|finished|built|confirmed|reached|released|shipped|ready for distribution)\b`)
	decimalVersion     = regexp.MustCompile(`(?i)\bv?([0-9]+(?:\.[0-9]+)+)\b`)
)

// Never transfer a decision between named projects or versions based
// solely on words like "ship" or "release". Allow originals that name
// both versions, including comparisons and explicit renames.
func requiredSubjects(query string, rows []insight) []string {
	names := explicitNames(query)
	for _, match := range decimalVersion.FindAllStringSubmatch(query, -1) {
		names = append(names, " "+entityPhrase(match[1])+" ")
	}
	for _, group := range possibleTaskName.FindAllString(query, -1) {
		words := strings.Fields(group)
		for len(words) > 0 && keywordStop[strings.ToLower(words[0])] {
			words = words[1:]
		}
		if len(words) != 1 {
			continue
		}
		word := words[0]
		key := strings.ToLower(word)
		if len(key) < 3 || internalCapital.MatchString(word) {
			continue
		}
		// Names often occur before a version number in a relationship,
		// even when the project was still filed under its working title.
		matches := 0
		subject, project := false, false
		for _, r := range rows {
			if strings.EqualFold(r.Project, word) {
				project = true
				break
			}
			primary := entityPhrase(r.Relation.Subject)
			if primary == key || strings.HasPrefix(primary, key+" ") {
				subject = true
			}
			if strings.Contains(" "+entityPhrase(r.Text)+" ", " "+key+" ") {
				matches++
			}
		}
		if project || subject && matches > 0 && matches*3 < len(rows) || decimalVersion.MatchString(query) && strings.Contains(strings.ToLower(query), key+"'s") {
			names = append(names, " "+key+" ")
		}
	}
	return names
}
