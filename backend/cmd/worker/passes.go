package main

import (
	"context"
	"log/slog"
	"time"

	"github.com/danielliu30/dating-coach/backend/internal/coaching"
	"github.com/danielliu30/dating-coach/backend/internal/config"
	"github.com/danielliu30/dating-coach/backend/internal/crew"
)

func crewMatchConfig(cfg *config.Config) crew.MatchConfig {
	return crew.MatchConfig{
		MaxDistance:         cfg.CrewMatchMaxDistance,
		MinSize:             cfg.CrewMatchMinSize,
		MaxSize:             cfg.CrewMatchMaxSize,
		DeclineCooldownDays: int32(cfg.CrewMatchDeclineCooldownDays),
		MatchCooldownDays:   cfg.CrewMatchCooldownDays,
		HistoryLimit:        int32(cfg.CrewMatchHistoryLimit),
	}
}

func crewMatchPass(ctx context.Context, store crew.MatchStore, cfg crew.MatchConfig) (int, error) {
	n, err := crew.MatchRun(ctx, store, cfg)
	if err != nil {
		slog.Error("crew match", "error", err)
	} else if n > 0 {
		slog.Info("formed crews", "count", n)
	}
	return n, err
}

func crewCheckinPass(ctx context.Context, store crew.CheckinStore, pusher crew.Pusher) (int, error) {
	n, err := crew.CheckinRun(ctx, store, pusher)
	if err != nil {
		slog.Error("crew check-in", "error", err)
	} else if n > 0 {
		slog.Info("sent crew check-ins", "crews", n)
	}
	return n, err
}

func expireBookingsPass(ctx context.Context, svc *coaching.Service) (int, error) {
	n, err := svc.ExpirePending(ctx)
	if err != nil {
		slog.Error("expire session requests", "error", err)
	} else if n > 0 {
		slog.Info("expired unanswered session requests", "count", n)
	}
	return n, err
}

func sweepPaymentsPass(ctx context.Context, svc *coaching.Service) (coaching.SweepResult, error) {
	res, err := svc.SweepPayments(ctx, time.Now())
	if err != nil {
		slog.Error("sweep payments", "error", err)
	}
	if res != (coaching.SweepResult{}) {
		slog.Info("swept payments", "holds_released", res.HoldsReleased, "checkouts_expired", res.CheckoutsExpired, "authorizations_released", res.AuthorizationsFreed, "refunds_issued", res.RefundsIssued)
	}
	return res, err
}
