package admin

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"meteraiku-backend/internal/apierror"
	"meteraiku-backend/internal/middleware"
	"meteraiku-backend/internal/modules/identity"
	"meteraiku-backend/internal/modules/notification"
	"meteraiku-backend/internal/providers"
)

// TokenRevoker membatalkan access token yang masih berlaku milik pengguna.
type TokenRevoker interface {
	RevokeUser(ctx context.Context, userID string) error
	Restore(ctx context.Context, userID string) error
}

type Handler struct {
	repo          *Repository
	storage       providers.ObjectStorage
	notifications *notification.Repository
	revoker       TokenRevoker
}

func NewHandler(repo *Repository, storage providers.ObjectStorage, notifications *notification.Repository, revoker TokenRevoker) *Handler {
	return &Handler{repo: repo, storage: storage, notifications: notifications, revoker: revoker}
}

// RegisterRoutes — dipasang di dalam grup Auth; RequireAdmin menolak non-admin dengan 403.
func RegisterRoutes(r chi.Router, h *Handler) {
	r.Route("/admin", func(r chi.Router) {
		r.Use(h.RequireAdmin)
		r.Get("/stats", h.stats)
		r.Get("/users", h.listUsers)
		r.Post("/users/{id}/suspend", h.suspend)
		r.Post("/users/{id}/activate", h.activate)
		r.Get("/identity-verifications", h.listVerifications)
		r.Get("/identity-verifications/{id}/{image:ktp|selfie}", h.verificationImage)
		r.Post("/identity-verifications/{id}/approve", h.approve)
		r.Post("/identity-verifications/{id}/reject", h.reject)
		r.Get("/orders", h.listOrders)
		r.Get("/stamps", h.listStamps)
	})
}

func (h *Handler) RequireAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ok, err := h.repo.IsAdmin(r.Context(), middleware.GetUserID(r.Context()))
		if err != nil {
			apierror.Write(w, http.StatusInternalServerError, apierror.CodeInternal, "Terjadi kesalahan", middleware.GetCorrelationID(r.Context()), true)
			return
		}
		if !ok {
			apierror.Write(w, http.StatusForbidden, apierror.CodeForbidden, "Halaman ini khusus administrator", middleware.GetCorrelationID(r.Context()), false)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func page(r *http.Request) Page {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	if offset < 0 {
		offset = 0
	}
	return Page{Limit: limit, Offset: offset}
}

// filter mengizinkan hanya nilai yang dikenal; selain itu → 400.
func filter(w http.ResponseWriter, r *http.Request, allowed ...string) (string, bool) {
	v := r.URL.Query().Get("status")
	if v == "" {
		return "", true
	}
	for _, a := range allowed {
		if v == a {
			return v, true
		}
	}
	apierror.Write(w, http.StatusBadRequest, apierror.CodeValidation, "Filter status tidak dikenal", middleware.GetCorrelationID(r.Context()), false)
	return "", false
}

func writeList(w http.ResponseWriter, items any, total int, p Page) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{
		"data": items,
		"meta": map[string]any{"total": total, "limit": p.Limit, "offset": p.Offset},
	})
}

func writeData(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]any{"data": data})
}

func (h *Handler) fail(w http.ResponseWriter, r *http.Request, err error) {
	cid := middleware.GetCorrelationID(r.Context())
	switch {
	case errors.Is(err, ErrNotFound):
		apierror.Write(w, http.StatusNotFound, apierror.CodeNotFound, "Data tidak ditemukan", cid, false)
	case errors.Is(err, ErrInvalidState):
		apierror.Write(w, http.StatusConflict, "INVALID_STATE", "Tindakan tidak dapat dilakukan pada status saat ini", cid, false)
	case errors.Is(err, ErrCannotSuspend):
		apierror.Write(w, http.StatusConflict, "CANNOT_SUSPEND_ADMIN", "Akun administrator tidak dapat ditangguhkan", cid, false)
	default:
		apierror.Write(w, http.StatusInternalServerError, apierror.CodeInternal, "Terjadi kesalahan", cid, true)
	}
}

func idParam(w http.ResponseWriter, r *http.Request) (string, bool) {
	id := chi.URLParam(r, "id")
	if _, err := uuid.Parse(id); err != nil {
		apierror.Write(w, http.StatusNotFound, apierror.CodeNotFound, "Data tidak ditemukan", middleware.GetCorrelationID(r.Context()), false)
		return "", false
	}
	return id, true
}

// GET /api/v1/admin/stats
func (h *Handler) stats(w http.ResponseWriter, r *http.Request) {
	s, err := h.repo.Stats(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	writeData(w, http.StatusOK, s)
}

// GET /api/v1/admin/users?q=&status=&limit=&offset=
func (h *Handler) listUsers(w http.ResponseWriter, r *http.Request) {
	status, ok := filter(w, r, "unverified", "pending_verification", "verified", "rejected", "suspended")
	if !ok {
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	p := page(r)
	users, total, err := h.repo.ListUsers(r.Context(), q, status, p)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	writeList(w, users, total, p)
}

// POST /api/v1/admin/users/{id}/suspend
func (h *Handler) suspend(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(w, r)
	if !ok {
		return
	}
	if err := h.repo.Suspend(r.Context(), id); err != nil {
		h.fail(w, r, err)
		return
	}
	// Refresh token sudah dihapus oleh Suspend; access token yang masih
	// berlaku dicabut di sini agar penangguhan langsung berlaku.
	if h.revoker != nil {
		if err := h.revoker.RevokeUser(r.Context(), id); err != nil {
			h.fail(w, r, err)
			return
		}
	}
	writeData(w, http.StatusOK, map[string]any{"status": "suspended"})
}

// POST /api/v1/admin/users/{id}/activate
func (h *Handler) activate(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(w, r)
	if !ok {
		return
	}
	if err := h.repo.Activate(r.Context(), id); err != nil {
		h.fail(w, r, err)
		return
	}
	if h.revoker != nil {
		if err := h.revoker.Restore(r.Context(), id); err != nil {
			h.fail(w, r, err)
			return
		}
	}
	writeData(w, http.StatusOK, map[string]any{"activated": true})
}

// GET /api/v1/admin/identity-verifications?status=pending|submitted|in_review|approved|rejected
func (h *Handler) listVerifications(w http.ResponseWriter, r *http.Request) {
	status, ok := filter(w, r, "pending", "submitted", "in_review", "approved", "rejected")
	if !ok {
		return
	}
	p := page(r)
	items, total, err := h.repo.ListVerifications(r.Context(), status, p)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	writeList(w, items, total, p)
}

// GET /api/v1/admin/identity-verifications/{id}/ktp|selfie — foto untuk ditinjau.
func (h *Handler) verificationImage(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(w, r)
	if !ok {
		return
	}
	key, err := h.repo.VerificationImageKey(r.Context(), id, chi.URLParam(r, "image"))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	data, err := h.storage.Download(r.Context(), identity.BucketIdentity, key)
	if err != nil {
		apierror.Write(w, http.StatusServiceUnavailable, apierror.CodeProviderUnavailable, "Foto tidak dapat dimuat", middleware.GetCorrelationID(r.Context()), true)
		return
	}
	w.Header().Set("Content-Type", http.DetectContentType(data))
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Write(data)
}

// POST /api/v1/admin/identity-verifications/{id}/approve
func (h *Handler) approve(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(w, r)
	if !ok {
		return
	}
	userID, err := h.repo.Review(r.Context(), id, middleware.GetUserID(r.Context()), true, "")
	if err != nil {
		h.fail(w, r, err)
		return
	}
	_ = h.notifications.Create(r.Context(), userID, "security", "Identitas terverifikasi",
		"Verifikasi identitas Anda telah disetujui. Silakan buat PIN transaksi untuk mulai membubuhkan dokumen.", "identity_verification", id)
	writeData(w, http.StatusOK, map[string]any{"status": "approved"})
}

// POST /api/v1/admin/identity-verifications/{id}/reject {"reason": "..."}
func (h *Handler) reject(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(w, r)
	if !ok {
		return
	}
	var req struct {
		Reason string `json:"reason"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	req.Reason = strings.TrimSpace(req.Reason)
	if n := utf8.RuneCountInString(req.Reason); n < 5 || n > 300 {
		apierror.Write(w, http.StatusBadRequest, apierror.CodeValidation, "Alasan penolakan wajib diisi (5–300 karakter)", middleware.GetCorrelationID(r.Context()), false)
		return
	}
	userID, err := h.repo.Review(r.Context(), id, middleware.GetUserID(r.Context()), false, req.Reason)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	_ = h.notifications.Create(r.Context(), userID, "security", "Verifikasi identitas ditolak",
		"Alasan: "+req.Reason+". Silakan ajukan ulang dengan foto yang sesuai.", "identity_verification", id)
	writeData(w, http.StatusOK, map[string]any{"status": "rejected"})
}

// GET /api/v1/admin/orders?status=
func (h *Handler) listOrders(w http.ResponseWriter, r *http.Request) {
	status, ok := filter(w, r, "created", "pending", "success", "failed", "expired")
	if !ok {
		return
	}
	p := page(r)
	items, total, err := h.repo.ListOrders(r.Context(), status, p)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	writeList(w, items, total, p)
}

// GET /api/v1/admin/stamps?status=
func (h *Handler) listStamps(w http.ResponseWriter, r *http.Request) {
	status, ok := filter(w, r, "submitted", "processing", "success", "failed")
	if !ok {
		return
	}
	p := page(r)
	items, total, err := h.repo.ListStamps(r.Context(), status, p)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	writeList(w, items, total, p)
}
