package crew

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/danielliu30/dating-coach/backend/internal/store/db"
)

type stubCheckinStore struct {
	crews   []uuid.UUID
	members map[uuid.UUID][]db.ListActiveCrewMemberGoalsRow
	notifs  []db.CreateNotificationParams
	marked  []uuid.UUID
	pushes  []string
}

func (s *stubCheckinStore) ListCrewsDueForCheckin(context.Context, int32) ([]uuid.UUID, error) {
	return s.crews, nil
}
func (s *stubCheckinStore) ListActiveCrewMemberGoals(_ context.Context, crewID uuid.UUID) ([]db.ListActiveCrewMemberGoalsRow, error) {
	return s.members[crewID], nil
}
func (s *stubCheckinStore) MarkCrewCheckin(_ context.Context, id uuid.UUID) error {
	s.marked = append(s.marked, id)
	return nil
}
func (s *stubCheckinStore) CreateNotification(_ context.Context, arg db.CreateNotificationParams) (db.Notification, error) {
	s.notifs = append(s.notifs, arg)
	return db.Notification{ID: uuid.New()}, nil
}
func (s *stubCheckinStore) MarkNotificationSent(context.Context, uuid.UUID) error { return nil }

type stubPusher struct{ bodies []string }

func (p *stubPusher) Push(_ context.Context, _, _, body string) error {
	p.bodies = append(p.bodies, body)
	return nil
}

func TestCheckinRunNotifiesMembersAndStampsCrew(t *testing.T) {
	crewID := uuid.New()
	store := &stubCheckinStore{
		crews: []uuid.UUID{crewID},
		members: map[uuid.UUID][]db.ListActiveCrewMemberGoalsRow{
			crewID: {
				{UserID: uuid.New(), CoachingGoals: []string{"agency"}},
				{UserID: uuid.New(), CoachingGoals: []string{"feedback"}},
			},
		},
	}
	pusher := &stubPusher{}

	sent, err := CheckinRun(context.Background(), store, pusher)
	if err != nil {
		t.Fatal(err)
	}
	if sent != 1 {
		t.Fatalf("sent = %d, want 1", sent)
	}
	if len(store.notifs) != 2 || len(pusher.bodies) != 2 {
		t.Fatalf("notifs = %d pushes = %d, want 2/2", len(store.notifs), len(pusher.bodies))
	}
	if len(store.marked) != 1 || store.marked[0] != crewID {
		t.Fatalf("marked = %v, want [%s]", store.marked, crewID)
	}
	for _, n := range store.notifs {
		if n.Kind != "crew_checkin" {
			t.Fatalf("kind = %q, want crew_checkin", n.Kind)
		}
		var payload map[string]string
		if err := json.Unmarshal(n.Payload, &payload); err != nil {
			t.Fatal(err)
		}
		if payload["crew_id"] != crewID.String() || payload["prompt"] == "" {
			t.Fatalf("bad payload %s", n.Payload)
		}
	}
}

func TestCheckinRunSkipsCrewWithoutActiveMembers(t *testing.T) {
	crewID := uuid.New()
	store := &stubCheckinStore{
		crews:   []uuid.UUID{crewID},
		members: map[uuid.UUID][]db.ListActiveCrewMemberGoalsRow{crewID: {}},
	}
	sent, err := CheckinRun(context.Background(), store, &stubPusher{})
	if err != nil {
		t.Fatal(err)
	}
	if sent != 0 || len(store.marked) != 0 {
		t.Fatalf("sent = %d marked = %v, want 0/[]", sent, store.marked)
	}
}

func TestCheckinPromptRotatesByWeekAndFallsBack(t *testing.T) {
	crewID := uuid.New()
	goals := [][]string{{"agency"}, {"feedback"}, {"support"}}
	week1 := time.Date(2030, 1, 6, 0, 0, 0, 0, time.UTC)  // ISO week 2
	week2 := time.Date(2030, 1, 13, 0, 0, 0, 0, time.UTC) // ISO week 3
	p1 := checkinPrompt(crewID, goals, week1)
	p2 := checkinPrompt(crewID, goals, week2)
	if p1 == "" || p2 == "" {
		t.Fatal("empty prompt")
	}
	// Three sorted goals rotate across consecutive weeks.
	if p1 == p2 {
		t.Fatalf("prompt did not rotate: %q", p1)
	}
	if got := checkinPrompt(crewID, [][]string{{"unknown-goal"}}, week1); got != genericCheckinPrompt {
		t.Fatalf("fallback = %q, want generic", got)
	}
}
