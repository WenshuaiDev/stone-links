//go:build integration

// Package integration uses only a dedicated disposable database and Redis
// instance. It never reads development DSNs or the application's .env file.
package integration

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"slices"
	"strings"

	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/redis/go-redis/v9"
	postgresdriver "gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"stone-links/server/internal/access"
	"stone-links/server/internal/modules/identity"
	"stone-links/server/internal/modules/identity/adapter/outbound/password"
	"stone-links/server/internal/modules/identity/adapter/outbound/postgres"
	cache "stone-links/server/internal/modules/identity/adapter/outbound/redis"
	"stone-links/server/internal/modules/identity/application"
	"stone-links/server/internal/modules/identity/domain"
	in "stone-links/server/internal/modules/identity/port/inbound"
	out "stone-links/server/internal/modules/identity/port/outbound"
	"stone-links/server/migrations"
)

var (
	ctx                = context.Background()
	log                = slog.New(slog.NewJSONHandler(io.Discard, nil))
	owner, app         *gorm.DB
	ownerSQL, appSQL   *sql.DB
	migrationsProvider *goose.Provider
	redisClient        *redis.Client
	cfg                *pgx.ConnConfig
	sourceID           atomic.Int64
	secretKey          = []byte(random())
	initialPassword    = random()
	initialHash        string
	denied             = random()
	hasher             *password.Hasher
)

func random() string {
	var data [32]byte
	rand.Read(data[:])
	return base64.RawURLEncoding.EncodeToString(data[:])
}

func openORM(db *sql.DB) *gorm.DB {
	instance, err := gorm.Open(postgresdriver.New(postgresdriver.Config{Conn: db}), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		panic("isolated database connection failed")
	}
	return instance
}

func TestMain(m *testing.M) {
	dsn, addr := os.Getenv("INTEGRATION_DSN"), os.Getenv("INTEGRATION_REDIS")
	if dsn == "" || addr == "" {
		panic("integration requires dedicated INTEGRATION_DSN and INTEGRATION_REDIS")
	}
	var err error
	cfg, err = pgx.ParseConfig(dsn)
	if err != nil || cfg.Database != "stone_test" || cfg.Host != "postgres" || cfg.Port != 5432 || cfg.User != "postgres" || addr != "redis:6379" {
		panic("refusing non-test database")
	}
	ownerSQL = stdlib.OpenDB(*cfg)
	redisClient = redis.NewClient(&redis.Options{Addr: addr, MaxRetries: -1, ContextTimeoutEnabled: true, ReadTimeout: 500 * time.Millisecond, WriteTimeout: 500 * time.Millisecond})
	if err = redisClient.Ping(ctx).Err(); err != nil {
		panic("redis unavailable")
	}
	expected := os.Getenv("INTEGRATION_INSTANCE")
	var actual string
	marker, e := redisClient.Get(ctx, "verification:instance").Result()
	if e != nil || !strings.HasPrefix(expected, "slcheck-") || marker != expected ||
		ownerSQL.QueryRowContext(ctx, "SELECT instance FROM verification.instance WHERE id=1").Scan(&actual) != nil || actual != expected {
		panic("refusing database or Redis with unexpected verification instance")
	}
	owner = openORM(ownerSQL)
	migrationsProvider, err = goose.NewProvider(goose.DialectPostgres, ownerSQL, migrations.FS)
	if err != nil {
		panic("migration provider unavailable")
	}
	if _, err = migrationsProvider.Up(ctx); err != nil {
		panic("migrations failed; ensure stone_app exists")
	}
	catalogConfig := cfg.Copy()
	catalogConfig.RuntimeParams["role"] = "stone_catalog"
	catalogSQL := stdlib.OpenDB(*catalogConfig)
	if err = identity.SyncCatalog(ctx, openORM(catalogSQL), nil, nil, nil); err != nil {
		panic(err)
	}
	catalogSQL.Close()
	appConfig := cfg.Copy()
	appConfig.RuntimeParams["role"] = "stone_app"
	appConfig.RuntimeParams["application_name"] = "identity-test"
	appSQL = stdlib.OpenDB(*appConfig)
	app = openORM(appSQL)
	hasher, err = password.New(4, 2*time.Second, []string{denied})
	if err != nil {
		panic("hash policy unavailable")
	}
	if initialHash, err = hasher.Hash(ctx, initialPassword); err != nil {
		panic("hash unavailable")
	}
	rc := m.Run()
	redisClient.Close()
	appSQL.Close()
	ownerSQL.Close()
	os.Exit(rc)
}

type fixture struct {
	maintenance           *gorm.DB
	t                     *testing.T
	service               in.Service
	config                identity.Config
	policy                application.Policy
	cache                 *cache.Cache
	store                 *postgres.Store
	a, b, u, d, p, n, h   in.User
	admin, second, member in.Meta
	grant                 string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	return newFixtureIn(t, owner, app)
}

func newFixtureIn(t *testing.T, maintenance, runtime *gorm.DB) *fixture {
	t.Helper()
	f := &fixture{t: t, maintenance: maintenance}
	f.exec("TRUNCATE TABLE audit_logs,password_tokens,grant_scope_conditions,grant_scope_groups,grants")
	f.exec("DELETE FROM role_permissions WHERE role_id IN (SELECT id FROM roles WHERE type='CUSTOM')")
	f.exec("DELETE FROM roles WHERE type='CUSTOM'")
	f.exec("DELETE FROM users")
	f.exec("UPDATE authorization_state SET revision=1 WHERE id=1")
	f.exec("INSERT INTO identity_guard(id) VALUES(1) ON CONFLICT DO NOTHING")
	f.config = identity.Config{
		Env: "test-" + uuid.NewString(), DigestKey: secretKey, DenyList: []string{denied},
		IdleTTL: 30 * time.Minute, AbsoluteTTL: 8 * time.Hour, TokenTTL: 30 * time.Minute,
		IPWindow: time.Minute, FailureWindow: 15 * time.Minute, IPLimit: 30, FailureLimit: 5,
		HashConcurrency: 4, HashTimeout: 2 * time.Second, RedisTimeout: 500 * time.Millisecond, LockTimeout: 2 * time.Second,
	}
	f.service = f.makeService(runtime, redisClient)
	f.cache = cache.New(redisClient, f.config.Env, secretKey, f.config.RedisTimeout)
	f.store = postgres.New(runtime, f.config.LockTimeout)
	f.policy = application.Policy{Env: f.config.Env, IdleTTL: f.config.IdleTTL, AbsoluteTTL: f.config.AbsoluteTTL, TokenTTL: f.config.TokenTTL,
		IPWindow: f.config.IPWindow, FailureWindow: f.config.FailureWindow, IPLimit: f.config.IPLimit, FailureLimit: f.config.FailureLimit}
	return f
}

func (f *fixture) makeService(db *gorm.DB, r *redis.Client) in.Service {
	svc, err := identity.New(db, r, f.config, log)
	check(f.t, err)
	return svc
}
func (f *fixture) withPorts(s out.Store, c out.Cache) in.Service {
	return application.New(s, c, hasher, time.Now, log, f.policy)
}

func (f *fixture) exec(query string, args ...any) {
	f.t.Helper()
	check(f.t, f.maintenance.Exec(query, args...).Error)
}
func (f *fixture) count(query string, args ...any) int64 {
	f.t.Helper()
	var n int64
	check(f.t, f.maintenance.Raw(query, args...).Row().Scan(&n))
	return n
}
func (f *fixture) expectCount(want int64, query string, args ...any) {
	f.t.Helper()
	if got := f.count(query, args...); got != want {
		f.t.Fatalf("unexpected count got=%d want=%d", got, want)
	}
}
func (f *fixture) state(id string) domain.User {
	f.t.Helper()
	u, err := f.store.ByID(ctx, id)
	check(f.t, err)
	return u
}
func (f *fixture) versions(id string, management, auth int64) {
	f.t.Helper()
	u := f.state(id)
	if u.Version != management || u.AuthVersion != auth {
		f.t.Fatalf("versions got=%d/%d want=%d/%d", u.Version, u.AuthVersion, management, auth)
	}
}

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		var e *in.Error
		if errors.As(err, &e) {
			t.Fatalf("unexpected error %s field %s", e.Reason, e.Field)
		}
		// Driver errors may contain a rendered row. Keep values out of evidence.
		t.Fatalf("unexpected error of type %T", err)
	}
}
func expect(t *testing.T, err error, reason string) {
	t.Helper()
	if reason == "" {
		check(t, err)
		return
	}
	var e *in.Error
	if !errors.As(err, &e) || e.Reason != reason {
		t.Fatalf("expected %s got %s", reason, reasonOf(err))
	}
}
func reasonOf(err error) string {
	if err == nil {
		return "SUCCESS"
	}
	var e *in.Error
	if errors.As(err, &e) {
		return e.Reason
	}
	return "UNKNOWN"
}
func meta() in.Meta {
	// Simulate independent clients to avoid carrying rate counters across cases.
	return in.Meta{RequestID: uuid.NewString(), ClientRequestID: uuid.NewString(), IP: fmt.Sprintf("2001:db8::%x", sourceID.Add(1))}
}
func next(m in.Meta) in.Meta {
	fresh := meta()
	m.RequestID, m.ClientRequestID = fresh.RequestID, fresh.ClientRequestID
	return m
}

func (f *fixture) login(username, password string) in.Meta {
	f.t.Helper()
	r := meta()
	session, err := f.service.Login(ctx, r, username, password)
	check(f.t, err)
	r.SID, r.CSRF = session.SID, session.CSRF
	return f.auth(r, in.GetMe, "")
}

func (f *fixture) auth(m in.Meta, action, target string) in.Meta {
	f.t.Helper()
	m = next(m)
	p, err := f.service.Authenticate(ctx, m, action, target)
	check(f.t, err)
	m.Principal = p
	return m
}

func (f *fixture) invalid(m in.Meta) {
	f.t.Helper()
	_, err := f.service.Authenticate(ctx, next(m), in.GetMe, "")
	expect(f.t, err, "SESSION_INVALID")
}

func (f *fixture) create(name string) (in.User, string) {
	f.t.Helper()
	u, g, err := f.service.CreateUser(ctx, f.auth(f.admin, in.CreateUser, ""), in.Create{Username: name, DisplayName: name})
	check(f.t, err)
	return u, g.Token
}
func (f *fixture) bootstrap() {
	f.t.Helper()
	var err error
	f.a, err = f.service.BootstrapAdmin(ctx, meta(), "admin-a", "甲", initialPassword)
	check(f.t, err)
	f.admin = f.login(f.a.Username, initialPassword)
}

func (f *fixture) seed(name string, first bool, status string, ready bool) in.User {
	f.t.Helper()
	id := uuid.NewString()
	var hash any
	if ready {
		hash = initialHash
	}
	f.exec("INSERT INTO users (id,username,display_name,status,password_hash) VALUES (?,?,?,?,?)", id, name, name, status, hash)
	c, e := access.Freeze(nil)
	check(f.t, e)
	templates := c.Ordinary
	if first {
		// D1 simulates multiple delegate administrators. Only BootstrapAdmin
		// may create the installation's managed grant.
		templates = append(slices.Clone(c.Ordinary), access.InitialGrant{RoleCode: "identity.admin"})
	}
	for _, template := range templates {
		gid := uuid.NewString()
		f.exec("INSERT INTO grants(id,subject_kind,issuer,subject_id,user_id,role_id,status,accepted_role_version,remark,created_by) SELECT ?,'USER','identity',?,?,id,'ACTIVE',version,'开户初始绑定',? FROM roles WHERE code=?", gid, id, id, id, template.RoleCode)
		if template.RoleCode == "identity.admin" {
			f.exec(`WITH groups AS (
                INSERT INTO grant_scope_groups(grant_id,role_id,role_permission_id,permission_id,scope_domain,position)
                SELECT g.id,g.role_id,rp.id,p.id,p.scope_domain,1 FROM grants g JOIN role_permissions rp ON rp.role_id=g.role_id
                JOIN permissions p ON p.id=rp.permission_id WHERE g.id=? AND rp.retired_at IS NULL AND p.scope_required RETURNING id)
                INSERT INTO grant_scope_conditions(group_id,scope_code,scope_version,parameters,position)
                SELECT id,?,?,'{"none":{}}',1 FROM groups`, gid, access.AllAccounts, c.Scopes[access.AllAccounts].Version)
		}
	}
	return in.User{ID: id, Username: name, DisplayName: name, Status: status, PasswordSet: ready, Version: 1}
}

// Deterministic D1/D3 users. Seed sessions via the production store. Requests
// still pass real Redis and PostgreSQL authentication and authorization.
func (f *fixture) device(u in.User) in.Meta {
	f.t.Helper()
	m := meta()
	now := time.Now()
	m.SID, m.CSRF = random(), random()
	state := out.Session{IssuedRevision: f.count("select revision from authorization_state"), UserID: u.ID, AuthVersion: f.state(u.ID).AuthVersion, CSRF: m.CSRF,
		IssuedAt: now.UnixMilli(), AbsoluteExpiresAt: now.Add(f.config.AbsoluteTTL).UnixMilli()}
	check(f.t, f.cache.Create(ctx, m.SID, state, f.config.IdleTTL))
	return f.auth(m, in.GetMe, "")
}

// installed starts with the actual installation owner and its managed binding.
// D1 separately exercises the legacy scenario with two removable delegates.
func installed(t *testing.T) *fixture {
	t.Helper()
	f := newFixture(t)
	f.bootstrap()
	f.u = f.seed("member", false, domain.Enabled, true)
	f.member = f.device(f.u)
	f.h = f.seed("admin-pending", true, domain.Enabled, false)
	return f
}

func d1(t *testing.T) *fixture {
	t.Helper()
	f := newFixture(t)
	f.a = f.seed("admin-a", true, domain.Enabled, true)
	f.b = f.seed("admin-b", true, domain.Enabled, true)
	f.u = f.seed("member", false, domain.Enabled, true)
	f.d = f.seed("disabled", false, domain.Disabled, true)
	f.n = f.seed("disabled-pending", false, domain.Disabled, false)
	f.h = f.seed("admin-pending", true, domain.Enabled, false)
	f.admin = f.device(f.a)
	f.second = f.device(f.b)
	f.member = f.device(f.u)
	f.p, f.grant = f.create("pending")
	return f
}
func (f *fixture) sessionKey(m in.Meta) string {
	sum := sha256.Sum256([]byte(m.SID))
	return "admin:" + f.config.Env + ":identity:v1:session:" + hex.EncodeToString(sum[:])
}
func ptr(s string) *string { return &s }

func boolRef(v bool) *bool { return &v }
func (f *fixture) preview(m in.Meta, q in.Request) (in.Meta, error) {
	r, err := f.service.Manage(ctx, next(m), "PreviewChange", q)
	if err != nil {
		return m, err
	}
	if r.Preview == nil || r.Preview.PreviewToken == "" {
		return m, domain.Fail("INTERNAL")
	}
	m.PreviewToken = r.Preview.PreviewToken
	m.Reason = q.Reason
	return m, nil
}
func (f *fixture) enable(m in.Meta, id string, version int64) (in.User, error) {
	proof, e := f.preview(m, in.Request{Operation: in.EnableUser, ID: id, ExpectedVersion: version})
	if e != nil {
		return in.User{}, e
	}
	return f.service.EnableUser(ctx, proof, id, version)
}

func initialCatalog(t *testing.T) access.Catalog {
	t.Helper()
	c, e := access.Freeze(nil)
	check(t, e)
	return c
}
func (f *fixture) grantOf(id, code string) string {
	f.t.Helper()
	var gid string
	check(f.t, f.maintenance.Raw(`select g.id from grants g join role_permissions rp on rp.role_id=g.role_id
    join permissions p on p.id=rp.permission_id where g.user_id=? and p.code=? and g.status='ACTIVE'
    and rp.retired_at is null and rp.introduced_version<=g.accepted_role_version limit 1`, id, code).Row().Scan(&gid))
	return gid
}
func (f *fixture) revokeAs(m in.Meta, id string) error {
	q := in.Request{Operation: "RevokeGrant", ID: id, ExpectedVersion: 1, Reason: "撤销交接授权"}
	p, e := f.preview(m, q)
	if e != nil {
		return e
	}
	q.PreviewToken = p.PreviewToken
	_, e = f.service.Manage(ctx, m, q.Operation, q)
	return e
}
