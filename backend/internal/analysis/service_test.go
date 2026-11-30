package analysis

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/danielliu30/dating-coach/backend/internal/store/db"
)

// testPool connects to TEST_DATABASE_URL, skipping the test when it is unset.
func testPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	pool, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		t.Fatalf("connect postgres: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// insertConversation creates a user owning one empty conversation; deleting the
// user cascades to the conversation and its training_examples rows.
func insertConversation(t *testing.T, pool *pgxpool.Pool) (userID, conversationID uuid.UUID) {
	t.Helper()
	ctx := context.Background()
	if err := pool.QueryRow(ctx,
		`INSERT INTO users (email, password_hash, display_name) VALUES ($1, 'hash', 'labeller') RETURNING id`,
		uuid.NewString()+"@example.test").Scan(&userID); err != nil {
		t.Fatalf("insert user: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), "DELETE FROM users WHERE id = $1", userID)
	})
	if err := pool.QueryRow(ctx,
		`INSERT INTO conversations (user_id, platform) VALUES ($1, 'hinge') RETURNING id`, userID).Scan(&conversationID); err != nil {
		t.Fatalf("insert conversation: %v", err)
	}
	return userID, conversationID
}

// TestLabelStoresAppOutcomeWithEmptySegments posts the exact body the app's
// "What happened next?" card sends and checks the weak-label row it leaves.
func TestLabelStoresAppOutcomeWithEmptySegments(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	svc := NewService(pool, db.New(pool), nil)

	for _, body := range []string{
		`{"outcome":"ghosted","reply_received":false,"engagement_score":null,"segment_labels":null,"notes":"","consented":true,"label_source":"user"}`,
		`{"outcome":"date_set","reply_received":true,"consented":true}`,
	} {
		userID, conversationID := insertConversation(t, pool)
		var in LabelInput
		if err := json.Unmarshal([]byte(body), &in); err != nil {
			t.Fatalf("decode %s: %v", body, err)
		}
		if _, err := svc.Label(ctx, conversationID, userID, in); err != nil {
			t.Fatalf("Label(%s): %v", body, err)
		}

		var outcome, labelSource, segmentsType string
		var replyReceived, consented bool
		if err := pool.QueryRow(ctx,
			`SELECT outcome, label_source, reply_received, consented, jsonb_typeof(segment_labels)
			 FROM training_examples WHERE conversation_id = $1`, conversationID,
		).Scan(&outcome, &labelSource, &replyReceived, &consented, &segmentsType); err != nil {
			t.Fatalf("read training example: %v", err)
		}
		if outcome != *in.Outcome || replyReceived != *in.ReplyReceived || !consented || labelSource != "user" {
			t.Errorf("row = (%s, %v, %v, %s), want (%s, %v, true, user)",
				outcome, replyReceived, consented, labelSource, *in.Outcome, *in.ReplyReceived)
		}
		if segmentsType != "array" {
			t.Errorf("segment_labels stored as jsonb %s for %s, want array", segmentsType, body)
		}
	}
}

// TestMessagesReturnsStoredTranscriptInOrder covers the view-original read:
// the owner's transcript comes back position-ordered, other users are refused.
func TestMessagesReturnsStoredTranscriptInOrder(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	svc := NewService(pool, db.New(pool), nil)
	userID, conversationID := insertConversation(t, pool)

	for i, body := range []string{"hey", "hi!", "how was your weekend"} {
		if _, err := pool.Exec(ctx,
			`INSERT INTO messages (conversation_id, position, sender, body) VALUES ($1, $2, $3, $4)`,
			conversationID, i, []string{"self", "match", "self"}[i], body); err != nil {
			t.Fatalf("insert message %d: %v", i, err)
		}
	}

	messages, err := svc.Messages(ctx, conversationID, userID)
	if err != nil {
		t.Fatalf("Messages: %v", err)
	}
	if len(messages) != 3 {
		t.Fatalf("Messages returned %d rows, want 3", len(messages))
	}
	for i, want := range []string{"hey", "hi!", "how was your weekend"} {
		if messages[i].Body != want || messages[i].Position != int32(i) {
			t.Errorf("message %d = (%d, %q), want (%d, %q)", i, messages[i].Position, messages[i].Body, i, want)
		}
	}
	if messages[0].Sender != "self" || messages[1].Sender != "match" {
		t.Errorf("senders = %q, %q, want self, match", messages[0].Sender, messages[1].Sender)
	}

	otherUser, _ := insertConversation(t, pool)
	if _, err := svc.Messages(ctx, conversationID, otherUser); !errors.Is(err, ErrForbidden) {
		t.Errorf("Messages(other user) error = %v, want ErrForbidden", err)
	}
	if _, err := svc.Messages(ctx, uuid.New(), userID); !errors.Is(err, ErrNotFound) {
		t.Errorf("Messages(unknown) error = %v, want ErrNotFound", err)
	}
}

func TestSubmitRejectsOversizedTranscript(t *testing.T) {
	// Validation runs before any store access, so a dependency-free Service
	// exercises the hard cap: 38 x maxMessageLength exceeds maxTranscriptLength
	// while staying under the message count and per-message limits.
	s := &Service{}
	msgs := make([]SubmitMessage, 38)
	for i := range msgs {
		msgs[i] = SubmitMessage{Sender: "self", Body: strings.Repeat("x", maxMessageLength)}
	}
	_, err := s.Submit(context.Background(), uuid.New(), SubmitInput{Messages: msgs})
	if !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("Submit() error = %v, want ErrInvalidInput", err)
	}
}
