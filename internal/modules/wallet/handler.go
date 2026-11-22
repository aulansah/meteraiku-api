package wallet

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
	r.Route("/wallet", func(r chi.Router) {
		r.Get("/balance", h.getBalance) // FR-011
		r.Get("/history", h.getHistory) // FR-014
	})
}

// GET /api/v1/wallet/balance — kontrak Phase 7.6
func (h *Handler) getBalance(w http.ResponseWriter, r *http.Request) {
	userID := middleware.GetUserID(r.Context())
	correlationID := middleware.GetCorrelationID(r.Context())

	b, err := h.repo.GetBalance(r.Context(), userID)
	if err != nil {
		apierror.Write(w, http.StatusInternalServerError, apierror.CodeInternal, "Gagal memuat saldo", correlationID, true)
		return
	}

	writeData(w, http.StatusOK, map[string]any{
		// Satuan: jumlah e-Meterai (bukan Rupiah). Credit() menambah saldo sebesar
		// quantity yang dibeli dan stamping memotong 1 per dokumen.
		// balance = saldo bebas (sudah dikurangi yang direservasi).
		"balance":          b.Balance,
		"reserved_balance": b.ReservedBalance,
		"unit":             "e-meterai",
	})
}

// GET /api/v1/wallet/history — kontrak Phase 7.6
func (h *Handler) getHistory(w http.ResponseWriter, r *http.Request) {
	userID := middleware.GetUserID(r.Context())
	correlationID := middleware.GetCorrelationID(r.Context())

	txs, err := h.repo.GetHistory(r.Context(), userID, 50)
	if err != nil {
		apierror.Write(w, http.StatusInternalServerError, apierror.CodeInternal, "Gagal memuat riwayat", correlationID, true)
		return
	}
	writeData(w, http.StatusOK, txs)
}

func writeData(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]any{"data": data})
}
