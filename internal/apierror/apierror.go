package apierror

import (
	"encoding/json"
	"net/http"
)

// Struktur response error terpusat — Phase 6.28 & Phase 7 kontrak API.
// Pesan untuk pengguna terpisah dari detail internal (tidak pernah
// dikembalikan ke client).
type ErrorBody struct {
	Code          string `json:"code"`
	Message       string `json:"message"`
	CorrelationID string `json:"correlation_id"`
	Retryable     bool   `json:"retryable"`
}

type Envelope struct {
	Error *ErrorBody `json:"error,omitempty"`
}

func Write(w http.ResponseWriter, status int, code, message, correlationID string, retryable bool) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(Envelope{
		Error: &ErrorBody{Code: code, Message: message, CorrelationID: correlationID, Retryable: retryable},
	})
}

// Katalog kode error — Phase 7.11.
const (
	CodeValidation          = "VALIDATION_ERROR"
	CodeInvalidCredentials  = "INVALID_CREDENTIALS"
	CodeAccountLocked       = "ACCOUNT_LOCKED"
	CodePinIncorrect        = "PIN_INCORRECT"
	CodePinLocked           = "PIN_LOCKED"
	CodeIdentityNotVerified = "IDENTITY_NOT_VERIFIED"
	CodeInsufficientBalance = "INSUFFICIENT_BALANCE"
	CodePositionOverlap     = "POSITION_OVERLAPS_SIGNATURE"
	CodeProviderUnavailable = "PROVIDER_UNAVAILABLE"
	CodeNotFound            = "NOT_FOUND"
	CodeForbidden           = "FORBIDDEN"
	CodeIdempotencyMissing  = "IDEMPOTENCY_KEY_REQUIRED"
	CodeInternal            = "INTERNAL_ERROR"
)
