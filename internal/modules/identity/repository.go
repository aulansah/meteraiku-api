package identity

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"meteraiku-backend/internal/providers"
)

const BucketIdentity = "identity-documents" // bucket terpisah, akses lebih ketat (Phase 6.15)

var (
	ErrAlreadyVerified = errors.New("already_verified")
	ErrReviewPending   = errors.New("review_pending")
	ErrNotAllowed      = errors.New("account_not_allowed")
)

type Repository struct {
	pool     *pgxpool.Pool
	storage  providers.ObjectStorage
	verifier providers.IdentityVerifier
}

func NewRepository(pool *pgxpool.Pool, storage providers.ObjectStorage, verifier providers.IdentityVerifier) *Repository {
	return &Repository{pool: pool, storage: storage, verifier: verifier}
}

// Image — foto yang diunggah beserta jenisnya (image/jpeg | image/png).
type Image struct {
	Data        []byte
	ContentType string
}

func ext(ct string) string {
	if ct == "image/png" {
		return ".png"
	}
	return ".jpg"
}

// Submit — FR-009. Unggah KTP+selfie ke storage, kirim ke penyedia, simpan
// pengajuan. Status akun TIDAK langsung 'verified' kecuali penyedia
// menyetujui seketika; selain itu menunggu tinjauan (admin / webhook vendor).
func (r *Repository) Submit(ctx context.Context, userID string, ktp, selfie Image) (verificationID, status string, err error) {
	var userStatus string
	var pending bool
	if err := r.pool.QueryRow(ctx, `
		SELECT u.status,
		       EXISTS (SELECT 1 FROM identity_verifications iv
		               WHERE iv.user_id = u.id AND iv.status IN ('submitted','in_review'))
		FROM users u WHERE u.id = $1`, userID).Scan(&userStatus, &pending); err != nil {
		return "", "", err
	}
	switch {
	case userStatus == "verified":
		return "", "", ErrAlreadyVerified
	case userStatus == "suspended" || userStatus == "unverified":
		return "", "", ErrNotAllowed
	case pending:
		return "", "", ErrReviewPending
	}

	stamp := time.Now().Format("20060102T150405")
	ktpKey := userID + "/" + stamp + "-ktp" + ext(ktp.ContentType)
	selfieKey := userID + "/" + stamp + "-selfie" + ext(selfie.ContentType)
	if err := r.storage.Upload(ctx, BucketIdentity, ktpKey, ktp.Data, ktp.ContentType); err != nil {
		return "", "", err
	}
	if err := r.storage.Upload(ctx, BucketIdentity, selfieKey, selfie.Data, selfie.ContentType); err != nil {
		return "", "", err
	}

	providerRef, err := r.verifier.Submit(ctx, ktpKey, selfieKey)
	if err != nil {
		return "", "", err
	}
	status = "in_review"
	if s, err := r.verifier.CheckStatus(ctx, providerRef); err == nil && s == "approved" {
		status = "approved"
	}

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return "", "", err
	}
	defer tx.Rollback(ctx)

	if err := tx.QueryRow(ctx, `
		INSERT INTO identity_verifications (user_id, ktp_image_url, selfie_image_url, status, provider_reference_id)
		VALUES ($1, $2, $3, $4, $5)
		RETURNING id`, userID, ktpKey, selfieKey, status, providerRef,
	).Scan(&verificationID); err != nil {
		return "", "", err
	}
	userNext := "pending_verification"
	if status == "approved" {
		userNext = "verified"
	}
	if _, err := tx.Exec(ctx, `UPDATE users SET status = $1, updated_at = now() WHERE id = $2`, userNext, userID); err != nil {
		return "", "", err
	}
	return verificationID, status, tx.Commit(ctx)
}

// Status — status akun + pengajuan terakhir (untuk menampilkan alasan penolakan).
type Status struct {
	Status             string  `json:"status"`
	VerificationStatus *string `json:"verification_status"`
	RejectionReason    *string `json:"rejection_reason"`
}

// GetStatus — FR-010.
func (r *Repository) GetStatus(ctx context.Context, userID string) (Status, error) {
	var s Status
	err := r.pool.QueryRow(ctx, `
		SELECT u.status, iv.status::text, iv.rejection_reason
		FROM users u
		LEFT JOIN LATERAL (
			SELECT status, rejection_reason FROM identity_verifications
			WHERE user_id = u.id ORDER BY created_at DESC LIMIT 1
		) iv ON true
		WHERE u.id = $1`, userID).Scan(&s.Status, &s.VerificationStatus, &s.RejectionReason)
	if errors.Is(err, pgx.ErrNoRows) {
		return s, err
	}
	return s, err
}
