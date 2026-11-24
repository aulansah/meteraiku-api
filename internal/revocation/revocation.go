// Package revocation mencabut access token yang masih berlaku.
//
// Access token (JWT) bersifat stateless dan berumur 15 menit. Menghapus
// refresh token saat akun ditangguhkan belum cukup: access token yang sudah
// terbit tetap lolos verifikasi tanda tangan sampai kedaluwarsa. Paket ini
// mencatat "dicabut sejak" per pengguna di Redis; middleware Auth menolak
// token yang terbit (iat) pada atau sebelum waktu tersebut.
//
// Kunci cukup hidup selama umur access token: setelah itu semua token lama
// sudah kedaluwarsa dengan sendirinya.
package revocation

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
)

type Store struct {
	rdb *redis.Client
	ttl time.Duration
}

// New — ttl harus >= umur access token.
func New(rdb *redis.Client, ttl time.Duration) *Store { return &Store{rdb: rdb, ttl: ttl} }

func key(userID string) string { return "revoked:user:" + userID }

// RevokeUser membatalkan semua access token pengguna yang terbit sampai detik ini.
func (s *Store) RevokeUser(ctx context.Context, userID string) error {
	return s.rdb.Set(ctx, key(userID), strconv.FormatInt(time.Now().Unix(), 10), s.ttl).Err()
}

// Restore menghapus pencabutan saat akun diaktifkan kembali. Tanpa ini,
// token baru yang terbit pada detik yang sama dengan penangguhan (iat
// berpresisi detik) ikut tertolak.
func (s *Store) Restore(ctx context.Context, userID string) error {
	return s.rdb.Del(ctx, key(userID)).Err()
}

// IsRevoked melaporkan apakah token dengan iat tersebut sudah dicabut.
func (s *Store) IsRevoked(ctx context.Context, userID string, issuedAt time.Time) (bool, error) {
	v, err := s.rdb.Get(ctx, key(userID)).Result()
	if errors.Is(err, redis.Nil) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	since, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return false, err
	}
	return issuedAt.Unix() <= since, nil
}
