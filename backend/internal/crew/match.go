package crew

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"sort"
	"time"

	"github.com/google/uuid"

	"github.com/danielliu30/dating-coach/backend/internal/store/db"
)

// MatchConfig tunes one matcher run; every threshold is data, not code, so
// real opt-in volumes can recalibrate without a deploy.
type MatchConfig struct {
	// MaxDistance is the cosine-distance ceiling for seed-to-neighbor matches.
	MaxDistance float64
	// MinSize/MaxSize bound the formed crew (design: crews of 3-5).
	MinSize int
	MaxSize int
	// DeclineCooldownDays keeps a user who recently declined out of matching.
	DeclineCooldownDays int32
	// MatchCooldownDays skips users matched inside the window so the same
	// people are not re-invited nightly into fresh crews.
	MatchCooldownDays int
	// HistoryLimit caps how many past analyses feed the journey vector.
	HistoryLimit int32
}

// DefaultMatchConfig is the conservative v1: tight distance, 14-day
// rematch cooldown, 30-day decline cooldown.
func DefaultMatchConfig() MatchConfig {
	return MatchConfig{
		MaxDistance:         0.45,
		MinSize:             3,
		MaxSize:             5,
		DeclineCooldownDays: 30,
		MatchCooldownDays:   14,
		HistoryLimit:        5,
	}
}

// MatchStore is the store seam the matcher needs; *db.Queries satisfies it.
type MatchStore interface {
	ListCrewMatchCandidates(ctx context.Context) ([]db.ListCrewMatchCandidatesRow, error)
	ListRecentPatternsForUser(ctx context.Context, arg db.ListRecentPatternsForUserParams) ([]db.ListRecentPatternsForUserRow, error)
	ListRecentCrewMatchesForUser(ctx context.Context, userID uuid.UUID) ([]db.ListRecentCrewMatchesForUserRow, error)
	HasRecentDeclinedCrewInvite(ctx context.Context, arg db.HasRecentDeclinedCrewInviteParams) (bool, error)
	CreateCrew(ctx context.Context) (db.Crew, error)
	AddCrewMember(ctx context.Context, arg db.AddCrewMemberParams) error
	RecordCrewMatch(ctx context.Context, arg db.RecordCrewMatchParams) error
	CreateNotification(ctx context.Context, arg db.CreateNotificationParams) (db.Notification, error)
}

// pillarOrder fixes the goal/pillar vocabulary the vector indexes into; it
// mirrors the analyzer's PILLARS (agency, feedback, support).
var pillarOrder = []string{"agency", "feedback", "support"}

// journeyVector encodes a candidate's coaching journey: declared goal
// one-hots, latest per-pillar goal scores, and the first-to-latest delta so
// trajectory direction counts as much as position.
func journeyVector(goals []string, analyses []db.ListRecentPatternsForUserRow) []float64 {
	vec := make([]float64, 0, 3*len(pillarOrder))
	declared := map[string]bool{}
	for _, g := range goals {
		declared[g] = true
	}
	for _, p := range pillarOrder {
		if declared[p] {
			vec = append(vec, 1)
		} else {
			vec = append(vec, 0)
		}
	}
	latest := map[string]float64{}
	earliest := map[string]float64{}
	for i, row := range analyses {
		for _, gs := range parseGoalScores(row.GoalScores) {
			idx := indexOf(pillarOrder, gs.Goal)
			if idx < 0 {
				continue
			}
			if i == 0 {
				latest[gs.Goal] = gs.Score
			}
			// Rows arrive newest-first, so the last write per pillar is the
			// oldest observation - the delta's baseline.
			earliest[gs.Goal] = gs.Score
		}
	}
	for _, p := range pillarOrder {
		vec = append(vec, clamp01(latest[p]))
	}
	for _, p := range pillarOrder {
		vec = append(vec, clamp(latest[p]-earliest[p], -1, 1))
	}
	return vec
}

type goalScoreEntry struct {
	Goal  string  `json:"goal"`
	Score float64 `json:"score"`
}

func parseGoalScores(raw json.RawMessage) []goalScoreEntry {
	if len(raw) == 0 {
		return nil
	}
	var entries []goalScoreEntry
	if err := json.Unmarshal(raw, &entries); err != nil {
		return nil
	}
	return entries
}

func indexOf(list []string, s string) int {
	for i, v := range list {
		if v == s {
			return i
		}
	}
	return -1
}

func clamp01(v float64) float64 { return clamp(v, 0, 1) }

func clamp(v, lo, hi float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return math.Min(math.Max(v, lo), hi)
}

// cosineDistance is 1 - cosine similarity; orthogonal vectors score 1,
// identical vectors 0.
func cosineDistance(a, b []float64) float64 {
	var dot, na, nb float64
	for i := range a {
		dot += a[i] * b[i]
		na += a[i] * a[i]
		nb += b[i] * b[i]
	}
	if na == 0 || nb == 0 {
		return 1
	}
	return 1 - dot/math.Sqrt(na*nb)
}

func sharedGoals(a, b []string) int {
	set := map[string]bool{}
	for _, g := range a {
		set[g] = true
	}
	n := 0
	for _, g := range b {
		if set[g] {
			n++
		}
	}
	return n
}

type candidate struct {
	row       db.ListCrewMatchCandidatesRow
	vector    []float64
	priorRuns int
}

// MatchRun executes one nightly matching pass: gather eligible candidates,
// build journey vectors, greedily seed-and-grow crews under the distance and
// overlap thresholds, and invite members. Returns the number of crews formed.
// Idempotent per run: crew_matches rows and the active-crew candidate filter
// keep a second run from re-proposing the same people.
func MatchRun(ctx context.Context, store MatchStore, cfg MatchConfig) (int, error) {
	rows, err := store.ListCrewMatchCandidates(ctx)
	if err != nil {
		return 0, fmt.Errorf("list candidates: %w", err)
	}
	cands := make([]candidate, 0, len(rows))
	for _, row := range rows {
		declined, err := store.HasRecentDeclinedCrewInvite(ctx, db.HasRecentDeclinedCrewInviteParams{
			UserID: row.ID, CooldownDays: cfg.DeclineCooldownDays,
		})
		if err != nil {
			return 0, fmt.Errorf("decline check: %w", err)
		}
		if declined {
			continue
		}
		matches, err := store.ListRecentCrewMatchesForUser(ctx, row.ID)
		if err != nil {
			return 0, fmt.Errorf("match history: %w", err)
		}
		cutoff := time.Now().AddDate(0, 0, -cfg.MatchCooldownDays)
		recent := 0
		for _, m := range matches {
			if m.MatchedAt.After(cutoff) {
				recent++
			}
		}
		if recent > 0 {
			continue
		}
		analyses, err := store.ListRecentPatternsForUser(ctx, db.ListRecentPatternsForUserParams{
			OwnerID: row.ID, RowLimit: cfg.HistoryLimit,
		})
		if err != nil {
			return 0, fmt.Errorf("journey history: %w", err)
		}
		cands = append(cands, candidate{
			row:       row,
			vector:    journeyVector(row.CoachingGoals, analyses),
			priorRuns: len(matches),
		})
	}

	// Fewest prior matches seeds first so repeat players do not starve.
	sort.Slice(cands, func(i, j int) bool {
		if cands[i].priorRuns != cands[j].priorRuns {
			return cands[i].priorRuns < cands[j].priorRuns
		}
		return cands[i].row.ID.String() < cands[j].row.ID.String()
	})

	formed := 0
	used := map[uuid.UUID]bool{}
	for i := range cands {
		seed := &cands[i]
		if used[seed.row.ID] {
			continue
		}
		type neighbor struct {
			cand candidate
			dist float64
		}
		var neighbors []neighbor
		for j := range cands {
			if j == i || used[cands[j].row.ID] {
				continue
			}
			other := &cands[j]
			if sharedGoals(seed.row.CoachingGoals, other.row.CoachingGoals) == 0 {
				continue
			}
			d := cosineDistance(seed.vector, other.vector)
			if d <= cfg.MaxDistance {
				neighbors = append(neighbors, neighbor{cand: *other, dist: d})
			}
		}
		sort.Slice(neighbors, func(a, b int) bool {
			if neighbors[a].dist != neighbors[b].dist {
				return neighbors[a].dist < neighbors[b].dist
			}
			return neighbors[a].cand.row.ID.String() < neighbors[b].cand.row.ID.String()
		})
		need := cfg.MinSize - 1
		if len(neighbors) < need {
			continue
		}
		take := min(len(neighbors), cfg.MaxSize-1)
		members := []candidate{*seed}
		for _, n := range neighbors[:take] {
			members = append(members, n.cand)
		}
		if len(members) < cfg.MinSize {
			continue
		}
		if err := formCrew(ctx, store, members); err != nil {
			slog.Error("form crew failed", "error", err, "seed", seed.row.ID)
			continue
		}
		for _, m := range members {
			used[m.row.ID] = true
		}
		formed++
	}
	return formed, nil
}

// formCrew writes the crew, invites every member and records the match for
// idempotent re-runs.
func formCrew(ctx context.Context, store MatchStore, members []candidate) error {
	crew, err := store.CreateCrew(ctx)
	if err != nil {
		return fmt.Errorf("create crew: %w", err)
	}
	for _, m := range members {
		if err := store.AddCrewMember(ctx, db.AddCrewMemberParams{
			CrewID: crew.ID, UserID: m.row.ID, Status: "invited",
		}); err != nil {
			return fmt.Errorf("add member %s: %w", m.row.ID, err)
		}
	}
	for _, m := range members {
		if err := store.RecordCrewMatch(ctx, db.RecordCrewMatchParams{UserID: m.row.ID, CrewID: &crew.ID}); err != nil {
			return fmt.Errorf("record match %s: %w", m.row.ID, err)
		}
		payload, err := json.Marshal(map[string]string{"crew_id": crew.ID.String()})
		if err != nil {
			return fmt.Errorf("encode notification: %w", err)
		}
		if _, err := store.CreateNotification(ctx, db.CreateNotificationParams{
			UserID: m.row.ID, Kind: "crew_invite", Payload: payload,
		}); err != nil {
			slog.Warn("crew invite notification failed", "error", err, "user_id", m.row.ID)
		}
	}
	return nil
}
