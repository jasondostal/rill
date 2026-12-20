package memory

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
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
	Salience string `json:"salience,omitempty"`
	RecallFinding
}

type Activity struct {
	Entries     []DreamEntry `json:"entries"`
	Coverage    string       `json:"coverage,omitempty"`
	LocalReason string       `json:"local_reason,omitempty"`
}

// Only explain the requested source. Never return a policy, hidden page ID
// or list of private inputs. This is the same revision test as DreamStatus.
func (r *reviews) coverage(source string, notes []dream.Note) (coverage, localReason string) {
	if source == "" {
		return "", ""
	}
	if r.eligible == nil {
		return "disabled", ""
	}
	if !strings.HasPrefix(source, "memory:") {
		source = "memory:" + source
	}
	source = normalizeMemoryID(source)
	for _, n := range notes {
		if normalizeMemoryID(n.ID) != source {
			continue
		}
		if r.done[n.ID] {
			return "reviewed", ""
		}
		if _, ok := r.eligible[n.ID]; ok {
			return "pending", ""
		}
		return "local", string(r.policy.Classify(n))
	}
	return "unavailable", ""
}

// Use an opaque, stable locator in browser history. Reconciliation can change
// a finding's position within the surviving set at any time.
func (f RecallFinding) activityID() string {
	b, _ := json.Marshal(struct {
		Finding
		Relation *Relation `json:"relation,omitempty"`
	}{f.Finding, f.Relation})
	key := sha256.Sum256(b)
	return fmt.Sprintf("%x", key[:16])
}

func activityFinding(f RecallFinding, salience string) ActivityFinding {
	f.ID = f.activityID()
	return ActivityFinding{Salience: salience, RecallFinding: f}
}

// DreamActivity projects the same valid heads and reconciled findings used in
// retrieval. Drafts, withdrawn pages and superseded wording never enter the
// response. The administrative withdrawal ledger is a separate endpoint.
func (s *Store) DreamActivity(ctx context.Context, source string) (*Activity, error) {
	r, notes, err := s.reviewSnapshot(ctx, "", true, source != "")
	if err != nil {
		return nil, err
	}
	items := make(map[string][]ActivityFinding)
	// A manually submitted briefing can contain the same finding twice.
	// Keep both inspectable without giving two rows the same selection ID.
	seen := make(map[string]int)
	identify := func(f RecallFinding, level string) ActivityFinding {
		found := activityFinding(f, level)
		seen[found.ID]++
		if n := seen[found.ID]; n > 1 {
			found.ID = fmt.Sprintf("%s-%d", found.ID, n)
		}
		return found
	}
	for _, f := range r.resolve() {
		items[f.RunID] = append(items[f.RunID], identify(f.RecallFinding, f.level))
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
			Targets: len(brief.Inputs), Inputs: []dream.Ref{}, Findings: []ActivityFinding{},
		}
		for _, input := range brief.Inputs {
			at, err := time.Parse(time.RFC3339Nano, input.Revision)
			if err != nil {
				return nil, err
			}
			entry.Inputs = append(entry.Inputs, dream.Ref{ID: input.MemoryID, Revision: at})
		}
		for _, f := range brief.Output.Findings {
			entry.Findings = append(entry.Findings, identify(RecallFinding{Finding: f, EvidenceThrough: brief.Cutoff}, ""))
		}
		result = append(result, entry)
	}
	slices.SortFunc(result, func(a, b DreamEntry) int {
		return cmp.Or(b.Published.Compare(a.Published), cmp.Compare(a.ID, b.ID))
	})
	coverage, reason := r.coverage(source, notes)
	return &Activity{Entries: result, Coverage: coverage, LocalReason: reason}, nil
}
