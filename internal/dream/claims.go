package dream

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"
)

//go:embed extract.txt
var extractPrompt string

//go:embed summary.txt
var summaryPrompt string

//go:embed check.txt
var checkPrompt string

//go:embed reconcile.txt
var reconcilePrompt string

//go:embed focus.txt
var focusPrompt string

type Quote struct {
	ID   string `json:"id"`
	Role string `json:"role"`
	Text string `json:"text"`
}

type citation struct {
	ID      string `json:"id"`
	Role    string `json:"role"`
	Passage string `json:"passage"`
}
type relation struct {
	From      string `json:"from"`
	Predicate string `json:"predicate"`
	To        string `json:"to"`
}

type draft struct {
	Fact
	Relation relation   `json:"relation"`
	Quotes   []citation `json:"quotes"`
}

type Fact struct {
	Scope     string  `json:"scope"`
	Category  string  `json:"category"`
	Kind      string  `json:"kind"`
	Subject   string  `json:"subject"`
	Predicate string  `json:"predicate"`
	Object    string  `json:"object"`
	Text      string  `json:"text"`
	Salience  string  `json:"salience"`
	Quotes    []Quote `json:"quotes"`
}

var (
	categories = []string{"identity", "collaboration", "preference", "decision", "state", "relationship", "constraint", "open", "outcome", "goal"}
	kinds      = []string{"report", "change", "correction", "pattern", "conflict"}
	levels     = []string{"standing", "handoff", "reference"}
	roles      = []string{"support", "earlier", "exception", "contrary"}
)

type obj = map[string]any

func schema(fields obj) obj {
	required := make([]string, 0, len(fields))
	for k := range fields {
		required = append(required, k)
	}
	slices.Sort(required)
	return obj{"type": "object", "properties": fields, "required": required, "additionalProperties": false}
}
func array(item obj) obj          { return obj{"type": "array", "items": item} }
func choice(allowed []string) obj { return obj{"type": "string", "enum": allowed} }

func factSchema(labels []string, overview bool) obj {
	text := obj{"type": "string"}
	quotes := array(schema(obj{"id": choice(labels), "role": choice(roles), "passage": text}))
	quotes["minItems"] = 1
	quotes["maxItems"] = 8
	facts := array(schema(obj{
		"scope": text, "category": choice(categories), "kind": choice(kinds), "salience": choice(levels),
		"relation": schema(obj{"from": obj{"type": "string", "maxLength": 120}, "predicate": obj{"type": "string", "maxLength": 72}, "to": obj{"type": "string", "maxLength": 256}}), "text": obj{"type": "string", "maxLength": 520},
		"quotes": quotes,
	}))
	facts["maxItems"] = 12
	if overview {
		facts["maxItems"] = 5
	}
	return schema(obj{"facts": facts})
}

func clean(text string) string { return strings.Join(strings.Fields(text), " ") }
func safeText(text string, limit int) bool {
	return clean(text) != "" && utf8.RuneCountInString(text) <= limit && !privateValues.MatchString(text)
}

// A plausible paraphrase is not a citation. Validate literal evidence
// against this exact request, independently of provider schema support.
func validate(f Fact, b Batch, labels map[string]int) bool {
	if !slices.Contains(categories, f.Category) || !slices.Contains(kinds, f.Kind) || !slices.Contains(levels, f.Salience) || !safeText(f.Text, 520) || !safeText(f.Scope, 128) || !safeText(f.Subject, 120) || !safeText(f.Predicate, 72) || !safeText(f.Object, 256) || len(f.Quotes) == 0 || len(f.Quotes) > 8 {
		return false
	}
	if strings.EqualFold(clean(f.Subject), clean(f.Object)) || len(strings.Fields(f.Predicate)) > 8 {
		return false
	}
	if f.Salience == "standing" && !slices.Contains([]string{"identity", "collaboration", "preference", "constraint"}, f.Category) {
		return false
	}
	counts := map[string]int{}
	// A fact may need a second sentence from the same record. Don't let
	// this turn a single account into corroboration, or allow a note to
	// contradict itself using a second passage or a duplicate filing.
	sourceRoles := map[string]string{}
	unique := map[string]bool{}
	fresh := false
	for _, q := range f.Quotes {
		i, ok := labels[q.ID]
		if !ok || !slices.Contains(roles, q.Role) || !safeText(q.Text, 480) {
			return false
		}
		n := b.Notes[i]
		source, excerpt := clean(n.Text), clean(q.Text)
		if len([]rune(excerpt)) < min(12, len([]rune(source))) && excerpt != clean(n.Outcome) {
			return false
		}
		if !strings.Contains(source, excerpt) && !strings.Contains(clean(n.Outcome), excerpt) {
			return false
		}
		key := textKey(n)
		span := key + "\x00" + excerpt
		if unique[span] {
			return false
		}
		unique[span] = true
		if prev, seen := sourceRoles[key]; seen {
			if prev != q.ID+"\x00"+q.Role {
				return false
			}
		} else {
			sourceRoles[key] = q.ID + "\x00" + q.Role
			counts[q.Role]++
		}
		fresh = fresh || i < b.Targets
	}
	// A single record can explicitly report a dispute. It remains a
	// warning with one source, never two independent votes.
	flagged := counts["contrary"] > 0 || disagreement.MatchString(f.Text) && slices.ContainsFunc(f.Quotes, func(q Quote) bool { return disagreement.MatchString(q.Text) })
	return fresh && len(missingFigures(f)) == 0 && counts["support"] >= 1 && (f.Kind != "pattern" || counts["support"] >= 2) &&
		(f.Kind == "conflict") == flagged &&
		(f.Kind == "change" || f.Kind == "correction") == (counts["earlier"] > 0)
}

// Complete receives only minimal, policy-checked data. It accounts for each
// call before sending it, including calls which never return a valid draft.
type Complete func(prompt string, evidence any, name string, format obj, limit int) (json.RawMessage, int64, error)

var ErrResponse = errors.New("invalid structured response")

func Review(b Batch, policy *Policy, call Complete) (Page, error) {
	if b.Targets < 1 || b.Targets > len(b.Notes) || !b.Overview && (b.Targets > maxNew || len(b.Notes) > maxNew+maxContext) || len(b.Notes) > 36 {
		return Page{}, ErrPolicy
	}
	labels := make(map[string]int)
	var keys []string
	records := []obj{}
	spans := map[string]map[string]string{}
	for i, n := range b.Notes {
		if !policy.Allows(n) || n.Project != b.Notes[0].Project {
			return Page{}, ErrPolicy
		}
		key := fmt.Sprintf("n%d", i+1)
		labels[key] = i
		keys = append(keys, key)
		spans[key] = passages(n)
		if len(spans[key]) == 0 {
			return Page{}, ErrPolicy
		}
		row := obj{"passages": spans[key], "filed": n.Created.UTC().Format("2006-01-02"), "new": i < b.Targets}
		if !n.Updated.Equal(n.Created) {
			row["revised"] = n.Updated.UTC().Format("2006-01-02")
		}
		if n.Open {
			row["open"] = true
		}
		if n.Outcome != "" {
			row["outcome"] = strings.Join(disclosedParts(n.Outcome), " [omitted] ")
		}
		row["id"] = key
		records = append(records, row)
	}
	page := b.Page()
	page.Model = Model
	page.Provider = Provider
	prompt := extractPrompt
	focused := policy.AllSources && !b.Overview
	if focused {
		if b.Targets != 1 {
			return Page{}, ErrPolicy
		}
		prompt = focusPrompt
	}
	if b.Overview {
		prompt = summaryPrompt
	}
	format := factSchema(keys, b.Overview)
	if focused {
		facts := format["properties"].(obj)["facts"].(obj)
		facts["maxItems"] = 3
		fields := facts["items"].(obj)["properties"].(obj)
		link := fields["relation"].(obj)["properties"].(obj)
		link["from"].(obj)["description"] = "The named person, thing, feature or project that performs the action. Use a real name from the target passage. No labels such as n1."
		link["predicate"].(obj)["description"] = "A short verb phrase of one to five words. Keep the affected item in to."
		fields["salience"].(obj)["description"] = "Use reference for technical details and past events. Only explicit, enduring identity, collaboration, preference or constraint can be standing."
		// Replaying an identical temperature-zero request can reproduce
		// the same malformed link indefinitely. Narrow the next draft
		// while preserving all citation and support checks.
		if b.Attempts > 0 {
			prompt += "\nThe previous draft failed validation. Select at most one clear fact. Use a brief verb in predicate. Put the affected item in to. Cite the exact passage labels for the subject and every detail, including numbers."
			facts["maxItems"] = 1
			link["predicate"].(obj)["maxLength"] = 28
			if b.Attempts > 1 {
				prompt += "\nChoose a simple reference observation supported within one passage. An empty result is valid when no observation qualifies."
				fields["kind"] = choice([]string{"report"})
				fields["salience"] = choice([]string{"reference"})
				fields["quotes"].(obj)["maxItems"] = 1
			}
		}
	}
	raw, fee, err := call(prompt, obj{"records": records}, "facts", format, 8000)
	if err != nil {
		return page, err
	}
	page.CostMicros += fee
	var out struct {
		Facts []draft `json:"facts"`
	}
	if json.Unmarshal(raw, &out) != nil || out.Facts == nil || len(out.Facts) > 32 {
		return page, ErrResponse
	}
	proposals := map[string]Fact{}
	var allowed []string
	for i, proposal := range out.Facts {
		f := proposal.Fact
		f.Subject, f.Predicate, f.Object = clean(proposal.Relation.From), clean(proposal.Relation.Predicate), clean(proposal.Relation.To)
		f.Quotes = nil
		for _, q := range proposal.Quotes {
			f.Quotes = append(f.Quotes, Quote{ID: q.ID, Role: q.Role, Text: resolvePassage(spans[q.ID], q.Passage)})
		}
		checkDisagreement(&f, spans)
		if focused && !slices.ContainsFunc(f.Quotes, func(q Quote) bool {
			return q.ID == "n1" && q.Role == "support"
		}) {
			page.Invalid++
			page.Rejected++
			continue
		}
		if !validate(f, b, labels) || policy.excludes(strings.Join([]string{f.Subject, f.Predicate, f.Object, f.Scope, f.Text}, "\n")) {
			page.Invalid++
			page.Rejected++
			continue
		}
		if !completeSupport(&f, spans) {
			page.Rejected++
			continue
		}
		completeSubject(&f, spans)
		key := fmt.Sprintf("f%d", i+1)
		proposals[key] = f
		allowed = append(allowed, key)
	}
	if len(proposals) == 0 {
		if page.Invalid > 0 {
			return page, ErrResponse
		}
		return page, nil
	}
	audit := checkPrompt
	evidence := obj{"records": records, "candidates": proposals}
	// Force a separate decision on every proposed statement and link.
	// A decoder can silently stop an array of accepted IDs at any point.
	reviews := obj{}
	links := obj{}
	verdict := choice([]string{"supported", "withhold"})
	for _, key := range allowed {
		f := proposals[key]
		links[key] = strings.Join([]string{f.Subject, f.Predicate, f.Object}, " ")
		reviews[key] = schema(obj{"statement": verdict, "link": verdict})
	}
	evidence["links"] = links
	response := obj{"reviews": schema(reviews)}
	prior, wire := revisionChoices(b, policy)
	if len(prior) > 0 {
		evidence["prior"] = wire
		decisions := obj{}
		options := append([]string{"keep"}, allowed...)
		for id := range prior {
			decisions[id] = choice(options)
		}
		response["updates"] = schema(decisions)
		audit += reconcilePrompt
		if focused {
			audit += "\nReplace a prior claim only if n1 itself explicitly changes the same point. Preserve independent restrictions in the same record."
		}
	}
	raw, fee, err = call(audit, evidence, "checks", schema(response), 3000)
	if err != nil {
		return page, err
	}
	page.CostMicros += fee
	var checked struct {
		Reviews map[string]struct{ Statement, Link string } `json:"reviews"`
		Updates map[string]string                           `json:"updates"`
	}
	if json.Unmarshal(raw, &checked) != nil || len(checked.Reviews) != len(allowed) {
		return page, ErrResponse
	}
	for _, key := range allowed {
		d := checked.Reviews[key]
		if (d.Statement != "supported" && d.Statement != "withhold") || (d.Link != "supported" && d.Link != "withhold") {
			return page, ErrResponse
		}
	}
	if len(prior) > 0 {
		if len(checked.Updates) != len(prior) {
			return page, ErrResponse
		}
		for key := range prior {
			v := checked.Updates[key]
			if v != "keep" && !slices.Contains(allowed, v) {
				return page, ErrResponse
			}
		}
	}
	accepted := map[string]int{}
	for _, key := range allowed {
		f := proposals[key]
		if d := checked.Reviews[key]; d.Statement != "supported" || d.Link != "supported" || !groundedRelation(f) {
			page.Rejected++
			continue
		}
		for j, q := range f.Quotes {
			f.Quotes[j].ID = b.Notes[labels[q.ID]].ID
		}
		accepted[key] = len(page.Facts)
		page.Facts = append(page.Facts, f)
	}
	var changes []comparison
	for old, by := range checked.Updates {
		if by != "keep" {
			changes = append(changes, comparison{old, by})
		}
	}
	slices.SortFunc(changes, func(a, b comparison) int { return strings.Compare(a.Old, b.Old) })
	reconcile(&page, prior, accepted, changes)
	return page, nil
}
