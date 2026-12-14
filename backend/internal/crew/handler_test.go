package crew

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/danielliu30/dating-coach/backend/internal/store/db"

	"github.com/danielliu30/dating-coach/backend/internal/auth"
)

func serve(t *testing.T, store *stubStore, method, target, body string, withPrincipal bool) *httptest.ResponseRecorder {
	t.Helper()
	h := NewHandler(NewService(store))
	r := chi.NewRouter()
	r.Mount("/crew", h.Routes())

	var req *http.Request
	if body != "" {
		req = httptest.NewRequest(method, target, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
	} else {
		req = httptest.NewRequest(method, target, nil)
	}
	if withPrincipal {
		req = req.WithContext(auth.WithPrincipal(req.Context(), auth.Principal{UserID: uuid.New()}))
	}
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec
}

func TestMeRequiresPrincipal(t *testing.T) {
	rec := serve(t, &stubStore{}, http.MethodGet, "/crew/me", "", false)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}

func TestMeReturnsPayload(t *testing.T) {
	rec := serve(t, &stubStore{}, http.MethodGet, "/crew/me", "", true)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"crews"`) || !strings.Contains(rec.Body.String(), `"pending_invites"`) {
		t.Fatalf("body = %s", rec.Body.String())
	}
}

func TestMembersBadUUIDIs400(t *testing.T) {
	rec := serve(t, &stubStore{}, http.MethodGet, "/crew/not-a-uuid/members", "", true)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
}

func TestMembersNonMemberIs404(t *testing.T) {
	rec := serve(t, &stubStore{memberErr: pgx.ErrNoRows}, http.MethodGet, "/crew/"+uuid.NewString()+"/members", "", true)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}

func TestRespondMapsErrors(t *testing.T) {
	crewID := uuid.NewString()
	rec := serve(t, &stubStore{respondErr: pgx.ErrNoRows}, http.MethodPost,
		"/crew/invites/"+crewID+"/respond", `{"accept": true}`, true)
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409", rec.Code)
	}
}

func TestRespondAcceptReturnsActive(t *testing.T) {
	crewID := uuid.NewString()
	rec := serve(t, &stubStore{}, http.MethodPost,
		"/crew/invites/"+crewID+"/respond", `{"accept": true}`, true)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"active"`) {
		t.Fatalf("status = %d body %s", rec.Code, rec.Body.String())
	}
}

func TestLeaveWithoutCrewIs404(t *testing.T) {
	rec := serve(t, &stubStore{}, http.MethodPost, "/crew/leave", "", true)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}

func TestReportCreatesAndPauses(t *testing.T) {
	crewID := uuid.New()
	store := &stubStore{
		membership: db.CrewMember{CrewID: crewID, UserID: uuid.New(), Status: "active"},
		crew:       db.Crew{ID: crewID, Status: "active"},
	}
	rec := serve(t, store, http.MethodPost, "/crew/"+crewID.String()+"/report", `{"reason":"felt unsafe"}`, true)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d body %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"paused"`) {
		t.Fatalf("body = %s", rec.Body.String())
	}
}

func TestAdminResolveBadResolutionIs400(t *testing.T) {
	h := NewHandler(NewService(&stubStore{}))
	r := chi.NewRouter()
	r.Mount("/admin/crew-reports", h.AdminRoutes())
	req := httptest.NewRequest(http.MethodPost, "/admin/crew-reports/"+uuid.NewString()+"/resolve",
		strings.NewReader(`{"resolution":"bogus"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
}
