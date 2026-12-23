package outbound

import (
	"context"
	"time"
)

type PasswordHasher interface {
	Normalize(s string) string
	Denied(s string) bool
	Hash(ctx context.Context, password string) (string, error)
	// Empty hash performs equivalent work but can never match.
	Verify(ctx context.Context, password, hash string) (bool, error)
}

type Session struct {
	IssuedRevision    int64  `json:"issuedRevision,string"`
	UserID            string `json:"userId"`
	AuthVersion       int64  `json:"authVersion,string"`
	CSRF              string `json:"csrfToken"`
	IssuedAt          int64  `json:"issuedAt"`
	AbsoluteExpiresAt int64  `json:"absoluteExpiresAt"`
}

type SessionStore interface {
	Create(ctx context.Context, sid string, s Session, idleTTL time.Duration) error
	Read(ctx context.Context, sid string) (Session, error)
	Renew(ctx context.Context, sid string, s Session, idleTTL time.Duration) error
	Delete(ctx context.Context, sid string) error
}

type Reservation struct{ Key, Window string }
type LoginLimiter interface {
	IP(ctx context.Context, action, ip string, limit int, duration time.Duration) error
	Reserve(ctx context.Context, action, account string, limit int, duration time.Duration) (Reservation, error)
	Release(ctx context.Context, reservation Reservation) error
}
type Cache interface {
	Preview(context.Context, string) (string, error)
	StorePreview(context.Context, string, string, time.Time) error
	SessionStore
	LoginLimiter
}
type Clock func() time.Time
