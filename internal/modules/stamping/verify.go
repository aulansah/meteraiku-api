package stamping

import (
	"context"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"

	"meteraiku-backend/internal/apierror"
	"meteraiku-backend/internal/middleware"
)

// PublicVerification — data MINIMAL yang boleh dilihat siapa pun yang memindai QR.
// Sengaja TIDAK memuat: user_id, nama pemilik, nama file lengkap, URL file.
type PublicVerification struct {
	Code       string    `json:"code"`
	Valid      bool      `json:"valid"`
	StampedAt  time.Time `json:"stamped_at"`
	PageNumber int       `json:"page_number"`
	FileHint   string    `json:"file_hint"` // nama file tersamar: "kon***.pdf"
	// SHA256 berkas bertanda. Siapa pun yang memegang berkasnya bisa
	// menghitung ulang dan mencocokkan: berbeda = berkas sudah diubah.
	SHA256 *string `json:"sha256"`
}

func maskFileName(name string) string {
	ext := ""
	if i := strings.LastIndex(name, "."); i > 0 {
		ext, name = name[i:], name[:i]
	}
	r := []rune(name)
	if len(r) > 3 {
		r = r[:3]
	}
	return string(r) + "***" + ext
}

// FindPublicByCode hanya mengembalikan stempel berstatus success.
func (r *Repository) FindPublicByCode(ctx context.Context, code string) (*PublicVerification, error) {
	var (
		v    PublicVerification
		name string
	)
	err := r.pool.QueryRow(ctx, `
		SELECT sr.public_code, sr.updated_at, sp.page_number, d.file_name, d.stamped_sha256
		FROM stamping_requests sr
		JOIN documents d ON d.id = sr.document_id
		JOIN stamp_positions sp ON sp.id = sr.stamp_position_id
		WHERE sr.public_code = $1 AND sr.status = 'success'`, code,
	).Scan(&v.Code, &v.StampedAt, &v.PageNumber, &name, &v.SHA256)
	if err == pgx.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	v.Valid = true
	v.FileHint = maskFileName(name)
	return &v, nil
}

// --- rate limit sederhana per-IP (in-memory). Produksi: pindah ke Redis
// (Phase 6.22) agar konsisten antar-instance. ---
type ipLimiter struct {
	mu     sync.Mutex
	hits   map[string][]time.Time
	max    int
	window time.Duration
}

func newIPLimiter(max int, window time.Duration) *ipLimiter {
	return &ipLimiter{hits: map[string][]time.Time{}, max: max, window: window}
}

func (l *ipLimiter) allow(ip string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	cut := now.Add(-l.window)
	kept := l.hits[ip][:0]
	for _, t := range l.hits[ip] {
		if t.After(cut) {
			kept = append(kept, t)
		}
	}
	if len(kept) >= l.max {
		l.hits[ip] = kept
		return false
	}
	l.hits[ip] = append(kept, now)
	return true
}

var verifyLimiter = newIPLimiter(30, time.Minute)

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// RegisterPublicRoutes — TANPA Bearer token. Dipasang di luar grup Auth.
func RegisterPublicRoutes(r chi.Router, h *Handler) {
	r.Get("/verify/{code}", h.verify)
}

// GET /api/v1/verify/{code}
// Memverifikasi stempel terhadap catatan MeteraiKu. Ini BUKAN pengecekan
// keabsahan hukum meterai resmi; itu tetap lewat sistem penerbit/distributor.
func (h *Handler) verify(w http.ResponseWriter, r *http.Request) {
	cid := middleware.GetCorrelationID(r.Context())
	if !verifyLimiter.allow(clientIP(r)) {
		apierror.Write(w, http.StatusTooManyRequests, "RATE_LIMITED", "Terlalu banyak percobaan, coba lagi sebentar", cid, true)
		return
	}
	code := strings.ToUpper(strings.TrimSpace(chi.URLParam(r, "code")))
	if !IsValidPublicCode(code) {
		apierror.Write(w, http.StatusNotFound, apierror.CodeNotFound, "Stempel tidak ditemukan", cid, false)
		return
	}
	v, err := h.repo.FindPublicByCode(r.Context(), code)
	if err != nil {
		apierror.Write(w, http.StatusInternalServerError, apierror.CodeInternal, "Terjadi kesalahan", cid, true)
		return
	}
	if v == nil {
		// Pesan sama untuk "tidak ada" dan "belum sukses" agar tidak membocorkan status.
		apierror.Write(w, http.StatusNotFound, apierror.CodeNotFound, "Stempel tidak ditemukan", cid, false)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeData(w, http.StatusOK, v)
}
