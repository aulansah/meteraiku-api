package providers

import "context"

// IdentityVerifier — abstraksi vendor verifikasi identitas (Phase 6.6).
// Vendor belum dipilih (gap sejak Phase 0) — modul `identity` hanya
// bergantung pada interface ini.
type IdentityVerifier interface {
	Submit(ctx context.Context, ktpImageURL, selfieImageURL string) (referenceID string, err error)
	// CheckStatus: "approved" | "rejected" | "in_review".
	CheckStatus(ctx context.Context, referenceID string) (status string, err error)
}

// MockIdentityVerifier — pengganti sementara SELAMA vendor belum dipilih.
// autoApprove=true menyetujui seketika (praktis untuk pengembangan);
// false membiarkan pengajuan "in_review" sampai admin meninjaunya.
// TIDAK untuk produksi.
type MockIdentityVerifier struct {
	autoApprove bool
}

func NewMockIdentityVerifier(autoApprove bool) *MockIdentityVerifier {
	return &MockIdentityVerifier{autoApprove: autoApprove}
}

func (m *MockIdentityVerifier) Submit(ctx context.Context, ktpImageURL, selfieImageURL string) (string, error) {
	return "mock-verification-ref", nil
}

func (m *MockIdentityVerifier) CheckStatus(ctx context.Context, referenceID string) (string, error) {
	if m.autoApprove {
		return "approved", nil
	}
	return "in_review", nil
}
