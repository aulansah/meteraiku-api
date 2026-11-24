package config

import (
	"os"
	"strings"
)

// Config memuat seluruh konfigurasi dari environment variable.
// Sesuai Phase 6.37 (Environment Isolation) — tidak ada nilai
// production yang di-hardcode di kode.
type Config struct {
	DatabaseURL string // bawaan port 5433: docker-compose memetakan 5433→5432 (5432 sering dipakai Postgres Windows)
	RedisURL    string
	JWTSecret   string
	Port        string
	Environment string // local | development | staging | production

	// Object storage S3-compatible (MinIO lokal) — Phase 6.15
	StorageEndpoint  string
	StorageAccessKey string
	StorageSecretKey string
	StorageUseSSL    bool

	// PublicBaseURL: alamat backend yang bisa dibuka dari ponsel pemindai QR.
	// QR pada dokumen berisi {PublicBaseURL}/v/{kode}.
	PublicBaseURL string
	// WebhookSecret: kunci HMAC-SHA256 untuk memverifikasi webhook pembayaran.
	WebhookSecret string
	// MigrationsDir: folder berisi *.up.sql; kosong = jangan migrasi otomatis.
	MigrationsDir string
	// StampingProvider: "mock" (bawaan) atau "mock-fail" (selalu gagal; hanya local).
	StampingProvider string
	// IdentityAutoApprove: penyedia e-KYC tiruan langsung menyetujui. false =
	// pengajuan menunggu tinjauan admin di panel web.
	IdentityAutoApprove bool
	// AdminPhone/AdminPassword: akun admin yang disiapkan saat start. Di
	// lingkungan local ada nilai bawaan; di lingkungan lain wajib diisi
	// sendiri (kosong = tidak membuat admin).
	AdminPhone    string
	AdminPassword string
}

// IsLocal: fitur bantu pengembangan (OTP di response, simulasi pembayaran)
// HANYA aktif di lingkungan local.
func (c Config) IsLocal() bool { return c.Environment == "local" }

func Load() Config {
	port := getEnv("PORT", "8080")
	c := Config{
		DatabaseURL: getEnv("DATABASE_URL", "postgres://postgres:postgres@localhost:5433/meteraiku?sslmode=disable"),
		RedisURL:    getEnv("REDIS_URL", "localhost:6379"),
		JWTSecret:   getEnv("JWT_SECRET", "dev-secret-change-in-production"),
		Port:        port,
		Environment: getEnv("ENVIRONMENT", "local"),

		StorageEndpoint:  getEnv("STORAGE_ENDPOINT", "localhost:9000"),
		StorageAccessKey: getEnv("STORAGE_ACCESS_KEY", "minioadmin"),
		StorageSecretKey: getEnv("STORAGE_SECRET_KEY", "minioadmin"),
		StorageUseSSL:    getEnv("STORAGE_USE_SSL", "false") == "true",

		PublicBaseURL: strings.TrimRight(getEnv("PUBLIC_BASE_URL", "http://localhost:"+port), "/"),
		WebhookSecret: getEnv("PAYMENT_WEBHOOK_SECRET", "dev-webhook-secret"),
		MigrationsDir: getEnv("MIGRATIONS_DIR", "migrations"),

		StampingProvider:    getEnv("STAMPING_PROVIDER", "mock"),
		IdentityAutoApprove: getEnv("IDENTITY_AUTO_APPROVE", "true") == "true",
		AdminPhone:          os.Getenv("ADMIN_PHONE"),
		AdminPassword:       os.Getenv("ADMIN_PASSWORD"),
	}
	if c.IsLocal() && c.AdminPhone == "" {
		c.AdminPhone, c.AdminPassword = "080000000000", "admin12345"
	}
	return c
}

// Validate menolak konfigurasi berbahaya di luar lingkungan local.
func (c Config) Validate() error {
	if c.IsLocal() {
		return nil
	}
	if c.JWTSecret == "dev-secret-change-in-production" || len(c.JWTSecret) < 32 {
		return errConfig("JWT_SECRET wajib diisi (min. 32 karakter) di luar lingkungan local")
	}
	if c.WebhookSecret == "dev-webhook-secret" {
		return errConfig("PAYMENT_WEBHOOK_SECRET wajib diisi di luar lingkungan local")
	}
	if c.AdminPhone != "" && len(c.AdminPassword) < 12 {
		return errConfig("ADMIN_PASSWORD minimal 12 karakter di luar lingkungan local")
	}
	return nil
}

type errConfig string

func (e errConfig) Error() string { return string(e) }

func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
