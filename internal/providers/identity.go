package providers

import "context"

// IdentityVerifier — abstraksi vendor verifikasi identitas (Phase 6.6).
// Vendor belum dipilih (gap sejak Phase 0) — modul `identity` hanya
// bergantung pada interface ini.
type IdentityVerifier interface {
	Submit(ctx context.Context, ktpImageURL, selfieImageURL string) (referenceID string, err error)
	CheckStatus(ctx context.Context, referenceID string) (status string, err error)
}

// MockIdentityVerifier — auto-approve untuk development/testing SELAMA
// vendor belum dipilih. TIDAK untuk produksi — di dunia nyata verifikasi
// KTP butuh review manusia/AI dari pihak ketiga, tidak bisa instan.
type MockIdentityVerifier struct{}

func NewMockIdentityVerifier() *MockIdentityVerifier {
	return &MockIdentityVerifier{}
}

func (m *MockIdentityVerifier) Submit(ctx context.Context, ktpImageURL, selfieImageURL string) (string, error) {
	return "mock-verification-ref", nil
}

func (m *MockIdentityVerifier) CheckStatus(ctx context.Context, referenceID string) (string, error) {
	return "approved", nil // mock: selalu langsung disetujui
}
