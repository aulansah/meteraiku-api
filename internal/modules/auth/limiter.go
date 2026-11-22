package auth

import (
	"context"
	"time"

	"github.com/redis/go-redis/v9"
)

// AttemptLimiter — penghitung percobaan gagal di Redis (Phase 6.22).
// Dipakai untuk kunci sementara login (BRULE-AUTH-02) dan PIN (BRULE-AUTH-03).
type AttemptLimiter struct {
	redis  *redis.Client
	max    int64
	window time.Duration
}

func NewAttemptLimiter(redisClient *redis.Client, max int64, window time.Duration) *AttemptLimiter {
	return &AttemptLimiter{redis: redisClient, max: max, window: window}
}

// Locked: true jika percobaan gagal sudah mencapai batas.
func (l *AttemptLimiter) Locked(ctx context.Context, key string) bool {
	n, err := l.redis.Get(ctx, "attempts:"+key).Int64()
	return err == nil && n >= l.max
}

// Fail mencatat satu kegagalan dan mengembalikan sisa percobaan.
func (l *AttemptLimiter) Fail(ctx context.Context, key string) (remaining int64) {
	n, err := l.redis.Incr(ctx, "attempts:"+key).Result()
	if err != nil {
		return l.max
	}
	if n == 1 {
		l.redis.Expire(ctx, "attempts:"+key, l.window)
	}
	if n >= l.max {
		return 0
	}
	return l.max - n
}

func (l *AttemptLimiter) Reset(ctx context.Context, key string) {
	l.redis.Del(ctx, "attempts:"+key)
}
