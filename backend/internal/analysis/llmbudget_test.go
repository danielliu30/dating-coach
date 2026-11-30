package analysis

import (
	"context"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

func testBudget(t *testing.T, limit int64) (*TokenBudget, *miniredis.Miniredis) {
	t.Helper()
	mr := miniredis.RunT(t)
	return NewTokenBudget(redis.NewClient(&redis.Options{Addr: mr.Addr()}), limit), mr
}

func TestTokenBudgetUnmeteredAlwaysAllows(t *testing.T) {
	var nilBudget *TokenBudget
	ctx := context.Background()
	if !nilBudget.Allowed(ctx) {
		t.Fatal("nil budget should allow")
	}
	b, _ := testBudget(t, 0)
	if !b.Allowed(ctx) {
		t.Fatal("zero limit should be unmetered")
	}
	b.Record(ctx, 1000)
	if !b.Allowed(ctx) {
		t.Fatal("record on an unmetered budget must be a no-op")
	}
}

func TestTokenBudgetBlocksAtTheCap(t *testing.T) {
	b, _ := testBudget(t, 100)
	ctx := context.Background()
	if !b.Allowed(ctx) {
		t.Fatal("fresh budget should allow")
	}
	b.Record(ctx, 60)
	if !b.Allowed(ctx) {
		t.Fatal("60 < 100 should still allow")
	}
	b.Record(ctx, 50)
	if b.Allowed(ctx) {
		t.Fatal("110 >= 100 should block")
	}
}

func TestTokenBudgetIsDayKeyed(t *testing.T) {
	b, mr := testBudget(t, 10)
	ctx := context.Background()

	// The counter lives under a per-day key, so spend from other days - past
	// or future - never counts against today.
	mr.Set(b.dayKey(time.Now().Add(-24*time.Hour)), "999999")
	mr.Set(b.dayKey(time.Now().Add(24*time.Hour)), "999999")
	if !b.Allowed(ctx) {
		t.Fatal("other days' spend must not count against today")
	}

	// Today's key reaching the cap is what blocks.
	mr.Set(b.dayKey(time.Now()), "10")
	if b.Allowed(ctx) {
		t.Fatal("today at cap should block")
	}
	if b.dayKey(time.Now()) == b.dayKey(time.Now().Add(24*time.Hour)) {
		t.Fatal("day keys must differ across the boundary")
	}
}
