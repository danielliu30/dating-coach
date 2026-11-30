package analysis

import (
	"context"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

// tokenBudgetTTL keeps a day's counter around a little past the boundary so a
// job that straddles midnight still records against the day it started.
const tokenBudgetTTL = 48 * time.Hour

// TokenBudget is a Redis-backed daily cap on LLM completion tokens. The
// analyzer is scale-to-zero and holds no in-process state, so the caller -
// the only process that invokes it - meters spend here. A nil or zero-limit
// budget is unmetered: Allowed is always true and Record is a no-op.
type TokenBudget struct {
	rdb   *redis.Client
	limit int64
}

// NewTokenBudget returns the daily budget; a non-positive limit disables
// metering entirely.
func NewTokenBudget(rdb *redis.Client, dailyLimit int64) *TokenBudget {
	return &TokenBudget{rdb: rdb, limit: dailyLimit}
}

// metered reports whether the budget bounds anything at all.
func (b *TokenBudget) metered() bool {
	return b != nil && b.rdb != nil && b.limit > 0
}

// dayKey is the counter key for the UTC day containing t.
func (b *TokenBudget) dayKey(t time.Time) string {
	return fmt.Sprintf("llm:tokens:%s", t.UTC().Format("2006-01-02"))
}

// Allowed reports whether today's spend is under the cap. Redis errors fail
// open: the breaker exists to bound cost, never to block analysis.
func (b *TokenBudget) Allowed(ctx context.Context) bool {
	if !b.metered() {
		return true
	}
	spent, err := b.rdb.Get(ctx, b.dayKey(time.Now())).Int64()
	if err != nil {
		return true
	}
	return spent < b.limit
}

// Record adds tokens to today's counter. Best-effort: a Redis error is
// swallowed for the same reason Allowed fails open.
func (b *TokenBudget) Record(ctx context.Context, tokens int64) {
	if !b.metered() || tokens <= 0 {
		return
	}
	key := b.dayKey(time.Now())
	if _, err := b.rdb.IncrBy(ctx, key, tokens).Result(); err == nil {
		_ = b.rdb.Expire(ctx, key, tokenBudgetTTL)
	}
}
