// Package admin — panel operasional: statistik, tinjauan verifikasi
// identitas, pengguna, pesanan, dan riwayat pembubuhan. Hanya dapat
// diakses akun ber-role admin.
package admin

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrNotFound      = errors.New("not_found")
	ErrInvalidState  = errors.New("invalid_state")
	ErrCannotSuspend = errors.New("cannot_suspend_admin")
)

type Repository struct {
	pool *pgxpool.Pool
}

func NewRepository(pool *pgxpool.Pool) *Repository { return &Repository{pool: pool} }

// IsAdmin dicek ke database pada setiap request admin, sehingga pencabutan
// peran berlaku seketika (tidak menunggu token kedaluwarsa).
func (r *Repository) IsAdmin(ctx context.Context, userID string) (bool, error) {
	var ok bool
	err := r.pool.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM users WHERE id = $1 AND role = 'admin' AND status <> 'suspended')`, userID).Scan(&ok)
	return ok, err
}

// Page — parameter paginasi yang sudah dinormalisasi.
type Page struct{ Limit, Offset int }

type Stats struct {
	Users              int   `json:"users"`
	VerifiedUsers      int   `json:"verified_users"`
	PendingReviews     int   `json:"pending_reviews"`
	SuspendedUsers     int   `json:"suspended_users"`
	PaidOrders         int   `json:"paid_orders"`
	Revenue            int64 `json:"revenue"`
	CreditsSold        int64 `json:"credits_sold"`
	Documents          int   `json:"documents"`
	StampsSucceeded    int   `json:"stamps_succeeded"`
	StampsFailed       int   `json:"stamps_failed"`
	StampsLast7Days    int   `json:"stamps_last_7_days"`
	CreditsOutstanding int64 `json:"credits_outstanding"`
}

func (r *Repository) Stats(ctx context.Context) (Stats, error) {
	var s Stats
	err := r.pool.QueryRow(ctx, `
		SELECT
		  (SELECT count(*) FROM users WHERE role = 'user'),
		  (SELECT count(*) FROM users WHERE role = 'user' AND status = 'verified'),
		  (SELECT count(*) FROM identity_verifications WHERE status IN ('submitted','in_review')),
		  (SELECT count(*) FROM users WHERE status = 'suspended'),
		  (SELECT count(*) FROM orders WHERE status = 'success'),
		  (SELECT COALESCE(sum(total_amount), 0) FROM orders WHERE status = 'success'),
		  (SELECT COALESCE(sum(quantity), 0) FROM orders WHERE status = 'success'),
		  (SELECT count(*) FROM documents),
		  (SELECT count(*) FROM stamping_requests WHERE status = 'success'),
		  (SELECT count(*) FROM stamping_requests WHERE status = 'failed'),
		  (SELECT count(*) FROM stamping_requests WHERE status = 'success' AND updated_at > now() - interval '7 days'),
		  (SELECT COALESCE(sum(balance + reserved_balance), 0) FROM wallets)`,
	).Scan(&s.Users, &s.VerifiedUsers, &s.PendingReviews, &s.SuspendedUsers, &s.PaidOrders, &s.Revenue,
		&s.CreditsSold, &s.Documents, &s.StampsSucceeded, &s.StampsFailed, &s.StampsLast7Days, &s.CreditsOutstanding)
	return s, err
}

// ---------------------------------------------------------------- pengguna

type User struct {
	ID          string    `json:"id"`
	PhoneNumber string    `json:"phone_number"`
	Status      string    `json:"status"`
	Role        string    `json:"role"`
	PinSet      bool      `json:"pin_set"`
	Balance     int       `json:"balance"`
	Documents   int       `json:"documents"`
	CreatedAt   time.Time `json:"created_at"`
}

func (r *Repository) ListUsers(ctx context.Context, q, status string, p Page) ([]User, int, error) {
	const where = `($1 = '' OR u.phone_number LIKE '%' || $1 || '%') AND ($2 = '' OR u.status::text = $2)`
	var total int
	if err := r.pool.QueryRow(ctx, `SELECT count(*) FROM users u WHERE `+where, q, status).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := r.pool.Query(ctx, `
		SELECT u.id, u.phone_number, u.status, u.role, u.pin_hash IS NOT NULL, COALESCE(w.balance, 0),
		       (SELECT count(*) FROM documents d WHERE d.user_id = u.id), u.created_at
		FROM users u LEFT JOIN wallets w ON w.user_id = u.id
		WHERE `+where+`
		ORDER BY u.created_at DESC LIMIT $3 OFFSET $4`, q, status, p.Limit, p.Offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []User{}
	for rows.Next() {
		var u User
		if err := rows.Scan(&u.ID, &u.PhoneNumber, &u.Status, &u.Role, &u.PinSet, &u.Balance, &u.Documents, &u.CreatedAt); err != nil {
			return nil, 0, err
		}
		out = append(out, u)
	}
	return out, total, rows.Err()
}

// Suspend menangguhkan akun dan mencabut semua sesinya (satu transaction).
// Access token yang sudah terbit tetap berlaku sampai kedaluwarsa (≤15 menit).
func (r *Repository) Suspend(ctx context.Context, userID string) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var role string
	err = tx.QueryRow(ctx, `SELECT role FROM users WHERE id = $1 FOR UPDATE`, userID).Scan(&role)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if role == "admin" {
		return ErrCannotSuspend
	}
	if _, err := tx.Exec(ctx, `UPDATE users SET status = 'suspended', updated_at = now() WHERE id = $1`, userID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE sessions SET revoked_at = now() WHERE user_id = $1 AND revoked_at IS NULL`, userID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// Activate memulihkan akun yang ditangguhkan ke status sesuai riwayat verifikasinya.
func (r *Repository) Activate(ctx context.Context, userID string) error {
	tag, err := r.pool.Exec(ctx, `
		UPDATE users u SET updated_at = now(), status = CASE
		    WHEN EXISTS (SELECT 1 FROM identity_verifications iv WHERE iv.user_id = u.id AND iv.status = 'approved')
		    THEN 'verified'::user_status ELSE 'pending_verification'::user_status END
		WHERE u.id = $1 AND u.status = 'suspended'`, userID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		var exists bool
		if err := r.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM users WHERE id = $1)`, userID).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return ErrNotFound
		}
		return ErrInvalidState
	}
	return nil
}

// ---------------------------------------------------------------- verifikasi identitas

type Verification struct {
	ID              string     `json:"id"`
	UserID          string     `json:"user_id"`
	PhoneNumber     string     `json:"phone_number"`
	Status          string     `json:"status"`
	RejectionReason *string    `json:"rejection_reason"`
	ReviewedAt      *time.Time `json:"reviewed_at"`
	CreatedAt       time.Time  `json:"created_at"`
}

func (r *Repository) ListVerifications(ctx context.Context, status string, p Page) ([]Verification, int, error) {
	const where = `($1 = '' OR iv.status::text = $1 OR ($1 = 'pending' AND iv.status IN ('submitted','in_review')))`
	var total int
	if err := r.pool.QueryRow(ctx, `SELECT count(*) FROM identity_verifications iv WHERE `+where, status).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := r.pool.Query(ctx, `
		SELECT iv.id, iv.user_id, u.phone_number, iv.status, iv.rejection_reason, iv.reviewed_at, iv.created_at
		FROM identity_verifications iv JOIN users u ON u.id = iv.user_id
		WHERE `+where+`
		ORDER BY (iv.status IN ('submitted','in_review')) DESC, iv.created_at ASC
		LIMIT $2 OFFSET $3`, status, p.Limit, p.Offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []Verification{}
	for rows.Next() {
		var v Verification
		if err := rows.Scan(&v.ID, &v.UserID, &v.PhoneNumber, &v.Status, &v.RejectionReason, &v.ReviewedAt, &v.CreatedAt); err != nil {
			return nil, 0, err
		}
		out = append(out, v)
	}
	return out, total, rows.Err()
}

// VerificationImageKey — kunci objek foto KTP atau selfie.
func (r *Repository) VerificationImageKey(ctx context.Context, id, which string) (string, error) {
	col := "ktp_image_url"
	if which == "selfie" {
		col = "selfie_image_url"
	}
	var key string
	err := r.pool.QueryRow(ctx, `SELECT `+col+` FROM identity_verifications WHERE id = $1`, id).Scan(&key)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	return key, err
}

// Review menyetujui atau menolak pengajuan yang masih menunggu. Status akun
// ikut berubah dalam transaction yang sama. Mengembalikan user_id pengaju.
func (r *Repository) Review(ctx context.Context, id, reviewerID string, approve bool, reason string) (userID string, err error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)

	next := "rejected"
	var reasonArg any
	if approve {
		next = "approved"
	} else {
		reasonArg = reason
	}
	err = tx.QueryRow(ctx, `
		UPDATE identity_verifications
		SET status = $1, rejection_reason = $2, reviewed_by = $3, reviewed_at = now(), updated_at = now()
		WHERE id = $4 AND status IN ('submitted','in_review')
		RETURNING user_id`, next, reasonArg, reviewerID, id).Scan(&userID)
	if errors.Is(err, pgx.ErrNoRows) {
		var exists bool
		if qerr := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM identity_verifications WHERE id = $1)`, id).Scan(&exists); qerr != nil {
			return "", qerr
		}
		if !exists {
			return "", ErrNotFound
		}
		return "", ErrInvalidState
	}
	if err != nil {
		return "", err
	}
	// Ditolak: akun kembali ke pending_verification agar pengguna bisa mengajukan ulang.
	userNext := "pending_verification"
	if approve {
		userNext = "verified"
	}
	if _, err := tx.Exec(ctx, `
		UPDATE users SET status = $1, updated_at = now() WHERE id = $2 AND status <> 'suspended'`, userNext, userID); err != nil {
		return "", err
	}
	return userID, tx.Commit(ctx)
}

// ---------------------------------------------------------------- pesanan & pembubuhan

type Order struct {
	ID            string    `json:"id"`
	PhoneNumber   string    `json:"phone_number"`
	Quantity      int       `json:"quantity"`
	TotalAmount   int       `json:"total_amount"`
	Status        string    `json:"status"`
	PaymentMethod *string   `json:"payment_method"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

func (r *Repository) ListOrders(ctx context.Context, status string, p Page) ([]Order, int, error) {
	const where = `($1 = '' OR o.status::text = $1)`
	var total int
	if err := r.pool.QueryRow(ctx, `SELECT count(*) FROM orders o WHERE `+where, status).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := r.pool.Query(ctx, `
		SELECT o.id, u.phone_number, o.quantity, o.total_amount, o.status, o.payment_method, o.created_at, o.updated_at
		FROM orders o JOIN users u ON u.id = o.user_id
		WHERE `+where+` ORDER BY o.created_at DESC LIMIT $2 OFFSET $3`, status, p.Limit, p.Offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []Order{}
	for rows.Next() {
		var o Order
		if err := rows.Scan(&o.ID, &o.PhoneNumber, &o.Quantity, &o.TotalAmount, &o.Status, &o.PaymentMethod, &o.CreatedAt, &o.UpdatedAt); err != nil {
			return nil, 0, err
		}
		out = append(out, o)
	}
	return out, total, rows.Err()
}

type Stamp struct {
	ID            string    `json:"id"`
	DocumentID    string    `json:"document_id"`
	FileName      string    `json:"file_name"`
	PhoneNumber   string    `json:"phone_number"`
	PageNumber    int       `json:"page_number"`
	Status        string    `json:"status"`
	PublicCode    *string   `json:"public_code"`
	FailureReason *string   `json:"failure_reason"`
	CreatedAt     time.Time `json:"created_at"`
}

func (r *Repository) ListStamps(ctx context.Context, status string, p Page) ([]Stamp, int, error) {
	const where = `($1 = '' OR sr.status::text = $1)`
	var total int
	if err := r.pool.QueryRow(ctx, `SELECT count(*) FROM stamping_requests sr WHERE `+where, status).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := r.pool.Query(ctx, `
		SELECT sr.id, d.id, d.file_name, u.phone_number, sp.page_number, sr.status, sr.public_code, sr.failure_reason, sr.created_at
		FROM stamping_requests sr
		JOIN documents d ON d.id = sr.document_id
		JOIN users u ON u.id = d.user_id
		JOIN stamp_positions sp ON sp.id = sr.stamp_position_id
		WHERE `+where+` ORDER BY sr.created_at DESC LIMIT $2 OFFSET $3`, status, p.Limit, p.Offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []Stamp{}
	for rows.Next() {
		var s Stamp
		if err := rows.Scan(&s.ID, &s.DocumentID, &s.FileName, &s.PhoneNumber, &s.PageNumber, &s.Status, &s.PublicCode, &s.FailureReason, &s.CreatedAt); err != nil {
			return nil, 0, err
		}
		out = append(out, s)
	}
	return out, total, rows.Err()
}
