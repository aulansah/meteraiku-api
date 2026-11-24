package middleware

import (
	"context"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

type userCtxKey string

const UserIDKey userCtxKey = "user_id"

func unauthorized(w http.ResponseWriter, r *http.Request, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusUnauthorized)
	w.Write([]byte(`{"error":{"code":"UNAUTHORIZED","message":"` + msg + `","correlation_id":"` + GetCorrelationID(r.Context()) + `","retryable":false}}`))
}

// RevocationChecker memeriksa apakah access token pengguna sudah dicabut
// (mis. akun ditangguhkan admin). Implementasi: internal/revocation.
type RevocationChecker interface {
	IsRevoked(ctx context.Context, userID string, issuedAt time.Time) (bool, error)
}

// Auth memvalidasi Bearer JWT sesuai Phase 6.23. Hanya menerima token
// HS256 bertipe "access" — refresh token TIDAK bisa dipakai memanggil API.
// Bila revoked tidak nil, token yang sudah dicabut ditolak walau belum kedaluwarsa.
func Auth(jwtSecret string, revoked RevocationChecker) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			authHeader := r.Header.Get("Authorization")
			if !strings.HasPrefix(authHeader, "Bearer ") {
				unauthorized(w, r, "Token tidak ditemukan")
				return
			}
			tokenStr := strings.TrimPrefix(authHeader, "Bearer ")

			token, err := jwt.Parse(tokenStr, func(t *jwt.Token) (interface{}, error) {
				return []byte(jwtSecret), nil
			}, jwt.WithValidMethods([]string{"HS256"}), jwt.WithExpirationRequired())
			if err != nil || !token.Valid {
				unauthorized(w, r, "Token tidak valid atau kedaluwarsa")
				return
			}
			claims, ok := token.Claims.(jwt.MapClaims)
			if !ok {
				unauthorized(w, r, "Token tidak valid")
				return
			}
			userID, _ := claims["sub"].(string)
			if typ, _ := claims["typ"].(string); typ != "access" || userID == "" {
				unauthorized(w, r, "Token tidak valid")
				return
			}

			if revoked != nil {
				iat, _ := claims.GetIssuedAt()
				issued := time.Time{}
				if iat != nil {
					issued = iat.Time
				}
				isRevoked, err := revoked.IsRevoked(r.Context(), userID, issued)
				if err != nil {
					// Gagal terbuka: Redis yang tidak tersedia tidak boleh mematikan
					// seluruh API. Token tetap dibatasi umur 15 menit.
					log.Printf("revocation check gagal: %v", err)
				} else if isRevoked {
					unauthorized(w, r, "Sesi telah diakhiri")
					return
				}
			}

			ctx := context.WithValue(r.Context(), UserIDKey, userID)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

func GetUserID(ctx context.Context) string {
	if v, ok := ctx.Value(UserIDKey).(string); ok {
		return v
	}
	return ""
}
