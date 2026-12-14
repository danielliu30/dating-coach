// Package notifications serves the caller's durable notification feed -
// the rows written by analysis completion, crew invites and crew check-ins.
package notifications

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/danielliu30/dating-coach/backend/internal/auth"
	"github.com/danielliu30/dating-coach/backend/internal/httpx"
	"github.com/danielliu30/dating-coach/backend/internal/store/db"
)

const (
	defaultLimit = 50
	maxLimit     = 100
)

// Store is the read seam the feed needs; *db.Queries satisfies it.
type Store interface {
	ListNotificationsForUser(ctx context.Context, arg db.ListNotificationsForUserParams) ([]db.ListNotificationsForUserRow, error)
}

// Item is one feed entry; Payload stays raw so each kind's shape is owned by
// whoever wrote it, not by this endpoint.
type Item struct {
	ID        string          `json:"id"`
	Kind      string          `json:"kind"`
	Payload   json.RawMessage `json:"payload"`
	SentAt    *time.Time      `json:"sent_at"`
	CreatedAt time.Time       `json:"created_at"`
}

// Handler serves GET /notifications inside the authenticated group.
type Handler struct {
	store Store
}

func NewHandler(store Store) *Handler {
	return &Handler{store: store}
}

func (h *Handler) Routes() http.Handler {
	r := chi.NewRouter()
	r.Get("/", h.list)
	return r
}

func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	principal, ok := auth.PrincipalFrom(r.Context())
	if !ok {
		httpx.Error(w, http.StatusUnauthorized, "unauthenticated")
		return
	}
	limit := int32(defaultLimit)
	if raw := r.URL.Query().Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n <= 0 {
			httpx.Error(w, http.StatusBadRequest, "limit must be a positive integer")
			return
		}
		if n > maxLimit {
			n = maxLimit
		}
		limit = int32(n)
	}
	rows, err := h.store.ListNotificationsForUser(r.Context(), db.ListNotificationsForUserParams{
		UserID: principal.UserID, RowLimit: limit,
	})
	if err != nil {
		httpx.Error(w, http.StatusInternalServerError, "list notifications")
		return
	}
	items := make([]Item, 0, len(rows))
	for _, row := range rows {
		items = append(items, Item{
			ID:        row.ID.String(),
			Kind:      row.Kind,
			Payload:   row.Payload,
			SentAt:    row.SentAt,
			CreatedAt: row.CreatedAt,
		})
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"notifications": items})
}
