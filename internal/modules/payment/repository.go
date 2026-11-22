package payment

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"meteraiku-backend/internal/modules/wallet"
)

var (
	ErrOrderNotFound   = errors.New("order_not_found")
	ErrOrderNotPayable = errors.New("order_not_payable")
)

const (
	MaxQuantity = 100  // [OPEN QUESTION] batas pembelian per pesanan (VAL-010)
	serviceFee  = 2000 // [ARCHITECTURE ASSUMPTION] biaya layanan flat
)

const unitPrice = 10000 // Rp 10.000 per e-Meterai — [OPEN QUESTION] sumber harga final (config/DB) belum ditentukan

type Repository struct {
	pool       *pgxpool.Pool
	walletRepo *wallet.Repository
}

func NewRepository(pool *pgxpool.Pool, walletRepo *wallet.Repository) *Repository {
	return &Repository{pool: pool, walletRepo: walletRepo}
}

type Order struct {
	ID          string `json:"id"`
	Quantity    int    `json:"quantity"`
	UnitPrice   int    `json:"unit_price"`
	ServiceFee  int    `json:"service_fee"`
	TotalAmount int    `json:"total_amount"`
	Status      string `json:"status"`
}

// CreateOrder — FR-012/FR-015. Idempotency di level insert: jika key
// yang sama sudah ada, kembalikan order yang sudah ada (Phase 7.7).
func (r *Repository) CreateOrder(ctx context.Context, userID string, quantity int, idempotencyKey string) (Order, bool, error) {
	// Cek dulu apakah idempotency key sudah pernah dipakai.
	existing, err := r.findByIdempotencyKey(ctx, userID, idempotencyKey)
	if err != nil {
		return Order{}, false, err
	}
	if existing != nil {
		return *existing, true, nil // true = existing order dikembalikan, bukan dibuat baru
	}

	total := quantity*unitPrice + serviceFee

	var o Order
	err = r.pool.QueryRow(ctx, `
		INSERT INTO orders (user_id, quantity, unit_price, service_fee, total_amount, status, idempotency_key, expires_at)
		VALUES ($1, $2, $3, $4, $5, 'created', $6, now() + interval '1 hour')
		RETURNING id, quantity, unit_price, service_fee, total_amount, status`,
		userID, quantity, unitPrice, serviceFee, total, idempotencyKey,
	).Scan(&o.ID, &o.Quantity, &o.UnitPrice, &o.ServiceFee, &o.TotalAmount, &o.Status)
	return o, false, err
}

func (r *Repository) findByIdempotencyKey(ctx context.Context, userID, key string) (*Order, error) {
	var o Order
	err := r.pool.QueryRow(ctx, `
		SELECT id, quantity, unit_price, service_fee, total_amount, status
		FROM orders WHERE idempotency_key = $1 AND user_id = $2`, key, userID,
	).Scan(&o.ID, &o.Quantity, &o.UnitPrice, &o.ServiceFee, &o.TotalAmount, &o.Status)
	if err == pgx.ErrNoRows {
		return nil, nil
	}
	return &o, err
}

// AttachPaymentInstruction — dipanggil setelah CreatePayment ke provider sukses.
// GetPayable — pesanan milik userID yang masih boleh dibayar. Pesanan yang
// lewat batas waktu ditandai 'expired' di sini (kedaluwarsa "malas").
func (r *Repository) GetPayable(ctx context.Context, orderID, userID string) (Order, error) {
	if _, err := r.pool.Exec(ctx, `
		UPDATE orders SET status = 'expired', updated_at = now()
		WHERE id = $1 AND user_id = $2 AND status IN ('created','pending') AND expires_at < now()`, orderID, userID); err != nil {
		return Order{}, err
	}
	var o Order
	err := r.pool.QueryRow(ctx, `
		SELECT id, quantity, unit_price, service_fee, total_amount, status
		FROM orders WHERE id = $1 AND user_id = $2`, orderID, userID,
	).Scan(&o.ID, &o.Quantity, &o.UnitPrice, &o.ServiceFee, &o.TotalAmount, &o.Status)
	if errors.Is(err, pgx.ErrNoRows) {
		return o, ErrOrderNotFound
	}
	if err != nil {
		return o, err
	}
	if o.Status != "created" && o.Status != "pending" {
		return o, ErrOrderNotPayable
	}
	return o, nil
}

// AttachPaymentInstruction — hanya untuk pesanan yang belum final. Penjaga
// status di WHERE mencegah pesanan 'success' kembali ke 'pending' (yang
// akan membuka kredit ganda saat webhook berikutnya datang).
func (r *Repository) AttachPaymentInstruction(ctx context.Context, orderID, userID, providerRef, method string) error {
	tag, err := r.pool.Exec(ctx, `
		UPDATE orders SET status = 'pending', provider_reference_id = $1, payment_method = $2, updated_at = now()
		WHERE id = $3 AND user_id = $4 AND status IN ('created','pending')`, providerRef, method, orderID, userID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrOrderNotPayable
	}
	return nil
}

// OrderStatus — untuk polling status (FR-017).
type OrderStatus struct {
	Status      string  `json:"status"`
	Quantity    int     `json:"quantity"`
	TotalAmount int     `json:"total_amount"`
	ProviderRef *string `json:"-"`
}

func (r *Repository) GetStatus(ctx context.Context, orderID, userID string) (OrderStatus, error) {
	if _, err := r.pool.Exec(ctx, `
		UPDATE orders SET status = 'expired', updated_at = now()
		WHERE id = $1 AND user_id = $2 AND status IN ('created','pending') AND expires_at < now()`, orderID, userID); err != nil {
		return OrderStatus{}, err
	}
	var st OrderStatus
	err := r.pool.QueryRow(ctx,
		`SELECT status, quantity, total_amount, provider_reference_id FROM orders WHERE id = $1 AND user_id = $2`, orderID, userID,
	).Scan(&st.Status, &st.Quantity, &st.TotalAmount, &st.ProviderRef)
	if errors.Is(err, pgx.ErrNoRows) {
		return st, ErrOrderNotFound
	}
	return st, err
}

// HandleWebhookSuccess — inti dari Phase 6.18/7.4: update order.status +
// wallet.Credit() dalam SATU database transaction. Duplicate webhook
// (providerRef sama, order sudah 'success') diabaikan secara aman
// (ERR-PAY-04, Phase 6.32). Mengembalikan userID & quantity untuk
// keperluan notifikasi best-effort oleh pemanggil (Handler).
func (r *Repository) HandleWebhookSuccess(ctx context.Context, providerRef string) (userID, orderID string, quantity int, alreadyProcessed bool, err error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return "", "", 0, false, err
	}
	defer tx.Rollback(ctx)

	var status string
	err = tx.QueryRow(ctx, `
		SELECT id, user_id, quantity, status FROM orders
		WHERE provider_reference_id = $1 FOR UPDATE`, providerRef,
	).Scan(&orderID, &userID, &quantity, &status)
	if err == pgx.ErrNoRows {
		return "", "", 0, false, ErrOrderNotFound
	}
	if err != nil {
		return "", "", 0, false, err
	}

	// Idempotent guard: kalau sudah 'success', webhook duplikat — abaikan tanpa efek ganda.
	if status == "success" {
		return userID, orderID, quantity, true, nil
	}

	if _, err := tx.Exec(ctx, `UPDATE orders SET status = 'success', updated_at = now() WHERE id = $1`, orderID); err != nil {
		return "", "", 0, false, err
	}
	if err := r.walletRepo.Credit(ctx, tx, userID, quantity, orderID, "order"); err != nil {
		return "", "", 0, false, err
	}

	if err := tx.Commit(ctx); err != nil {
		return "", "", 0, false, err
	}
	return userID, orderID, quantity, false, nil
}

func (r *Repository) HandleWebhookFailed(ctx context.Context, providerRef string) (userID, orderID string, err error) {
	err = r.pool.QueryRow(ctx, `
		UPDATE orders SET status = 'failed', updated_at = now()
		WHERE provider_reference_id = $1 AND status = 'pending'
		RETURNING user_id, id`, providerRef,
	).Scan(&userID, &orderID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", nil // sudah final atau tidak ditemukan — bukan error fatal
	}
	return userID, orderID, err
}
