package cache

import (
	"context"
	"github.com/redis/go-redis/v9"
	"time"
)

func Open(address string, pool int, timeout time.Duration) *redis.Client {
	return redis.NewClient(&redis.Options{Addr: address, PoolSize: pool, MaxActiveConns: pool,
		DialTimeout: timeout, ReadTimeout: timeout, WriteTimeout: timeout, PoolTimeout: timeout,
		MaxRetries: -1, ContextTimeoutEnabled: true})
}
func Ready(ctx context.Context, r *redis.Client, timeout time.Duration) bool {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return r.Ping(ctx).Err() == nil
}
