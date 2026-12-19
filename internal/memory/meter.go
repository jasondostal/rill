package memory

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/jasondostal/rill/internal/dream"
)

// Spend includes the full reservation for any call without a verified bill.
type Spend struct {
	Day   string `json:"day"`
	Used  int64  `json:"used"`
	Total int64  `json:"total"`
	Calls int64  `json:"calls"`
}

type meter struct {
	db     *Client
	policy *dream.Policy
}

func (m meter) usage(ctx context.Context) (Spend, error) {
	var rows []Spend
	if err := m.db.First(ctx, "SELECT day, used, total, calls FROM dream_meter:inference;", &rows); err != nil {
		return Spend{}, err
	}
	today := now().UTC().Format(time.DateOnly)
	if len(rows) == 0 {
		return Spend{Day: today}, nil
	}
	row := rows[0]
	if row.Day != today {
		row.Day, row.Used = today, 0
	}
	return row, nil
}

func (m meter) init(ctx context.Context) error {
	return m.db.First(ctx, "UPSERT dream_meter:inference SET day = day ?? "+EscapeStr(now().UTC().Format(time.DateOnly))+" RETURN NONE;", nil)
}

// Only one worker can send a batch. An expired lease recovers after a crash.
func (m meter) acquire(ctx context.Context, owner string) (bool, error) {
	var rows []Spend
	err := m.db.First(ctx, `UPDATE dream_meter:inference SET owner=`+EscapeStr(owner)+`, lease=time::now()+8m
        WHERE lease IS NONE OR lease < time::now() RETURN AFTER;`, &rows)
	return len(rows) == 1, err
}

func (m meter) release(owner string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = m.db.First(ctx, "UPDATE dream_meter:inference SET owner=NONE, lease=NONE WHERE owner="+EscapeStr(owner)+" RETURN NONE;", nil)
}

func (m meter) reserve(ctx context.Context, micros int64) (func(int64) error, error) {
	if micros <= 0 || m.policy == nil {
		return nil, dream.ErrBudget
	}
	day := EscapeStr(now().UTC().Format(time.DateOnly))
	daily, total := m.policy.DailyCents*10000, m.policy.LifetimeCents*10000
	// Single conditional update, including the midnight rollover. Refunding
	// yesterday's call must not increase the allowance for today.
	stmt := fmt.Sprintf(`UPDATE dream_meter:inference SET
        used=(IF day = %[1]s THEN used ELSE 0 END)+%[2]d, day=%[1]s, total+=%[2]d, calls+=1
        WHERE (IF day = %[1]s THEN used ELSE 0 END)+%[2]d <= %[3]d
            AND (%[4]d=0 OR total+%[2]d <= %[4]d) RETURN AFTER;`, day, micros, daily, total)
	var rows []Spend
	if err := m.db.First(ctx, stmt, &rows); err != nil {
		return nil, err
	}
	if len(rows) != 1 {
		return nil, dream.ErrBudget
	}
	var once sync.Once
	return func(actual int64) error {
		err := dream.ErrBilling
		if actual < 0 || actual > micros {
			return err
		}
		once.Do(func() {
			refund := micros - actual
			stmt := fmt.Sprintf(`UPDATE dream_meter:inference SET total-=%d,
              used-=(IF day = %s THEN %d ELSE 0 END) RETURN NONE;`, refund, day, refund)
			err = m.db.First(ctx, stmt, nil)
		})
		return err
	}, nil
}
