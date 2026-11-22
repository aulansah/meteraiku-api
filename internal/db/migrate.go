package db

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Migrate menjalankan semua berkas *.up.sql di dir yang belum tercatat di
// tabel schema_migrations, berurutan menurut nama, masing-masing dalam
// satu transaction. Aman dijalankan berulang.
func Migrate(ctx context.Context, pool *pgxpool.Pool, dir string) (applied []string, err error) {
	files, err := filepath.Glob(filepath.Join(dir, "*.up.sql"))
	if err != nil {
		return nil, err
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("tidak ada berkas migrasi di %s", dir)
	}
	sort.Strings(files)

	if _, err := pool.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		version TEXT PRIMARY KEY, applied_at TIMESTAMPTZ NOT NULL DEFAULT now())`); err != nil {
		return nil, err
	}
	// Basis data lama yang skemanya dibuat manual sebelum ada pencatatan:
	// tandai 0001 sudah terpasang. Migrasi berikutnya memakai IF NOT EXISTS
	// sehingga aman dijalankan pada skema yang sebagian sudah ada.
	var hasUsers bool
	if err := pool.QueryRow(ctx, `SELECT to_regclass('public.users') IS NOT NULL`).Scan(&hasUsers); err != nil {
		return nil, err
	}
	if hasUsers {
		if _, err := pool.Exec(ctx, `INSERT INTO schema_migrations (version) VALUES ('0001_init') ON CONFLICT DO NOTHING`); err != nil {
			return nil, err
		}
	}

	for _, f := range files {
		version := strings.TrimSuffix(filepath.Base(f), ".up.sql")
		var done bool
		if err := pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM schema_migrations WHERE version = $1)`, version).Scan(&done); err != nil {
			return applied, err
		}
		if done {
			continue
		}
		sqlBytes, err := os.ReadFile(f)
		if err != nil {
			return applied, err
		}
		tx, err := pool.Begin(ctx)
		if err != nil {
			return applied, err
		}
		if _, err := tx.Exec(ctx, string(sqlBytes)); err != nil {
			tx.Rollback(ctx)
			return applied, fmt.Errorf("migrasi %s gagal: %w", version, err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO schema_migrations (version) VALUES ($1)`, version); err != nil {
			tx.Rollback(ctx)
			return applied, err
		}
		if err := tx.Commit(ctx); err != nil {
			return applied, err
		}
		applied = append(applied, version)
	}
	return applied, nil
}
