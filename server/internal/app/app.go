// Package app owns startup order, health probes and graceful shutdown.
package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"stone-links/server/internal/middleware"
	"stone-links/server/internal/modules/identity"
	"stone-links/server/internal/modules/identity/adapter/inbound/cli"
	web "stone-links/server/internal/modules/identity/adapter/inbound/http"
	"stone-links/server/internal/modules/identity/port/inbound"
	"stone-links/server/internal/platform/cache"
	"stone-links/server/internal/platform/config"
	"stone-links/server/internal/platform/database"
	"stone-links/server/internal/platform/logging"
)

func RunWith(ctx context.Context, command string, assembly Assembly) error {
	return run(ctx, command, assembly, nil)
}

// Only the stone executable selects these maintenance operations. Neither a
// server command string nor an HTTP route can initiate a handover.
func CreateAdmin(ctx context.Context, username, displayName string, assembly Assembly) error {
	return run(ctx, "", assembly, cli.CreateAdmin{Username: username, DisplayName: displayName}.Run)
}

func TransferAdmin(ctx context.Context, assembly Assembly) error {
	return run(ctx, "", assembly, cli.TransferAdmin)
}

func run(ctx context.Context, command string, assembly Assembly, maintenance func(context.Context, inbound.Service, string) error) error {
	extensions, routes, err := assembly.resolve()
	if err != nil {
		return err
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	log := logging.New(cfg.LogLevel)
	db, pool, err := database.Open(cfg.DSN, cfg.DBPool)
	if err != nil {
		return errors.New("database configuration invalid")
	}
	defer pool.Close()
	ready := func(c context.Context) bool {
		if !database.Ready(c, pool) {
			return false
		}
		for _, m := range assembly.Modules {
			if m.Ready != nil && !m.Ready(c, pool) {
				return false
			}
		}
		return true
	}
	if command == "sync-catalog" {
		if !ready(ctx) {
			return errors.New("required base migrations missing")
		}
		var retire, roles []string
		if names := os.Getenv("RETIRE_MODULES"); names != "" {
			retire = strings.Split(names, ",")
		}
		if names := os.Getenv("RETIRE_ROLES"); names != "" {
			roles = strings.Split(names, ",")
		}
		return identity.SyncCatalog(ctx, db, extensions, retire, roles)
	}
	if command == "migrate" {
		if database.Migrate(ctx, pool) != nil {
			return errors.New("migration failed: check database permissions and schema, use a fresh development database for incompatible changes")
		}
		for _, m := range assembly.Modules {
			if m.Migrate != nil {
				if err := m.Migrate(ctx, pool); err != nil {
					return fmt.Errorf("module %s migration failed: %w", m.Manifest.Definition.Module, err)
				}
			}
		}
		return nil
	}
	client := cache.Open(cfg.Redis, cfg.RedisPool, cfg.Cache)
	defer client.Close()
	s, err := identity.New(db, client, identity.Config{
		Extensions: extensions, Providers: assembly.Providers, Site: cfg.Site, Env: cfg.Env, DigestKey: cfg.Digest, DenyList: cfg.Deny, IdleTTL: cfg.Idle, AbsoluteTTL: cfg.Absolute, TokenTTL: cfg.Token,
		IPWindow: cfg.IPWindow, FailureWindow: cfg.FailureWindow, IPLimit: cfg.IPLimit, FailureLimit: cfg.FailureLimit,
		HashConcurrency: cfg.HashConcurrency, HashTimeout: cfg.Hash, RedisTimeout: cfg.Cache, LockTimeout: cfg.Lock,
	}, log)
	if err != nil {
		return errors.New("identity configuration invalid")
	}
	if maintenance != nil {
		return maintenance(ctx, s, cfg.Env)
	}
	cleanup := func(c context.Context) error {
		for _, m := range assembly.Modules {
			if m.Cleanup != nil {
				if err := m.Cleanup(c, pool); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if command == "cleanup" {
		if err := cleanup(ctx); err != nil {
			return errors.New("module cleanup failed")
		}
	}
	if command != "serve" {
		return cli.Run(ctx, s, command)
	}
	limits := map[string]int64{}
	for _, route := range routes {
		limits[route.path] = route.policy.Limit
	}
	for _, m := range assembly.Modules {
		if m.Start != nil {
			if err := m.Start(ctx, pool, client); err != nil {
				return fmt.Errorf("could not initialize %s", m.Manifest.Definition.Module)
			}
		}
		if m.Close != nil {
			defer m.Close()
		}
	}
	metrics := &middleware.Metrics{}
	srv := web.Server(s, middleware.Guard{ModuleLimits: limits, Cookie: cfg.Cookie, Origin: cfg.Origin, Proxy: cfg.Proxy, Budget: cfg.Request, Log: log, Metrics: metrics}, cfg.Local)
	for _, route := range routes {
		route.mount(srv, s, cfg.Origin, metrics)
	}
	var draining atomic.Bool
	var mismatch atomic.Uint64
	srv.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			w.WriteHeader(405)
			return
		}
		fmt.Fprintln(w, "alive")
	})
	srv.HandleFunc("/readyz", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			w.WriteHeader(405)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		dbOK := ready(r.Context())
		catalogOK := dbOK && s.CatalogReady(r.Context())
		if dbOK && !catalogOK {
			mismatch.Add(1)
			log.Error("readiness failed: verify catalog, permanent maintainer coverage")
		}
		if draining.Load() || !catalogOK || !cache.Ready(r.Context(), client, cfg.Cache) {
			w.WriteHeader(503)
			fmt.Fprintln(w, "unavailable")
			return
		}
		fmt.Fprintln(w, "ready")
	})
	srv.HandleFunc("/metrics", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			w.WriteHeader(405)
			return
		}
		stats := client.PoolStats()
		metrics.Write(w, pool.Stats(), stats.TotalConns, stats.IdleConns)
		rollbacks, wait, failures := identity.StorageMetrics()
		fmt.Fprintf(w, "stone_transaction_rollbacks_total %d\nstone_authorization_lock_seconds_sum %f\nstone_audit_failures_total %d\n", rollbacks, float64(wait)/1e9, failures)
		fmt.Fprintf(w, "stone_catalog_readiness_failures_total %d\n", mismatch.Load())
	})
	serviceCtx, stop := context.WithCancel(ctx)
	defer stop()
	go func() {
		ticker := time.NewTicker(24 * time.Hour)
		defer ticker.Stop()
		maintenance := time.NewTicker(5 * time.Minute)
		defer maintenance.Stop()
		for {
			select {
			case <-serviceCtx.Done():
				return
			case <-maintenance.C:
				if err := cleanup(serviceCtx); err != nil {
					log.Error("module cleanup failed")
				}
			case <-ticker.C:
				if _, err := s.Cleanup(serviceCtx); err != nil {
					log.Error("token cleanup failed")
				}
			}
		}
	}()
	done := make(chan error, 1)
	go func() { done <- srv.Start(context.Background()) }()
	select {
	case e := <-done:
		if e != nil && !errors.Is(e, http.ErrServerClosed) {
			return errors.New("HTTP startup failed")
		}
		return nil
	case <-ctx.Done():
		draining.Store(true)
		drain, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if srv.Stop(drain) != nil {
			return errors.New("HTTP drain failed")
		}
		log.Info("shutdown complete")
		return nil
	}
}
