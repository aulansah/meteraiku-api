// Package webui menyajikan halaman publik yang dibuka saat QR dipindai.
package webui

import (
	_ "embed"
	"net/http"
)

//go:embed verify.html
var verifyHTML []byte

// VerifyPage — GET /v/{code}. Halaman statis; data diambil lewat
// GET /api/v1/verify/{code} oleh skrip di halaman.
func VerifyPage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; connect-src 'self'; base-uri 'none'; form-action 'none'")
	w.Write(verifyHTML)
}
