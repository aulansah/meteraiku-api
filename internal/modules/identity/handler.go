package identity

import (
	"encoding/json"
	"errors"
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

const maxImageSize = 5 << 20 // 5 MB per foto

// readImage membaca satu foto dan memastikan isinya JPEG/PNG (bukan dari ekstensi).
func readImage(r *http.Request, field string) (Image, string) {
	f, _, err := r.FormFile(field)
	if err != nil {
		return Image{}, "wajib disertakan"
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxImageSize+1))
	if err != nil {
		return Image{}, "gagal dibaca"
	}
	if len(data) > maxImageSize {
		return Image{}, "melebihi 5 MB"
	}
	ct := http.DetectContentType(data)
	if ct != "image/jpeg" && ct != "image/png" {
		return Image{}, "harus berformat JPEG atau PNG"
	}
	return Image{Data: data, ContentType: ct}, ""
}

// POST /api/v1/identity/verify (multipart: ktp_image, selfie_image) — Phase 5/7
func (h *Handler) submit(w http.ResponseWriter, r *http.Request) {
	userID := middleware.GetUserID(r.Context())
	cid := middleware.GetCorrelationID(r.Context())

	r.Body = http.MaxBytesReader(w, r.Body, 2*maxImageSize+(1<<20))
	if err := r.ParseMultipartForm(2 * maxImageSize); err != nil {
		apierror.Write(w, http.StatusRequestEntityTooLarge, "FILE_TOO_LARGE", "Ukuran foto melebihi batas", cid, false)
		return
	}
	ktp, problem := readImage(r, "ktp_image")
	if problem != "" {
		apierror.Write(w, http.StatusBadRequest, apierror.CodeValidation, "Foto KTP "+problem, cid, false)
		return
	}
	selfie, problem := readImage(r, "selfie_image")
	if problem != "" {
		apierror.Write(w, http.StatusBadRequest, apierror.CodeValidation, "Foto selfie "+problem, cid, false)
		return
	}

	verificationID, status, err := h.repo.Submit(r.Context(), userID, ktp, selfie)
	switch {
	case errors.Is(err, ErrAlreadyVerified):
		apierror.Write(w, http.StatusConflict, "ALREADY_VERIFIED", "Identitas Anda sudah terverifikasi", cid, false)
	case errors.Is(err, ErrReviewPending):
		apierror.Write(w, http.StatusConflict, "REVIEW_PENDING", "Pengajuan sebelumnya masih ditinjau", cid, false)
	case errors.Is(err, ErrNotAllowed):
		apierror.Write(w, http.StatusForbidden, apierror.CodeForbidden, "Akun ini belum dapat mengajukan verifikasi identitas", cid, false)
	case err != nil:
		apierror.Write(w, http.StatusServiceUnavailable, apierror.CodeProviderUnavailable, "Gagal mengirim verifikasi, silakan coba lagi", cid, true)
	default:
		writeData(w, http.StatusCreated, map[string]any{"verification_id": verificationID, "status": status})
	}
}

// GET /api/v1/identity/status
func (h *Handler) status(w http.ResponseWriter, r *http.Request) {
	st, err := h.repo.GetStatus(r.Context(), middleware.GetUserID(r.Context()))
	if err != nil {
		apierror.Write(w, http.StatusInternalServerError, apierror.CodeInternal, "Gagal memuat status", middleware.GetCorrelationID(r.Context()), true)
		return
	}
	writeData(w, http.StatusOK, st)
}

func writeData(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]any{"data": data})
}
