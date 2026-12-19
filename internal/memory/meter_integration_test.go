//go:build integration

package memory

import (
	"errors"
	"github.com/jasondostal/rill/internal/dream"
	"testing"
)

func TestMeterReservesBeforeNetwork(t *testing.T) {
	m := meter{newTestStore(t).db, &dream.Policy{DailyCents: 1, LifetimeCents: 2}}
	ctx := t.Context()
	if err := m.init(ctx); err != nil {
		t.Fatal(err)
	}
	check := func(want int64, total int64, calls int64) {
		t.Helper()
		got, err := m.usage(ctx)
		if err != nil || got.Used != want || got.Total != total || got.Calls != calls {
			t.Fatalf("want %d %d %d got %+v %v", want, total, calls, got, err)
		}
	}
	if ok, err := m.acquire(ctx, "A"); err != nil || !ok {
		t.Fatalf("lease %t %v", ok, err)
	}
	if ok, err := m.acquire(ctx, "B"); err != nil || ok {
		t.Fatalf("stolen lease %t %v", ok, err)
	}
	m.release("A")
	if ok, err := m.acquire(ctx, "B"); err != nil || !ok {
		t.Fatalf("lease after release %t %v", ok, err)
	}
	settle, err := m.reserve(ctx, 8400)
	if err != nil {
		t.Fatal(err)
	}
	check(8400, 8400, 1)
	if _, err = m.reserve(ctx, 1601); !errors.Is(err, dream.ErrBudget) {
		t.Fatalf("daily limit %v", err)
	}
	if err = settle(5000); err != nil {
		t.Fatal(err)
	}
	if err = settle(0); err == nil {
		t.Fatal("second settlement")
	}
	if _, err = m.reserve(ctx, 5000); err != nil {
		t.Fatal(err)
	}
	if err = m.init(ctx); err != nil {
		t.Fatal(err)
	}
	check(10000, 10000, 2)
	if _, err = m.db.SQL(ctx, "UPDATE dream_meter:inference SET day='2024-01-01';", true); err != nil {
		t.Fatal(err)
	}
	check(0, 10000, 2)
	if _, err = m.reserve(ctx, 10000); err != nil {
		t.Fatal(err)
	}
	check(10000, 20000, 3)
	if _, err = m.db.SQL(ctx, "UPDATE dream_meter:inference SET day='2024-01-01';", true); err != nil {
		t.Fatal(err)
	}
	if _, err = m.reserve(ctx, 1); !errors.Is(err, dream.ErrBudget) {
		t.Fatalf("lifetime limit %v", err)
	}
}
