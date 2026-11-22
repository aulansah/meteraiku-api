package providers

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
)

// PaymentProcessor — abstraksi vendor Payment Gateway (Phase 6.6, 6.17).
// Vendor konkret belum dipilih (gap sejak Phase 0) — modul `payment`
// hanya bergantung pada interface ini.
type PaymentProcessor interface {
	CreatePayment(ctx context.Context, orderID string, amount int64, method string) (paymentInstruction string, providerRef string, err error)
	VerifyWebhookSignature(payload []byte, signature string) bool
	// SignWebhook dipakai simulasi pembayaran lokal & pengujian.
	SignWebhook(payload []byte) string
}

// MockPaymentProcessor — pengganti sementara SELAMA vendor belum dipilih.
// Instruksi pembayarannya palsu, TETAPI tanda tangan webhook-nya nyata
// (HMAC-SHA256), sehingga webhook tanpa kunci rahasia ditolak.
type MockPaymentProcessor struct {
	secret []byte
}

func NewMockPaymentProcessor(webhookSecret string) *MockPaymentProcessor {
	return &MockPaymentProcessor{secret: []byte(webhookSecret)}
}

func (m *MockPaymentProcessor) CreatePayment(ctx context.Context, orderID string, amount int64, method string) (string, string, error) {
	fakeVA := "8888" + orderID[:8]
	return fakeVA, "mock-ref-" + orderID, nil
}

func (m *MockPaymentProcessor) SignWebhook(payload []byte) string {
	mac := hmac.New(sha256.New, m.secret)
	mac.Write(payload)
	return hex.EncodeToString(mac.Sum(nil))
}

func (m *MockPaymentProcessor) VerifyWebhookSignature(payload []byte, signature string) bool {
	got, err := hex.DecodeString(signature)
	if err != nil || len(got) == 0 {
		return false
	}
	mac := hmac.New(sha256.New, m.secret)
	mac.Write(payload)
	return hmac.Equal(got, mac.Sum(nil))
}
