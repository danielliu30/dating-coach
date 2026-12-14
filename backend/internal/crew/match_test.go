package crew

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/danielliu30/dating-coach/backend/internal/store/db"
)

// stubMatchStore records writes and serves fixture reads.
type stubMatchStore struct {
	candidates []db.ListCrewMatchCandidatesRow
	analyses   map[uuid.UUID][]db.ListRecentPatternsForUserRow
	declined   map[uuid.UUID]bool
	matchHist  map[uuid.UUID][]db.ListRecentCrewMatchesForUserRow

	createdCrews  int
	addedMembers  []db.AddCrewMemberParams
	recordedMatch []db.RecordCrewMatchParams
	notifications []db.CreateNotificationParams
}

func (s *stubMatchStore) ListCrewMatchCandidates(context.Context) ([]db.ListCrewMatchCandidatesRow, error) {
	return s.candidates, nil
}
func (s *stubMatchStore) ListRecentPatternsForUser(_ context.Context, arg db.ListRecentPatternsForUserParams) ([]db.ListRecentPatternsForUserRow, error) {
	return s.analyses[arg.OwnerID], nil
}
func (s *stubMatchStore) ListRecentCrewMatchesForUser(_ context.Context, userID uuid.UUID) ([]db.ListRecentCrewMatchesForUserRow, error) {
	return s.matchHist[userID], nil
}
func (s *stubMatchStore) HasRecentDeclinedCrewInvite(_ context.Context, arg db.HasRecentDeclinedCrewInviteParams) (bool, error) {
	return s.declined[arg.UserID], nil
}
func (s *stubMatchStore) CreateCrew(context.Context) (db.Crew, error) {
	s.createdCrews++
	return db.Crew{ID: uuid.New(), Status: "forming"}, nil
}
func (s *stubMatchStore) AddCrewMember(_ context.Context, arg db.AddCrewMemberParams) error {
	s.addedMembers = append(s.addedMembers, arg)
	return nil
}
func (s *stubMatchStore) RecordCrewMatch(_ context.Context, arg db.RecordCrewMatchParams) error {
	s.recordedMatch = append(s.recordedMatch, arg)
	return nil
}
func (s *stubMatchStore) CreateNotification(_ context.Context, arg db.CreateNotificationParams) (db.Notification, error) {
	s.notifications = append(s.notifications, arg)
	return db.Notification{ID: uuid.New()}, nil
}

func goalScoresJSON(t *testing.T, scores map[string]float64) json.RawMessage {
	t.Helper()
	type entry struct {
		Goal  string  `json:"goal"`
		Score float64 `json:"score"`
	}
	var entries []entry
	for g, s := range scores {
		entries = append(entries, entry{Goal: g, Score: s})
	}
	raw, err := json.Marshal(entries)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// candidate builds a fixture user whose journey vector mirrors `scores`
// (latest analysis) preceded by `prior` scores five analyses back.
func mkCandidate(t *testing.T, goals []string, scores, prior map[string]float64) (db.ListCrewMatchCandidatesRow, []db.ListRecentPatternsForUserRow) {
	t.Helper()
	id := uuid.New()
	row := db.ListCrewMatchCandidatesRow{ID: id, DisplayName: "u", CoachingGoals: goals, CreatedAt: time.Now()}
	analyses := []db.ListRecentPatternsForUserRow{
		{GoalScores: goalScoresJSON(t, scores)},
	}
	if prior != nil {
		analyses = append(analyses, db.ListRecentPatternsForUserRow{GoalScores: goalScoresJSON(t, prior)})
	}
	return row, analyses
}

func testConfig() MatchConfig {
	cfg := DefaultMatchConfig()
	cfg.MatchCooldownDays = 14
	return cfg
}

func TestMatchRunFormsCrewFromSimilarJourneys(t *testing.T) {
	store := &stubMatchStore{
		analyses:  map[uuid.UUID][]db.ListRecentPatternsForUserRow{},
		declined:  map[uuid.UUID]bool{},
		matchHist: map[uuid.UUID][]db.ListRecentCrewMatchesForUserRow{},
	}
	goals := []string{"agency", "feedback"}
	var rows []db.ListCrewMatchCandidatesRow
	for i := 0; i < 4; i++ {
		row, analyses := mkCandidate(t, goals, map[string]float64{"agency": 0.4, "feedback": 0.5, "support": 0.3}, map[string]float64{"agency": 0.2, "feedback": 0.3, "support": 0.3})
		store.analyses[row.ID] = analyses
		rows = append(rows, row)
	}
	// An outlier with different goals and scores must not join.
	odd, oddAnalyses := mkCandidate(t, []string{"support"}, map[string]float64{"support": 0.9}, nil)
	store.analyses[odd.ID] = oddAnalyses
	rows = append(rows, odd)
	store.candidates = rows

	formed, err := MatchRun(context.Background(), store, testConfig())
	if err != nil {
		t.Fatal(err)
	}
	if formed != 1 {
		t.Fatalf("formed = %d, want 1", formed)
	}
	if store.createdCrews != 1 {
		t.Fatalf("created crews = %d, want 1", store.createdCrews)
	}
	// The odd candidate shares no goal with the cluster, so the crew is 4.
	if len(store.addedMembers) != 4 {
		t.Fatalf("members = %d, want 4", len(store.addedMembers))
	}
	for _, n := range store.notifications {
		if n.Kind != "crew_invite" {
			t.Fatalf("notification kind = %q, want crew_invite", n.Kind)
		}
		var payload map[string]string
		if err := json.Unmarshal(n.Payload, &payload); err != nil || payload["crew_id"] == "" {
			t.Fatalf("bad payload %s: %v", n.Payload, err)
		}
	}
}

func TestMatchRunSkipsDeclinedAndRecentlyMatched(t *testing.T) {
	store := &stubMatchStore{
		analyses:  map[uuid.UUID][]db.ListRecentPatternsForUserRow{},
		declined:  map[uuid.UUID]bool{},
		matchHist: map[uuid.UUID][]db.ListRecentCrewMatchesForUserRow{},
	}
	goals := []string{"agency"}
	scores := map[string]float64{"agency": 0.5}
	for i := 0; i < 3; i++ {
		row, analyses := mkCandidate(t, goals, scores, nil)
		store.analyses[row.ID] = analyses
		store.candidates = append(store.candidates, row)
	}
	// First candidate declined recently -> excluded, leaving only 2 -> no crew.
	store.declined[store.candidates[0].ID] = true

	formed, err := MatchRun(context.Background(), store, testConfig())
	if err != nil {
		t.Fatal(err)
	}
	if formed != 0 {
		t.Fatalf("formed = %d, want 0", formed)
	}

	// A candidate matched within the cooldown is likewise excluded.
	store.declined = map[uuid.UUID]bool{}
	store.matchHist = map[uuid.UUID][]db.ListRecentCrewMatchesForUserRow{
		store.candidates[0].ID: {{MatchedAt: time.Now()}},
	}
	formed, err = MatchRun(context.Background(), store, testConfig())
	if err != nil {
		t.Fatal(err)
	}
	if formed != 0 {
		t.Fatalf("formed with recent match = %d, want 0", formed)
	}
}

func TestMatchRunBelowMinSizeFormsNothing(t *testing.T) {
	store := &stubMatchStore{
		analyses:  map[uuid.UUID][]db.ListRecentPatternsForUserRow{},
		declined:  map[uuid.UUID]bool{},
		matchHist: map[uuid.UUID][]db.ListRecentCrewMatchesForUserRow{},
	}
	for i := 0; i < 2; i++ {
		row, analyses := mkCandidate(t, []string{"agency"}, map[string]float64{"agency": 0.5}, nil)
		store.analyses[row.ID] = analyses
		store.candidates = append(store.candidates, row)
	}
	formed, err := MatchRun(context.Background(), store, testConfig())
	if err != nil {
		t.Fatal(err)
	}
	if formed != 0 || store.createdCrews != 0 {
		t.Fatalf("formed = %d crews = %d, want 0/0", formed, store.createdCrews)
	}
}

func TestJourneyVectorEncodesGoalsScoresAndDelta(t *testing.T) {
	analyses := []db.ListRecentPatternsForUserRow{
		{GoalScores: goalScoresJSON(t, map[string]float64{"agency": 0.8, "feedback": 0.4})},
		{GoalScores: goalScoresJSON(t, map[string]float64{"agency": 0.4, "feedback": 0.4})},
	}
	vec := journeyVector([]string{"agency", "support"}, analyses)
	// Layout: 3 goal one-hots, 3 latest scores, 3 deltas.
	if len(vec) != 9 {
		t.Fatalf("len(vec) = %d, want 9", len(vec))
	}
	if vec[0] != 1 || vec[1] != 0 || vec[2] != 1 {
		t.Fatalf("goal one-hots = %v, want [1 0 1]", vec[:3])
	}
	if vec[3] != 0.8 || vec[4] != 0.4 || vec[5] != 0 {
		t.Fatalf("latest scores = %v, want [0.8 0.4 0]", vec[3:6])
	}
	if vec[6] != 0.4 || vec[7] != 0 || vec[8] != 0 {
		t.Fatalf("deltas = %v, want [0.4 0 0]", vec[6:])
	}
}

func TestCosineDistanceIdenticalAndOrthogonal(t *testing.T) {
	if d := cosineDistance([]float64{1, 0}, []float64{1, 0}); d != 0 {
		t.Fatalf("identical distance = %v, want 0", d)
	}
	if d := cosineDistance([]float64{1, 0}, []float64{0, 1}); d != 1 {
		t.Fatalf("orthogonal distance = %v, want 1", d)
	}
	if d := cosineDistance(nil, []float64{1}); d != 1 {
		t.Fatalf("zero-norm distance = %v, want 1", d)
	}
}
