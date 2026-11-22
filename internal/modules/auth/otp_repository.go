package auth

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

var (
	ErrOTPInvalid     = errors.New("otp_invalid")
	ErrOTPExpired     = errors.New("otp_expired")
	ErrOTPMaxAttempts = errors.New("otp_max_attempts")
)

const (
	otpTTL         = 5 * time.Minute // [ARCHITECTURE ASSUMPTION — Phase 6.22] nilai kerja sementara
	otpMaxAttempts = 3               // BRULE-AUTH-01
)

// OTPRepository — implementasi konkret dari desain Phase 6.22: OTP
// disimpan sementara di Redis dengan TTL, BUKAN di PostgreSQL (data
// sementara tidak butuh persistensi permanen).
type OTPRepository struct {
	redis *redis.Client
}

func NewOTPRepository(redisClient *redis.Client) *OTPRepository {
	return &OTPRepository{redis: redisClient}
}

func otpKey(phoneNumber, purpose string) string {
	return fmt.Sprintf("otp:%s:%s", purpose, phoneNumber)
}
func otpAttemptsKey(phoneNumber, purpose string) string {
	return fmt.Sprintf("otp_attempts:%s:%s", purpose, phoneNumber)
}

// Generate — FR-004. Membuat kode 6 digit acak, simpan ke Redis dengan TTL.
func (r *OTPRepository) Generate(ctx context.Context, phoneNumber, purpose string) (string, error) {
	code := randomDigits(6)
	if err := r.redis.Set(ctx, otpKey(phoneNumber, purpose), code, otpTTL).Err(); err != nil {
		return "", err
	}
	r.redis.Del(ctx, otpAttemptsKey(phoneNumber, purpose)) // reset counter percobaan
	return code, nil
}

// Verify — memvalidasi kode, menghitung percobaan gagal (BRULE-AUTH-01).
func (r *OTPRepository) Verify(ctx context.Context, phoneNumber, purpose, code string) error {
	attemptsKey := otpAttemptsKey(phoneNumber, purpose)
	attempts, _ := r.redis.Incr(ctx, attemptsKey).Result()
	r.redis.Expire(ctx, attemptsKey, otpTTL)

	if attempts > otpMaxAttempts {
		return ErrOTPMaxAttempts
	}

	stored, err := r.redis.Get(ctx, otpKey(phoneNumber, purpose)).Result()
	if err == redis.Nil {
		return ErrOTPExpired
	}
	if err != nil {
		return err
	}
	if stored != code {
		return ErrOTPInvalid
	}

	// Sukses — hapus agar tidak bisa dipakai ulang (single-use).
	r.redis.Del(ctx, otpKey(phoneNumber, purpose))
	r.redis.Del(ctx, attemptsKey)
	return nil
}

func randomDigits(n int) string {
	digits := make([]byte, n)
	b := make([]byte, n)
	rand.Read(b)
	for i := range digits {
		digits[i] = '0' + b[i]%10
	}
	return string(digits)
}

// AllowSend membatasi permintaan kirim-ulang OTP: 1 kali per 30 detik per nomor
// (mencegah spam SMS dan pemborosan biaya gateway).
func (r *OTPRepository) AllowSend(ctx context.Context, phoneNumber string) bool {
	ok, err := r.redis.SetNX(ctx, "otp_cooldown:"+phoneNumber, 1, 30*time.Second).Result()
	return err != nil || ok
}
