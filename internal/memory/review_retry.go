package memory

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jasondostal/rill/internal/dream"
)

// A bad reply should neither consume the allowance on every write nor
// starve other notes. Do not persist upstream errors or request bodies.
type deferredReview struct {
	ID       string     `json:"id"`
	Issue    string     `json:"issue"`
	Attempts int        `json:"attempts"`
	RetryAt  *time.Time `json:"retry_at"`
}

func (s *Store) deferredReviews(ctx context.Context) (map[string]deferredReview, error) {
	var records []deferredReview
	if err := s.db.First(ctx, "SELECT id,issue,attempts,retry_at FROM dream_retry;", &records); err != nil {
		return nil, err
	}
	out := map[string]deferredReview{}
	for _, r := range records {
		out[r.ID] = r
	}
	return out, nil
}

const providerRetry = "dream_retry:provider"

func failureCode(err error) string {
	switch {
	case errors.Is(err, dream.ErrBudget):
		return "budget"
	case errors.Is(err, dream.ErrBilling):
		return "billing"
	case errors.Is(err, dream.ErrProvider):
		return "provider"
	case errors.Is(err, dream.ErrResponse):
		return "invalid output"
	case errors.Is(err, dream.ErrPolicy):
		return "policy"
	}
	return "storage"
}

func (s *Store) deferReview(ctx context.Context, b dream.Batch, failures map[string]deferredReview, issue string) error {
	id := providerRetry
	if issue == "invalid output" {
		id = "dream_retry:p" + b.Page().ID
	}
	previous := failures[id]
	delays := []time.Duration{15 * time.Minute, 2 * time.Hour, 12 * time.Hour}
	until := "NONE"
	if id == providerRetry || previous.Attempts < 2 {
		until = EscapeDatetime(now().Add(delays[min(previous.Attempts, 2)]))
	}
	stmt := fmt.Sprintf("UPSERT %s SET issue=%s,attempts=%d,retry_at=%s RETURN NONE;", id, EscapeStr(issue), previous.Attempts+1, until)
	return s.db.First(ctx, stmt, nil)
}

// RetryReviews releases only malformed-output holds. Neither a billing
// cooldown nor the spending ledger can be reset by an API call.
func (s *Store) RetryReviews(ctx context.Context) error {
	if err := s.db.First(ctx, "DELETE dream_retry WHERE issue='invalid output' RETURN NONE;", nil); err != nil {
		return err
	}
	s.wakeDreams()
	return nil
}

func (d *DreamStatus) waiting(r deferredReview) bool {
	if r.ID == "" || r.RetryAt != nil && !r.RetryAt.After(d.Checked) {
		return false
	}
	d.Deferred++
	d.Issue = r.Issue
	if r.RetryAt != nil && (d.RetryAt == nil || r.RetryAt.Before(*d.RetryAt)) {
		d.RetryAt = r.RetryAt
	}
	return true
}

// Work on recently active scopes first. Process their evidence from old to
// new. An invalid batch waits separately; another project can still make
// progress. Defer the overview until all its sources have receipts.
func (r *reviews) next(notes []dream.Note, failures map[string]deferredReview, d *DreamStatus) dream.Batch {
	d.State = "ready"
	if d.waiting(failures[providerRetry]) {
		d.State = "blocked"
		return dream.Batch{}
	}
	checked := map[string]bool{}
	var overview dream.Batch
	for i := len(notes) - 1; i >= 0; i-- {
		project := notes[i].Project
		if checked[project] {
			continue
		}
		checked[project] = true
		group := r.groups[project]
		if len(group) == 0 {
			continue
		}
		visible := slices.DeleteFunc(slices.Clone(group), func(n dream.Note) bool { return r.withheld[n.ID] })
		allowSummary := len(group) > 2 && len(visible) == len(group)
		for {
			var b dream.Batch
			if r.policy != nil && r.policy.AllSources {
				for _, n := range visible {
					if !r.done[n.ID] {
						b = dream.FocusWithPrior(n, visible, r.valid)
						break
					}
				}
			} else {
				b = dream.Next(visible, r.valid, r.done)
			}
			if b.Targets == 0 {
				break
			}
			failure := failures["dream_retry:p"+b.Page().ID]
			if !d.waiting(failure) {
				b.Attempts = failure.Attempts
				d.State = "processing"
				return b
			}
			allowSummary = false
			skipped := map[string]bool{}
			for _, n := range b.Notes[:b.Targets] {
				skipped[n.ID] = true
			}
			visible = slices.DeleteFunc(visible, func(n dream.Note) bool { return skipped[n.ID] })
		}
		if allowSummary && overview.Targets == 0 {
			summary := dream.Overview(group)
			id := summary.Page().ID
			if !r.summaries[id] && !d.waiting(failures["dream_retry:p"+id]) {
				summary.Prior = r.valid
				overview = summary
			}
		}
	}
	if overview.Targets > 0 {
		d.State = "summarizing"
	} else if d.Deferred > 0 {
		d.State = "blocked"
	}
	return overview
}
