// Package redis implements ephemeral identity data. No script scans keys.
package redis

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"github.com/redis/go-redis/v9"

	"stone-links/server/internal/modules/identity/domain"
	"stone-links/server/internal/modules/identity/port/outbound"
)

type Cache struct {
	client    *redis.Client
	prefix    string
	digestKey []byte
	timeout   time.Duration
}

func New(c *redis.Client, env string, key []byte, timeout time.Duration) *Cache {
	return NewSite(c, "admin", env, key, timeout)
}
func NewSite(c *redis.Client, site, env string, key []byte, timeout time.Duration) *Cache {
	if site == "" {
		site = "admin"
	}
	return &Cache{client: c, prefix: site + ":" + env + ":identity:v1:", digestKey: append([]byte(nil), key...), timeout: timeout}
}

func (c *Cache) sessionKey(sid string) string {
	h := sha256.Sum256([]byte(sid))
	return c.prefix + "session:" + hex.EncodeToString(h[:])
}
func (c *Cache) digest(value string) string {
	h := hmac.New(sha256.New, c.digestKey)
	h.Write([]byte(value))
	return hex.EncodeToString(h.Sum(nil))
}

const deadline = `
local t = redis.call('TIME')
local now = t[1]*1000 + math.floor(t[2]/1000)
local untilMS = math.min(now + tonumber(ARGV[2]), tonumber(ARGV[3]))
if untilMS <= now then return 0 end
`

const createSession = deadline + `
if redis.call('SET',KEYS[1],ARGV[1],'PXAT',untilMS,'NX') then return 1 end
return 0
`

// At exactly zero milliseconds a key can still exist. Never accept an
// expired or unbounded key, even for operations that do not refresh it.
const readSession = `#!lua flags=no-writes,allow-oom
if redis.call('PTTL',KEYS[1]) <= 0 then return false end
return redis.call('GET',KEYS[1])
`

// Bounded expiry refresh may proceed even if noeviction has rejected new
// sessions. Compare and touch the exact record. Never SET in this script.
const renewSession = `#!lua flags=allow-oom
` + deadline + `
if redis.call('PTTL',KEYS[1]) <= 0 then return 0 end
if redis.call('GET',KEYS[1]) ~= ARGV[1] then return 0 end
return redis.call('PEXPIREAT',KEYS[1],untilMS)
`

func (c *Cache) sessionCommand(ctx context.Context, script, sid string, s outbound.Session, idle time.Duration) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	raw, err := json.Marshal(s)
	if err != nil {
		return false, domain.Fail("INTERNAL")
	}
	n, err := c.client.Eval(ctx, script, []string{c.sessionKey(sid)}, raw, idle.Milliseconds(), s.AbsoluteExpiresAt).Int()
	if err != nil {
		return false, domain.Fail("DEPENDENCY_UNAVAILABLE")
	}
	return n == 1, nil
}

func (c *Cache) Create(ctx context.Context, sid string, s outbound.Session, idle time.Duration) error {
	ok, err := c.sessionCommand(ctx, createSession, sid, s, idle)
	if err != nil {
		return err
	}
	if !ok {
		return domain.Fail("DEPENDENCY_UNAVAILABLE")
	}
	return nil
}

func (c *Cache) Read(ctx context.Context, sid string) (outbound.Session, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	var s outbound.Session
	data, err := c.client.Eval(ctx, readSession, []string{c.sessionKey(sid)}).Text()
	if errors.Is(err, redis.Nil) {
		return s, domain.Fail("SESSION_INVALID")
	}
	if err != nil {
		return s, domain.Fail("DEPENDENCY_UNAVAILABLE")
	}
	if json.Unmarshal([]byte(data), &s) != nil || !domain.ValidID(s.UserID) || s.AuthVersion < 1 || s.IssuedRevision < 1 || s.IssuedAt >= s.AbsoluteExpiresAt {
		return s, domain.Fail("SESSION_INVALID")
	}
	return s, nil
}

func (c *Cache) Renew(ctx context.Context, sid string, s outbound.Session, idle time.Duration) error {
	ok, err := c.sessionCommand(ctx, renewSession, sid, s, idle)
	if err != nil {
		return err
	}
	if !ok {
		return domain.Fail("SESSION_INVALID")
	}
	return nil
}

func (c *Cache) Delete(ctx context.Context, sid string) error {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	removed, err := c.client.Del(ctx, c.sessionKey(sid)).Result()
	if err != nil {
		return domain.Fail("OUTCOME_UNKNOWN")
	}
	if removed != 1 {
		return domain.Fail("SESSION_INVALID")
	}
	return nil
}

func (c *Cache) StorePreview(ctx context.Context, token, proof string, expires time.Time) error {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	// SET EXAT discards subseconds. Keep the proof through its last
	// millisecond. The transaction still checks the exact database deadline.
	deadline := expires.Add(time.Millisecond - time.Nanosecond).UnixMilli()
	err := c.client.Do(ctx, "SET", c.prefix+"preview:"+c.digest(token), proof, "NX", "PXAT", deadline).Err()
	if err != nil {
		return domain.Fail("DEPENDENCY_UNAVAILABLE")
	}
	return nil
}
func (c *Cache) Preview(ctx context.Context, token string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	proof, err := c.client.Get(ctx, c.prefix+"preview:"+c.digest(token)).Result()
	if errors.Is(err, redis.Nil) {
		return "", nil
	}
	if err != nil {
		return "", domain.Fail("DEPENDENCY_UNAVAILABLE")
	}
	return proof, nil
}
