package payment

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strconv"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"meteraiku-backend/internal/apierror"
	"meteraiku-backend/internal/middleware"
	"meteraiku-backend/internal/modules/notification"
	"meteraiku-backend/internal/providers"
)

type Handler struct {
	repo             *Repository
	processor        providers.PaymentProcessor
	notificationRepo *notification.Repository
	devMode          bool
}

func NewHandler(repo *Repository, processor providers.PaymentProcessor, notificationRepo *notification.Repository, devMode bool) *Handler {
	return &Handler{repo: repo, processor: processor, notificationRepo: notificationRepo, devMode: devMode}
}

func RegisterProtectedRoutes(r chi.Router, h *Handler) {
	r.Route("/orders", func(r chi.Router) {
		r.Post("/", h.createOrder)         // FR-012, FR-015
		r.Post("/{id}/pay", h.pay)         // FR-016
		r.Get("/{id}/status", h.getStatus) // FR-017
		if h.devMode {
			// HANYA ENVIRONMENT=local: menggantikan "pengguna membayar di bank"
			// selama Payment Gateway belum dipilih. Tidak terdaftar di produksi.
			r.Post("/{id}/dev-simulate-payment", h.devSimulate)
		}
	})
}

// RegisterWebhookRoutes — dipanggil penyedia pembayaran (tanpa Bearer token,
// diautentikasi dengan tanda tangan HMAC di header X-Signature).
func RegisterWebhookRoutes(r chi.Router, h *Handler) {
	r.Post("/webhooks/payment-callback", h.webhookCallback)
}

var (
	idemKeyRe = regexp.MustCompile(`^[A-Za-z0-9_\-:.]{8,128}$`)
	methods   = map[string]bool{"virtual_account": true, "qris": true, "ewallet": true}
)

// POST /api/v1/orders — kontrak Phase 7.7
func (h *Handler) createOrder(w http.ResponseWriter, r *http.Request) {
	userID := middleware.GetUserID(r.Context())
	cid := middleware.GetCorrelationID(r.Context())

	idempotencyKey := r.Header.Get("Idempotency-Key")
	if !idemKeyRe.MatchString(idempotencyKey) {
		apierror.Write(w, http.StatusBadRequest, apierror.CodeIdempotencyMissing, "Header Idempotency-Key wajib disertakan (8–128 karakter)", cid, false)
		return
	}
	var req struct {
		Quantity int `json:"quantity"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Quantity <= 0 || req.Quantity > MaxQuantity {
		apierror.Write(w, http.StatusBadRequest, apierror.CodeValidation, "Jumlah e-Meterai harus 1–"+strconv.Itoa(MaxQuantity), cid, false)
		return
	}

	order, wasExisting, err := h.repo.CreateOrder(r.Context(), userID, req.Quantity, idempotencyKey)
	if err != nil {
		apierror.Write(w, http.StatusInternalServerError, apierror.CodeInternal, "Gagal membuat pesanan", cid, true)
		return
	}
	status := http.StatusCreated
	if wasExisting {
		status = http.StatusOK
	}
	writeData(w, status, order)
}

func (h *Handler) orderError(w http.ResponseWriter, err error, cid string) {
	switch {
	case errors.Is(err, ErrOrderNotFound):
		apierror.Write(w, http.StatusNotFound, apierror.CodeNotFound, "Pesanan tidak ditemukan", cid, false)
	case errors.Is(err, ErrOrderNotPayable):
		apierror.Write(w, http.StatusConflict, "ORDER_NOT_PAYABLE", "Pesanan ini sudah selesai, gagal, atau kedaluwarsa", cid, false)
	default:
		apierror.Write(w, http.StatusInternalServerError, apierror.CodeInternal, "Terjadi kesalahan", cid, true)
	}
}

func orderID(r *http.Request) (string, bool) {
	id := chi.URLParam(r, "id")
	_, err := uuid.Parse(id)
	return id, err == nil
}

// POST /api/v1/orders/{id}/pay
func (h *Handler) pay(w http.ResponseWriter, r *http.Request) {
	userID := middleware.GetUserID(r.Context())
	cid := middleware.GetCorrelationID(r.Context())
	id, ok := orderID(r)
	if !ok {
		h.orderError(w, ErrOrderNotFound, cid)
		return
	}
	var req struct {
		PaymentMethod string `json:"payment_method"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || !methods[req.PaymentMethod] {
		apierror.Write(w, http.StatusBadRequest, apierror.CodeValidation, "Metode pembayaran tidak dikenal", cid, false)
		return
	}
	// Kepemilikan + status + nominal diambil dari server, bukan dari klien.
	order, err := h.repo.GetPayable(r.Context(), id, userID)
	if err != nil {
		h.orderError(w, err, cid)
		return
	}
	instruction, providerRef, err := h.processor.CreatePayment(r.Context(), order.ID, int64(order.TotalAmount), req.PaymentMethod)
	if err != nil {
		apierror.Write(w, http.StatusServiceUnavailable, apierror.CodeProviderUnavailable, "Penyedia pembayaran sedang tidak dapat diakses", cid, true)
		return
	}
	if err := h.repo.AttachPaymentInstruction(r.Context(), order.ID, userID, providerRef, req.PaymentMethod); err != nil {
		h.orderError(w, err, cid)
		return
	}
	writeData(w, http.StatusOK, map[string]any{
		"payment_instruction": instruction,
		"total_amount":        order.TotalAmount,
		"status":              "pending",
	})
}

// GET /api/v1/orders/{id}/status
func (h *Handler) getStatus(w http.ResponseWriter, r *http.Request) {
	cid := middleware.GetCorrelationID(r.Context())
	id, ok := orderID(r)
	if !ok {
		h.orderError(w, ErrOrderNotFound, cid)
		return
	}
	st, err := h.repo.GetStatus(r.Context(), id, middleware.GetUserID(r.Context()))
	if err != nil {
		h.orderError(w, err, cid)
		return
	}
	writeData(w, http.StatusOK, st)
}

type webhookPayload struct {
	ProviderReferenceID string `json:"provider_reference_id"`
	Status              string `json:"status"` // "success" | "failed"
}

// process — satu-satunya jalur yang mengubah saldo dari pembayaran.
// Aman dipanggil berulang (webhook duplikat tidak mengkredit dua kali).
func (h *Handler) process(r *http.Request, payload webhookPayload) error {
	ctx := r.Context()
	switch payload.Status {
	case "success":
		userID, oid, quantity, already, err := h.repo.HandleWebhookSuccess(ctx, payload.ProviderReferenceID)
		if err != nil {
			return err
		}
		if !already {
			_ = h.notificationRepo.Create(ctx, userID, "transaction", "Pembayaran berhasil",
				"Saldo Anda bertambah "+strconv.Itoa(quantity)+" e-Meterai", "order", oid)
		}
	case "failed":
		userID, oid, err := h.repo.HandleWebhookFailed(ctx, payload.ProviderReferenceID)
		if err != nil {
			return err
		}
		if userID != "" {
			_ = h.notificationRepo.Create(ctx, userID, "transaction", "Pembayaran tidak berhasil",
				"Silakan coba metode lain atau ulangi beberapa saat lagi", "order", oid)
		}
	default:
		return errUnknownStatus
	}
	return nil
}

var errUnknownStatus = errors.New("unknown_status")

// POST /api/v1/webhooks/payment-callback — Phase 6.18. Backend adalah
// sumber kebenaran status pembayaran; aplikasi mobile tidak dipercaya.
func (h *Handler) webhookCallback(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<16))
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if !h.processor.VerifyWebhookSignature(body, r.Header.Get("X-Signature")) {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	var payload webhookPayload
	if err := json.Unmarshal(body, &payload); err != nil || payload.ProviderReferenceID == "" {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	switch err := h.process(r, payload); {
	case err == nil, errors.Is(err, ErrOrderNotFound):
		w.WriteHeader(http.StatusOK) // referensi tak dikenal: 200 agar penyedia berhenti mengulang
	case errors.Is(err, errUnknownStatus):
		w.WriteHeader(http.StatusBadRequest)
	default:
		w.WriteHeader(http.StatusInternalServerError) // penyedia akan mengirim ulang
	}
}

// POST /api/v1/orders/{id}/dev-simulate-payment {"result":"success"|"failed"}
// Meniru webhook penyedia untuk pesanan milik pemanggil. Hanya di local.
func (h *Handler) devSimulate(w http.ResponseWriter, r *http.Request) {
	cid := middleware.GetCorrelationID(r.Context())
	id, ok := orderID(r)
	if !ok {
		h.orderError(w, ErrOrderNotFound, cid)
		return
	}
	var req struct {
		Result string `json:"result"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	if req.Result == "" {
		req.Result = "success"
	}
	st, err := h.repo.GetStatus(r.Context(), id, middleware.GetUserID(r.Context()))
	if err != nil {
		h.orderError(w, err, cid)
		return
	}
	if st.Status != "pending" || st.ProviderRef == nil {
		h.orderError(w, ErrOrderNotPayable, cid)
		return
	}
	if err := h.process(r, webhookPayload{ProviderReferenceID: *st.ProviderRef, Status: req.Result}); err != nil {
		apierror.Write(w, http.StatusBadRequest, apierror.CodeValidation, "Hasil simulasi harus success atau failed", cid, false)
		return
	}
	st, _ = h.repo.GetStatus(r.Context(), id, middleware.GetUserID(r.Context()))
	writeData(w, http.StatusOK, st)
}

func writeData(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]any{"data": data})
}
