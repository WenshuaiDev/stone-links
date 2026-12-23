package redis

import (
	"context"
	"time"

	"github.com/google/uuid"

	"stone-links/server/internal/modules/identity/domain"
	"stone-links/server/internal/modules/identity/port/outbound"
)

// Each window has a distinct identity. An in-flight check from a previous
// window cannot release a slot in the new one, even at an identical count.
const reserve = `
local ttl = redis.call('PTTL',KEYS[1])
if ttl == -2 then
    redis.call('HSET',KEYS[1],'window',ARGV[3],'count',1)
    redis.call('PEXPIRE',KEYS[1],ARGV[2])
    return {ARGV[3],0}
end
if ttl < 0 then return redis.error_reply('missing expiry') end
local count = tonumber(redis.call('HGET',KEYS[1],'count'))
if count >= tonumber(ARGV[1]) then return {'',math.max(1,math.ceil(ttl/1000))} end
redis.call('HINCRBY',KEYS[1],'count',1)
return {redis.call('HGET',KEYS[1],'window'),0}
`
const release = `
if redis.call('HGET',KEYS[1],'window') == ARGV[1] and tonumber(redis.call('HGET',KEYS[1],'count'))>0 then
    redis.call('HINCRBY',KEYS[1],'count',-1)
    return 1
end
return 0
`

func (c *Cache) take(ctx context.Context, key string, limit int, duration time.Duration) (outbound.Reservation, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	var r outbound.Reservation
	values, err := c.client.Eval(ctx, reserve, []string{key}, limit, duration.Milliseconds(), uuid.NewString()).Slice()
	if err != nil || len(values) != 2 {
		return r, domain.Fail("DEPENDENCY_UNAVAILABLE")
	}
	window, ok := values[0].(string)
	wait, valid := values[1].(int64)
	if !ok || !valid {
		return r, domain.Fail("DEPENDENCY_UNAVAILABLE")
	}
	if wait > 0 {
		return r, &domain.Error{Reason: "RATE_LIMITED", RetryAfter: int(wait)}
	}
	return outbound.Reservation{Key: key, Window: window}, nil
}
func (c *Cache) IP(ctx context.Context, action, ip string, limit int, duration time.Duration) error {
	_, err := c.take(ctx, c.prefix+"rate:"+action+":"+c.digest(ip), limit, duration)
	return err
}
func (c *Cache) Reserve(ctx context.Context, action, account string, limit int, duration time.Duration) (outbound.Reservation, error) {
	key := c.prefix + "login-fail:" + c.digest(account)
	if action == "change-password" {
		key = c.prefix + "change-fail:" + account
	}
	return c.take(ctx, key, limit, duration)
}
func (c *Cache) Release(ctx context.Context, r outbound.Reservation) error {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	if err := c.client.Eval(ctx, release, []string{r.Key}, r.Window).Err(); err != nil {
		return domain.Fail("DEPENDENCY_UNAVAILABLE")
	}
	return nil
}
