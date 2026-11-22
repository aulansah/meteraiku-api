package stamping

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrDocumentNotFound = errors.New("document_not_found")
	ErrDocumentBusy     = errors.New("document_busy")
	ErrPositionInvalid  = errors.New("position_invalid")
)

type Repository struct {
	pool *pgxpool.Pool
}

func NewRepository(pool *pgxpool.Pool) *Repository {
	return &Repository{pool: pool}
}

// DocumentInfo — yang dibutuhkan alur pembubuhan dari tabel documents.
type DocumentInfo struct {
	FileURL   string
	FileName  string
	PageCount int
	Status    string
}

// GetOwnedDocument mengembalikan dokumen HANYA jika milik userID. Dipakai
// semua endpoint /documents/{id}/... (cegah BOLA/IDOR). Pemanggil membalas
// 404, bukan 403, supaya keberadaan dokumen orang lain tidak bocor.
func (r *Repository) GetOwnedDocument(ctx context.Context, documentID, userID string) (DocumentInfo, error) {
	var d DocumentInfo
	err := r.pool.QueryRow(ctx,
		`SELECT file_url, file_name, page_count, status FROM documents WHERE id = $1 AND user_id = $2`, documentID, userID,
	).Scan(&d.FileURL, &d.FileName, &d.PageCount, &d.Status)
	if errors.Is(err, pgx.ErrNoRows) {
		return d, ErrDocumentNotFound
	}
	return d, err
}

// Zona tanda tangan contoh (kanan-bawah) — lihat wireframe SCR-024.
// [OPEN QUESTION] Deteksi area tanda tangan sungguhan belum ada; sampai
// itu ada, zona tetap ini yang dijaga agar stempel tidak menimpanya.
const signatureZoneX, signatureZoneY = 0.6, 0.7

func overlapsSignatureZone(x, y, width, height float64) bool {
	return x+width > signatureZoneX && y+height > signatureZoneY
}

// SetPosition menyimpan posisi (BRULE-STAMP-01).
func (r *Repository) SetPosition(ctx context.Context, documentID string, page int, x, y, width, height float64) (positionID string, isValid bool, err error) {
	isValid = !overlapsSignatureZone(x, y, width, height)
	err = r.pool.QueryRow(ctx, `
		INSERT INTO stamp_positions (document_id, page_number, x, y, width, height, is_valid)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		RETURNING id`,
		documentID, page, x, y, width, height, isValid,
	).Scan(&positionID)
	return positionID, isValid, err
}

type Position struct {
	PageNumber          int
	X, Y, Width, Height float64
}

// GetValidPosition — posisi harus milik dokumen yang sama DAN lolos validasi.
func (r *Repository) GetValidPosition(ctx context.Context, positionID, documentID string) (Position, error) {
	var p Position
	var valid bool
	err := r.pool.QueryRow(ctx, `
		SELECT page_number, x::float8, y::float8, width::float8, height::float8, is_valid
		FROM stamp_positions WHERE id = $1 AND document_id = $2`, positionID, documentID,
	).Scan(&p.PageNumber, &p.X, &p.Y, &p.Width, &p.Height, &valid)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !valid) {
		return p, ErrPositionInvalid
	}
	return p, err
}

// CreateAndReserve mengunci dokumen (status → stamping_in_progress),
// mereservasi saldo, dan membuat stamping_request dalam SATU transaction
// (Phase 7.4). Dokumen yang sedang diproses / sudah selesai ditolak
// (ErrDocumentBusy) sehingga dua permintaan paralel tidak bisa keduanya lolos.
func (r *Repository) CreateAndReserve(
	ctx context.Context,
	documentID, positionID, idempotencyKey, publicCode string,
	reserveFn func(ctx context.Context, tx pgx.Tx) error,
) (requestID string, err error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx) // no-op jika sudah di-commit

	tag, err := tx.Exec(ctx, `
		UPDATE documents SET status = 'stamping_in_progress', updated_at = now()
		WHERE id = $1 AND status NOT IN ('stamping_in_progress', 'completed')`, documentID)
	if err != nil {
		return "", err
	}
	if tag.RowsAffected() == 0 {
		return "", ErrDocumentBusy
	}
	if err := reserveFn(ctx, tx); err != nil {
		return "", err // termasuk ErrInsufficientBalance dari modul wallet
	}
	err = tx.QueryRow(ctx, `
		INSERT INTO stamping_requests (document_id, stamp_position_id, idempotency_key, status, public_code)
		VALUES ($1, $2, $3, 'submitted', $4)
		RETURNING id`, documentID, positionID, idempotencyKey, publicCode,
	).Scan(&requestID)
	if err != nil {
		return "", err
	}
	return requestID, tx.Commit(ctx)
}

// FinalizeSuccess — tandai sukses, simpan lokasi & sidik jari berkas
// bertanda, DAN hapus reserved_balance permanen — satu transaction.
func (r *Repository) FinalizeSuccess(
	ctx context.Context,
	requestID, documentID, providerRef, verificationCode, stampedKey, stampedSHA string,
	finalizeFn func(ctx context.Context, tx pgx.Tx) error,
) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	if err := finalizeFn(ctx, tx); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE stamping_requests
		SET status = 'success', verification_code = $1, provider_reference_id = $2, updated_at = now()
		WHERE id = $3`, verificationCode, providerRef, requestID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE documents SET status = 'completed', stamped_file_url = $1, stamped_sha256 = $2, updated_at = now()
		WHERE id = $3`, stampedKey, stampedSHA, documentID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// MarkProcessing — penyedia menerima permintaan; hasil menyusul (async).
func (r *Repository) MarkProcessing(ctx context.Context, requestID, providerRef string) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE stamping_requests SET status = 'processing', provider_reference_id = $1, updated_at = now()
		WHERE id = $2`, providerRef, requestID)
	return err
}

// MarkFailed — kembalikan saldo (Release) DAN tandai gagal, satu transaction.
// Dokumen kembali berstatus 'failed' sehingga boleh dicoba lagi.
func (r *Repository) MarkFailed(
	ctx context.Context,
	requestID, documentID, failureReason string,
	releaseFn func(ctx context.Context, tx pgx.Tx) error,
) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	if err := releaseFn(ctx, tx); err != nil {
		return err
	}
	// public_code dikosongkan: kode stempel gagal tidak boleh bisa diverifikasi.
	if _, err := tx.Exec(ctx, `
		UPDATE stamping_requests SET status = 'failed', failure_reason = $1, public_code = NULL, updated_at = now()
		WHERE id = $2`, failureReason, requestID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE documents SET status = 'failed', updated_at = now() WHERE id = $1`, documentID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

type StampingRequest struct {
	ID               string
	DocumentID       string
	Status           string
	VerificationCode *string
	PublicCode       *string
	FailureReason    *string
}

const srColumns = `id, document_id, status, verification_code, public_code, failure_reason`

func scanSR(row pgx.Row) (*StampingRequest, error) {
	var sr StampingRequest
	err := row.Scan(&sr.ID, &sr.DocumentID, &sr.Status, &sr.VerificationCode, &sr.PublicCode, &sr.FailureReason)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &sr, err
}

// GetStatus — permintaan stempel terbaru untuk dokumen (Phase 7.9).
func (r *Repository) GetStatus(ctx context.Context, documentID string) (*StampingRequest, error) {
	return scanSR(r.pool.QueryRow(ctx, `
		SELECT `+srColumns+` FROM stamping_requests
		WHERE document_id = $1 ORDER BY created_at DESC LIMIT 1`, documentID))
}

// FindByIdempotencyKey — inti BRULE-STAMP-02 (Phase 6.32): kunci yang sudah
// pernah diproses mengembalikan hasil ASLI, tidak diproses ulang.
func (r *Repository) FindByIdempotencyKey(ctx context.Context, key string) (*StampingRequest, error) {
	return scanSR(r.pool.QueryRow(ctx, `
		SELECT `+srColumns+` FROM stamping_requests WHERE idempotency_key = $1`, key))
}
