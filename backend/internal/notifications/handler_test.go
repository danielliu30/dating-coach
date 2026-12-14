package notifications

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/danielliu30/dating-coach/backend/internal/auth"
	"github.com/danielliu30/dating-coach/backend/internal/store/db"
)

type stubStore struct {
	rows []db.ListNotificationsForUserRow
	args []db.ListNotificationsForUserParams
	err  error
}

func (s *stubStore) ListNotificationsForUser(_ context.Context, arg db.ListNotificationsForUserParams) ([]db.ListNotificationsForUserRow, error) {
	s.args = append(s.args, arg)
	return s.rows, s.err
}

func testRouter(t *testing.T, store Store, userID uuid.UUID) http.Handler {
	t.Helper()
	issuer := auth.NewTokenIssuer("test-secret")
	token, _, err := issuer.Issue(userID, "u@example.com", auth.RoleUser, auth.ScopeSession, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	h := NewHandler(store)
	r := chi.NewRouter()
	r.Use(auth.Middleware(issuer, nil, nil))
	r.Mount("/api/v1/notifications", h.Routes())
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		req.Header.Set("Authorization", "Bearer "+token)
		r.ServeHTTP(w, req)
	})
}

func TestListReturnsFeedNewestFirst(t *testing.T) {
	userID := uuid.New()
	store := &stubStore{rows: []db.ListNotificationsForUserRow{
		{ID: uuid.New(), Kind: "crew_checkin", Payload: json.RawMessage(`{"crew_id":"c1","prompt":"hi"}`), CreatedAt: time.Now()},
		{ID: uuid.New(), Kind: "analysis_ready", Payload: json.RawMessage(`{"analysis_id":"a1"}`), CreatedAt: time.Now().Add(-time.Hour)},
	}}
	r := testRouter(t, store, userID)

	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/notifications/", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body)
	}
	var body struct {
		Notifications []Item `json:"notifications"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Notifications) != 2 || body.Notifications[0].Kind != "crew_checkin" {
		t.Fatalf("notifications = %+v", body.Notifications)
	}
	if store.args[0].UserID != userID || store.args[0].RowLimit != defaultLimit {
		t.Fatalf("query args = %+v", store.args[0])
	}
}

func TestListHonorsAndCapsLimit(t *testing.T) {
	store := &stubStore{}
	r := testRouter(t, store, uuid.New())

	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/notifications/?limit=10", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if store.args[0].RowLimit != 10 {
		t.Fatalf("limit = %d, want 10", store.args[0].RowLimit)
	}

	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/notifications/?limit=500", nil))
	if store.args[1].RowLimit != maxLimit {
		t.Fatalf("limit = %d, want capped %d", store.args[1].RowLimit, maxLimit)
	}

	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/notifications/?limit=abc", nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad limit status = %d, want 400", rec.Code)
	}
}

func TestListRequiresAuth(t *testing.T) {
	store := &stubStore{}
	h := NewHandler(store)
	r := chi.NewRouter()
	r.Mount("/api/v1/notifications", h.Routes())
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/notifications/", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}
