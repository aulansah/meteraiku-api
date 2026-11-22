package middleware

import (
	"net/http"
	"net/url"
)

// LocalCORS mengizinkan request dari origin localhost/127.0.0.1 (port apa
// pun) — dibutuhkan saat app Flutter dijalankan di Chrome (flutter run -d
// chrome), karena origin web app berbeda dengan backend :8080.
// Hanya dipasang di environment "local" (Phase 6.37) — staging/production
// wajib pakai daftar origin eksplisit, bukan wildcard localhost.
func LocalCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if u, err := url.Parse(origin); err == nil && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1") {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Vary", "Origin")
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, X-Correlation-ID, Idempotency-Key")
			w.Header().Set("Access-Control-Expose-Headers", "X-Correlation-ID, Content-Disposition")

			if r.Method == http.MethodOptions {
				w.WriteHeader(http.StatusNoContent)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}
