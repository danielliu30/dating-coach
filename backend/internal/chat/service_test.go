package chat

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"reflect"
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

// insertUser creates a user with the given role and registers its removal,
// which cascades to coach profiles and threads.
func insertUser(t *testing.T, pool *pgxpool.Pool, role string) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := pool.QueryRow(context.Background(),
		`INSERT INTO users (email, password_hash, display_name, role) VALUES ($1, 'hash', $2, $3) RETURNING id`,
		uuid.NewString()+"@example.test", role, role).Scan(&id); err != nil {
		t.Fatalf("insert %s: %v", role, err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), "DELETE FROM users WHERE id = $1", id)
	})
	return id
}

func TestStartThreadRequiresApprovedCoach(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	svc := NewService(db.New(pool), nil)
	client, coach := insertUser(t, pool, "user"), insertUser(t, pool, "coach")

	// A coach account with no profile row is unavailable too.
	if _, err := svc.StartThread(ctx, client, coach, nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("thread with profile-less coach: err = %v, want ErrNotFound", err)
	}

	if _, err := pool.Exec(ctx, `INSERT INTO coaches (user_id) VALUES ($1)`, coach); err != nil {
		t.Fatalf("insert coach: %v", err)
	}
	for _, status := range []string{"pending", "rejected"} {
		if _, err := pool.Exec(ctx, `UPDATE coaches SET approval_status = $2 WHERE user_id = $1`, coach, status); err != nil {
			t.Fatal(err)
		}
		if _, err := svc.StartThread(ctx, client, coach, nil); !errors.Is(err, ErrNotFound) {
			t.Fatalf("thread with %s coach: err = %v, want ErrNotFound", status, err)
		}
	}

	if _, err := pool.Exec(ctx, `UPDATE coaches SET approval_status = 'approved' WHERE user_id = $1`, coach); err != nil {
		t.Fatal(err)
	}
	thread, err := svc.StartThread(ctx, client, coach, nil)
	if err != nil {
		t.Fatalf("thread with approved coach: %v", err)
	}
	// An existing thread stays reachable even if the coach is later un-approved.
	if _, err := pool.Exec(ctx, `UPDATE coaches SET approval_status = 'rejected' WHERE user_id = $1`, coach); err != nil {
		t.Fatal(err)
	}
	again, err := svc.StartThread(ctx, client, coach, nil)
	if err != nil || again.ID != thread.ID {
		t.Fatalf("re-open existing thread = %+v, %v; want %s", again, err, thread.ID)
	}
}

func TestStartThreadRejectsSelfAndForeignSession(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	svc := NewService(db.New(pool), nil)
	client := insertUser(t, pool, "user")
	coach := insertUser(t, pool, "coach")
	otherClient := insertUser(t, pool, "user")
	if _, err := pool.Exec(ctx, `INSERT INTO coaches (user_id, approval_status) VALUES ($1, 'approved')`, coach); err != nil {
		t.Fatalf("insert coach: %v", err)
	}

	// A coach cannot open a thread with themselves, approved profile or not.
	if _, err := svc.StartThread(ctx, coach, coach, nil); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("self thread: err = %v, want ErrInvalidInput", err)
	}

	insertSession := func(userID uuid.UUID, hoursAhead int) uuid.UUID {
		t.Helper()
		var id uuid.UUID
		if err := pool.QueryRow(ctx,
			`INSERT INTO coaching_sessions (user_id, coach_id, scheduled_time)
			 VALUES ($1, $2, now() + make_interval(hours => $3)) RETURNING id`, userID, coach, hoursAhead,
		).Scan(&id); err != nil {
			t.Fatalf("insert session: %v", err)
		}
		return id
	}

	// A session between a different client and this coach cannot be attached.
	foreign := insertSession(otherClient, 48)
	if _, err := svc.StartThread(ctx, client, coach, &foreign); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("foreign session: err = %v, want ErrInvalidInput", err)
	}

	// The caller's own session with this coach links normally.
	own := insertSession(client, 72)
	thread, err := svc.StartThread(ctx, client, coach, &own)
	if err != nil {
		t.Fatalf("thread with own session: %v", err)
	}
	if thread.SessionID != own.String() {
		t.Fatalf("thread.SessionID = %q, want %q", thread.SessionID, own)
	}
}

// staggerMessages rewrites created_at so resume ordering is deterministic
// regardless of how fast the sends landed.
func staggerMessages(t *testing.T, f closedThreadFixture, ids []string) {
	t.Helper()
	ctx := context.Background()
	for i, id := range ids {
		if _, err := f.pool.Exec(ctx,
			`UPDATE chat_messages SET created_at = now() - make_interval(secs => $2) WHERE id = $1`,
			id, len(ids)-i); err != nil {
			t.Fatalf("stagger message %s: %v", id, err)
		}
	}
}

func sendBodies(t *testing.T, f closedThreadFixture, bodies ...string) []string {
	t.Helper()
	ids := make([]string, 0, len(bodies))
	for _, body := range bodies {
		msg, err := f.svc.Send(context.Background(), f.threadID, f.client, body, "")
		if err != nil {
			t.Fatalf("send %q: %v", body, err)
		}
		ids = append(ids, msg.ID)
	}
	return ids
}

func TestResumeHistoryReturnsOnlyMessagesAfterCursor(t *testing.T) {
	f := newClosedThreadFixture(t)
	ids := sendBodies(t, f, "one", "two", "three")
	staggerMessages(t, f, ids)

	sinceID := uuid.MustParse(ids[0])
	got, err := f.svc.ResumeHistory(context.Background(), f.threadID, f.client, sinceID, 50)
	if err != nil {
		t.Fatalf("ResumeHistory: %v", err)
	}
	// Newest first, like the join snapshot: "three" then "two", never "one".
	if len(got) != 2 || got[0].Body != "three" || got[1].Body != "two" {
		t.Fatalf("resume = %+v, want [three two]", got)
	}
}

func TestResumeHistoryCursorAtNewestReturnsEmpty(t *testing.T) {
	f := newClosedThreadFixture(t)
	ids := sendBodies(t, f, "one", "two")
	staggerMessages(t, f, ids)

	got, err := f.svc.ResumeHistory(context.Background(), f.threadID, f.client, uuid.MustParse(ids[1]), 50)
	if err != nil {
		t.Fatalf("ResumeHistory: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("resume after newest = %+v, want empty", got)
	}
}

func TestResumeHistoryFallsBackForUnusableCursor(t *testing.T) {
	f := newClosedThreadFixture(t)
	ids := sendBodies(t, f, "one", "two", "three")
	staggerMessages(t, f, ids)

	// An unknown id and another thread's message both degrade to the snapshot.
	other := newClosedThreadFixture(t)
	otherIDs := sendBodies(t, other, "foreign")

	for name, since := range map[string]uuid.UUID{
		"unknown": uuid.New(),
		"foreign": uuid.MustParse(otherIDs[0]),
	} {
		got, err := f.svc.ResumeHistory(context.Background(), f.threadID, f.client, since, 50)
		if err != nil {
			t.Fatalf("%s cursor: %v", name, err)
		}
		if len(got) != 3 {
			t.Fatalf("%s cursor resume = %d messages, want the 3-message snapshot", name, len(got))
		}
	}
}

func TestResumeHistoryRequiresThreadAccess(t *testing.T) {
	f := newClosedThreadFixture(t)
	ids := sendBodies(t, f, "one")
	staggerMessages(t, f, ids)

	stranger := insertUser(t, f.pool, "user")
	if _, err := f.svc.ResumeHistory(context.Background(), f.threadID, stranger, uuid.MustParse(ids[0]), 50); err == nil {
		t.Fatal("ResumeHistory for a non-member succeeded")
	}
}

func TestEchoEventCarriesClientID(t *testing.T) {
	msg := Message{ID: "m1", ThreadID: "t1", SenderID: "u1", Body: "hi", CreatedAt: "2030-01-01T00:00:00Z"}

	got := echoEvent(msg, "c1")
	want := Event{Type: EventMessage, ThreadID: "t1", MessageID: "m1", ClientID: "c1", SenderID: "u1", Body: "hi", CreatedAt: "2030-01-01T00:00:00Z"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("echoEvent = %+v, want %+v", got, want)
	}

	// REST sends have no client id and must not put an empty one on the wire.
	raw, err := json.Marshal(echoEvent(msg, ""))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "client_id") {
		t.Fatalf("echo without client id serialised %s", raw)
	}
}
