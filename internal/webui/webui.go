// Package webui menyajikan halaman publik yang dibuka saat QR dipindai.
package webui

import (
	"embed"
	"io/fs"
	"net/http"
)

//go:embed verify.html
var verifyHTML []byte

//go:embed docs.html
var docsHTML []byte

//go:embed openapi.yaml
var openAPIYAML []byte

// OpenAPI mengembalikan spesifikasi OpenAPI (dipakai juga oleh uji rute).
func OpenAPI() []byte { return openAPIYAML }

//go:embed swagger/swagger-ui-bundle.js swagger/swagger-ui.css swagger/init.js
var swaggerFS embed.FS

const docsCSP = "default-src 'none'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self'; font-src 'self' data:; base-uri 'none'; form-action 'none'"

// DocsPage — GET /docs: Swagger UI untuk mencoba API langsung dari browser.
// Asetnya tertanam di binary (tanpa CDN), jadi bekerja juga tanpa internet.
func DocsPage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", docsCSP)
	w.Write(docsHTML)
}

// DocsAssets — GET /docs/assets/*: berkas Swagger UI.
func DocsAssets() http.Handler {
	sub, err := fs.Sub(swaggerFS, "swagger")
	if err != nil {
		panic(err)
	}
	files := http.StripPrefix("/docs/assets/", http.FileServer(http.FS(sub)))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "public, max-age=86400")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		files.ServeHTTP(w, r)
	})
}

// OpenAPISpec — GET /openapi.yaml.
func OpenAPISpec(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/yaml; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Write(openAPIYAML)
}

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
