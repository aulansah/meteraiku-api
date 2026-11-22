package notification

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

type Repository struct {
	pool *pgxpool.Pool
}

func NewRepository(pool *pgxpool.Pool) *Repository {
	return &Repository{pool: pool}
}

// Create — dipanggil modul LAIN (stamping, payment), bukan langsung oleh
// pengguna. Sesuai Phase 6.9: notification adalah consumer pasif, tidak
// pernah memanggil balik modul bisnis (mencegah dependensi sirkular).
// Menerima pgx.Tx opsional agar bisa ikut dalam transaction pemanggil
// (mis. dicatat bersamaan dengan finalisasi stamping) — tapi kegagalan
// notifikasi TIDAK BOLEH membatalkan transaksi bisnis inti (Phase 6.20:
// notifikasi bersifat eventual consistency, bukan strong consistency),
// jadi dipanggil best-effort SETELAH commit, bukan di dalam transaction.
func (r *Repository) Create(ctx context.Context, userID, notifType, title, body, relatedEntityType, relatedEntityID string) error {
	_, err := r.pool.Exec(ctx, `
		INSERT INTO notifications (user_id, type, title, body, related_entity_type, related_entity_id)
		VALUES ($1, $2, $3, $4, $5, $6)`,
		userID, notifType, title, body, relatedEntityType, relatedEntityID)
	return err
}

type Notification struct {
	ID        string     `json:"id"`
	Type      string     `json:"type"`
	Title     string     `json:"title"`
	Body      string     `json:"body"`
	ReadAt    *time.Time `json:"read_at"`
	CreatedAt time.Time  `json:"created_at"`
}

func (r *Repository) List(ctx context.Context, userID string, limit int) ([]Notification, int, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT id, type, title, body, read_at, created_at
		FROM notifications WHERE user_id = $1
		ORDER BY created_at DESC LIMIT $2`, userID, limit)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	notifs := []Notification{}
	for rows.Next() {
		var n Notification
		if err := rows.Scan(&n.ID, &n.Type, &n.Title, &n.Body, &n.ReadAt, &n.CreatedAt); err != nil {
			return nil, 0, err
		}
		notifs = append(notifs, n)
	}

	var unreadCount int
	err = r.pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM notifications WHERE user_id = $1 AND read_at IS NULL`, userID,
	).Scan(&unreadCount)
	return notifs, unreadCount, err
}

func (r *Repository) MarkAllRead(ctx context.Context, userID string) (int, error) {
	tag, err := r.pool.Exec(ctx, `
		UPDATE notifications SET read_at = now() WHERE user_id = $1 AND read_at IS NULL`, userID)
	if err != nil {
		return 0, err
	}
	return int(tag.RowsAffected()), nil
}
