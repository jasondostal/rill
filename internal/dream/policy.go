// Package dream prepares cited interpretations off the capture and recall
// paths. It has no database credentials. Only individually eligible notes
// can be included in a network request, including comparison material.
package dream

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const Version = "review-3"

type Note struct {
	ID, Project, Text, Kind, Outcome string
	Sender                           string `json:"-"`
	Created, Updated                 time.Time
	Open, Pinned                     bool
}

// A route is operator configuration, never an instruction in a note or a
// field the model can choose. Public inference is off absent a policy.
type Policy struct {
	DailyCents    int64 `json:"daily_cents"`
	LifetimeCents int64 `json:"lifetime_cents,omitempty"`
	// An archive owner can opt in to reviewing all current originals.
	// This mode cannot be combined with a selective policy, even a cutoff.
	AllSources bool `json:"all_sources,omitempty"`
	// An exact activity ID removes a reading from use, never its source.
	// It identifies one interpretation of a particular set of revisions.
	WithholdFindings []string `json:"withhold_findings,omitempty"`
	// Exact text approvals can include unscoped and pre-cutover material.
	Approved []string `json:"approved_sha256,omitempty"`
	// For new notes require a trusted personal source AND a content match.
	// An empty key represents an unscoped capture.
	// Sender IDs are authenticated record identifiers, never token values.
	Senders  []string          `json:"personal_senders,omitempty"`
	Since    time.Time         `json:"since,omitzero"`
	Personal map[string]string `json:"personal,omitempty"`
	// PersonalExclude can hold otherwise eligible captures for individual
	// review. Exclude also applies to individually approved revisions.
	PersonalExclude string `json:"personal_exclude,omitempty"`
	Exclude         string `json:"exclude,omitempty"`
	// Separately allow displaying names (never raw project notes) at boot.
	Projects []string `json:"show_projects,omitempty"`
	allow    map[string]bool
	include  map[string]*regexp.Regexp
	exclude  *regexp.Regexp
	hold     *regexp.Regexp
}

func ReadPolicy(r io.Reader) (*Policy, error) {
	var raw bytes.Buffer
	d := json.NewDecoder(io.TeeReader(r, &raw))
	d.DisallowUnknownFields()
	p := new(Policy)
	bad := errors.New("invalid dream policy")
	if d.Decode(p) != nil || d.Decode(new(any)) != io.EOF || p.DailyCents < 1 || p.DailyCents > 10000 || p.LifetimeCents < 0 || p.LifetimeCents > 1000000 {
		return nil, bad
	}
	p.allow = make(map[string]bool)
	if len(p.WithholdFindings) > 0 {
		locator := regexp.MustCompile("^[a-f0-9]{32}$")
		seen := make(map[string]bool)
		for _, id := range p.WithholdFindings {
			if !locator.MatchString(id) || seen[id] {
				return nil, bad
			}
			seen[id] = true
		}
	}
	if p.AllSources {
		if !archiveFields(&raw) {
			return nil, bad
		}
		return p, nil
	}
	if strings.TrimSpace(p.Exclude) == "" {
		return nil, bad
	}
	if len(p.Personal) > 0 && (p.Since.IsZero() || len(p.Senders) == 0) {
		return nil, bad
	}
	for _, id := range p.Senders {
		if !strings.HasPrefix(id, "auth_token:") || len(id) == len("auth_token:") || strings.IndexFunc(id, unicode.IsSpace) >= 0 {
			return nil, bad
		}
	}
	var err error
	p.exclude, err = regexp.Compile("(?i)" + p.Exclude)
	if err != nil || p.exclude.MatchString("") {
		return nil, bad
	}
	if p.PersonalExclude != "" {
		p.hold, err = regexp.Compile("(?i)" + p.PersonalExclude)
		if err != nil || strings.TrimSpace(p.PersonalExclude) == "" || p.hold.MatchString("") {
			return nil, bad
		}
	}
	p.include = make(map[string]*regexp.Regexp)
	for key, expr := range p.Personal {
		re, e := regexp.Compile("(?i)" + expr)
		if e != nil || re.MatchString("") || re.MatchString("unrelated") {
			return nil, bad
		}
		// For alternatives like "museum|museum tours", a valid full
		// match can extend beyond the first successful branch.
		re.Longest()
		p.include[key] = re
	}
	hex := regexp.MustCompile("^[a-f0-9]{64}$")
	for _, id := range p.Approved {
		if !hex.MatchString(id) {
			return nil, bad
		}
		p.allow[id] = true
	}
	return p, nil
}

// Decode normally to check types, then require an unambiguous archive
// opt-in. The standard decoder accepts duplicate and case-folded keys
// and can silently ignore an empty selective filter.
func archiveFields(r io.Reader) bool {
	d := json.NewDecoder(r)
	if tok, err := d.Token(); err != nil || tok != json.Delim('{') {
		return false
	}
	allowed := map[any]bool{"all_sources": true, "daily_cents": true, "lifetime_cents": true, "show_projects": true, "withhold_findings": true}
	for d.More() {
		key, err := d.Token()
		if err != nil || !allowed[key] || d.Decode(new(json.RawMessage)) != nil {
			return false
		}
		delete(allowed, key)
	}
	return !allowed["all_sources"]
}

func (n Note) Fingerprint() string {
	// Include the scope and outcome. Editing or moving the text cannot
	// inherit a one-off approval for an older version.
	return fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join([]string{n.ID, n.Project, n.Text, n.Outcome, n.Updated.UTC().Format(time.RFC3339Nano)}, "\x00"))))
}

var sensitive = regexp.MustCompile(`(?i)\b(?:bank(?:ing)?|credit[\s_-]*union|payroll|mortgage|patient|diagnosis|ssn|credentials?|passwords?|secrets?|private[ _-]?key|bearer|api[ _-]?key|access[ _-]?token|oauth|authorization|cookies?)\b|https?://|(?:[0-9]{1,3}\.){3}[0-9]{1,3}|[\w.+-]+@[\w-]+\.|[A-Za-z0-9+/=_-]{40,}`)

// Eligibility is the path to review or the first rule that stopped it.
// Only positive paths allow a model request. All other values
// are local, including the zero value.
type Eligibility string

const (
	ByRevision Eligibility = "approved"
	ByRule     Eligibility = "automatic"
	ByArchive  Eligibility = "archive"
)

func (e Eligibility) Allowed() bool {
	return e == ByRevision || e == ByRule || e == ByArchive
}

func (p *Policy) Allows(n Note) bool {
	return p.Classify(n).Allowed()
}

// Classify only exposes categories, never matching text, token
// identifiers, fingerprints or the operator's expressions.
func (p *Policy) Classify(n Note) Eligibility {
	switch {
	case p == nil || p.allow == nil:
		return "disabled"
	case n.Kind == "rule" || n.ID == "" || strings.TrimSpace(n.Text) == "":
		return "invalid"
	case len(n.Text)+len(n.Outcome) > maxBody:
		return "size"
	}
	// In selective mode an exact approval or the entire configured rule
	// is required. Nothing inside a note can opt an archive in.
	include := p.include[n.Project]
	individual := p.allow[n.Fingerprint()]
	if !individual && !p.AllSources {
		// A client-supplied scope or model name is not a trust boundary.
		// Edits, including project moves, need their own explicit approval.
		switch {
		case n.Created.Before(p.Since):
			return "before_cutoff"
		case n.Kind != "note" || n.Outcome != "":
			return "structured"
		case !n.Created.Equal(n.Updated):
			return "edited"
		case !slices.Contains(p.Senders, n.Sender):
			return "sender"
		case include == nil:
			return "project"
		}
		// A matching prefix or a single line must not approve the rest.
		match := include.FindStringIndex(n.Text)
		if match == nil || match[0] != 0 || match[1] != len(n.Text) {
			return "wording"
		}
		if p.hold != nil && p.hold.MatchString(n.Text) {
			return "hold"
		}
	}
	all := n.Project + "\n" + n.Text + "\n" + n.Outcome
	if !utf8.ValidString(all) || strings.ContainsRune(all, utf8.RuneError) || strings.IndexFunc(all, func(r rune) bool { return unicode.Is(unicode.Cf, r) || unicode.IsControl(r) && !unicode.IsSpace(r) }) >= 0 {
		return "invalid"
	}
	if p.AllSources {
		if !hasPassage(n.Text) && !hasPassage(n.Outcome) {
			return "redacted"
		}
		return ByArchive
	}
	if p.excludes(all) {
		return "excluded"
	}
	if individual {
		return ByRevision
	}
	return ByRule
}

func (p *Policy) excludes(text string) bool {
	return p == nil || p.allow == nil || !p.AllSources && (p.exclude == nil || p.exclude.MatchString(text) || sensitive.MatchString(text))
}

func (p *Policy) Show(project string) bool {
	return p != nil && project != "" && slices.Contains(p.Projects, project)
}
