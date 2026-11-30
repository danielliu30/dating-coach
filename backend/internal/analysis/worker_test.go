package analysis

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/danielliu30/dating-coach/backend/internal/store/db"
)

func TestNewMLRequestCarriesOwnerTailoring(t *testing.T) {
	conversation := db.Conversation{ID: uuid.New(), Platform: "hinge", MatchName: "Sam"}
	sent := time.Date(2026, 1, 2, 3, 4, 5, 0, time.FixedZone("PST", -8*3600))
	messages := []db.Message{{Position: 0, Sender: "self", Body: "Hi Sam", SentAt: sent}}

	req := newMLRequest(conversation, messages, db.User{DatingPreferences: "someone who hikes", CoachingGoals: []string{"agency", "support"}})
	if req.ConversationID != conversation.ID.String() || req.Platform != "hinge" || req.MatchName != "Sam" {
		t.Fatalf("request %+v", req)
	}
	if req.Preferences != "someone who hikes" || !slices.Equal(req.FocusAreas, []string{"agency", "support"}) {
		t.Fatalf("tailoring not forwarded: %+v", req)
	}
	if len(req.Messages) != 1 || req.Messages[0].SentAt != "2026-01-02T11:04:05Z" {
		t.Fatalf("messages %+v", req.Messages)
	}

	untailored := newMLRequest(conversation, messages, db.User{})
	if untailored.Preferences != "" || len(untailored.FocusAreas) != 0 || untailored.Profile != nil {
		t.Fatalf("zero tailoring leaked into %+v", untailored)
	}
}

func TestNewMLRequestCarriesOwnerProfile(t *testing.T) {
	conversation := db.Conversation{ID: uuid.New(), Platform: "hinge"}
	messages := []db.Message{{Position: 0, Sender: "self", Body: "Hi", SentAt: time.Now()}}
	owner := db.User{
		DatingStyles:    []string{"hinge", "in_person"},
		PhasesWorkingOn: []string{"building_rapport"},
		PhasesStrong:    []string{},
	}

	req := newMLRequest(conversation, messages, owner)
	if req.Profile == nil ||
		!slices.Equal(req.Profile.DatingStyles, []string{"hinge", "in_person"}) ||
		!slices.Equal(req.Profile.PhasesWorkingOn, []string{"building_rapport"}) ||
		len(req.Profile.PhasesStrong) != 0 {
		t.Fatalf("profile not forwarded: %+v", req.Profile)
	}

	body, err := json.Marshal(req)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var wire map[string]json.RawMessage
	if err := json.Unmarshal(body, &wire); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if got := string(wire["profile"]); got != `{"dating_styles":["hinge","in_person"],"phases_working_on":["building_rapport"]}` {
		t.Fatalf("profile on the wire = %s", got)
	}

	empty := newMLRequest(conversation, messages, db.User{DatingStyles: []string{}, PhasesStrong: []string{}, PhasesWorkingOn: []string{}})
	if empty.Profile != nil {
		t.Fatalf("empty profile sent: %+v", empty.Profile)
	}
	body, err = json.Marshal(empty)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(body), `"profile"`) {
		t.Fatalf("empty profile key on the wire: %s", body)
	}
}

func TestCoachingStateDigestsRecentPatterns(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	q := db.New(pool)
	userID, _ := insertConversation(t, pool)

	seed := func(title string, patterns []string, at time.Time) {
		t.Helper()
		conv, err := q.CreateConversation(ctx, db.CreateConversationParams{
			UserID: userID, Title: title, Platform: "hinge", MatchName: "m",
		})
		if err != nil {
			t.Fatalf("create conversation: %v", err)
		}
		analysis, err := q.CreateAnalysisResult(ctx, conv.ID)
		if err != nil {
			t.Fatalf("create analysis: %v", err)
		}
		overall, err := json.Marshal(MLOverall{Patterns: patterns})
		if err != nil {
			t.Fatalf("marshal overall: %v", err)
		}
		if _, err := q.CompleteAnalysis(ctx, db.CompleteAnalysisParams{
			ID: analysis.ID, Segments: []byte("[]"), Overall: overall, ModelVersion: "test",
		}); err != nil {
			t.Fatalf("complete analysis: %v", err)
		}
		if _, err := pool.Exec(ctx, "UPDATE analysis_results SET created_at = $1 WHERE id = $2", at, analysis.ID); err != nil {
			t.Fatalf("backdate analysis: %v", err)
		}
	}
	old := time.Now().Add(-48 * time.Hour)
	recent := time.Now().Add(-time.Hour)
	seed("old", []string{"You wrote about 2x as many words.", "You sent 3 unanswered messages."}, old)
	seedReps := func(at time.Time, reps []MLRep, goalScores []MLGoalScoreScore) {
		t.Helper()
		conv, err := q.CreateConversation(ctx, db.CreateConversationParams{
			UserID: userID, Title: "reps", Platform: "hinge", MatchName: "m",
		})
		if err != nil {
			t.Fatalf("create conversation: %v", err)
		}
		analysis, err := q.CreateAnalysisResult(ctx, conv.ID)
		if err != nil {
			t.Fatalf("create analysis: %v", err)
		}
		overall, err := json.Marshal(map[string]any{"reps": reps, "goal_scores": goalScores})
		if err != nil {
			t.Fatalf("marshal overall: %v", err)
		}
		if _, err := q.CompleteAnalysis(ctx, db.CompleteAnalysisParams{
			ID: analysis.ID, Segments: []byte("[]"), Overall: overall, ModelVersion: "test",
		}); err != nil {
			t.Fatalf("complete analysis: %v", err)
		}
		if _, err := pool.Exec(ctx, "UPDATE analysis_results SET created_at = $1 WHERE id = $2", at, analysis.ID); err != nil {
			t.Fatalf("backdate analysis: %v", err)
		}
	}
	openRep := MLRep{Pattern: "p", Constraint: "one per send", Status: "in_progress"}
	metRep := MLRep{Pattern: "q", Constraint: "done", Status: "met"}
	seedReps(time.Now(), []MLRep{openRep, metRep}, []MLGoalScoreScore{{Goal: "agency", Score: 0.8}})
	seedReps(old, nil, []MLGoalScoreScore{{Goal: "agency", Score: 0.5}, {Goal: "feedback", Score: 0.3}})
	seed("recent", []string{"You wrote about 4x as many words.", "You answered your own question."}, recent)

	w := &Worker{queries: q}
	state := w.coachingState(ctx, userID, db.User{CoachingGoals: []string{"agency"}})
	if state == nil {
		t.Fatal("coachingState returned nil for an owner with analyses")
	}
	want := []string{
		"You wrote about 4x as many words.",
		"You answered your own question.",
		"You wrote about 2x as many words.",
		"You sent 3 unanswered messages.",
	}
	if !slices.Equal(state.OpenPatterns, want) {
		t.Fatalf("OpenPatterns = %v, want newest-first deduped %v", state.OpenPatterns, want)
	}
	if !slices.Equal(state.FocusAreas, []string{"agency"}) {
		t.Fatalf("FocusAreas = %v", state.FocusAreas)
	}
	if state.LastAssessedAt == "" {
		t.Fatal("LastAssessedAt empty despite prior analyses")
	}
	if len(state.OpenReps) != 1 || state.OpenReps[0].Status != "in_progress" {
		t.Fatalf("OpenReps = %+v, want only the in_progress rep carried", state.OpenReps)
	}
	wantScores := map[string]float64{"agency": 0.8, "feedback": 0.3}
	if !maps.Equal(state.PriorGoalScores, wantScores) {
		t.Fatalf("PriorGoalScores = %v, want newest-per-pillar %v", state.PriorGoalScores, wantScores)
	}
}

func TestCoachingStateNilForFirstAssessment(t *testing.T) {
	pool := testPool(t)
	userID, _ := insertConversation(t, pool)
	w := &Worker{queries: db.New(pool)}
	if state := w.coachingState(context.Background(), userID, db.User{}); state != nil {
		t.Fatalf("coachingState = %+v, want nil for an owner with no analyses and no goals", state)
	}
}
