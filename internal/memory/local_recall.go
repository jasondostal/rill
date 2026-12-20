package memory

import (
	"context"
	"crypto/sha256"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	rilllog "github.com/jasondostal/rill/internal/log"
)

// One process serves the filtered views. It has no write path into Rill.
// Requests can time out to keywords while a cold index continues warming.
type localRanker struct {
	warming atomic.Bool
	jobs    chan localJob
	pending chan string
	done    chan struct{}
}

// Offer committed text to the local vector cache without blocking the
// writer. Skip large pastes and overflow (at most 512 KiB queued).
// The next filtered read fills any gaps.
func (l *localRanker) prepareText(body string) {
	if l == nil || len(body) == 0 || len(body) > 64<<10 {
		return
	}
	select {
	case <-l.done:
		return
	default:
	}
	select {
	case l.pending <- body:
	default:
	}
}

type localJob struct {
	ctx   context.Context
	where string
	msg   localMessage
	out   chan localResult
}

type localResult struct {
	scores       []float64 // transient comparison of eligible passages
	weak         bool
	topicOnly    bool
	hits         []MemoryHit
	unfamiliar   bool
	naming       string
	identifier   [2]string // later source and its earlier match in this view
	checkEarlier []string  // possible prior accounts of the strongest direct hit
	err          error
}

// StartLocalRecall is called once before accepting requests. It never delays
// boot for model loading. Stop releases the child and waits for its owner.
func (s *Store) StartLocalRecall(parent context.Context) func() {
	dir := os.Getenv("RILL_LOCAL_RECALL_DIR")
	if !s.Freeform() || dir == "" {
		return func() {}
	}
	ctx, cancel := context.WithCancel(parent)
	local := &localRanker{jobs: make(chan localJob), pending: make(chan string, 8), done: make(chan struct{})}
	s.local = local
	go func() {
		defer close(local.done)
		child := &rankProcess{command: localCommand(dir)}
		defer child.close()
		load := localJob{ctx: ctx, where: RecallQuery{}.where("")}
		tasks := localJob{ctx: ctx, where: s.taskWhere("", now()), msg: localMessage{Slot: allTasks}}
		if s.localSearch(ctx, child, load).err != nil || s.localSearch(ctx, child, tasks).err != nil {
			rilllog.Logger().Warn("local recall could not warm, keyword search available")
		} else {
			rilllog.Logger().Info("local recall ready")
		}
		for ctx.Err() == nil {
			var job localJob
			select {
			case <-ctx.Done():
				return
			case job = <-local.jobs:
			case body := <-local.pending:
				// If both channels were ready, prioritize the waiting
				// reader. Its view may already include this capture.
				select {
				case job = <-local.jobs:
				default:
					child.prepareText(ctx, body)
					continue
				}
			}
			job.out <- s.localSearch(ctx, child, job)
		}
	}()
	return func() { cancel(); <-local.done }
}

func (l *localRanker) rank(ctx context.Context, where, mode, query string, scoped bool, k int) localResult {
	failure := localResult{err: errWorker}
	if l == nil || l.warming.Load() || utf8.RuneCountInString(query) > 2000 {
		return failure
	}
	// A briefing can queue behind a lookup or share the database with
	// the explorer. Bound both time on the worker and the entire wait.
	work, total := 3*time.Second, 4*time.Second
	if mode == "recall" {
		work, total = 4*time.Second, 6*time.Second
	}
	return l.submit(ctx, where, localMessage{Mode: mode, Query: query, Scoped: scoped, K: min(k, 12)}, work, total)
}

func (l *localRanker) submit(ctx context.Context, where string, msg localMessage, work, total time.Duration) localResult {
	failure := localResult{err: errWorker}
	limited, cancel := context.WithTimeout(ctx, total)
	defer cancel()
	job := localJob{
		ctx: limited, where: where, out: make(chan localResult, 1),
		msg: msg,
	}
	select {
	case <-limited.Done():
		return failure
	case <-l.done:
		return failure
	case l.jobs <- job:
	}
	timer := time.NewTimer(work)
	defer timer.Stop()
	select {
	case <-limited.Done():
		return failure
	case <-timer.C:
		return failure
	case result := <-job.out:
		return result
	}
}

func sourceBody(h MemoryHit) string {
	text := h.Memory
	if text == "" {
		text = strings.TrimSpace(h.Summary + "\n\n" + h.Details)
	}
	// The latest outcome can reverse the original request. Keep it in
	// front even in clipped previews. ReviewNote passes the two fields
	// separately, so display labels never become citable source text.
	if h.Outcome != "" {
		return "[Outcome] " + h.Outcome + "\n\n[Original] " + text
	}
	return text
}

type localRevision struct {
	ID        string `json:"id"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
	Project   string `json:"project"`
}

func revision(h MemoryHit) localRevision {
	return localRevision{h.ID, h.CreatedAt, h.UpdatedAt, h.Project}
}

// Reads check the ordered, filtered revision list even if another process
// made the last edit. No document text is retained in this Go cache. The
// full projection is needed only on startup or after the visible set changes.
func (s *Store) localView(root context.Context, p *rankProcess, job localJob) ([]localRevision, error) {
	from := " FROM memory WHERE " + job.where + " ORDER BY created_at ASC, id ASC;"
	index := &p.indexes[job.msg.Slot]
	if len(index.versions) > 0 {
		var keys []localRevision
		if err := s.db.First(job.ctx, "SELECT id,created_at,updated_at,project"+from, &keys); err != nil {
			return nil, errWorker
		}
		if len(keys) == 0 || slices.Equal(keys, index.versions) {
			return keys, nil
		}
	}
	var rows []MemoryHit
	stmt := "SELECT id,body AS memory,summary,details,outcome,project,created_at,updated_at" + from
	if err := s.db.First(job.ctx, stmt, &rows); err != nil {
		return nil, errWorker
	}
	if len(rows) == 0 {
		return nil, nil
	}

	docs := make([]localNote, len(rows))
	keys := make([]localRevision, len(rows))
	sums := make([][32]byte, len(rows))
	for pos, r := range rows {
		at, err := time.Parse(time.RFC3339Nano, r.CreatedAt)
		if err != nil {
			return nil, errWorker
		}
		// Fixed width preserves fractional-second order in the text index.
		docs[pos] = localNote{Body: sourceBody(r), Project: r.Project, Recorded: at.UTC().Format("2006-01-02T15:04:05.000000000Z")}
		keys[pos] = revision(r)
		sums[pos] = sha256.Sum256([]byte(docs[pos].Body))
	}
	p.view++
	msg := localMessage{Mode: "load", View: p.view, Slot: job.msg.Slot, Rows: docs}
	warm, cancel := context.WithTimeout(root, 4*time.Minute)
	defer cancel()
	// Only skip the queue during bootstrap or a cold worker restart.
	// Switching projects and filters also loads a view, but the model is
	// already resident. Concurrent readers can use their usual wait budget.
	if s.local != nil && (p.cmd == nil || job.msg.Mode == "") {
		s.local.warming.Store(true)
		defer s.local.warming.Store(false)
	}
	if _, err := p.exchange(warm, msg, len(rows)); err != nil {
		return nil, errWorker
	}
	*index = localIndex{id: p.view, versions: keys, bodies: sums}
	return keys, nil
}

func (s *Store) localSearch(root context.Context, p *rankProcess, job localJob) localResult {
	failure := localResult{err: errWorker}
	if job.ctx.Err() != nil || time.Now().Before(p.retry) {
		return failure
	}
	if job.msg.Mode == "compare" {
		// This request already contains only text selected by the scoped
		// read. It must neither load a view nor consume any cached rows.
		job.msg.View = p.view
		limited, cancel := context.WithTimeout(root, 2*time.Second)
		defer cancel()
		reply, err := p.exchange(limited, job.msg, 0)
		return localResult{scores: reply.Scores, err: err}
	}
	if job.msg.Mode == "orient" {
		job.msg.Slot = allTasks
		if job.msg.Scoped {
			job.msg.Slot = projectTasks
		}
	} else if job.msg.Mode == "recall" {
		job.msg.Slot = allRecall
		if job.where != (RecallQuery{}).where("") {
			job.msg.Slot = filteredRecall
		}
	}
	index := &p.indexes[job.msg.Slot]
	rows, err := s.localView(root, p, job)
	if err != nil {
		return failure
	}
	if len(rows) == 0 {
		return localResult{}
	}
	if job.msg.Mode == "" {
		return localResult{}
	}
	if job.ctx.Err() != nil {
		return failure
	}
	job.msg.View = index.id
	// A cancelled caller can leave while the bounded exchange drains. Never
	// allow its reply to be consumed as the next request's ranking.
	query, cancel := context.WithTimeout(root, 6*time.Second)
	reply, err := p.exchange(query, job.msg, len(rows))
	cancel()
	if err != nil {
		return failure
	}
	result := localResult{unfamiliar: reply.Unfamiliar, weak: reply.Weak, topicOnly: reply.TopicOnly}
	if len(reply.Hits) == 0 {
		return result
	}
	ids := make([]string, len(reply.Hits))
	for i, pos := range reply.Hits {
		ids[i] = rows[pos-1].ID
	}
	live, err := s.recheckLocal(job.ctx, job.where, ids)
	if err != nil {
		return failure
	}
	for _, pos := range reply.Hits {
		old := rows[pos-1]
		h, ok := live[old.ID]
		if !ok || old != revision(h) || index.bodies[pos-1] != sha256.Sum256([]byte(sourceBody(h))) {
			*index = localIndex{}
			// A write won the race. Re-run the normal keyword path against
			// current rows rather than attaching old relevance to a new note.
			return failure
		}
		result.hits = append(result.hits, h)
		if reply.Naming == pos {
			result.naming = h.ID
		}
	}
	for j, pos := range reply.Identifier {
		result.identifier[j] = rows[pos-1].ID
	}
	for _, pos := range reply.CheckEarlier {
		result.checkEarlier = append(result.checkEarlier, rows[pos-1].ID)
	}
	return result
}

func (s *Store) recheckLocal(ctx context.Context, where string, ids []string) (map[string]MemoryHit, error) {
	// Read the ranked records directly. WHERE id IN on the table scans
	// the whole archive again. Keep the original scope and live filters.
	for _, id := range ids {
		if !strings.HasPrefix(id, "memory:") {
			return nil, errWorker
		}
	}
	literals, err := recallIDs(ids)
	if err != nil {
		return nil, errWorker
	}
	var rows []MemoryHit
	if err := s.db.First(ctx, `SELECT `+recallFields+` FROM `+literals+` WHERE `+where+";", &rows); err != nil {
		return nil, errWorker
	}
	byID := make(map[string]MemoryHit, len(rows))
	for _, r := range rows {
		byID[r.ID] = r
	}
	return byID, nil
}
