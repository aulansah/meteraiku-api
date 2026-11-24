package main

import (
	"context"
	"net/http"

	"github.com/go-chi/chi/v5"
	chimw "github.com/go-chi/chi/v5/middleware"

	"meteraiku-backend/internal/config"
	"meteraiku-backend/internal/middleware"
	"meteraiku-backend/internal/modules/admin"
	"meteraiku-backend/internal/modules/auth"
	"meteraiku-backend/internal/modules/document"
	"meteraiku-backend/internal/modules/identity"
	"meteraiku-backend/internal/modules/notification"
	"meteraiku-backend/internal/modules/payment"
	"meteraiku-backend/internal/modules/stamping"
	"meteraiku-backend/internal/modules/wallet"
	"meteraiku-backend/internal/webui"
)

type handlers struct {
	auth         *auth.Handler
	wallet       *wallet.Handler
	stamping     *stamping.Handler
	document     *document.Handler
	payment      *payment.Handler
	identity     *identity.Handler
	notification *notification.Handler
	admin        *admin.Handler
	revocations  middleware.RevocationChecker // boleh nil (uji rute)
}

// newRouter menyusun seluruh rute HTTP. Dipisah dari main() agar daftar
// rutenya bisa diuji terhadap openapi.yaml (router_test.go).
func newRouter(cfg config.Config, h handlers, ping func(context.Context) error) http.Handler {
	r := chi.NewRouter()
	r.Use(chimw.Recoverer)
	r.Use(middleware.CorrelationID)
	r.Use(chimw.Logger)
	if cfg.IsLocal() {
		r.Use(middleware.LocalCORS) // untuk flutter run -d chrome dan meteraiku-web
	}
	r.Use(chimw.StripSlashes) // "/documents/" dan "/documents" diperlakukan sama

	r.Get("/healthz", func(w http.ResponseWriter, r *http.Request) {
		if err := ping(r.Context()); err != nil {
			http.Error(w, "database tidak terjangkau", http.StatusServiceUnavailable)
			return
		}
		w.Write([]byte("ok"))
	})
	// Halaman yang terbuka saat QR pada dokumen dipindai.
	r.Get("/v/{code}", webui.VerifyPage)
	// Dokumentasi API: Swagger UI + spesifikasi OpenAPI.
	r.Get("/docs", webui.DocsPage)
	r.Get("/openapi.yaml", webui.OpenAPISpec)
	r.Handle("/docs/assets/*", webui.DocsAssets())

	r.Route("/api/v1", func(r chi.Router) {
		// Publik — tidak butuh Bearer token
		auth.RegisterRoutes(r, h.auth)
		payment.RegisterWebhookRoutes(r, h.payment)  // dipanggil penyedia, bertanda tangan HMAC
		stamping.RegisterPublicRoutes(r, h.stamping) // GET /verify/{code}

		// Terproteksi — wajib Bearer token (Phase 6.23-6.24)
		r.Group(func(r chi.Router) {
			r.Use(middleware.Auth(cfg.JWTSecret, h.revocations))
			auth.RegisterProtectedRoutes(r, h.auth)
			wallet.RegisterRoutes(r, h.wallet)
			stamping.RegisterRoutes(r, h.stamping)
			document.RegisterRoutes(r, h.document)
			payment.RegisterProtectedRoutes(r, h.payment)
			identity.RegisterRoutes(r, h.identity)
			notification.RegisterRoutes(r, h.notification)
			admin.RegisterRoutes(r, h.admin)
		})
	})
	return r
}
