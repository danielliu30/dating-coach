package analysis

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/danielliu30/dating-coach/backend/internal/notify"
	"github.com/danielliu30/dating-coach/backend/internal/store/db"
)

// Worker consumes analysis jobs, calls the ML service and writes the results back.
type Worker struct {
	queries  *db.Queries
	ml       *MLClient
	notifier notify.Notifier
	rag      RAGConfig
	budget   *TokenBudget
}

// NewWorker wires the worker dependencies; called once from cmd/worker, whose
// consumer loop invokes Handle for every delivery. budget may be nil, in
// which case LLM spend is unmetered.
func NewWorker(queries *db.Queries, ml *MLClient, notifier notify.Notifier, rag RAGConfig, budget *TokenBudget) *Worker {
	return &Worker{queries: queries, ml: ml, notifier: notifier, rag: rag, budget: budget}
}

// Handle processes a single job. It returns an error only for failures worth
// another delivery; on the last attempt the failure is recorded on the analysis
// row and the job is acked.
func (w *Worker) Handle(ctx context.Context, job Job, lastAttempt bool) error {
	analysisID, err := uuid.Parse(job.AnalysisID)
	if err != nil {
		return fmt.Errorf("parse analysis id: %w", err)
	}
	conversationID, err := uuid.Parse(job.ConversationID)
	if err != nil {
		return fmt.Errorf("parse conversation id: %w", err)
	}

	// Redeliveries of an already finished analysis are acked without rescoring.
	if _, err := w.queries.ClaimAnalysis(ctx, analysisID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			slog.Info("skipping analysis in terminal state", "analysis_id", analysisID)
			return nil
		}
		return fmt.Errorf("claim analysis: %w", err)
	}

	conversation, err := w.queries.GetConversation(ctx, conversationID)
	if err != nil {
		return w.fail(ctx, analysisID, lastAttempt, fmt.Errorf("load conversation: %w", err))
	}
	messages, err := w.queries.ListMessages(ctx, conversationID)
	if err != nil {
		return w.fail(ctx, analysisID, lastAttempt, fmt.Errorf("load messages: %w", err))
	}
	owner, err := w.ownerTailoring(ctx, conversation.UserID)
	if err != nil {
		return w.fail(ctx, analysisID, lastAttempt, fmt.Errorf("load preferences: %w", err))
	}

	req := newMLRequest(conversation, messages, owner)
	// Retrieval is best-effort: every failure inside is logged and swallowed,
	// so a RAG outage degrades the scoring context but can never fail the job.
	req.SimilarConversations = w.similarConversations(ctx, conversation, messages)
	req.PriorState = w.coachingState(ctx, conversation.UserID, owner)
	if !w.budget.Allowed(ctx) {
		// The day's LLM budget is spent: ask the analyzer to score with the
		// deterministic backend instead of failing the analysis.
		req.ForceBackend = "heuristic"
	}
	resp, err := w.ml.Analyze(ctx, req)
	if err != nil {
		return w.fail(ctx, analysisID, lastAttempt, err)
	}
	var promptTokens, completionTokens int64
	usageSource := "none"
	if resp.TokenUsage != nil {
		promptTokens = resp.TokenUsage.PromptTokens
		completionTokens = resp.TokenUsage.CompletionTokens
		usageSource = resp.TokenUsage.Source
		w.budget.Record(ctx, promptTokens+completionTokens)
	}
	slog.Info("analysis scored",
		"analysis_id", analysisID,
		"model_version", resp.ModelVersion,
		"force_backend", req.ForceBackend,
		"prompt_tokens", promptTokens,
		"completion_tokens", completionTokens,
		"usage_source", usageSource,
	)

	segments, err := json.Marshal(resp.Segments)
	if err != nil {
		return w.fail(ctx, analysisID, lastAttempt, fmt.Errorf("encode segments: %w", err))
	}
	overall, err := json.Marshal(resp.Overall)
	if err != nil {
		return w.fail(ctx, analysisID, lastAttempt, fmt.Errorf("encode overall: %w", err))
	}

	if _, err := w.queries.CompleteAnalysis(ctx, db.CompleteAnalysisParams{
		ID:           analysisID,
		Segments:     segments,
		Overall:      overall,
		ModelVersion: resp.ModelVersion,
	}); err != nil {
		return fmt.Errorf("complete analysis: %w", err)
	}

	// Indexing is best-effort like retrieval: every failure inside is logged
	// and swallowed, so it can never fail an already-completed job.
	w.indexConversation(ctx, conversation, messages, resp.Overall.Summary)

	w.notifyReady(ctx, job, analysisID)
	return nil
}

// ownerTailoring loads current preferences, goals and dating profile; missing owners leave analysis untailored.
func (w *Worker) ownerTailoring(ctx context.Context, userID uuid.UUID) (db.User, error) {
	user, err := w.queries.GetUserByID(ctx, userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return db.User{}, nil
	}
	return user, err
}

func newMLRequest(conversation db.Conversation, messages []db.Message, owner db.User) MLRequest {
	req := MLRequest{
		ConversationID: conversation.ID.String(),
		Platform:       conversation.Platform,
		MatchName:      conversation.MatchName,
		Preferences:    owner.DatingPreferences,
		FocusAreas:     owner.CoachingGoals,
		Profile:        newMLProfile(owner),
		Messages:       make([]MLMessage, 0, len(messages)),
	}
	for _, m := range messages {
		req.Messages = append(req.Messages, MLMessage{
			Position: m.Position,
			Sender:   m.Sender,
			Body:     m.Body,
			SentAt:   m.SentAt.UTC().Format("2006-01-02T15:04:05Z07:00"),
		})
	}
	return req
}

// newMLProfile returns the owner's dating profile, or nil when it is empty so
// the analyzer takes its untailored path.
func newMLProfile(owner db.User) *MLProfile {
	if len(owner.DatingStyles) == 0 && len(owner.PhasesStrong) == 0 && len(owner.PhasesWorkingOn) == 0 {
		return nil
	}
	return &MLProfile{
		DatingStyles:    owner.DatingStyles,
		PhasesStrong:    owner.PhasesStrong,
		PhasesWorkingOn: owner.PhasesWorkingOn,
	}
}

// coachingState digests the owner's coaching memory for prior_state: their active
// focus areas plus patterns from their most recent successful analyses, deduplicated
// and capped at the analyzer's bound. Best-effort like retrieval: failures are logged
// and swallowed so a digest outage can never fail the job.
func (w *Worker) coachingState(ctx context.Context, userID uuid.UUID, owner db.User) *MLCoachingState {
	rows, err := w.queries.ListRecentPatternsForUser(ctx, db.ListRecentPatternsForUserParams{OwnerID: userID, RowLimit: 5})
	if err != nil {
		slog.Error("load prior coaching state", "error", err, "user_id", userID)
		return nil
	}
	seen := map[string]bool{}
	open := map[string]bool{"assigned": true, "in_progress": true}
	state := &MLCoachingState{FocusAreas: owner.CoachingGoals}
	for _, row := range rows {
		var patterns []string
		if err := json.Unmarshal(row.Patterns, &patterns); err != nil {
			continue
		}
		for _, p := range patterns {
			if !seen[p] && len(state.OpenPatterns) < 20 {
				seen[p] = true
				state.OpenPatterns = append(state.OpenPatterns, p)
			}
		}
	}
	for _, row := range rows {
		var reps []MLRep
		if err := json.Unmarshal(row.Reps, &reps); err != nil {
			continue
		}
		for _, rep := range reps {
			if open[rep.Status] && len(state.OpenReps) < 10 {
				state.OpenReps = append(state.OpenReps, rep)
			}
		}
	}
	for _, row := range rows {
		var goalScores []MLGoalScoreScore
		if err := json.Unmarshal(row.GoalScores, &goalScores); err != nil {
			continue
		}
		for _, gs := range goalScores {
			// Rows are newest-first: the first score seen per pillar is the
			// client's latest - the arc's comparison point.
			if state.PriorGoalScores == nil {
				state.PriorGoalScores = map[string]float64{}
			}
			if _, ok := state.PriorGoalScores[gs.Goal]; !ok {
				state.PriorGoalScores[gs.Goal] = gs.Score
			}
		}
	}
	if len(rows) > 0 {
		state.LastAssessedAt = rows[0].CreatedAt.UTC().Format(time.RFC3339)
	}
	if len(state.OpenPatterns) == 0 && len(state.FocusAreas) == 0 && len(state.OpenReps) == 0 && len(state.PriorGoalScores) == 0 {
		return nil // a first assessment takes the untailored path
	}
	return state
}

// fail records a permanent failure on the analysis row, or returns cause so the
// job is redelivered when there are attempts left.
func (w *Worker) fail(ctx context.Context, analysisID uuid.UUID, lastAttempt bool, cause error) error {
	if !lastAttempt {
		return cause
	}
	slog.Error("analysis failed", "error", cause, "analysis_id", analysisID)
	if _, err := w.queries.FailAnalysis(ctx, db.FailAnalysisParams{ID: analysisID, Error: cause.Error()}); err != nil {
		return fmt.Errorf("mark analysis failed: %w", err)
	}
	return nil
}

// notifyReady records and delivers the "analysis ready" notification. Email/push
// delivery itself is a stub until the mobile clients register device tokens.
func (w *Worker) notifyReady(ctx context.Context, job Job, analysisID uuid.UUID) {
	userID, err := uuid.Parse(job.UserID)
	if err != nil {
		slog.Error("parse user id", "error", err, "analysis_id", analysisID)
		return
	}
	payload, err := json.Marshal(map[string]string{
		"analysis_id":     analysisID.String(),
		"conversation_id": job.ConversationID,
	})
	if err != nil {
		slog.Error("encode notification payload", "error", err)
		return
	}
	notification, err := w.queries.CreateNotification(ctx, db.CreateNotificationParams{
		UserID:  userID,
		Kind:    analysisQueueKind,
		Payload: payload,
	})
	if err != nil {
		slog.Error("create notification", "error", err)
		return
	}
	if err := w.notifier.Push(ctx, userID.String(), "Your conversation analysis is ready",
		"Open the app to see where the conversation was engaging."); err != nil {
		slog.Error("push notification", "error", err)
		return
	}
	if err := w.queries.MarkNotificationSent(ctx, notification.ID); err != nil {
		slog.Error("mark notification sent", "error", err)
	}
}
