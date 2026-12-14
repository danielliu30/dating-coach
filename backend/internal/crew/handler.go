package crew

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/danielliu30/dating-coach/backend/internal/auth"
	"github.com/danielliu30/dating-coach/backend/internal/httpx"
)

// Handler serves the crew membership routes; cmd/api mounts Routes under
// /api/v1/crew inside the authenticated group.
type Handler struct {
	svc *Service
}

// NewHandler builds the handler; the service is always concrete because its
// store seam is what tests stub.
func NewHandler(svc *Service) *Handler {
	return &Handler{svc: svc}
}

// Routes returns the crew route tree: read state, answer invites, leave,
// and list members.
func (h *Handler) Routes() http.Handler {
	r := chi.NewRouter()
	r.Get("/me", h.me)
	r.Get("/{crewID}/members", h.members)
	r.Post("/invites/{crewID}/respond", h.respond)
	r.Post("/leave", h.leave)
	r.Post("/{crewID}/report", h.report)
	return r
}

// AdminRoutes mounts the report review queue; cmd/api wraps it in
// auth.RequireAdmin like the coaching admin routes.
func (h *Handler) AdminRoutes() http.Handler {
	r := chi.NewRouter()
	r.Get("/", h.adminListReports)
	r.Post("/{reportID}/resolve", h.adminResolveReport)
	return r
}

func principalUserID(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	principal, ok := auth.PrincipalFrom(r.Context())
	if !ok {
		httpx.Error(w, http.StatusUnauthorized, "unauthenticated")
		return uuid.Nil, false
	}
	return principal.UserID, true
}

func crewIDParam(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	id, err := uuid.Parse(chi.URLParam(r, "crewID"))
	if err != nil {
		httpx.Error(w, http.StatusBadRequest, "crew_id must be a uuid")
		return uuid.Nil, false
	}
	return id, true
}

func writeServiceError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, ErrNoCrew), errors.Is(err, ErrNotMember), errors.Is(err, ErrNotFound):
		httpx.Error(w, http.StatusNotFound, err.Error())
	case errors.Is(err, ErrNotInvited):
		httpx.Error(w, http.StatusConflict, err.Error())
	case errors.Is(err, ErrInvalidInput):
		httpx.Error(w, http.StatusBadRequest, err.Error())
	default:
		slog.Error("crew request failed", "error", err, "path", r.URL.Path)
		httpx.Error(w, http.StatusInternalServerError, "crew request failed")
	}
}

// me serves GET /crew/me.
func (h *Handler) me(w http.ResponseWriter, r *http.Request) {
	userID, ok := principalUserID(w, r)
	if !ok {
		return
	}
	out, err := h.svc.Me(r.Context(), userID)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, out)
}

// members serves GET /crew/{crewID}/members.
func (h *Handler) members(w http.ResponseWriter, r *http.Request) {
	userID, ok := principalUserID(w, r)
	if !ok {
		return
	}
	crewID, ok := crewIDParam(w, r)
	if !ok {
		return
	}
	members, err := h.svc.Members(r.Context(), userID, crewID)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"members": members})
}

// respondInput is the POST /crew/invites/{crewID}/respond body.
type respondInput struct {
	Accept bool `json:"accept"`
}

// respond serves POST /crew/invites/{crewID}/respond.
func (h *Handler) respond(w http.ResponseWriter, r *http.Request) {
	userID, ok := principalUserID(w, r)
	if !ok {
		return
	}
	crewID, ok := crewIDParam(w, r)
	if !ok {
		return
	}
	var in respondInput
	if err := httpx.Decode(r, &in); err != nil {
		httpx.DecodeError(w, err)
		return
	}
	if err := h.svc.Respond(r.Context(), userID, crewID, in.Accept); err != nil {
		writeServiceError(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]string{"status": map[bool]string{true: "active", false: "declined"}[in.Accept]})
}

// leave serves POST /crew/leave.
func (h *Handler) leave(w http.ResponseWriter, r *http.Request) {
	userID, ok := principalUserID(w, r)
	if !ok {
		return
	}
	if err := h.svc.Leave(r.Context(), userID); err != nil {
		writeServiceError(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]string{"status": "left"})
}

// reportInput is the POST /crew/{crewID}/report body.
type reportInput struct {
	Reason    string     `json:"reason"`
	MessageID *uuid.UUID `json:"message_id"`
}

// report serves POST /crew/{crewID}/report.
func (h *Handler) report(w http.ResponseWriter, r *http.Request) {
	userID, ok := principalUserID(w, r)
	if !ok {
		return
	}
	crewID, ok := crewIDParam(w, r)
	if !ok {
		return
	}
	var in reportInput
	if err := httpx.Decode(r, &in); err != nil {
		httpx.DecodeError(w, err)
		return
	}
	view, err := h.svc.Report(r.Context(), userID, crewID, in.Reason, in.MessageID)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusCreated, view)
}

// adminListReports serves GET /admin/crew-reports.
func (h *Handler) adminListReports(w http.ResponseWriter, r *http.Request) {
	status := r.URL.Query().Get("status")
	var statusPtr *string
	if status != "" {
		statusPtr = &status
	}
	limit := int32(httpx.QueryInt(r, "limit", 50, 200))
	reports, err := h.svc.ListReports(r.Context(), statusPtr, limit)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"reports": reports})
}

// resolveInput is the POST /admin/crew-reports/{reportID}/resolve body.
type resolveInput struct {
	Resolution string `json:"resolution"`
}

// adminResolveReport serves POST /admin/crew-reports/{reportID}/resolve.
func (h *Handler) adminResolveReport(w http.ResponseWriter, r *http.Request) {
	reportID, err := uuid.Parse(chi.URLParam(r, "reportID"))
	if err != nil {
		httpx.Error(w, http.StatusBadRequest, "report_id must be a uuid")
		return
	}
	var in resolveInput
	if err := httpx.Decode(r, &in); err != nil {
		httpx.DecodeError(w, err)
		return
	}
	view, err := h.svc.ResolveReport(r.Context(), reportID, in.Resolution)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, view)
}
