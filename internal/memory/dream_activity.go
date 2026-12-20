package memory

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jasondostal/rill/internal/dream"
)

// DreamEntry is a currently published review, handoff, or curated briefing.
// Inputs are the exact revisions the reviewer saw, including uncited context.
// Only Findings describe evidence that survived subsequent reconciliation.
type DreamEntry struct {
	ID           string            `json:"id"`
	Project      string            `json:"project"`
	Published    time.Time         `json:"published_at"`
	Type         string            `json:"type"`
	Model        string            `json:"model"`
	Provider     string            `json:"provider,omitempty"`
	Version      string            `json:"version"`
	CostUSD      *float64          `json:"cost_usd,omitempty"`
	Inputs       []dream.Ref       `json:"inputs"`
	Targets      int               `json:"targets"`
	Rejected     int               `json:"rejected"`
	Invalid      int               `json:"invalid"`
	Replacements int               `json:"replacements"`
	Findings     []ActivityFinding `json:"findings"`
}

type ActivityFinding struct {
	ID       string `json:"id"`
	Salience string `json:"salience,omitempty"`
	RecallFinding
}

// Use an opaque, stable locator in browser history. Reconciliation can change
// a finding's position within the surviving set at any time.
func activityFinding(f RecallFinding, salience string) ActivityFinding {
	b, _ := json.Marshal(f.Finding)
	key := sha256.Sum256(b)
	return ActivityFinding{ID: fmt.Sprintf("%x", key[:16]), Salience: salience, RecallFinding: f}
}

// DreamActivity projects the same valid heads and reconciled findings used in
// retrieval. Drafts, withdrawn pages and superseded wording never enter the
// response. The administrative withdrawal ledger is a separate endpoint.
func (s *Store) DreamActivity(ctx context.Context) ([]DreamEntry, error) {
	r, err := s.readReviews(ctx, "", true)
	if err != nil {
		return nil, err
	}
	items := make(map[string][]ActivityFinding)
	for _, f := range r.resolve() {
		items[f.RunID] = append(items[f.RunID], activityFinding(f.RecallFinding, f.level))
	}
	result := make([]DreamEntry, 0, len(r.valid))
	for _, p := range r.valid {
		id := "dream_page:p" + p.ID
		kind := "review"
		if p.Overview {
			kind = "handoff"
		}
		cost := float64(p.CostMicros) / 1e6
		result = append(result, DreamEntry{
			ID: id, Project: p.Project, Published: p.At, Type: kind,
			Model: p.Model, Provider: p.Provider, Version: p.Version, CostUSD: &cost,
			Inputs: p.Inputs, Targets: p.Targets, Rejected: p.Rejected, Invalid: p.Invalid,
			Replacements: len(p.Revisions), Findings: append([]ActivityFinding{}, items[id]...),
		})
	}

	var heads []struct {
		RunID     string    `json:"run_id"`
		Published time.Time `json:"published_at"`
	}
	if err := s.db.First(ctx, "SELECT run_id, published_at FROM dream_head;", &heads); err != nil {
		return nil, err
	}
	for _, h := range heads {
		brief, err := s.InspectDream(ctx, h.RunID)
		if errors.Is(err, ErrConflict) || errors.Is(err, ErrNotFound) {
			continue // evidence changed since publication
		}
		if err != nil {
			return nil, err
		}
		if !brief.Published || brief.Output == nil {
			continue
		}
		entry := DreamEntry{
			ID: h.RunID, Project: brief.Project, Published: h.Published, Type: "briefing",
			Model: brief.Output.Model, Version: brief.PromptVersion, CostUSD: brief.Output.CostUSD,
			Targets: len(brief.Inputs), Findings: []ActivityFinding{},
		}
		for _, input := range brief.Inputs {
			at, err := time.Parse(time.RFC3339Nano, input.Revision)
			if err != nil {
				return nil, err
			}
			entry.Inputs = append(entry.Inputs, dream.Ref{ID: input.MemoryID, Revision: at})
		}
		for _, f := range brief.Output.Findings {
			entry.Findings = append(entry.Findings, activityFinding(RecallFinding{Finding: f, EvidenceThrough: brief.Cutoff}, ""))
		}
		result = append(result, entry)
	}
	slices.SortFunc(result, func(a, b DreamEntry) int {
		return cmp.Or(b.Published.Compare(a.Published), cmp.Compare(a.ID, b.ID))
	})
	return result, nil
}
