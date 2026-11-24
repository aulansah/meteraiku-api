package middleware

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const secret = "test-secret"

type fakeRevoker struct{ since map[string]time.Time }

func (f fakeRevoker) IsRevoked(_ context.Context, userID string, iat time.Time) (bool, error) {
	t, ok := f.since[userID]
	return ok && !iat.After(t), nil
}

func sign(t *testing.T, claims jwt.MapClaims) string {
	t.Helper()
	s, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(secret))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestAuth(t *testing.T) {
	now := time.Now()
	access := func(sub string, iat time.Time) jwt.MapClaims {
		return jwt.MapClaims{"sub": sub, "typ": "access", "iat": iat.Unix(), "exp": now.Add(15 * time.Minute).Unix()}
	}
	rev := fakeRevoker{since: map[string]time.Time{"suspended": now}}

	cases := []struct {
		name   string
		header string
		want   int
	}{
		{"no header", "", http.StatusUnauthorized},
		{"valid", "Bearer " + sign(t, access("u1", now)), http.StatusOK},
		{"refresh type rejected", "Bearer " + sign(t, jwt.MapClaims{"sub": "u1", "typ": "refresh", "exp": now.Add(time.Hour).Unix()}), http.StatusUnauthorized},
		{"expired", "Bearer " + sign(t, jwt.MapClaims{"sub": "u1", "typ": "access", "exp": now.Add(-time.Minute).Unix()}), http.StatusUnauthorized},
		{"no exp", "Bearer " + sign(t, jwt.MapClaims{"sub": "u1", "typ": "access"}), http.StatusUnauthorized},
		{"revoked: issued before suspension", "Bearer " + sign(t, access("suspended", now.Add(-time.Minute))), http.StatusUnauthorized},
		{"issued after revocation", "Bearer " + sign(t, access("suspended", now.Add(2*time.Second))), http.StatusOK},
	}
	h := Auth(secret, rev)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if GetUserID(r.Context()) == "" {
			t.Error("user id missing from context")
		}
	}))
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			if c.header != "" {
				req.Header.Set("Authorization", c.header)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != c.want {
				t.Fatalf("got %d, want %d (%s)", rec.Code, c.want, rec.Body.String())
			}
		})
	}
}

func TestAuthWrongAlgorithm(t *testing.T) {
	tok := jwt.NewWithClaims(jwt.SigningMethodNone, jwt.MapClaims{"sub": "u1", "typ": "access", "exp": time.Now().Add(time.Minute).Unix()})
	s, _ := tok.SignedString(jwt.UnsafeAllowNoneSignatureType)
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Authorization", "Bearer "+s)
	rec := httptest.NewRecorder()
	Auth(secret, nil)(http.NotFoundHandler()).ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("alg=none accepted: %d", rec.Code)
	}
}
