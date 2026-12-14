package crew

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sort"
	"time"

	"github.com/google/uuid"

	"github.com/danielliu30/dating-coach/backend/internal/store/db"
)

// CheckinIntervalDays paces prompts to roughly weekly; the due query treats
// anything older as eligible, so daily task runs still yield ~one prompt a
// week per crew.
const CheckinIntervalDays = 6

// checkinPrompts maps a coaching pillar to the week's rep suggestion. The
// prompt is generated from the crew's shared goal set only - never member
// data - so it stays cheap and private (docs/community-crews.md §7).
var checkinPrompts = map[string]string{
	"agency":   "this week: notice one moment you could have owned the choice instead of going along with it",
	"feedback": "this week: notice one moment you could have asked a question instead of performing",
	"support":  "this week: notice one moment you could have been direct instead of hinting",
}

const genericCheckinPrompt = "this week: share one small win or one thing that flopped - both count"

// CheckinStore is the store seam the check-in pass needs; *db.Queries
// satisfies it.
type CheckinStore interface {
	ListCrewsDueForCheckin(ctx context.Context, intervalDays int32) ([]uuid.UUID, error)
	ListActiveCrewMemberGoals(ctx context.Context, crewID uuid.UUID) ([]db.ListActiveCrewMemberGoalsRow, error)
	MarkCrewCheckin(ctx context.Context, id uuid.UUID) error
	CreateNotification(ctx context.Context, arg db.CreateNotificationParams) (db.Notification, error)
	MarkNotificationSent(ctx context.Context, id uuid.UUID) error
}

// Pusher delivers the push half of a check-in; notify.Notifier satisfies it.
type Pusher interface {
	Push(ctx context.Context, userID, title, body string) error
}

// checkinPrompt picks one prompt for the crew: the union of active members'
// declared goals, rotated by ISO week so consecutive weeks do not repeat the
// same pillar while the same crew sees a stable order.
func checkinPrompt(crewID uuid.UUID, memberGoals [][]string, now time.Time) string {
	seen := map[string]bool{}
	var goals []string
	for _, gs := range memberGoals {
		for _, g := range gs {
			if checkinPrompts[g] != "" && !seen[g] {
				seen[g] = true
				goals = append(goals, g)
			}
		}
	}
	if len(goals) == 0 {
		return genericCheckinPrompt
	}
	sort.Strings(goals)
	_, week := now.ISOWeek()
	return checkinPrompts[goals[week%len(goals)]]
}

// CheckinRun posts this week's prompt to every active crew that is due. Each
// member gets a durable notification row plus a push; the crew is stamped
// afterwards so a replayed task run skips it. A crew whose notification fails
// partway is still stamped - the prompt is a nicety, not a ledger.
func CheckinRun(ctx context.Context, store CheckinStore, pusher Pusher) (int, error) {
	crews, err := store.ListCrewsDueForCheckin(ctx, CheckinIntervalDays)
	if err != nil {
		return 0, fmt.Errorf("list due crews: %w", err)
	}
	sent := 0
	for _, crewID := range crews {
		members, err := store.ListActiveCrewMemberGoals(ctx, crewID)
		if err != nil {
			slog.Error("crew check-in members", "error", err, "crew_id", crewID)
			continue
		}
		if len(members) == 0 {
			continue
		}
		goals := make([][]string, 0, len(members))
		for _, m := range members {
			goals = append(goals, m.CoachingGoals)
		}
		prompt := checkinPrompt(crewID, goals, time.Now())
		payload, err := json.Marshal(map[string]string{"crew_id": crewID.String(), "prompt": prompt})
		if err != nil {
			continue
		}
		for _, m := range members {
			n, err := store.CreateNotification(ctx, db.CreateNotificationParams{
				UserID: m.UserID, Kind: "crew_checkin", Payload: payload,
			})
			if err != nil {
				slog.Warn("crew check-in notification", "error", err, "user_id", m.UserID)
				continue
			}
			if err := pusher.Push(ctx, m.UserID.String(), "Your crew check-in", prompt); err != nil {
				slog.Warn("crew check-in push", "error", err, "user_id", m.UserID)
			}
			if err := store.MarkNotificationSent(ctx, n.ID); err != nil {
				slog.Warn("mark check-in sent", "error", err, "notification_id", n.ID)
			}
		}
		if err := store.MarkCrewCheckin(ctx, crewID); err != nil {
			slog.Error("mark crew check-in", "error", err, "crew_id", crewID)
			continue
		}
		sent++
	}
	return sent, nil
}
