package stamping

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"regexp"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"meteraiku-backend/internal/apierror"
	"meteraiku-backend/internal/middleware"
	"meteraiku-backend/internal/modules/auth"
	"meteraiku-backend/internal/modules/document"
	"meteraiku-backend/internal/modules/notification"
	"meteraiku-backend/internal/modules/wallet"
	"meteraiku-backend/internal/providers"
)

const stampCostPerUnit = 1 // 1 e-Meterai per stamping request

type Handler struct {
	repo             *Repository
	walletRepo       *wallet.Repository
	authRepo         *auth.Repository
	pinLimiter       *auth.AttemptLimiter
	provider         providers.StampingProvider
	storage          providers.ObjectStorage
	notificationRepo *notification.Repository
	publicBaseURL    string
}

func NewHandler(repo *Repository, walletRepo *wallet.Repository, authRepo *auth.Repository, pinLimiter *auth.AttemptLimiter,
	provider providers.StampingProvider, storage providers.ObjectStorage, notificationRepo *notification.Repository, publicBaseURL string) *Handler {
	return &Handler{repo: repo, walletRepo: walletRepo, authRepo: authRepo, pinLimiter: pinLimiter,
		provider: provider, storage: storage, notificationRepo: notificationRepo, publicBaseURL: publicBaseURL}
}

func RegisterRoutes(r chi.Router, h *Handler) {
	// Path ditulis lengkap agar tidak berebut subrouter dengan modul document.
	r.Post("/documents/{documentID}/stamp-position", h.setPosition) // FR-025
	r.Post("/documents/{documentID}/stamp", h.executeStamp)         // FR-027, FR-028, BRULE-STAMP-02
	r.Get("/documents/{documentID}/stamp-status", h.getStatus)      // FR-029
}

// VerifyURL — alamat yang ditanam di QR.
func (h *Handler) VerifyURL(publicCode string) string { return h.publicBaseURL + "/v/" + publicCode }

// ownedDocument memuat dokumen milik pemanggil atau menulis 404/500.
func (h *Handler) ownedDocument(w http.ResponseWriter, r *http.Request) (DocumentInfo, bool) {
	cid := middleware.GetCorrelationID(r.Context())
	documentID := chi.URLParam(r, "documentID")
	if _, err := uuid.Parse(documentID); err != nil {
		apierror.Write(w, http.StatusNotFound, apierror.CodeNotFound, "Dokumen tidak ditemukan", cid, false)
		return DocumentInfo{}, false
	}
	doc, err := h.repo.GetOwnedDocument(r.Context(), documentID, middleware.GetUserID(r.Context()))
	if errors.Is(err, ErrDocumentNotFound) {
		apierror.Write(w, http.StatusNotFound, apierror.CodeNotFound, "Dokumen tidak ditemukan", cid, false)
		return doc, false
	}
	if err != nil {
		apierror.Write(w, http.StatusInternalServerError, apierror.CodeInternal, "Terjadi kesalahan", cid, true)
		return doc, false
	}
	return doc, true
}

type positionRequest struct {
	PageNumber int     `json:"page_number"`
	X          float64 `json:"x"`
	Y          float64 `json:"y"`
	Width      float64 `json:"width"`
	Height     float64 `json:"height"`
}

// POST /api/v1/documents/{id}/stamp-position — Phase 7.9
func (h *Handler) setPosition(w http.ResponseWriter, r *http.Request) {
	cid := middleware.GetCorrelationID(r.Context())
	doc, ok := h.ownedDocument(w, r)
	if !ok {
		return
	}
	documentID := chi.URLParam(r, "documentID")

	var req positionRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		apierror.Write(w, http.StatusBadRequest, apierror.CodeValidation, "Body tidak valid", cid, false)
		return
	}
	if req.PageNumber < 1 || req.PageNumber > doc.PageCount {
		apierror.Write(w, http.StatusUnprocessableEntity, apierror.CodeValidation, "Halaman tidak ada di dokumen ini", cid, false)
		return
	}
	in01 := func(v float64) bool { return v >= 0 && v <= 1 }
	if !in01(req.X) || !in01(req.Y) || req.Width <= 0 || req.Height <= 0 || req.X+req.Width > 1.0001 || req.Y+req.Height > 1.0001 {
		apierror.Write(w, http.StatusUnprocessableEntity, apierror.CodeValidation, "Posisi stempel berada di luar halaman", cid, false)
		return
	}

	positionID, isValid, err := h.repo.SetPosition(r.Context(), documentID, req.PageNumber, req.X, req.Y, req.Width, req.Height)
	if err != nil {
		apierror.Write(w, http.StatusInternalServerError, apierror.CodeInternal, "Gagal menyimpan posisi", cid, true)
		return
	}
	if !isValid {
		apierror.Write(w, http.StatusUnprocessableEntity, apierror.CodePositionOverlap,
			"Posisi menimpa area tanda tangan, silakan geser ke area lain", cid, false)
		return
	}
	writeData(w, http.StatusOK, map[string]any{"stamp_position_id": positionID, "is_valid": isValid})
}

type stampRequest struct {
	StampPositionID string `json:"stamp_position_id"`
	PIN             string `json:"pin"`
}

var idemKeyRe = regexp.MustCompile(`^[A-Za-z0-9_\-:.]{8,128}$`)

func (h *Handler) resultPayload(sr *StampingRequest) map[string]any {
	out := map[string]any{
		"stamping_request_id": sr.ID,
		"status":              sr.Status,
		"verification_code":   sr.VerificationCode,
		"public_code":         sr.PublicCode,
		"failure_reason":      sr.FailureReason,
	}
	if sr.Status == "success" && sr.PublicCode != nil {
		out["verify_url"] = h.VerifyURL(*sr.PublicCode)
	}
	return out
}

// POST /api/v1/documents/{id}/stamp — endpoint paling sensitif di seluruh
// sistem (Phase 6.17, 7.9). WAJIB header Idempotency-Key (BRULE-STAMP-02).
//
// Urutan dijaga supaya saldo TIDAK PERNAH tertahan: semua validasi yang
// bisa gagal dilakukan SEBELUM reservasi; setelah reservasi, setiap jalur
// gagal melepas saldo lewat MarkFailed.
func (h *Handler) executeStamp(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	userID := middleware.GetUserID(ctx)
	cid := middleware.GetCorrelationID(ctx)
	documentID := chi.URLParam(r, "documentID")

	doc, ok := h.ownedDocument(w, r)
	if !ok {
		return
	}
	idempotencyKey := r.Header.Get("Idempotency-Key")
	if !idemKeyRe.MatchString(idempotencyKey) {
		apierror.Write(w, http.StatusBadRequest, apierror.CodeIdempotencyMissing,
			"Header Idempotency-Key wajib disertakan (8–128 karakter)", cid, false)
		return
	}

	// 1. Idempotency — kunci yang sama mengembalikan hasil ASLI.
	existing, err := h.repo.FindByIdempotencyKey(ctx, idempotencyKey)
	if err != nil {
		apierror.Write(w, http.StatusInternalServerError, apierror.CodeInternal, "Terjadi kesalahan", cid, true)
		return
	}
	if existing != nil {
		if existing.DocumentID != documentID {
			apierror.Write(w, http.StatusConflict, "IDEMPOTENCY_KEY_REUSED", "Idempotency-Key sudah dipakai untuk dokumen lain", cid, false)
			return
		}
		writeData(w, http.StatusOK, h.resultPayload(existing))
		return
	}

	var req stampRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		apierror.Write(w, http.StatusBadRequest, apierror.CodeValidation, "Body tidak valid", cid, false)
		return
	}
	if _, err := uuid.Parse(req.StampPositionID); err != nil {
		apierror.Write(w, http.StatusUnprocessableEntity, apierror.CodeValidation, "Posisi stempel tidak valid untuk dokumen ini", cid, false)
		return
	}

	// 2. Identitas terverifikasi (BR-003).
	verified, err := h.authRepo.IsVerified(ctx, userID)
	if err != nil {
		apierror.Write(w, http.StatusInternalServerError, apierror.CodeInternal, "Terjadi kesalahan", cid, true)
		return
	}
	if !verified {
		apierror.Write(w, http.StatusForbidden, apierror.CodeIdentityNotVerified, "Identitas Anda belum terverifikasi", cid, false)
		return
	}

	// 3. PIN (FR-027) dengan kunci sementara setelah 5 kali salah (BRULE-AUTH-03).
	pinKey := "pin:" + userID
	if h.pinLimiter.Locked(ctx, pinKey) {
		apierror.Write(w, http.StatusLocked, apierror.CodePinLocked, "PIN terkunci karena terlalu banyak percobaan. Coba lagi dalam 15 menit", cid, false)
		return
	}
	if err := h.authRepo.VerifyPIN(ctx, userID, req.PIN); err != nil {
		switch {
		case errors.Is(err, auth.ErrPinIncorrect):
			if h.pinLimiter.Fail(ctx, pinKey) == 0 {
				apierror.Write(w, http.StatusLocked, apierror.CodePinLocked, "PIN terkunci karena terlalu banyak percobaan. Coba lagi dalam 15 menit", cid, false)
				return
			}
			apierror.Write(w, http.StatusBadRequest, apierror.CodePinIncorrect, "PIN yang Anda masukkan salah", cid, true)
		case errors.Is(err, auth.ErrNotVerified):
			apierror.Write(w, http.StatusForbidden, "PIN_NOT_SET", "PIN belum diatur", cid, false)
		default:
			apierror.Write(w, http.StatusInternalServerError, apierror.CodeInternal, "Terjadi kesalahan", cid, true)
		}
		return
	}
	h.pinLimiter.Reset(ctx, pinKey)

	// 4. Posisi harus milik dokumen ini dan sudah lolos validasi.
	position, err := h.repo.GetValidPosition(ctx, req.StampPositionID, documentID)
	if errors.Is(err, ErrPositionInvalid) {
		apierror.Write(w, http.StatusUnprocessableEntity, apierror.CodeValidation, "Posisi stempel tidak valid untuk dokumen ini", cid, false)
		return
	}
	if err != nil {
		apierror.Write(w, http.StatusInternalServerError, apierror.CodeInternal, "Terjadi kesalahan", cid, true)
		return
	}

	// 5. Ambil berkas asli SEBELUM menyentuh saldo.
	original, err := h.storage.Download(ctx, document.BucketOriginal, doc.FileURL)
	if err != nil {
		apierror.Write(w, http.StatusServiceUnavailable, apierror.CodeProviderUnavailable, "Penyimpanan sedang tidak dapat diakses, coba lagi", cid, true)
		return
	}
	publicCode, err := GeneratePublicCode()
	if err != nil {
		apierror.Write(w, http.StatusInternalServerError, apierror.CodeInternal, "Terjadi kesalahan", cid, true)
		return
	}

	// 6. Kunci dokumen + reservasi saldo + buat stamping_request — SATU
	//    transaction (Phase 7.4, 6.19/6.20).
	requestID, err := h.repo.CreateAndReserve(ctx, documentID, req.StampPositionID, idempotencyKey, publicCode,
		func(ctx context.Context, tx pgx.Tx) error {
			return h.walletRepo.Reserve(ctx, tx, userID, stampCostPerUnit, documentID, "stamping")
		})
	if err != nil {
		switch {
		case errors.Is(err, wallet.ErrInsufficientBalance):
			apierror.Write(w, http.StatusPaymentRequired, apierror.CodeInsufficientBalance, "Saldo e-Meterai Anda tidak cukup", cid, false)
		case errors.Is(err, ErrDocumentBusy):
			apierror.Write(w, http.StatusConflict, "DOCUMENT_ALREADY_STAMPED", "Dokumen ini sudah atau sedang dibubuhi", cid, false)
		default:
			// Balapan dua request dengan Idempotency-Key sama: yang kalah
			// mendapat hasil milik pemenang.
			if again, ferr := h.repo.FindByIdempotencyKey(ctx, idempotencyKey); ferr == nil && again != nil {
				writeData(w, http.StatusOK, h.resultPayload(again))
				return
			}
			apierror.Write(w, http.StatusInternalServerError, apierror.CodeInternal, "Gagal memproses permintaan", cid, true)
		}
		return
	}

	// Mulai dari sini saldo sudah direservasi. Pakai context terpisah agar
	// pemutusan koneksi klien tidak meninggalkan saldo tertahan.
	bg := context.WithoutCancel(ctx)
	fail := func(reason, logMsg string, cause error) {
		log.Printf("[stamping] request=%s gagal: %s: %v", requestID, logMsg, cause)
		if mErr := h.repo.MarkFailed(bg, requestID, documentID, reason, func(ctx context.Context, tx pgx.Tx) error {
			return h.walletRepo.Release(ctx, tx, userID, stampCostPerUnit, documentID, "stamping")
		}); mErr != nil {
			// Tidak boleh terjadi; butuh rekonsiliasi manual (Phase 6.31).
			log.Printf("[stamping] KRITIS request=%s: saldo tertahan, MarkFailed gagal: %v", requestID, mErr)
		}
		_ = h.notificationRepo.Create(bg, userID, "stamping", "Pembubuhan gagal", "Saldo Anda telah dikembalikan. Silakan coba lagi.", "document", documentID)
		apierror.Write(w, http.StatusServiceUnavailable, apierror.CodeProviderUnavailable, "Pembubuhan gagal, saldo Anda telah dikembalikan", cid, true)
	}

	// 7. Penyedia membubuhkan stempel.
	out, err := h.provider.Submit(bg, providers.StampInput{
		PDF: original, PageNumber: position.PageNumber, X: position.X, Y: position.Y, Width: position.Width,
		PublicCode: publicCode, VerifyURL: h.VerifyURL(publicCode),
	})
	if err != nil {
		fail("Penyedia layanan e-Meterai tidak dapat memproses dokumen", "provider.Submit", err)
		return
	}
	if !out.IsFinal {
		// Penyedia asinkron: hasil datang lewat webhook (menunggu vendor,
		// [ARCHITECTURE QUESTION Phase 6.42 #11]). Saldo tetap direservasi.
		if err := h.repo.MarkProcessing(bg, requestID, out.ProviderRef); err != nil {
			log.Printf("[stamping] request=%s MarkProcessing: %v", requestID, err)
		}
		writeData(w, http.StatusAccepted, map[string]any{"stamping_request_id": requestID, "status": "processing"})
		return
	}
	if out.Status != "success" || len(out.StampedPDF) == 0 {
		fail("Penyedia layanan e-Meterai menolak permintaan", "status penyedia="+out.Status, nil)
		return
	}

	// 8. Simpan berkas bertanda, lalu finalisasi (saldo terpakai permanen).
	stampedKey := userID + "/" + documentID + "/" + requestID + ".pdf"
	if err := h.storage.Upload(bg, document.BucketStamped, stampedKey, out.StampedPDF, "application/pdf"); err != nil {
		fail("Gagal menyimpan dokumen hasil", "storage.Upload", err)
		return
	}
	err = h.repo.FinalizeSuccess(bg, requestID, documentID, out.ProviderRef, out.VerificationCode, stampedKey, document.SHA256Hex(out.StampedPDF),
		func(ctx context.Context, tx pgx.Tx) error {
			return h.walletRepo.Finalize(ctx, tx, userID, stampCostPerUnit, documentID, "stamping")
		})
	if err != nil {
		fail("Gagal menyelesaikan pembubuhan", "FinalizeSuccess", err)
		return
	}
	// Notifikasi best-effort SETELAH commit (Phase 6.20).
	_ = h.notificationRepo.Create(bg, userID, "stamping", "Dokumen berhasil dibubuhi", doc.FileName+" siap diunduh", "document", documentID)

	writeData(w, http.StatusOK, map[string]any{
		"stamping_request_id": requestID,
		"status":              "success",
		"verification_code":   out.VerificationCode,
		"public_code":         publicCode,
		"verify_url":          h.VerifyURL(publicCode),
	})
}

// GET /api/v1/documents/{id}/stamp-status — kontrak Phase 7.9
func (h *Handler) getStatus(w http.ResponseWriter, r *http.Request) {
	cid := middleware.GetCorrelationID(r.Context())
	if _, ok := h.ownedDocument(w, r); !ok {
		return
	}
	sr, err := h.repo.GetStatus(r.Context(), chi.URLParam(r, "documentID"))
	if err != nil {
		apierror.Write(w, http.StatusInternalServerError, apierror.CodeInternal, "Gagal memuat status", cid, true)
		return
	}
	if sr == nil {
		apierror.Write(w, http.StatusNotFound, apierror.CodeNotFound, "Permintaan stempel tidak ditemukan", cid, false)
		return
	}
	writeData(w, http.StatusOK, h.resultPayload(sr))
}

func writeData(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]any{"data": data})
}
