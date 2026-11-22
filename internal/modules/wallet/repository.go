package wallet

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var ErrInsufficientBalance = errors.New("insufficient_balance")

type Repository struct {
	pool *pgxpool.Pool
}

func NewRepository(pool *pgxpool.Pool) *Repository {
	return &Repository{pool: pool}
}

type Balance struct {
	Balance         int `json:"balance"`
	ReservedBalance int `json:"reserved_balance"`
}

func (r *Repository) GetBalance(ctx context.Context, userID string) (Balance, error) {
	var b Balance
	err := r.pool.QueryRow(ctx,
		`SELECT balance, reserved_balance FROM wallets WHERE user_id = $1`, userID,
	).Scan(&b.Balance, &b.ReservedBalance)
	return b, err
}

type Transaction struct {
	ID            string    `json:"id"`
	Type          string    `json:"type"`
	Amount        int       `json:"amount"`
	ReferenceType string    `json:"reference_type"`
	CreatedAt     time.Time `json:"created_at"`
}

func (r *Repository) GetHistory(ctx context.Context, userID string, limit int) ([]Transaction, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT wt.id, wt.type, wt.amount, COALESCE(wt.reference_type,''), wt.created_at
		FROM wallet_transactions wt
		JOIN wallets w ON w.id = wt.wallet_id
		WHERE w.user_id = $1 AND wt.type <> 'finalize'
		ORDER BY wt.created_at DESC
		LIMIT $2`, userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	// 'finalize' tidak ditampilkan: itu hanya mengubah reservasi menjadi
	// pemakaian permanen; pengurangan saldonya sudah tercatat di 'reserve'.
	txs := []Transaction{}
	for rows.Next() {
		var t Transaction
		if err := rows.Scan(&t.ID, &t.Type, &t.Amount, &t.ReferenceType, &t.CreatedAt); err != nil {
			return nil, err
		}
		txs = append(txs, t)
	}
	return txs, nil
}

// Credit menambah saldo bebas — dipanggil saat pembayaran sukses (FR-013).
// Wajib dijalankan dalam transaction yang sama dengan update orders.status
// oleh pemanggil (modul payment), sesuai Phase 7.4.
func (r *Repository) Credit(ctx context.Context, tx pgx.Tx, userID string, amount int, referenceID, referenceType string) error {
	var walletID string
	if err := tx.QueryRow(ctx,
		`UPDATE wallets SET balance = balance + $1, updated_at = now()
		 WHERE user_id = $2 RETURNING id`, amount, userID,
	).Scan(&walletID); err != nil {
		return err
	}
	_, err := tx.Exec(ctx,
		`INSERT INTO wallet_transactions (wallet_id, type, amount, reference_id, reference_type)
		 VALUES ($1, 'purchase', $2, $3, $4)`, walletID, amount, referenceID, referenceType)
	return err
}

// Reserve meng-hold saldo untuk stamping request (Phase 6.19).
// balance -= n, reserved_balance += n, dalam satu transaction dengan
// pembuatan stamping_requests oleh pemanggil (modul stamping).
func (r *Repository) Reserve(ctx context.Context, tx pgx.Tx, userID string, amount int, referenceID, referenceType string) error {
	var walletID string
	err := tx.QueryRow(ctx, `
		UPDATE wallets
		SET balance = balance - $1, reserved_balance = reserved_balance + $1, updated_at = now()
		WHERE user_id = $2 AND balance >= $1
		RETURNING id`, amount, userID,
	).Scan(&walletID)
	if err == pgx.ErrNoRows {
		return ErrInsufficientBalance
	}
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx,
		`INSERT INTO wallet_transactions (wallet_id, type, amount, reference_id, reference_type)
		 VALUES ($1, 'reserve', $2, $3, $4)`, walletID, -amount, referenceID, referenceType)
	return err
}

// Finalize menghapus saldo yang di-reserve secara permanen (stamping sukses).
func (r *Repository) Finalize(ctx context.Context, tx pgx.Tx, userID string, amount int, referenceID, referenceType string) error {
	var walletID string
	if err := tx.QueryRow(ctx,
		`UPDATE wallets SET reserved_balance = reserved_balance - $1, updated_at = now()
		 WHERE user_id = $2 RETURNING id`, amount, userID,
	).Scan(&walletID); err != nil {
		return err
	}
	_, err := tx.Exec(ctx,
		`INSERT INTO wallet_transactions (wallet_id, type, amount, reference_id, reference_type)
		 VALUES ($1, 'finalize', $2, $3, $4)`, walletID, -amount, referenceID, referenceType)
	return err
}

// Release mengembalikan saldo yang di-reserve (stamping gagal permanen — BRULE-BAL-02).
func (r *Repository) Release(ctx context.Context, tx pgx.Tx, userID string, amount int, referenceID, referenceType string) error {
	var walletID string
	if err := tx.QueryRow(ctx, `
		UPDATE wallets
		SET balance = balance + $1, reserved_balance = reserved_balance - $1, updated_at = now()
		WHERE user_id = $2 RETURNING id`, amount, userID,
	).Scan(&walletID); err != nil {
		return err
	}
	_, err := tx.Exec(ctx,
		`INSERT INTO wallet_transactions (wallet_id, type, amount, reference_id, reference_type)
		 VALUES ($1, 'release', $2, $3, $4)`, walletID, amount, referenceID, referenceType)
	return err
}
