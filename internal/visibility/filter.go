// Package visibility defines a deployment-wide filter for a personal
// instance that holds a mixed archive. A client cannot opt out by setting
// a project or requesting a specific record. This is a selection rule,
// not an authorization system or a substitute for separate databases.
package visibility

import (
	"encoding/json"
	"errors"
	"os"
	"regexp"
	"strings"
)

const Env = "RILL_RETRIEVAL_FILTER_FILE"

type Filter struct {
	pattern *regexp.Regexp
}

var invalid = errors.New("invalid retrieval filter")
var words = regexp.MustCompile("^[a-zA-Z0-9]+(?: [a-zA-Z0-9]+)*$")

// Load fails closed if a filter was requested but could not be read.
// Accept only literal words. No operator-supplied SQL or regular expressions.
func Load() (*Filter, error) {
	path, set := os.LookupEnv(Env)
	if !set {
		return nil, nil
	}
	data, err := os.ReadFile(path) // #nosec G304,G703 -- read-only operator configuration
	if err != nil {
		return nil, errors.New("cannot read retrieval filter")
	}
	var terms []string
	if json.Unmarshal(data, &terms) != nil {
		return nil, invalid
	}
	return New(terms)
}

func New(terms []string) (*Filter, error) {
	if len(terms) == 0 || len(terms) > 128 {
		return nil, invalid
	}
	parts := make([]string, 0, len(terms))
	for _, t := range terms {
		if !words.MatchString(t) || len(t) > 100 {
			return nil, invalid
		}
		parts = append(parts, strings.ReplaceAll(t, " ", `[\s_.-]*`))
	}
	re, err := regexp.Compile(`(?i)(?:^|[^a-z0-9])(?:` + strings.Join(parts, "|") + `)(?:[^a-z0-9]|$)`)
	if err != nil {
		return nil, invalid
	}
	return &Filter{pattern: re}, nil
}

func (f *Filter) Excludes(fields ...string) bool {
	if f == nil {
		return false
	}
	for _, s := range fields {
		if f.pattern.MatchString(s) {
			return true
		}
	}
	return false
}

// SQL runs on the original record before ordering or truncation. Only
// fixed column names and prefixes from the query builders are used. The
// expression is constructed from the validated alphabet above.
func (f *Filter) sql(prefix string, fields ...string) string {
	if f == nil {
		return ""
	}
	parts := make([]string, 0, len(fields))
	for _, field := range fields {
		parts = append(parts, "type::string("+prefix+field+" ?? '')")
	}
	return " AND string::matches(string::join('|', " + strings.Join(parts, ", ") + "), /" + f.pattern.String() + "/) = false"
}

func (f *Filter) Memory(prefix string) string {
	return f.sql(prefix, "project", "author", "body", "summary", "details", "outcome", "tags", "origin.body", "origin.project", "origin.channel")
}
func (f *Filter) Document() string {
	return f.sql("", "project", "author", "title", "content", "source", "doc_type")
}
func (f *Filter) Entity(prefix string) string {
	return f.sql(prefix, "id", "name", "aliases", "summary", "hand_notes", "last_edited_by")
}
func (f *Filter) Project() string { return f.sql("", "project") }

// Edges without a live source do not establish which part of an archive
// they came from. Check both endpoints and any free-form relationship text.
func (f *Filter) Edge() string {
	if f == nil {
		return ""
	}
	return " AND source.is_active = true" + f.Memory("source.") + f.Endpoints()
}

func (f *Filter) Endpoints() string {
	return f.Entity("in.") + f.Entity("out.") + f.EdgeText()
}

// EdgeText checks only the fields on the relationship. A caller using
// this separately must already have filtered the source and both nodes.
func (f *Filter) EdgeText() string {
	return f.sql("", "predicate", "role_title", "valence")
}
