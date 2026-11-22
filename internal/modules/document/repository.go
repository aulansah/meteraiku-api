package document

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"meteraiku-backend/internal/providers"
)

const (
	BucketOriginal = "documents-original"
	BucketStamped  = "documents-stamped"
)

var ErrNotFound = errors.New("document_not_found")

type Repository struct {
	pool    *pgxpool.Pool
	storage providers.ObjectStorage
}

func NewRepository(pool *pgxpool.Pool, storage providers.ObjectStorage) *Repository {
	return &Repository{pool: pool, storage: storage}
}

type Document struct {
	ID        string    `json:"id"`
	FileName  string    `json:"file_name"`
	FileSize  int64     `json:"file_size"`
	PageCount int       `json:"page_count"`
	Status    string    `json:"status"`
	IsStamped bool      `json:"is_stamped"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	// Hanya terisi di GET /documents/{id} setelah pembubuhan sukses.
	PublicCode    *string `json:"public_code,omitempty"`
	StampedSHA256 *string `json:"stamped_sha256,omitempty"`
}

const docColumns = `id, file_name, file_size, page_count, status, stamped_file_url IS NOT NULL, created_at, updated_at`

func scanDoc(row pgx.Row, d *Document) error {
	return row.Scan(&d.ID, &d.FileName, &d.FileSize, &d.PageCount, &d.Status, &d.IsStamped, &d.CreatedAt, &d.UpdatedAt)
}

// Upload — FR-019/FR-020. Simpan file ke object storage DULU, baru
// catat metadata di PostgreSQL (ADR-004: mencegah metadata "yatim").
// Kunci objek memakai UUID, bukan nama file dari pengguna.
func (r *Repository) Upload(ctx context.Context, userID, fileName string, data []byte, pageCount int) (Document, error) {
	objectKey := userID + "/" + uuid.NewString() + ".pdf"
	if err := r.storage.Upload(ctx, BucketOriginal, objectKey, data, "application/pdf"); err != nil {
		return Document{}, err
	}
	var doc Document
	err := scanDoc(r.pool.QueryRow(ctx, `
		INSERT INTO documents (user_id, file_name, file_url, file_size, page_count, status)
		VALUES ($1, $2, $3, $4, $5, 'uploaded')
		RETURNING `+docColumns, userID, fileName, objectKey, len(data), pageCount), &doc)
	return doc, err
}

func (r *Repository) ListByUser(ctx context.Context, userID, statusFilter string, limit int) ([]Document, error) {
	query := `SELECT ` + docColumns + ` FROM documents WHERE user_id = $1`
	args := []any{userID}
	if statusFilter != "" {
		query += ` AND status = $2::document_status ORDER BY created_at DESC LIMIT $3`
		args = append(args, statusFilter, limit)
	} else {
		query += ` ORDER BY created_at DESC LIMIT $2`
		args = append(args, limit)
	}
	rows, err := r.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	docs := []Document{} // JSON "[]", bukan null
	for rows.Next() {
		var d Document
		if err := scanDoc(rows, &d); err != nil {
			return nil, err
		}
		docs = append(docs, d)
	}
	return docs, rows.Err()
}

// Get — satu dokumen milik userID, beserta kode publik stempel bila ada.
func (r *Repository) Get(ctx context.Context, documentID, userID string) (Document, error) {
	var d Document
	err := r.pool.QueryRow(ctx, `
		SELECT d.id, d.file_name, d.file_size, d.page_count, d.status, d.stamped_file_url IS NOT NULL,
		       d.created_at, d.updated_at, d.stamped_sha256,
		       (SELECT sr.public_code FROM stamping_requests sr
		         WHERE sr.document_id = d.id AND sr.status = 'success'
		         ORDER BY sr.updated_at DESC LIMIT 1)
		FROM documents d WHERE d.id = $1 AND d.user_id = $2`, documentID, userID,
	).Scan(&d.ID, &d.FileName, &d.FileSize, &d.PageCount, &d.Status, &d.IsStamped, &d.CreatedAt, &d.UpdatedAt, &d.StampedSHA256, &d.PublicCode)
	if errors.Is(err, pgx.ErrNoRows) {
		return d, ErrNotFound
	}
	return d, err
}

// File mengembalikan isi PDF milik userID. variant "stamped" hanya ada
// setelah pembubuhan sukses.
func (r *Repository) File(ctx context.Context, documentID, userID, variant string) (data []byte, fileName string, err error) {
	var original string
	var stamped *string
	err = r.pool.QueryRow(ctx,
		`SELECT file_url, stamped_file_url, file_name FROM documents WHERE id = $1 AND user_id = $2`, documentID, userID,
	).Scan(&original, &stamped, &fileName)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, "", ErrNotFound
	}
	if err != nil {
		return nil, "", err
	}
	if variant == "stamped" {
		if stamped == nil {
			return nil, "", ErrNotFound
		}
		data, err = r.storage.Download(ctx, BucketStamped, *stamped)
		return data, fileName, err
	}
	data, err = r.storage.Download(ctx, BucketOriginal, original)
	return data, fileName, err
}

// GetSignedPreviewURL — URL berumur pendek, hanya untuk pemilik (Phase 6.15/6.25).
func (r *Repository) GetSignedPreviewURL(ctx context.Context, documentID, userID string) (string, error) {
	var fileURL string
	err := r.pool.QueryRow(ctx,
		`SELECT file_url FROM documents WHERE id = $1 AND user_id = $2`, documentID, userID,
	).Scan(&fileURL)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	return r.storage.SignedURL(ctx, BucketOriginal, fileURL, 10*time.Minute, "")
}

// SHA256Hex — sidik jari berkas untuk verifikasi keutuhan.
func SHA256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
