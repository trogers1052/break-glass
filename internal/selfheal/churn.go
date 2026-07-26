package selfheal

import (
	"context"
	"time"

	"github.com/redis/go-redis/v9"
)

// RedisChurn tracks restart counts in Redis so the count survives the very
// restarts it is counting. Key expires after the window, giving a rolling count.
type RedisChurn struct {
	rdb    *redis.Client
	key    string
	window time.Duration
}

// NewRedisChurn builds a RedisChurn.
func NewRedisChurn(rdb *redis.Client, key string, window time.Duration) *RedisChurn {
	return &RedisChurn{rdb: rdb, key: key, window: window}
}

// Incr increments the restart counter and returns the new count. It sets the
// expiry on the first increment so the window rolls from the first restart.
func (r *RedisChurn) Incr(ctx context.Context) (int, error) {
	n, err := r.rdb.Incr(ctx, r.key).Result()
	if err != nil {
		return 0, err
	}
	if n == 1 {
		// Best-effort; a missed expiry just widens the window slightly.
		_ = r.rdb.Expire(ctx, r.key, r.window).Err()
	}
	return int(n), nil
}
