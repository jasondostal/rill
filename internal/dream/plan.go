package dream

import (
	"cmp"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
	"unicode"
)

const (
	maxBody    = 20000
	maxNew     = 6
	maxContext = 6
)

type Ref struct {
	ID       string    `json:"id"`
	Revision time.Time `json:"revision"`
}

func (n Note) Ref() Ref { return Ref{n.ID, n.Updated.UTC()} }

// Every input, even an uncited one, could have influenced the review.
type Page struct {
	Revisions  []Revision `json:"revisions,omitempty"`
	Overview   bool       `json:"overview,omitempty"`
	Invalid    int        `json:"invalid,omitempty"`
	ID         string     `json:"id"`
	Version    string     `json:"version"`
	Project    string     `json:"project"`
	At         time.Time  `json:"at"`
	Inputs     []Ref      `json:"inputs"`
	Targets    int        `json:"targets"`
	Facts      []Fact     `json:"facts"`
	Model      string     `json:"model"`
	Provider   string     `json:"provider"`
	Rejected   int        `json:"rejected"`
	CostMicros int64      `json:"cost_micros"`
}

func version(overview bool) string {
	if overview {
		return Version + "-handoff"
	}
	return Version
}

func (p Page) Current(live map[string]time.Time) bool {
	if p.Version != version(p.Overview) || p.Targets <= 0 || p.Targets > len(p.Inputs) {
		return false
	}
	for _, ref := range p.Inputs {
		if rev, ok := live[ref.ID]; !ok || !ref.Revision.Equal(rev) {
			return false
		}
	}
	return true
}

type Batch struct {
	Overview bool
	Notes    []Note
	Targets  int
	Prior    []Page
	// Earlier invalid responses for this exact manifest. A retry
	// changes the request, never the target or its receipt identity.
	Attempts int
}

func (b Batch) Page() Page {
	p := Page{Overview: b.Overview, Version: version(b.Overview), Project: b.Notes[0].Project, Targets: b.Targets}
	for _, n := range b.Notes {
		p.Inputs = append(p.Inputs, n.Ref())
	}
	key, _ := json.Marshal(p)
	p.ID = fmt.Sprintf("%x", sha256.Sum256(key))
	return p
}

func terms(text string) map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.FieldsFunc(strings.ToLower(text), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		if len(w) < 3 {
			continue
		}
		switch w {
		case "was", "with", "from", "that", "the", "and", "for", "this", "his", "her", "their", "has", "have", "were", "had", "into", "not", "are", "can", "would", "now", "after", "before", "then", "but", "wants", "only", "should", "when", "will", "did", "about", "use", "they", "said", "new", "all", "one", "also", "been", "than", "which", "where", "what", "how", "why", "who", "your", "you", "its", "our", "does", "any", "more", "just", "some", "out", "that’s":
			continue
		}
		out[w] = true
	}
	return out
}

func textKey(n Note) string {
	return strings.Join(strings.Fields(n.Text), " ") + "\x00" + strings.Join(strings.Fields(n.Outcome), " ")
}

// Focus reviews exactly one revision in an archive. Look in both time
// directions, including later originals that haven't had their own turn
// yet. Only the first record will receive credit for a completed review.
// The caller supplies the current, authorized, non-withdrawn group.
func Focus(target Note, group []Note) Batch {
	if target.ID == "" || len(target.Text)+len(target.Outcome) > maxBody {
		return Batch{}
	}
	notes := []Note{target}
	context := map[string]bool{}
	for _, n := range group {
		if n.Project == target.Project && n.ID != target.ID && !context[n.ID] {
			context[n.ID] = true
			notes = append(notes, n)
		}
	}
	b := Next(notes, nil, context)
	if len(b.Notes) <= 4 {
		return b
	}
	// Keep the two strongest lexical matches and look for the other
	// side of an event. Avoid filling a packet with one point in time.
	chosen := b.Notes[:3:3]
	later := func(n Note) bool { return n.Updated.After(target.Updated) }
	i := 3
	if later(chosen[1]) == later(chosen[2]) {
		for j := 3; j < len(b.Notes); j++ {
			if later(b.Notes[j]) != later(chosen[1]) {
				i = j
				break
			}
		}
	}
	b.Notes = append(chosen, b.Notes[i])
	return b
}

// Next uses previously checked sources from the same project. Assemble
// the packet only from eligible originals. A derived fact may help find
// its evidence but never counts as another source.
func Next(notes []Note, prior []Page, done map[string]bool) Batch {
	var targets, old []Note
	for _, n := range notes {
		if done[n.ID] {
			old = append(old, n)
		} else {
			targets = append(targets, n)
		}
	}
	if len(targets) == 0 {
		return Batch{}
	}
	slices.SortFunc(targets, func(a, b Note) int { return cmp.Or(a.Updated.Compare(b.Updated), strings.Compare(a.ID, b.ID)) })
	selected := map[string]bool{}
	var b Batch
	size := 0
	for _, n := range targets {
		if len(b.Notes) >= maxNew || size+len(n.Text)+len(n.Outcome) > maxBody {
			break
		}
		b.Notes = append(b.Notes, n)
		selected[textKey(n)] = true
		size += len(n.Text) + len(n.Outcome)
	}
	b.Targets = len(b.Notes)
	if len(old) == 0 {
		return b
	}
	words := func(n Note) map[string]bool { return terms(n.Text + " " + n.Outcome) }
	docs := map[string]map[string]bool{}
	df := map[string]int{}
	for _, n := range old {
		docs[n.ID] = words(n)
		for term := range docs[n.ID] {
			df[term]++
		}
	}
	query := map[string]bool{}
	score := map[string]float64{}
	for _, n := range b.Notes {
		qw := words(n)
		for term := range qw {
			query[term] = true
		}
		for id, doc := range docs {
			common := 0.0
			for token := range qw {
				if doc[token] {
					common += math.Log(1 + float64(len(old))/float64(df[token]))
				}
			}
			score[id] = max(score[id], common/math.Sqrt(float64(1+len(doc))))
		}
	}

	for _, p := range prior {
		if p.Project != b.Notes[0].Project {
			continue
		}
		for _, f := range p.Facts {
			for _, quote := range f.Quotes {
				if docs[quote.ID] == nil {
					continue
				}

				for w := range terms(f.Subject + " " + f.Predicate + " " + f.Scope) {
					if query[w] {
						score[quote.ID] += .15
					}
				}
			}
		}
	}
	slices.SortFunc(old, func(a, c Note) int {
		return cmp.Or(cmp.Compare(score[c.ID], score[a.ID]), c.Updated.Compare(a.Updated), strings.Compare(a.ID, c.ID))
	})
	size = 0
	for _, n := range old {
		if len(b.Notes) >= b.Targets+maxContext {
			break
		}
		if selected[textKey(n)] || size+len(n.Text)+len(n.Outcome) > maxBody {
			continue
		}
		if score[n.ID] == 0 && (n.Project == "" || len(b.Notes) > b.Targets) {
			continue
		}
		selected[textKey(n)] = true
		b.Notes = append(b.Notes, n)
		size += len(n.Text) + len(n.Outcome)

	}
	return b
}

// A separate, bounded cross-batch pass reasons from original records, not
// a concatenation of machine summaries. Include recent comparison evidence
// plus earlier originals that fit. A changed window has
// a new manifest. Other scopes need no refresh.
func Overview(notes []Note) Batch {
	ordered := slices.Clone(notes)
	slices.SortFunc(ordered, func(a, b Note) int { return cmp.Or(b.Updated.Compare(a.Updated), strings.Compare(b.ID, a.ID)) })
	var b Batch
	b.Overview = true
	total := 0
	for _, n := range ordered {
		if len(b.Notes) == 36 {
			break
		}
		size := len(n.Text) + len(n.Outcome)
		if size+total > 42000 {
			continue
		}
		b.Notes = append(b.Notes, n)
		total += size
	}
	slices.Reverse(b.Notes)
	b.Targets = len(b.Notes)
	return b
}
