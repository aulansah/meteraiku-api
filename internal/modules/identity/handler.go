package identity

import (
	"encoding/json"
	"io"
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
	r.Route("/identity", func(r chi.Router) {
		r.Post("/verify", h.submit) // FR-009
		r.Get("/status", h.status)  // FR-010
	})
}

// POST /api/v1/identity/verify (multipart: ktp_image, selfie_image) — Phase 5/7
func (h *Handler) submit(w http.ResponseWriter, r *http.Request) {
	userID := middleware.GetUserID(r.Context())
	correlationID := middleware.GetCorrelationID(r.Context())

	if err := r.ParseMultipartForm(10 << 20); err != nil {
		apierror.Write(w, http.StatusBadRequest, apierror.CodeValidation, "Gagal membaca file", correlationID, true)
		return
	}

	ktpFile, _, err := r.FormFile("ktp_image")
	if err != nil {
		apierror.Write(w, http.StatusBadRequest, apierror.CodeValidation, "Foto KTP wajib disertakan", correlationID, true)
		return
	}
	defer ktpFile.Close()

	selfieFile, _, err := r.FormFile("selfie_image")
	if err != nil {
		apierror.Write(w, http.StatusBadRequest, apierror.CodeValidation, "Foto selfie wajib disertakan", correlationID, true)
		return
	}
	defer selfieFile.Close()

	ktpData, err := io.ReadAll(ktpFile)
	if err != nil {
		apierror.Write(w, http.StatusInternalServerError, apierror.CodeInternal, "Gagal membaca foto KTP", correlationID, true)
		return
	}
	selfieData, err := io.ReadAll(selfieFile)
	if err != nil {
		apierror.Write(w, http.StatusInternalServerError, apierror.CodeInternal, "Gagal membaca foto selfie", correlationID, true)
		return
	}

	verificationID, err := h.repo.Submit(r.Context(), userID, ktpData, selfieData)
	if err != nil {
		apierror.Write(w, http.StatusInternalServerError, apierror.CodeInternal, "Gagal mengirim verifikasi", correlationID, true)
		return
	}

	writeData(w, http.StatusCreated, map[string]any{"verification_id": verificationID, "status": "submitted"})
}

// GET /api/v1/identity/status
func (h *Handler) status(w http.ResponseWriter, r *http.Request) {
	userID := middleware.GetUserID(r.Context())
	correlationID := middleware.GetCorrelationID(r.Context())

	status, err := h.repo.GetStatus(r.Context(), userID)
	if err != nil {
		apierror.Write(w, http.StatusInternalServerError, apierror.CodeInternal, "Gagal memuat status", correlationID, true)
		return
	}
	writeData(w, http.StatusOK, map[string]any{"status": status})
}

func writeData(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]any{"data": data})
}
