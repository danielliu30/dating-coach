package chat

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/danielliu30/dating-coach/backend/internal/store/db"
)

// Sentinel errors respondErr maps onto HTTP status codes.
var (
	ErrNotFound     = errors.New("not found")
	ErrForbidden    = errors.New("not allowed")
	ErrInvalidInput = errors.New("invalid input")
	ErrClosed       = errors.New("thread is closed")
)

const maxMessageLength = 4000

// Service owns the chat business rules: it opens threads between a user and a
// coach, enforces that only participants read or write a thread, persists the
// transcript and hands events to the Hub for delivery.
type Service struct {
	queries *db.Queries
	hub     *Hub
}

// NewService wires the service dependencies; called once from cmd/api.
func NewService(queries *db.Queries, hub *Hub) *Service {
	return &Service{queries: queries, hub: hub}
}

// Thread is the API view of a chat thread. CounterpartName and
// CounterpartOnline are only filled in by the list endpoints. Kind is "dm"
// for client/coach pairs and "crew" for peer accountability groups; crew
// threads leave the pair fields empty and carry CrewID instead.
type Thread struct {
	ID                string  `json:"id"`
	UserID            string  `json:"user_id,omitempty"`
	CoachID           string  `json:"coach_id,omitempty"`
	SessionID         string  `json:"session_id,omitempty"`
	Kind              string  `json:"kind"`
	CrewID            *string `json:"crew_id,omitempty"`
	CounterpartName   string  `json:"counterpart_name,omitempty"`
	Status            string  `json:"status"`
	LastMessageAt     string  `json:"last_message_at"`
	CounterpartOnline bool    `json:"counterpart_online"`
}

// threadOf projects a thread row onto the API shape.
func threadOf(t db.ChatThread) Thread {
	out := Thread{
		ID:            t.ID.String(),
		Kind:          t.Kind,
		Status:        t.Status,
		LastMessageAt: t.LastMessageAt.UTC().Format(time.RFC3339),
	}
	if t.UserID != nil {
		out.UserID = t.UserID.String()
	}
	if t.CoachID != nil {
		out.CoachID = t.CoachID.String()
	}
	if t.SessionID != nil {
		out.SessionID = t.SessionID.String()
	}
	if t.CrewID != nil {
		id := t.CrewID.String()
		out.CrewID = &id
	}
	return out
}

// coachApproved is the approval_status value under which a coach may be
// contacted; it mirrors coaching.ApprovalApproved without importing that package.
const coachApproved = "approved"

// StartThread returns the caller's active thread with a coach, creating one when
// none exists. A new thread is only opened with a coach whose profile an admin
// has approved; otherwise (or when the user has no coach profile) it returns
// ErrNotFound so unapproved coaches are indistinguishable from absent ones.
func (s *Service) StartThread(ctx context.Context, userID, coachID uuid.UUID, sessionID *uuid.UUID) (Thread, error) {
	// A thread needs two distinct parties; without this a coach could open a
	// conversation with themselves.
	if userID == coachID {
		return Thread{}, fmt.Errorf("%w: cannot start a chat with yourself", ErrInvalidInput)
	}
	existing, err := s.queries.GetActiveThreadForPair(ctx, db.GetActiveThreadForPairParams{UserID: &userID, CoachID: &coachID})
	if err == nil {
		return threadOf(existing), nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return Thread{}, fmt.Errorf("lookup thread: %w", err)
	}

	approval, err := s.queries.GetCoachApprovalStatus(ctx, coachID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return Thread{}, fmt.Errorf("lookup coach approval: %w", err)
	}
	if err != nil || approval != coachApproved {
		return Thread{}, fmt.Errorf("%w: coach is not available for chat", ErrNotFound)
	}

	// A linked session must be one between this caller and this coach; the FK
	// only proves the session exists, not whose it is.
	if sessionID != nil {
		session, err := s.queries.GetCoachingSession(ctx, *sessionID)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return Thread{}, ErrNotFound
			}
			return Thread{}, fmt.Errorf("get session: %w", err)
		}
		if session.UserID != userID || session.CoachID != coachID {
			return Thread{}, fmt.Errorf("%w: session does not belong to this coach", ErrInvalidInput)
		}
	}

	created, err := s.queries.CreateChatThread(ctx, db.CreateChatThreadParams{
		UserID:    &userID,
		CoachID:   &coachID,
		SessionID: sessionID,
	})
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23503" {
			return Thread{}, fmt.Errorf("%w: coach is not available for chat", ErrNotFound)
		}
		// A concurrent StartThread won the partial unique index: use its thread.
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			winner, lookupErr := s.queries.GetActiveThreadForPair(ctx, db.GetActiveThreadForPairParams{UserID: &userID, CoachID: &coachID})
			if lookupErr != nil {
				return Thread{}, fmt.Errorf("lookup thread after conflict: %w", lookupErr)
			}
			return threadOf(winner), nil
		}
		return Thread{}, fmt.Errorf("create thread: %w", err)
	}
	return threadOf(created), nil
}

// ListForUser returns a client's threads - DM threads plus any active crew
// threads - with counterpart names and presence.
func (s *Service) ListForUser(ctx context.Context, userID uuid.UUID) ([]Thread, error) {
	rows, err := s.queries.ListThreadsForUser(ctx, &userID)
	if err != nil {
		return nil, fmt.Errorf("list threads: %w", err)
	}
	out := make([]Thread, 0, len(rows))
	for _, row := range rows {
		thread := threadOf(db.ChatThread{
			ID: row.ID, UserID: row.UserID, CoachID: row.CoachID, SessionID: row.SessionID,
			Kind: row.Kind, CrewID: row.CrewID,
			Status: row.Status, CreatedAt: row.CreatedAt, LastMessageAt: row.LastMessageAt,
		})
		thread.CounterpartName = row.CounterpartName
		if row.CoachID != nil {
			thread.CounterpartOnline = s.online(ctx, *row.CoachID)
		}
		out = append(out, thread)
	}
	crewRows, err := s.queries.ListCrewThreadsForUser(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("list crew threads: %w", err)
	}
	for _, row := range crewRows {
		thread := threadOf(db.ChatThread{
			ID: row.ID, Kind: row.Kind, CrewID: row.CrewID,
			Status: row.Status, CreatedAt: row.CreatedAt, LastMessageAt: row.LastMessageAt,
		})
		thread.CounterpartName = "crew"
		out = append(out, thread)
	}
	return out, nil
}

// ListForCoach returns a coach's threads, optionally filtered by status, for
// the coach dashboard.
func (s *Service) ListForCoach(ctx context.Context, coachID uuid.UUID, status *string) ([]Thread, error) {
	rows, err := s.queries.ListThreadsForCoach(ctx, db.ListThreadsForCoachParams{CoachID: &coachID, Status: status})
	if err != nil {
		return nil, fmt.Errorf("list coach threads: %w", err)
	}
	out := make([]Thread, 0, len(rows))
	for _, row := range rows {
		thread := threadOf(db.ChatThread{
			ID: row.ID, UserID: row.UserID, CoachID: row.CoachID, SessionID: row.SessionID,
			Kind: row.Kind, CrewID: row.CrewID,
			Status: row.Status, CreatedAt: row.CreatedAt, LastMessageAt: row.LastMessageAt,
		})
		thread.CounterpartName = row.CounterpartName
		if row.UserID != nil {
			thread.CounterpartOnline = s.online(ctx, *row.UserID)
		}
		out = append(out, thread)
	}
	return out, nil
}

// online reports presence, treating a Redis failure as offline so a listing
// still succeeds without it.
func (s *Service) online(ctx context.Context, userID uuid.UUID) bool {
	online, err := s.hub.IsOnline(ctx, userID)
	return err == nil && online
}

// Thread loads a thread the caller may access: DM threads need the caller to
// be one of the pair; crew threads need active membership in the crew.
func (s *Service) Thread(ctx context.Context, threadID, actorID uuid.UUID) (db.ChatThread, error) {
	thread, err := s.queries.GetChatThread(ctx, threadID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return db.ChatThread{}, ErrNotFound
		}
		return db.ChatThread{}, fmt.Errorf("get thread: %w", err)
	}
	if thread.Kind == "crew" {
		if thread.CrewID == nil {
			return db.ChatThread{}, ErrForbidden
		}
		member, err := s.queries.IsActiveCrewMember(ctx, db.IsActiveCrewMemberParams{CrewID: *thread.CrewID, UserID: actorID})
		if err != nil {
			return db.ChatThread{}, fmt.Errorf("check crew membership: %w", err)
		}
		if !member {
			return db.ChatThread{}, ErrForbidden
		}
		return thread, nil
	}
	if (thread.UserID == nil || *thread.UserID != actorID) && (thread.CoachID == nil || *thread.CoachID != actorID) {
		return db.ChatThread{}, ErrForbidden
	}
	return thread, nil
}

// activeThread is Thread plus the requirement that the conversation is still open.
func (s *Service) activeThread(ctx context.Context, threadID, actorID uuid.UUID) (db.ChatThread, error) {
	thread, err := s.Thread(ctx, threadID, actorID)
	if err != nil {
		return db.ChatThread{}, err
	}
	if thread.Status != "active" {
		return db.ChatThread{}, ErrClosed
	}
	return thread, nil
}

// History returns a page of the transcript. Closed threads stay readable.
func (s *Service) History(ctx context.Context, threadID, actorID uuid.UUID, limit, offset int32) ([]Message, error) {
	if _, err := s.Thread(ctx, threadID, actorID); err != nil {
		return nil, err
	}
	rows, err := s.queries.ListChatMessages(ctx, db.ListChatMessagesParams{ThreadID: threadID, Limit: limit, Offset: offset})
	if err != nil {
		return nil, fmt.Errorf("list messages: %w", err)
	}
	return messageViews(rows), nil
}

// ResumeHistory returns the messages newer than the client's cursor, for a
// socket joining with ?since=<message id>. A since id that does not resolve to
// a message in this thread — unknown, deleted, or another thread's — falls
// back to the newest page, the same snapshot a cursorless join gets.
func (s *Service) ResumeHistory(ctx context.Context, threadID, actorID, sinceID uuid.UUID, limit int32) ([]Message, error) {
	if _, err := s.Thread(ctx, threadID, actorID); err != nil {
		return nil, err
	}
	if since, err := s.queries.GetChatMessage(ctx, sinceID); err == nil && since.ThreadID == threadID {
		rows, err := s.queries.ListChatMessagesAfter(ctx, db.ListChatMessagesAfterParams{
			ThreadID:  threadID,
			CreatedAt: since.CreatedAt,
			ID:        since.ID,
			Limit:     limit,
		})
		if err != nil {
			return nil, fmt.Errorf("list messages after cursor: %w", err)
		}
		return messageViews(rows), nil
	}
	rows, err := s.queries.ListChatMessages(ctx, db.ListChatMessagesParams{ThreadID: threadID, Limit: limit})
	if err != nil {
		return nil, fmt.Errorf("list messages: %w", err)
	}
	return messageViews(rows), nil
}

func messageViews(rows []db.ChatMessage) []Message {
	out := make([]Message, 0, len(rows))
	for _, row := range rows {
		out = append(out, Message{
			ID:        row.ID.String(),
			ThreadID:  row.ThreadID.String(),
			SenderID:  row.SenderID.String(),
			Body:      row.Body,
			CreatedAt: row.CreatedAt.UTC().Format(time.RFC3339),
		})
	}
	return out
}

// Send persists a message and broadcasts it to the thread. clientID, when
// non-empty, is carried on the broadcast unchanged so the sending client can
// match the echo to its own pending message; it is never stored.
func (s *Service) Send(ctx context.Context, threadID, senderID uuid.UUID, body, clientID string) (Message, error) {
	body = strings.TrimSpace(body)
	if body == "" {
		return Message{}, fmt.Errorf("%w: message body is empty", ErrInvalidInput)
	}
	if len(body) > maxMessageLength {
		return Message{}, fmt.Errorf("%w: message body is too long", ErrInvalidInput)
	}
	if _, err := s.activeThread(ctx, threadID, senderID); err != nil {
		return Message{}, err
	}

	// The insert re-checks the status itself, so a close that lands after the
	// read above still rejects the send instead of storing it.
	row, err := s.queries.CreateChatMessage(ctx, db.CreateChatMessageParams{ThreadID: threadID, SenderID: senderID, Body: body})
	if errors.Is(err, pgx.ErrNoRows) {
		return Message{}, ErrClosed
	}
	if err != nil {
		return Message{}, fmt.Errorf("create message: %w", err)
	}
	if err := s.queries.TouchChatThread(ctx, threadID); err != nil {
		slog.Error("touch chat thread", "error", err, "thread_id", threadID)
	}

	msg := Message{
		ID:        row.ID.String(),
		ThreadID:  row.ThreadID.String(),
		SenderID:  row.SenderID.String(),
		Body:      row.Body,
		CreatedAt: row.CreatedAt.UTC().Format(time.RFC3339),
	}
	if err := s.hub.Publish(ctx, threadID, echoEvent(msg, clientID)); err != nil {
		// The message is durably stored, so reporting failure here would only make
		// senders retry and store duplicates. Peers pick it up from the transcript.
		slog.Error("broadcast chat message", "error", err, "thread_id", threadID, "message_id", msg.ID)
	}
	return msg, nil
}

// echoEvent is the message event broadcast for a freshly stored msg. clientID
// is the sender's own id for the send, echoed so only that client can match
// it; it is empty for REST sends and then omitted from the frame.
func echoEvent(msg Message, clientID string) Event {
	return Event{
		Type:      EventMessage,
		ThreadID:  msg.ThreadID,
		MessageID: msg.ID,
		ClientID:  clientID,
		SenderID:  msg.SenderID,
		Body:      msg.Body,
		CreatedAt: msg.CreatedAt,
	}
}

// Typing broadcasts a typing indicator; it is not persisted.
func (s *Service) Typing(ctx context.Context, threadID, senderID uuid.UUID, typing bool) error {
	if _, err := s.activeThread(ctx, threadID, senderID); err != nil {
		return err
	}
	return s.hub.Publish(ctx, threadID, Event{
		Type:     EventTyping,
		ThreadID: threadID.String(),
		SenderID: senderID.String(),
		Typing:   typing,
	})
}

// Close ends a thread. Either participant may close it, after which Send and
// Typing are rejected but History still works.
func (s *Service) Close(ctx context.Context, threadID, actorID uuid.UUID) (Thread, error) {
	if _, err := s.Thread(ctx, threadID, actorID); err != nil {
		return Thread{}, err
	}
	closed, err := s.queries.CloseChatThread(ctx, threadID)
	if err != nil {
		return Thread{}, fmt.Errorf("close thread: %w", err)
	}
	return threadOf(closed), nil
}

// CrewThread returns the crew's active chat thread, creating it on first
// call (crew activation calls this). The partial unique index makes a racing
// creator reuse the winner's row.
func (s *Service) CrewThread(ctx context.Context, crewID uuid.UUID) (Thread, error) {
	existing, err := s.queries.GetActiveCrewThreadForCrew(ctx, &crewID)
	if err == nil {
		return threadOf(existing), nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return Thread{}, fmt.Errorf("lookup crew thread: %w", err)
	}
	created, err := s.queries.CreateCrewChatThread(ctx, &crewID)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			winner, lookupErr := s.queries.GetActiveCrewThreadForCrew(ctx, &crewID)
			if lookupErr != nil {
				return Thread{}, fmt.Errorf("lookup crew thread after conflict: %w", lookupErr)
			}
			return threadOf(winner), nil
		}
		return Thread{}, fmt.Errorf("create crew thread: %w", err)
	}
	return threadOf(created), nil
}
