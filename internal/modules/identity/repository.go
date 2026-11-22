package identity

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"meteraiku-backend/internal/providers"
)

const BucketIdentity = "identity-documents" // bucket terpisah, akses lebih ketat (Phase 6.15)

type Repository struct {
	pool     *pgxpool.Pool
	storage  providers.ObjectStorage
	verifier providers.IdentityVerifier
}

func NewRepository(pool *pgxpool.Pool, storage providers.ObjectStorage, verifier providers.IdentityVerifier) *Repository {
	return &Repository{pool: pool, storage: storage, verifier: verifier}
}

// Submit — FR-009. Upload KTP+selfie ke storage, kirim ke provider,
// simpan status. Status user TIDAK langsung 'verified' di sini —
// menunggu hasil (sync mock atau async webhook di dunia nyata).
func (r *Repository) Submit(ctx context.Context, userID string, ktpData, selfieData []byte) (verificationID string, err error) {
	ktpKey := userID + "/ktp.jpg"
	selfieKey := userID + "/selfie.jpg"

	if err := r.storage.Upload(ctx, BucketIdentity, ktpKey, ktpData, "image/jpeg"); err != nil {
		return "", err
	}
	if err := r.storage.Upload(ctx, BucketIdentity, selfieKey, selfieData, "image/jpeg"); err != nil {
		return "", err
	}

	providerRef, err := r.verifier.Submit(ctx, ktpKey, selfieKey)
	if err != nil {
		return "", err
	}

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)

	err = tx.QueryRow(ctx, `
		INSERT INTO identity_verifications (user_id, ktp_image_url, selfie_image_url, status, provider_reference_id)
		VALUES ($1, $2, $3, 'submitted', $4)
		RETURNING id`, userID, ktpKey, selfieKey, providerRef,
	).Scan(&verificationID)
	if err != nil {
		return "", err
	}

	if _, err := tx.Exec(ctx, `UPDATE users SET status = 'pending_verification', updated_at = now() WHERE id = $1`, userID); err != nil {
		return "", err
	}

	// Untuk MockIdentityVerifier: langsung cek status sinkron dan
	// finalisasi jika sudah approved (mensimulasikan proses instan
	// khusus untuk development — provider nyata akan async via webhook).
	status, err := r.verifier.CheckStatus(ctx, providerRef)
	if err == nil && status == "approved" {
		if _, err := tx.Exec(ctx, `UPDATE identity_verifications SET status = 'approved', updated_at = now() WHERE id = $1`, verificationID); err != nil {
			return "", err
		}
		if _, err := tx.Exec(ctx, `UPDATE users SET status = 'verified', updated_at = now() WHERE id = $1`, userID); err != nil {
			return "", err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return "", err
	}
	return verificationID, nil
}

// GetStatus — FR-010.
func (r *Repository) GetStatus(ctx context.Context, userID string) (string, error) {
	var status string
	err := r.pool.QueryRow(ctx, `SELECT status FROM users WHERE id = $1`, userID).Scan(&status)
	if err == pgx.ErrNoRows {
		return "", err
	}
	return status, err
}
