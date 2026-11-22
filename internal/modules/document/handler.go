package document

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"meteraiku-backend/internal/apierror"
	"meteraiku-backend/internal/middleware"
	"meteraiku-backend/internal/providers"
)

const (
	maxUploadSize = 10 << 20 // 10 MB — [OPEN QUESTION] nilai final belum ditentukan (VAL-007)
	maxPages      = 200      // [OPEN QUESTION] VAL-008
)

type Handler struct {
	repo *Repository
}

func NewHandler(repo *Repository) *Handler {
	return &Handler{repo: repo}
}

func RegisterRoutes(r chi.Router, h *Handler) {
	r.Post("/documents", h.upload)              // FR-019
	r.Get("/documents", h.list)                 // FR-023
	r.Get("/documents/{id}", h.get)             // FR-022
	r.Get("/documents/{id}/preview", h.preview) // FR-021
	r.Get("/documents/{id}/file", h.file)       // FR-024 (unduh; ?variant=stamped|original)
}

// POST /api/v1/documents (multipart/form-data, field "file") — kontrak Phase 7.8
func (h *Handler) upload(w http.ResponseWriter, r *http.Request) {
	userID := middleware.GetUserID(r.Context())
	cid := middleware.GetCorrelationID(r.Context())

	r.Body = http.MaxBytesReader(w, r.Body, maxUploadSize+(1<<20)) // + ruang untuk amplop multipart
	if err := r.ParseMultipartForm(maxUploadSize); err != nil {
		apierror.Write(w, http.StatusRequestEntityTooLarge, "FILE_TOO_LARGE", "Ukuran file melebihi batas 10 MB", cid, false)
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		apierror.Write(w, http.StatusBadRequest, apierror.CodeValidation, "File tidak ditemukan di request", cid, false)
		return
	}
	defer file.Close()

	data, err := io.ReadAll(io.LimitReader(file, maxUploadSize+1))
	if err != nil {
		apierror.Write(w, http.StatusInternalServerError, apierror.CodeInternal, "Gagal membaca file", cid, true)
		return
	}
	if len(data) > maxUploadSize {
		apierror.Write(w, http.StatusRequestEntityTooLarge, "FILE_TOO_LARGE", "Ukuran file melebihi batas 10 MB", cid, false)
		return
	}
	// Validasi tipe dari ISI file, bukan ekstensi (Phase 6.26).
	if !bytes.HasPrefix(data, []byte("%PDF-")) {
		apierror.Write(w, http.StatusUnsupportedMediaType, "UNSUPPORTED_FORMAT", "Hanya file PDF yang didukung", cid, false)
		return
	}
	pageCount := providers.CountPages(data)
	if pageCount < 1 {
		apierror.Write(w, http.StatusUnprocessableEntity, "CORRUPT_PDF", "PDF rusak atau terkunci sehingga tidak dapat dibaca", cid, false)
		return
	}
	if pageCount > maxPages {
		apierror.Write(w, http.StatusUnprocessableEntity, "TOO_MANY_PAGES", "Jumlah halaman melebihi batas "+strconv.Itoa(maxPages), cid, false)
		return
	}

	doc, err := h.repo.Upload(r.Context(), userID, cleanFileName(header.Filename), data, pageCount)
	if err != nil {
		apierror.Write(w, http.StatusServiceUnavailable, apierror.CodeProviderUnavailable, "Penyimpanan sedang tidak dapat diakses, coba lagi", cid, true)
		return
	}
	writeData(w, http.StatusCreated, doc)
}

// cleanFileName membuang path & karakter kontrol; nama hanya untuk tampilan.
func cleanFileName(name string) string {
	name = filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	name = strings.Map(func(r rune) rune {
		if r < 32 || r == '"' || r == 127 {
			return -1
		}
		return r
	}, name)
	if name == "" || name == "." || name == "/" {
		name = "dokumen.pdf"
	}
	if len(name) > 200 {
		name = name[len(name)-200:]
	}
	return name
}

// GET /api/v1/documents?status=
func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	userID := middleware.GetUserID(r.Context())
	cid := middleware.GetCorrelationID(r.Context())
	status := r.URL.Query().Get("status")
	switch status {
	case "", "uploaded", "validated", "rejected", "ready_for_stamping", "stamping_in_progress", "completed", "failed":
	default:
		apierror.Write(w, http.StatusBadRequest, apierror.CodeValidation, "Filter status tidak dikenal", cid, false)
		return
	}
	docs, err := h.repo.ListByUser(r.Context(), userID, status, 50)
	if err != nil {
		apierror.Write(w, http.StatusInternalServerError, apierror.CodeInternal, "Gagal memuat daftar dokumen", cid, true)
		return
	}
	writeData(w, http.StatusOK, docs)
}

func (h *Handler) notFoundOr500(w http.ResponseWriter, err error, cid string) {
	if errors.Is(err, ErrNotFound) {
		apierror.Write(w, http.StatusNotFound, apierror.CodeNotFound, "Dokumen tidak ditemukan", cid, false)
		return
	}
	apierror.Write(w, http.StatusInternalServerError, apierror.CodeInternal, "Terjadi kesalahan", cid, true)
}

// validID: ID bukan UUID tidak pernah menyentuh database (hindari error 500 dari cast).
func validID(id string) bool { _, err := uuid.Parse(id); return err == nil }

// GET /api/v1/documents/{id}
func (h *Handler) get(w http.ResponseWriter, r *http.Request) {
	cid := middleware.GetCorrelationID(r.Context())
	id := chi.URLParam(r, "id")
	if !validID(id) {
		h.notFoundOr500(w, ErrNotFound, cid)
		return
	}
	doc, err := h.repo.Get(r.Context(), id, middleware.GetUserID(r.Context()))
	if err != nil {
		h.notFoundOr500(w, err, cid)
		return
	}
	writeData(w, http.StatusOK, doc)
}

// GET /api/v1/documents/{id}/preview
func (h *Handler) preview(w http.ResponseWriter, r *http.Request) {
	cid := middleware.GetCorrelationID(r.Context())
	id := chi.URLParam(r, "id")
	if !validID(id) {
		h.notFoundOr500(w, ErrNotFound, cid)
		return
	}
	url, err := h.repo.GetSignedPreviewURL(r.Context(), id, middleware.GetUserID(r.Context()))
	if err != nil {
		h.notFoundOr500(w, err, cid)
		return
	}
	writeData(w, http.StatusOK, map[string]any{"signed_url": url})
}

// GET /api/v1/documents/{id}/file?variant=stamped|original
// Mengalirkan PDF lewat backend (dengan Bearer token), sehingga aplikasi
// tidak perlu menjangkau object storage secara langsung.
func (h *Handler) file(w http.ResponseWriter, r *http.Request) {
	cid := middleware.GetCorrelationID(r.Context())
	id := chi.URLParam(r, "id")
	variant := r.URL.Query().Get("variant")
	if variant == "" {
		variant = "stamped"
	}
	if !validID(id) || (variant != "stamped" && variant != "original") {
		h.notFoundOr500(w, ErrNotFound, cid)
		return
	}
	data, name, err := h.repo.File(r.Context(), id, middleware.GetUserID(r.Context()), variant)
	if err != nil {
		h.notFoundOr500(w, err, cid)
		return
	}
	if variant == "stamped" {
		name = strings.TrimSuffix(name, filepath.Ext(name)) + "-bermeterai.pdf"
	}
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.Header().Set("Cache-Control", "private, no-store")
	w.Write(data)
}

func writeData(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]any{"data": data})
}
