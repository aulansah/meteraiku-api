package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/bcrypt"
)

var (
	ErrPhoneAlreadyRegistered = errors.New("phone_already_registered")
	ErrInvalidCredentials     = errors.New("invalid_credentials")
	ErrSuspended              = errors.New("account_suspended")
)

type Repository struct {
	pool *pgxpool.Pool
}

func NewRepository(pool *pgxpool.Pool) *Repository {
	return &Repository{pool: pool}
}

// Register — FR-001. Membuat user + wallet dalam satu transaction,
// karena setiap user harus punya wallet sejak awal (FR-011 depends on it).
func (r *Repository) Register(ctx context.Context, phoneNumber, password string) (userID string, err error) {
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return "", err
	}

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)

	err = tx.QueryRow(ctx,
		`INSERT INTO users (phone_number, password_hash, status)
		 VALUES ($1, $2, 'unverified') RETURNING id`,
		phoneNumber, string(hash),
	).Scan(&userID)
	if err != nil {
		if isUniqueViolation(err) {
			return "", ErrPhoneAlreadyRegistered
		}
		return "", err
	}

	if _, err = tx.Exec(ctx, `INSERT INTO wallets (user_id, balance) VALUES ($1, 0)`, userID); err != nil {
		return "", err
	}

	if err := tx.Commit(ctx); err != nil {
		return "", err
	}
	return userID, nil
}

// Login — FR-002. Pengguna dengan status 'unverified' (belum verifikasi
// OTP) tetap boleh login — supaya mereka bisa melanjutkan alur OTP kalau
// app-nya sempat ditutup sebelum verifikasi selesai (mirip Phase 3.11
// alternative flow "pengguna kembali setelah lama").
func (r *Repository) Login(ctx context.Context, phoneNumber, password string) (userID string, err error) {
	var passwordHash, status string
	err = r.pool.QueryRow(ctx,
		`SELECT id, password_hash, status FROM users WHERE phone_number = $1`, phoneNumber,
	).Scan(&userID, &passwordHash, &status)
	if err == pgx.ErrNoRows {
		return "", ErrInvalidCredentials
	}
	if err != nil {
		return "", err
	}

	if err := bcrypt.CompareHashAndPassword([]byte(passwordHash), []byte(password)); err != nil {
		return "", ErrInvalidCredentials
	}
	// Dicek SETELAH password benar, agar status akun tidak bocor ke penebak password.
	if status == "suspended" {
		return "", ErrSuspended
	}
	return userID, nil
}

// MarkPhoneVerified — dipanggil setelah OTP register berhasil diverifikasi.
func (r *Repository) MarkPhoneVerified(ctx context.Context, phoneNumber string) error {
	_, err := r.pool.Exec(ctx,
		`UPDATE users SET status = 'pending_verification', updated_at = now()
		 WHERE phone_number = $1 AND status = 'unverified'`, phoneNumber)
	return err
}

var (
	ErrNotVerified  = errors.New("identity_not_verified")
	ErrPinIncorrect = errors.New("pin_incorrect")
)

// SetupPIN — FR-007. Hanya boleh dilakukan setelah status 'verified' (BR-003).
func (r *Repository) SetupPIN(ctx context.Context, userID, pin string) error {
	var status string
	if err := r.pool.QueryRow(ctx, `SELECT status FROM users WHERE id = $1`, userID).Scan(&status); err != nil {
		return err
	}
	if status != "verified" {
		return ErrNotVerified
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(pin), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	_, err = r.pool.Exec(ctx, `UPDATE users SET pin_hash = $1, updated_at = now() WHERE id = $2`, string(hash), userID)
	return err
}

// VerifyPIN — dipanggil modul stamping sebelum eksekusi stempel (FR-027).
// Ini yang tadinya TODO di stamping/handler.go.
func (r *Repository) VerifyPIN(ctx context.Context, userID, pin string) error {
	var pinHash *string
	if err := r.pool.QueryRow(ctx, `SELECT pin_hash FROM users WHERE id = $1`, userID).Scan(&pinHash); err != nil {
		return err
	}
	if pinHash == nil {
		return ErrNotVerified // PIN belum pernah di-setup
	}
	if err := bcrypt.CompareHashAndPassword([]byte(*pinHash), []byte(pin)); err != nil {
		return ErrPinIncorrect
	}
	return nil
}

// IsVerified — dipanggil modul stamping untuk cek BR-003 sebelum transaksi.
func (r *Repository) IsVerified(ctx context.Context, userID string) (bool, error) {
	var status string
	if err := r.pool.QueryRow(ctx, `SELECT status FROM users WHERE id = $1`, userID).Scan(&status); err != nil {
		return false, err
	}
	return status == "verified", nil
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

// ---------- Sesi & refresh token (Phase 6.23, tabel sessions Phase 7.3) ----------

var ErrSessionInvalid = errors.New("session_invalid")

const refreshTTL = 30 * 24 * time.Hour

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func newOpaqueToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// CreateSession menerbitkan refresh token acak; yang disimpan hanya hash-nya.
func (r *Repository) CreateSession(ctx context.Context, userID, deviceInfo string) (refreshToken string, err error) {
	refreshToken, err = newOpaqueToken()
	if err != nil {
		return "", err
	}
	_, err = r.pool.Exec(ctx, `
		INSERT INTO sessions (user_id, refresh_token_hash, device_info, expires_at)
		VALUES ($1, $2, $3, $4)`, userID, hashToken(refreshToken), deviceInfo, time.Now().Add(refreshTTL))
	return refreshToken, err
}

// RotateSession — refresh token sekali pakai: yang lama dicabut, yang baru terbit.
// Token yang sudah dicabut/kedaluwarsa/tak dikenal => ErrSessionInvalid.
func (r *Repository) RotateSession(ctx context.Context, oldToken, deviceInfo string) (userID, newToken string, err error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return "", "", err
	}
	defer tx.Rollback(ctx)

	err = tx.QueryRow(ctx, `
		UPDATE sessions SET revoked_at = now()
		WHERE refresh_token_hash = $1 AND revoked_at IS NULL AND expires_at > now()
		RETURNING user_id`, hashToken(oldToken)).Scan(&userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", ErrSessionInvalid
	}
	if err != nil {
		return "", "", err
	}
	newToken, err = newOpaqueToken()
	if err != nil {
		return "", "", err
	}
	if _, err = tx.Exec(ctx, `
		INSERT INTO sessions (user_id, refresh_token_hash, device_info, expires_at)
		VALUES ($1, $2, $3, $4)`, userID, hashToken(newToken), deviceInfo, time.Now().Add(refreshTTL)); err != nil {
		return "", "", err
	}
	return userID, newToken, tx.Commit(ctx)
}

func (r *Repository) RevokeSession(ctx context.Context, userID, refreshToken string) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE sessions SET revoked_at = now()
		WHERE refresh_token_hash = $1 AND user_id = $2 AND revoked_at IS NULL`, hashToken(refreshToken), userID)
	return err
}

func (r *Repository) RevokeAllSessions(ctx context.Context, userID string) error {
	_, err := r.pool.Exec(ctx, `UPDATE sessions SET revoked_at = now() WHERE user_id = $1 AND revoked_at IS NULL`, userID)
	return err
}

// Profile — data akun untuk GET /me.
type Profile struct {
	ID          string    `json:"id"`
	PhoneNumber string    `json:"phone_number"`
	Status      string    `json:"status"`
	Role        string    `json:"role"`
	PinSet      bool      `json:"pin_set"`
	CreatedAt   time.Time `json:"created_at"`
}

func (r *Repository) GetProfile(ctx context.Context, userID string) (Profile, error) {
	var p Profile
	err := r.pool.QueryRow(ctx, `
		SELECT id, phone_number, status, role, pin_hash IS NOT NULL, created_at FROM users WHERE id = $1`, userID,
	).Scan(&p.ID, &p.PhoneNumber, &p.Status, &p.Role, &p.PinSet, &p.CreatedAt)
	return p, err
}

// ResetPassword mengganti password dan mencabut semua sesi aktif.
// Mengembalikan false jika nomor tidak terdaftar.
func (r *Repository) ResetPassword(ctx context.Context, phoneNumber, newPassword string) (bool, error) {
	hash, err := bcrypt.GenerateFromPassword([]byte(newPassword), bcrypt.DefaultCost)
	if err != nil {
		return false, err
	}
	var userID string
	err = r.pool.QueryRow(ctx, `
		UPDATE users SET password_hash = $1, updated_at = now() WHERE phone_number = $2 RETURNING id`,
		string(hash), phoneNumber).Scan(&userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, r.RevokeAllSessions(ctx, userID)
}

// EnsureAdmin menyiapkan akun admin: dibuat (status verified, beserta wallet)
// bila nomor belum terdaftar, atau dinaikkan perannya bila sudah ada.
// Password akun yang sudah ada TIDAK diubah.
func (r *Repository) EnsureAdmin(ctx context.Context, phoneNumber, password string) (created bool, err error) {
	tag, err := r.pool.Exec(ctx, `UPDATE users SET role = 'admin', updated_at = now() WHERE phone_number = $1`, phoneNumber)
	if err != nil {
		return false, err
	}
	if tag.RowsAffected() > 0 {
		return false, nil
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return false, err
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)
	var userID string
	if err := tx.QueryRow(ctx, `
		INSERT INTO users (phone_number, password_hash, status, role) VALUES ($1, $2, 'verified', 'admin')
		RETURNING id`, phoneNumber, string(hash)).Scan(&userID); err != nil {
		return false, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO wallets (user_id, balance) VALUES ($1, 0)`, userID); err != nil {
		return false, err
	}
	return true, tx.Commit(ctx)
}
