package memory

import (
	"context"
	"crypto/sha256"
	"errors"
	"sync"

	"github.com/jasondostal/rill/internal/dream"
)

type insightView struct {
	project          string
	all              bool
	policy           *dream.Policy
	pages, revisions [32]byte
	rows             []insight
	once             sync.Once
	index            []insightIndex
	df               map[string]int
}

// Build once per revision and visibility snapshot. Blank introductions
// and project handoffs can use the rows without paying for a search.
func (v *insightView) prepareSearch() {
	v.once.Do(func() {
		v.df = make(map[string]int)
		v.index = make([]insightIndex, len(v.rows))
		for i, row := range v.rows {
			v.index[i] = indexInsight(row)
			for word := range v.index[i].content {
				v.df[word]++
			}
		}
	})
}

// Service calls on the same scope usually see the same reviews. Before
// reusing one, check the exact current set (including newly due, moved,
// expired or deleted notes) and every visibility flag. Reports are
// immutable. Never cache the unreviewed corpus or permissions on disk.
func (s *Store) insights(ctx context.Context, project string, all bool) (*insightView, error) {
	a := s.auto
	if a == nil || a.policy == nil {
		return nil, nil
	}
	slot := 0
	if project != "" {
		slot = 1
		all = false
	} else if all {
		slot = 2
	}
	pages, filter := reviewScope(project, all)
	sql := "SELECT id,hidden FROM dream_page WHERE " + pages + " ORDER BY id;" +
		"SELECT id, updated_at FROM memory WHERE " + currentAt(now()) + " AND kind != 'rule'" + filter + " ORDER BY id;"
	data, err := s.db.SQL(ctx, sql, true)
	if err != nil {
		return nil, err
	}
	if len(data) != 2 {
		return nil, errors.New("incomplete review index")
	}
	sig, rev := sha256.Sum256(data[0].Result), sha256.Sum256(data[1].Result)
	if v := a.views[slot].Load(); v != nil && v.project == project && v.all == all && v.policy == a.policy && v.pages == sig && v.revisions == rev {
		return v, nil
	}
	r, err := s.readReviews(ctx, project, all)
	if err != nil {
		return nil, err
	}
	view := &insightView{project: project, all: all, policy: a.policy, pages: sig, revisions: rev, rows: r.resolve()}
	a.views[slot].Store(view)
	return view, nil
}
