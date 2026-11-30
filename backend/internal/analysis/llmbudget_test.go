package analysis

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"

	"github.com/danielliu30/dating-coach/backend/internal/store/db"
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

func TestHandleSendsForceBackendWhenBudgetSpent(t *testing.T) {
	pool := testPool(t)
	q := db.New(pool)
	ctx := context.Background()
	job := seedJob(t, pool, q)

	mr := miniredis.RunT(t)
	budget := NewTokenBudget(redis.NewClient(&redis.Options{Addr: mr.Addr()}), 100)
	mr.Set(budget.dayKey(time.Now()), "100") // the day's cap is already spent

	var analyzeReq MLRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/analyze" {
			t.Errorf("unexpected ml call to %s", r.URL.Path)
			return
		}
		if err := json.NewDecoder(r.Body).Decode(&analyzeReq); err != nil {
			t.Errorf("decode analyze request: %v", err)
		}
		resp := analyzeResponse
		resp.TokenUsage = &MLTokenUsage{PromptTokens: 40, CompletionTokens: 20, Source: "provider"}
		_ = json.NewEncoder(w).Encode(resp)
	}))
	defer srv.Close()

	w := NewWorker(q, NewMLClient(srv.URL, 5*time.Second), stubNotifier{}, RAGConfig{Enabled: false}, budget)
	if err := w.Handle(ctx, job, true); err != nil {
		t.Fatalf("Handle over budget: %v", err)
	}
	if analyzeReq.ForceBackend != "heuristic" {
		t.Fatalf("ForceBackend = %q, want heuristic over a spent budget", analyzeReq.ForceBackend)
	}
	got, _ := mr.Get(budget.dayKey(time.Now()))
	if got != "160" {
		t.Fatalf("daily counter = %s, want 160 (100 spent + 60 recorded)", got)
	}
}

func TestHandleLeavesForceBackendUnsetUnderBudget(t *testing.T) {
	pool := testPool(t)
	q := db.New(pool)
	ctx := context.Background()
	job := seedJob(t, pool, q)

	mr := miniredis.RunT(t)
	budget := NewTokenBudget(redis.NewClient(&redis.Options{Addr: mr.Addr()}), 100)

	var analyzeReq MLRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/analyze" {
			t.Errorf("unexpected ml call to %s", r.URL.Path)
			return
		}
		if err := json.NewDecoder(r.Body).Decode(&analyzeReq); err != nil {
			t.Errorf("decode analyze request: %v", err)
		}
		_ = json.NewEncoder(w).Encode(analyzeResponse)
	}))
	defer srv.Close()

	w := NewWorker(q, NewMLClient(srv.URL, 5*time.Second), stubNotifier{}, RAGConfig{Enabled: false}, budget)
	if err := w.Handle(ctx, job, true); err != nil {
		t.Fatalf("Handle under budget: %v", err)
	}
	if analyzeReq.ForceBackend != "" {
		t.Fatalf("ForceBackend = %q, want unset under budget", analyzeReq.ForceBackend)
	}
}
