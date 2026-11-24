package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"meteraiku-backend/internal/config"
	"meteraiku-backend/internal/db"
	"meteraiku-backend/internal/modules/admin"
	"meteraiku-backend/internal/modules/auth"
	"meteraiku-backend/internal/modules/document"
	"meteraiku-backend/internal/modules/identity"
	"meteraiku-backend/internal/modules/notification"
	"meteraiku-backend/internal/modules/payment"
	"meteraiku-backend/internal/modules/stamping"
	"meteraiku-backend/internal/modules/wallet"
	"meteraiku-backend/internal/providers"
	"meteraiku-backend/internal/revocation"
)

func main() {
	cfg := config.Load()
	if err := cfg.Validate(); err != nil {
		log.Fatalf("konfigurasi tidak aman: %v", err)
	}

	ctx := context.Background()
	pool, err := db.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Fatalf("gagal konek database: %v", err)
	}
	defer pool.Close()

	if cfg.MigrationsDir != "" {
		applied, err := db.Migrate(ctx, pool, cfg.MigrationsDir)
		if err != nil {
			log.Fatalf("migrasi gagal: %v", err)
		}
		if len(applied) > 0 {
			log.Printf("migrasi diterapkan: %v", applied)
		}
	}

	redisClient, err := db.ConnectRedis(ctx, cfg.RedisURL)
	if err != nil {
		log.Fatalf("gagal konek redis: %v", err)
	}
	defer redisClient.Close()

	storage, err := providers.NewMinioStorage(cfg.StorageEndpoint, cfg.StorageAccessKey, cfg.StorageSecretKey, cfg.StorageUseSSL)
	if err != nil {
		log.Fatalf("gagal konek object storage: %v", err)
	}

	// Wiring modul — mengikuti Module Dependency Matrix Phase 6.10:
	// stamping bergantung pada wallet/auth/document, tidak sebaliknya.
	// Penyedia Mock* dipakai selama vendor belum dipilih
	// ([ARCHITECTURE QUESTION — Phase 6.42 #11]); GANTI sebelum produksi.
	authRepo := auth.NewRepository(pool)
	otpRepo := auth.NewOTPRepository(redisClient)
	loginLimiter := auth.NewAttemptLimiter(redisClient, 5, 15*time.Minute)
	pinLimiter := auth.NewAttemptLimiter(redisClient, 5, 15*time.Minute)
	authHandler := auth.NewHandler(authRepo, otpRepo, loginLimiter, cfg.JWTSecret, cfg.IsLocal())

	notificationRepo := notification.NewRepository(pool)
	notificationHandler := notification.NewHandler(notificationRepo)

	walletRepo := wallet.NewRepository(pool)
	walletHandler := wallet.NewHandler(walletRepo)

	documentHandler := document.NewHandler(document.NewRepository(pool, storage))

	var stampingProvider providers.StampingProvider = providers.NewMockStampingProvider()
	if cfg.IsLocal() && cfg.StampingProvider == "mock-fail" {
		log.Print("PERHATIAN: STAMPING_PROVIDER=mock-fail — semua pembubuhan akan gagal (simulasi)")
		stampingProvider = providers.FailingStampingProvider{}
	}
	stampingHandler := stamping.NewHandler(stamping.NewRepository(pool), walletRepo, authRepo, pinLimiter,
		stampingProvider, storage, notificationRepo, cfg.PublicBaseURL)

	identityHandler := identity.NewHandler(identity.NewRepository(pool, storage, providers.NewMockIdentityVerifier(cfg.IdentityAutoApprove)))
	// Umur kunci = umur access token (15 menit) + jeda jam.
	revocations := revocation.New(redisClient, 20*time.Minute)
	adminHandler := admin.NewHandler(admin.NewRepository(pool), storage, notificationRepo, revocations)

	if cfg.AdminPhone != "" {
		created, err := authRepo.EnsureAdmin(ctx, cfg.AdminPhone, cfg.AdminPassword)
		if err != nil {
			log.Fatalf("gagal menyiapkan akun admin: %v", err)
		}
		if created {
			log.Printf("akun admin dibuat: %s", cfg.AdminPhone)
		}
	}

	paymentHandler := payment.NewHandler(payment.NewRepository(pool, walletRepo),
		providers.NewMockPaymentProcessor(cfg.WebhookSecret), notificationRepo, cfg.IsLocal())

	r := newRouter(cfg, handlers{
		auth: authHandler, wallet: walletHandler, stamping: stampingHandler, document: documentHandler,
		payment: paymentHandler, identity: identityHandler, notification: notificationHandler, admin: adminHandler,
		revocations: revocations,
	}, pool.Ping)

	srv := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           r,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       60 * time.Second,
		WriteTimeout:      120 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	go func() {
		log.Printf("meteraiku-backend [%s] di :%s — QR mengarah ke %s/v/{kode}", cfg.Environment, cfg.Port, cfg.PublicBaseURL)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatal(err)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Printf("shutdown: %v", err)
	}
}
