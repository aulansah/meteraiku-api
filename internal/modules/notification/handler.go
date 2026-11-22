package notification

import (
	"encoding/json"
	"net/http"

	"github.com/go-chi/chi/v5"

	"meteraiku-backend/internal/apierror"
	"meteraiku-backend/internal/middleware"
)

type Handler struct {
	repo *Repository
}

func NewHandler(repo *Repository) *Handler {
	return &Handler{repo: repo}
}

func RegisterRoutes(r chi.Router, h *Handler) {
	r.Route("/notifications", func(r chi.Router) {
		r.Get("/", h.list) // FR-030
		r.Patch("/read-all", h.markAllRead)
	})
}

// GET /api/v1/notifications — kontrak Phase 7.10
func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	userID := middleware.GetUserID(r.Context())
	correlationID := middleware.GetCorrelationID(r.Context())

	notifs, unreadCount, err := h.repo.List(r.Context(), userID, 50)
	if err != nil {
		apierror.Write(w, http.StatusInternalServerError, apierror.CodeInternal, "Gagal memuat notifikasi", correlationID, true)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(map[string]any{
		"data": notifs,
		"meta": map[string]any{"unread_count": unreadCount},
	})
}

// PATCH /api/v1/notifications/read-all
func (h *Handler) markAllRead(w http.ResponseWriter, r *http.Request) {
	userID := middleware.GetUserID(r.Context())
	correlationID := middleware.GetCorrelationID(r.Context())

	count, err := h.repo.MarkAllRead(r.Context(), userID)
	if err != nil {
		apierror.Write(w, http.StatusInternalServerError, apierror.CodeInternal, "Gagal memperbarui notifikasi", correlationID, true)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"marked_count": count}})
}
