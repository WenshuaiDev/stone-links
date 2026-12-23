package identity

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"

	"stone-links/server/internal/access"
	"stone-links/server/internal/modules/identity/adapter/outbound/password"
	"stone-links/server/internal/modules/identity/adapter/outbound/postgres"
	cache "stone-links/server/internal/modules/identity/adapter/outbound/redis"
	"stone-links/server/internal/modules/identity/application"
	"stone-links/server/internal/modules/identity/domain"
	"stone-links/server/internal/modules/identity/port/inbound"
)

type Config struct {
	Site                                   string
	Extensions                             []inbound.Extension
	Providers                              []inbound.PrincipalProvider
	Env                                    string
	DigestKey                              []byte   // >=32 bytes
	DenyList                               []string // versioned list loaded by platform
	IdleTTL, AbsoluteTTL, TokenTTL         time.Duration
	IPWindow, FailureWindow                time.Duration
	IPLimit, FailureLimit                  int
	HashConcurrency                        int
	HashTimeout, RedisTimeout, LockTimeout time.Duration
}

func New(db *gorm.DB, client *redis.Client, cfg Config, logger *slog.Logger) (inbound.Service, error) {
	if cfg.Env == "" || len(cfg.DigestKey) < 32 || len(cfg.DenyList) == 0 ||
		cfg.IdleTTL <= 0 || cfg.AbsoluteTTL < cfg.IdleTTL || cfg.TokenTTL <= 0 ||
		cfg.IPWindow <= 0 || cfg.FailureWindow <= 0 || cfg.IPLimit <= 0 || cfg.FailureLimit <= 0 ||
		cfg.HashConcurrency <= 0 || cfg.HashTimeout <= 0 || cfg.RedisTimeout <= 0 || cfg.LockTimeout <= 0 {
		return nil, errors.New("invalid identity configuration")
	}
	catalog, err := domain.Freeze(cfg.Extensions)
	if err != nil {
		return nil, err
	}
	providers := map[string]inbound.PrincipalProvider{}
	for _, p := range cfg.Providers {
		if p == nil || !access.ValidModule(p.Issuer()) || providers[p.Issuer()] != nil {
			return nil, errors.New("invalid application provider")
		}
		providers[p.Issuer()] = p
	}
	store := postgres.New(db, cfg.LockTimeout)
	sessions := cache.NewSite(client, cfg.Site, cfg.Env, cfg.DigestKey, cfg.RedisTimeout)
	hasher, err := password.New(cfg.HashConcurrency, cfg.HashTimeout, cfg.DenyList)
	if err != nil {
		return nil, err
	}
	return application.New(store, sessions, hasher, time.Now, logger, application.Policy{
		Catalog: catalog, Providers: providers, Env: cfg.Env, IdleTTL: cfg.IdleTTL, AbsoluteTTL: cfg.AbsoluteTTL, TokenTTL: cfg.TokenTTL,
		IPWindow: cfg.IPWindow, FailureWindow: cfg.FailureWindow, IPLimit: cfg.IPLimit, FailureLimit: cfg.FailureLimit,
	}), nil
}

func SyncCatalog(ctx context.Context, db *gorm.DB, extensions []inbound.Extension, retireModules, retireRoles []string) error {
	catalog, err := domain.Freeze(extensions)
	if err != nil {
		return err
	}
	return postgres.SyncCatalog(ctx, db, catalog, retireModules, retireRoles)
}

// StorageMetrics exposes completed rollbacks, lock acquisition duration and
// failed audit appends since process start. Timings include database latency.
func StorageMetrics() (rollbacks, lockWaitNanos, auditFailures uint64) {
	return postgres.StorageMetrics()
}
