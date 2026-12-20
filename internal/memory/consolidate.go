package memory

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"github.com/jasondostal/rill/internal/dream"
	rilllog "github.com/jasondostal/rill/internal/log"
)

// No new queue or external scheduler. The difference between current
// revisions and completed manifests IS the backlog. A wake-up can be lost
// without losing a write. No request waits for an inference call.
type consolidation struct {
	views    [3]atomic.Pointer[insightView]
	policy   *dream.Policy
	complete func(context.Context) dream.Complete
	wake     chan struct{}
	status   atomic.Pointer[DreamStatus]
}

type DreamStatus struct {
	Deferred         int            `json:"deferred_batches,omitempty"`
	RetryAt          *time.Time     `json:"retry_at,omitempty"`
	State            string         `json:"state"`
	Issue            string         `json:"issue,omitempty"`
	Checked          time.Time      `json:"checked"`
	Latest           *time.Time     `json:"last_published,omitempty"`
	Active           int            `json:"current_sources"`
	AllSources       bool           `json:"all_sources"`
	Unreviewed       int            `json:"unreviewed"`
	Local            int            `json:"local_only"`
	LocalReasons     map[string]int `json:"local_reasons,omitempty"`
	Approved         int            `json:"individually_approved"`
	Pending          int            `json:"pending"`
	Reviewed         int            `json:"reviewed"`
	Rejected         int            `json:"rejected"`
	Withheld         int            `json:"withdrawn_batches"`
	WithheldFindings int            `json:"withheld_findings"`
	Facts            int            `json:"facts"`
	Conflicts        int            `json:"conflicts"`
	DailyCents       int64          `json:"daily_cents"`
	LifetimeCents    int64          `json:"lifetime_cents,omitempty"`
	Spend            Spend          `json:"spend"`
	BackfillSpend    *Spend         `json:"backfill_spend,omitempty"`
}

func (s *Store) DreamStatus() DreamStatus {
	if s.auto == nil {
		return DreamStatus{State: "manual"}
	}
	if d := s.auto.status.Load(); d != nil {
		out := *d
		out.LocalReasons = maps.Clone(d.LocalReasons)
		if d.BackfillSpend != nil {
			copy := *d.BackfillSpend
			out.BackfillSpend = &copy
		}
		return out
	}
	return DreamStatus{State: "starting"}
}

func (s *Store) wakeDreams() {
	if s.auto != nil {
		select {
		case s.auto.wake <- struct{}{}:
		default:
		}
	}
}

// StartDreams never uses an ambient model, provider key or user-supplied
// executable. An incomplete opt-in leaves the journal and search available.
func (s *Store) StartDreams(parent context.Context) func() {
	path := os.Getenv("RILL_DREAM_POLICY_FILE")
	if !s.Freeform() || path == "" {
		return func() {}
	}
	a := &consolidation{wake: make(chan struct{}, 1)}
	s.auto = a
	fail := func() func() {
		a.status.Store(&DreamStatus{State: "blocked", Issue: "configuration", Checked: now()})
		rilllog.Logger().Error("dreams disabled, check policy and key mounts")
		return func() {}
	}
	f, err := os.Open(path) // #nosec G304,G703 -- operator configuration file
	if err != nil {
		return fail()
	}
	p, err := dream.ReadPolicy(f)
	_ = f.Close() // The policy is read-only. Keep the decoder's result.
	if err != nil {
		return fail()
	}
	a.policy = p
	if os.Getenv("RILL_DREAM_PAUSED") != "1" {
		key, err := os.ReadFile(os.Getenv("RILL_DREAM_KEY_FILE")) // #nosec G304,G703 -- operator secret mount
		if err != nil || strings.TrimSpace(string(key)) == "" {
			return fail()
		}
		a.complete = dream.NewRouter(strings.TrimSpace(string(key)), meter{s.db, p}.reserve).For
	}
	ctx, cancel := context.WithCancel(parent)
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		s.processDreams(ctx)
	}()
	return func() { cancel(); <-finished }
}

func (s *Store) processDreams(ctx context.Context) {
	delay := time.Duration(0)
	for ctx.Err() == nil {
		a := s.auto
		select {
		case <-ctx.Done():
			return
		case <-a.wake:
			// Coalesce a burst of writes into a single comparison.
			select {
			case <-ctx.Done():
				return
			case <-time.After(2 * time.Second):
			}
		case <-time.After(delay):
		}
		did, err := s.consolidateOnce(ctx)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			d := s.DreamStatus()
			d.State, d.Issue, d.Checked = "blocked", failureCode(err), now()
			a.status.Store(&d)
			// Do not print upstream errors or SQL containing a private note.
			rilllog.Logger().Warn("dreams deferred", "reason", d.Issue)
			delay = 15 * time.Minute
		} else if did {
			delay = 250 * time.Millisecond
		} else {
			delay = 2 * time.Minute
		}
	}
}

func (s *Store) dreamSources(ctx context.Context, at time.Time) ([]dream.Note, error) {
	return s.dreamNotes(ctx, at, "")
}
func (s *Store) dreamNotes(ctx context.Context, at time.Time, filter string) ([]dream.Note, error) {
	var rows []struct {
		MemoryRow
		Sender string `json:"sender"`
	}
	stmt := `SELECT id, origin.sender AS sender, project, kind, body AS memory, summary, details, open, pinned, outcome, created_at, updated_at FROM memory WHERE ` + currentAt(at) + ` AND kind != 'rule'` + filter + ` ORDER BY updated_at ASC, id ASC;`
	if err := s.db.First(ctx, stmt, &rows); err != nil {
		return nil, err
	}
	notes := make([]dream.Note, 0, len(rows))
	for _, r := range rows {
		notes = append(notes, r.ReviewNote(r.Sender))
	}
	return notes, nil
}

// ReviewNote produces the exact source used to compute a one-off
// fingerprint. The operator can inspect the same text through the CLI.
func (r MemoryRow) ReviewNote(sender string) dream.Note {
	return dream.Note{ID: r.ID, Sender: sender, Project: r.Project, Kind: r.Kind,
		Text:    sourceBody(MemoryHit{Memory: r.Memory, Summary: r.Summary, Details: r.Details}),
		Outcome: r.Outcome, Open: r.Open, Pinned: r.Pinned, Created: r.CreatedAt, Updated: r.UpdatedAt}
}

type storedPage struct {
	Report string `json:"report"`
	Hidden bool   `json:"hidden"`
}

func (s *Store) pages(ctx context.Context, where string) ([]storedPage, error) {
	var result []storedPage
	err := s.db.First(ctx, "SELECT report, hidden, published_at, id FROM dream_page WHERE "+where+" ORDER BY published_at DESC, id ASC;", &result)
	return result, err
}

func (s *Store) consolidateOnce(ctx context.Context) (bool, error) {
	a := s.auto
	m := meter{s.db, a.policy}
	owner := rand.Text()
	if a.complete != nil {
		if err := m.init(ctx); err != nil {
			return false, err
		}
		ok, err := m.acquire(ctx, owner)
		if err != nil {
			return false, err
		}
		if !ok {
			d := s.DreamStatus()
			d.State = "waiting"
			d.Checked = now()
			a.status.Store(&d)
			return false, nil
		}
		defer m.release(owner)
	}
	d := DreamStatus{State: "ready", Checked: now(), DailyCents: a.policy.DailyCents, LifetimeCents: a.policy.LifetimeCents}
	notes, err := s.dreamSources(ctx, d.Checked)
	if err != nil {
		return false, err
	}
	d.Active = len(notes)
	d.AllSources = a.policy.AllSources
	rows, err := s.pages(ctx, "true")
	if err != nil {
		return false, err
	}
	r, err := currentReviews(a.policy, notes, rows)
	if err != nil {
		return false, err
	}
	eligible, done, valid := r.eligible, r.done, r.valid
	d.Local = d.Active - len(eligible)
	d.LocalReasons = r.localReasons
	d.Approved = r.approved
	d.Withheld = len(r.hidden)
	d.WithheldFindings = r.withheldFindings
	for _, p := range valid {
		if d.Latest == nil {
			d.Latest = &p.At
		}
		d.Rejected += p.Rejected
	}
	insights := r.resolve()
	d.Facts = len(insights)
	for _, f := range insights {
		if f.Kind == "conflict" {
			d.Conflicts++
		}
	}
	d.Reviewed, d.Pending = len(done), len(eligible)-len(done)
	// A drained queue can still leave most of the archive unreviewed.
	d.Unreviewed = d.Active - d.Reviewed
	d.Spend, err = m.usage(ctx)
	if err != nil {
		return false, err
	}
	// A separately funded import is visible here. The automatic worker
	// can neither draw from its allowance nor reset its reservations.
	var backfill []Spend
	if err := s.db.First(ctx, "SELECT day, used, total, calls FROM dream_meter:backfill;", &backfill); err != nil {
		return false, err
	}
	if len(backfill) != 0 {
		d.BackfillSpend = &backfill[0]
	}
	if a.complete == nil {
		d.State = "paused"
		a.status.Store(&d)
		return false, nil
	}

	failures, err := s.deferredReviews(ctx)
	if err != nil {
		return false, err
	}
	b := r.next(notes, failures, &d)
	a.status.Store(&d)
	if b.Targets == 0 {
		return false, nil
	}
	// Re-check before each outbound call, not just publication. An edit,
	// scope move, snooze or deletion may have arrived during extraction.
	complete := a.complete(ctx)
	checked := func(prompt string, data any, name string, format map[string]any, limit int) (json.RawMessage, int64, error) {
		ok, err := s.pageCurrent(ctx, b.Page())
		if err != nil {
			return nil, 0, err
		}
		if !ok {
			return nil, 0, ErrConflict
		}
		return complete(prompt, data, name, format, limit)
	}
	page, err := dream.Review(b, a.policy, checked)
	if errors.Is(err, ErrConflict) {
		return true, nil
	}
	if err != nil {
		issue := failureCode(err)
		if ctx.Err() == nil && issue != "storage" && issue != "budget" {
			if storeErr := s.deferReview(ctx, b, failures, issue); storeErr != nil {
				return false, storeErr
			}
			if issue == "invalid output" {
				return true, nil
			}
		}
		return false, err
	}
	current, err := s.pageCurrent(ctx, page)
	if err != nil || !current {
		return true, err
	}
	page.At = now()
	blob, err := json.Marshal(page)
	if err != nil {
		return false, err
	}
	stmt := fmt.Sprintf("CREATE dream_page:p%s SET project=%s, published_at=%s, report=%s RETURN NONE;", page.ID, EscapeStr(page.Project), EscapeDatetime(page.At), EscapeStr(string(blob)))
	if len(failures) > 0 {
		stmt += " DELETE dream_retry:provider, dream_retry:p" + page.ID + " RETURN NONE;"
	}
	if _, err = s.db.SQL(ctx, stmt, true); err != nil {
		return false, err
	}
	return true, nil
}

func (s *Store) pageCurrent(ctx context.Context, p dream.Page) (bool, error) {
	// A withdrawal, an edit, or a change of permissions may arrive
	// between extraction and validation. Read the authoritative sources
	// again. A new filing also invalidates an in-flight overview.
	where, filter := reviewScope(p.Project, false)
	notes, err := s.dreamNotes(ctx, now(), filter)
	if err != nil {
		return false, err
	}
	hidden, err := s.pages(ctx, "hidden=true AND "+where)
	if err != nil {
		return false, err
	}
	r, err := currentReviews(s.auto.policy, notes, hidden)
	if err != nil || !p.Current(r.eligible) || r.excludes(p) {
		return false, err
	}
	if p.Overview && (r.summaries[p.ID] || dream.Overview(r.groups[p.Project]).Page().ID != p.ID) {
		return false, nil
	}
	return true, nil
}
