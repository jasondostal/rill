package memory

import (
	"context"
	"encoding/json"
	"slices"
	"time"

	"github.com/jasondostal/rill/internal/dream"
)

// A receipt covers exact input revisions, including context the model
// didn't cite. Do the same policy and dependency checks on both worker and
// read paths. A restart with a narrower policy must also narrow the view.
type reviews struct {
	eligible                  map[string]time.Time
	groups                    map[string][]dream.Note
	done, summaries, withheld map[string]bool
	valid, hidden             []dream.Page
	retired                   map[string]bool
}

func (r *reviews) excludes(p dream.Page) bool {
	return slices.ContainsFunc(p.Inputs, func(v dream.Ref) bool { return r.withheld[v.ID] })
}

func currentReviews(policy *dream.Policy, notes []dream.Note, rows []storedPage) (*reviews, error) {
	r := &reviews{retired: map[string]bool{}, eligible: map[string]time.Time{}, groups: map[string][]dream.Note{}, done: map[string]bool{}, summaries: map[string]bool{}, withheld: map[string]bool{}}
	for _, n := range notes {
		if policy.Allows(n) {
			r.eligible[n.ID] = n.Updated
			r.groups[n.Project] = append(r.groups[n.Project], n)
		}
	}
	// Determine all withdrawals first, independent of publication order.
	var current []dream.Page
	windows := map[string]string{}
	for _, row := range rows {
		var p dream.Page
		if err := json.Unmarshal([]byte(row.Report), &p); err != nil {
			return nil, err
		}
		if !p.Current(r.eligible) || len(r.groups[p.Project]) == 0 {
			continue
		}
		if p.Overview {
			if _, ok := windows[p.Project]; !ok {
				windows[p.Project] = dream.Overview(r.groups[p.Project]).Page().ID
			}
			if p.ID == windows[p.Project] {
				r.summaries[p.ID] = true
			}
		} else {
			for _, v := range p.Inputs[:p.Targets] {
				r.done[v.ID] = true
				if row.Hidden {
					r.withheld[v.ID] = true
				}
			}
		}
		if row.Hidden {
			r.hidden = append(r.hidden, p)
			continue
		}
		current = append(current, p)
	}
	for _, p := range current {
		if r.excludes(p) {
			continue
		}
		// A newer filing closes the old overview window. Its supported
		// retractions remain in effect while their evidence remains valid.
		for _, v := range p.Revisions {
			if v.By >= 0 && v.By < len(p.Facts) {
				r.retired[v.Previous] = true
			}
		}
		if !p.Overview || r.summaries[p.ID] {
			r.valid = append(r.valid, p)
		}
	}
	return r, nil
}

// Scope all dependencies, including the overview window. A new note
// invalidates an older handoff immediately, before the worker catches up.
func (s *Store) readReviews(ctx context.Context, project string, all bool) (*reviews, error) {
	r, _, err := s.reviewSnapshot(ctx, project, all, false)
	return r, err
}

// A source trace needs the current notes even before the first review.
// Other readers can skip that work when there are no published pages.
func (s *Store) reviewSnapshot(ctx context.Context, project string, all, trace bool) (*reviews, []dream.Note, error) {
	if s.auto == nil || s.auto.policy == nil {
		return &reviews{}, nil, nil
	}
	where, filter := reviewScope(project, all)
	rows, err := s.pages(ctx, where)
	if err != nil || (len(rows) == 0 && !trace) {
		return &reviews{}, nil, err
	}
	notes, err := s.dreamNotes(ctx, now(), filter)
	if err != nil {
		return nil, nil, err
	}
	r, err := currentReviews(s.auto.policy, notes, rows)
	return r, notes, err
}

// ReviewInfo exposes only current, visible findings and the identifiers
// needed to reverse a withdrawal. Receipts for stale inputs are private.
type ReviewInfo struct {
	ID           string          `json:"id"`
	Project      string          `json:"project"`
	At           time.Time       `json:"published_at"`
	Hidden       bool            `json:"hidden"`
	Overview     bool            `json:"overview"`
	Inputs       int             `json:"inputs"`
	Rejected     int             `json:"rejected"`
	Replacements int             `json:"replacements"`
	Findings     []RecallFinding `json:"findings,omitempty"`
}

func (s *Store) Reviews(ctx context.Context, project string) ([]ReviewInfo, error) {
	r, err := s.readReviews(ctx, project, project == "")
	if err != nil {
		return nil, err
	}
	byID := map[string][]RecallFinding{}
	for _, f := range r.resolve() {
		byID[f.RunID] = append(byID[f.RunID], f.RecallFinding)
	}
	result := make([]ReviewInfo, 0, len(r.valid)+len(r.hidden))
	add := func(p dream.Page, hidden bool) {
		id := "dream_page:p" + p.ID
		result = append(result, ReviewInfo{ID: id, Project: p.Project, At: p.At, Hidden: hidden, Overview: p.Overview, Inputs: len(p.Inputs), Rejected: p.Rejected, Replacements: len(p.Revisions), Findings: byID[id]})
	}
	for _, p := range r.valid {
		add(p, false)
	}
	for _, p := range r.hidden {
		add(p, true)
	}
	return result, nil
}

func reviewScope(project string, all bool) (string, string) {
	where, filter := "true", ""
	if project != "" {
		where = "project = " + EscapeStr(project)
		filter = " AND " + where
	} else if !all {
		where = "project = ''"
		filter = " AND project IS NONE"
	}
	return where, filter
}
