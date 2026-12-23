//go:build integration

package integration

import (
	"bytes"
	"context"
	"database/sql"
	"database/sql/driver"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/stdlib"
	"github.com/redis/go-redis/v9"

	"stone-links/server/internal/access"
	"stone-links/server/internal/modules/identity/adapter/outbound/postgres"
	"stone-links/server/internal/modules/identity/application"
	"stone-links/server/internal/modules/identity/domain"
	in "stone-links/server/internal/modules/identity/port/inbound"
	out "stone-links/server/internal/modules/identity/port/outbound"
)

// Each trigger lives only in the disposable integration database. Trigger
// exceptions roll back all prior mutations in the same real transaction.
func (f *fixture) reject(table, clause string) func() {
	f.t.Helper()
	f.exec(`CREATE OR REPLACE FUNCTION test_fault() RETURNS trigger LANGUAGE plpgsql AS $$
        BEGIN RAISE EXCEPTION 'controlled failure'; END $$`)
	f.exec("CREATE TRIGGER test_fault BEFORE INSERT OR UPDATE ON " + table + " FOR EACH ROW " + clause + " EXECUTE FUNCTION test_fault()")
	return func() {
		f.exec("DROP TRIGGER test_fault ON " + table)
		f.exec("DROP FUNCTION test_fault()")
	}
}

func TestX08Rollback(t *testing.T) {
	for _, table := range []string{"users", "password_tokens", "audit_logs"} {
		t.Run(table, func(t *testing.T) {
			f := d1(t)
			condition := ""
			if table == "audit_logs" {
				condition = "WHEN (NEW.result='SUCCESS')"
			}
			restore := f.reject(table, condition)
			defer restore()
			m := next(f.admin)
			_, g, err := f.service.ResetPassword(ctx, m, f.u.ID, 1)
			expect(t, err, "DEPENDENCY_UNAVAILABLE")
			if g.Token != "" {
				t.Fatal("credential returned on rollback")
			}
			f.versions(f.u.ID, 1, 1)
			if f.state(f.u.ID).PasswordHash != initialHash {
				t.Fatal("partial hash reset")
			}
			f.auth(f.member, in.GetMe, "")
			f.expectCount(0, "SELECT count(*) FROM password_tokens WHERE user_id=?", f.u.ID)
			f.expectCount(0, "SELECT count(*) FROM audit_logs WHERE request_id=? AND result='SUCCESS'", m.RequestID)
			f.expectCount(1, "SELECT count(*) FROM audit_logs WHERE request_id=? AND result='FAILURE'", m.RequestID)
			_, _, err = f.service.CreateUser(ctx, next(f.admin), in.Create{Username: "aborted", DisplayName: "回滚"})
			expect(t, err, "DEPENDENCY_UNAVAILABLE")
			f.expectCount(0, "SELECT count(*) FROM users WHERE username='aborted'")
			t.Logf("trigger=%s request=%s state=1/1 grants=0 success=0", table, m.RequestID)
		})
	}
	f := d1(t)
	tx := owner.Begin()
	defer tx.Rollback()
	check(t, tx.Exec("SELECT id FROM identity_guard WHERE id=1 FOR UPDATE").Error)
	start := time.Now()
	done := async(func() error { _, err := f.service.DisableUser(ctx, next(f.admin), f.u.ID, 1); return err })
	waitUntil(t, func() bool { return len(lockWaiters(t)) == 1 })
	expect(t, <-done, "DEPENDENCY_UNAVAILABLE")
	elapsed := time.Since(start)
	if elapsed < 1900*time.Millisecond || elapsed >= 3*time.Second {
		t.Fatal("lock timeout outside budget")
	}
	t.Logf("lock timeout=%s", elapsed)
	f.versions(f.u.ID, 1, 1)
}

func TestX09RedisTimeoutAndNoEviction(t *testing.T) {
	f := d1(t)
	// Actual socket deadline on the first call. Then validate users whose
	// keys survived and users whose keys expired during the interruption.
	check(t, redisClient.Do(ctx, "CLIENT", "PAUSE", 700, "ALL").Err())
	_, err := f.service.Authenticate(ctx, next(f.member), in.GetMe, "")
	expect(t, err, "DEPENDENCY_UNAVAILABLE")
	waitUntil(t, func() bool { return redisClient.Ping(ctx).Err() == nil })
	f.auth(f.member, in.GetMe, "")
	closed := redis.NewClient(redisClient.Options())
	svc := f.makeService(app, closed)
	check(t, closed.Close())
	_, err = svc.Login(ctx, meta(), f.u.Username, initialPassword)
	expect(t, err, "DEPENDENCY_UNAVAILABLE")
	_, err = svc.Login(ctx, f.member, f.u.Username, initialPassword)
	expect(t, err, "DEPENDENCY_UNAVAILABLE")
	_, err = svc.Authenticate(ctx, next(f.member), in.GetMe, "")
	expect(t, err, "DEPENDENCY_UNAVAILABLE")
	expect(t, svc.Logout(ctx, next(f.member)), "OUTCOME_UNKNOWN")
	f.auth(f.member, in.GetMe, "")
	check(t, redisClient.Del(ctx, f.sessionKey(f.member)).Err())
	f.invalid(f.member)
	f.member = f.login(f.u.Username, initialPassword)

	settings, err := redisClient.ConfigGet(ctx, "maxmemory*").Result()
	check(t, err)
	if settings["maxmemory-policy"] != "noeviction" {
		t.Fatal("requires noeviction")
	}
	check(t, redisClient.ConfigSet(ctx, "maxmemory", "1").Err())
	defer func() { check(t, redisClient.ConfigSet(ctx, "maxmemory", settings["maxmemory"]).Err()) }()
	session, err := f.service.Login(ctx, meta(), f.u.Username, initialPassword)
	expect(t, err, "DEPENDENCY_UNAVAILABLE")
	if session.SID != "" {
		t.Fatal("issued a cookie under OOM")
	}
	state, err := f.cache.Read(ctx, f.member.SID)
	check(t, err)
	expect(t, f.cache.Create(ctx, random(), state, f.config.IdleTTL), "DEPENDENCY_UNAVAILABLE")
	f.auth(f.member, in.GetMe, "")
	check(t, f.service.Logout(ctx, f.auth(f.member, in.Logout, "")))
	f.invalid(f.member)
	_, err = f.service.DisableUser(ctx, next(f.admin), f.b.ID, 1)
	check(t, err)
	if redisClient.Exists(ctx, f.sessionKey(f.second)).Val() != 1 {
		t.Fatal("expected stale key for auth_version test")
	}
	f.invalid(f.second)
}

type observedCache struct {
	out.Cache
	sid     string
	failNew bool
}

func (c *observedCache) Create(ctx context.Context, sid string, state out.Session, idle time.Duration) error {
	c.sid = sid
	if c.failNew {
		// Exercise a real write refusal precisely after password verification.
		settings, err := redisClient.ConfigGet(ctx, "maxmemory").Result()
		if err != nil {
			return err
		}
		if err = redisClient.ConfigSet(ctx, "maxmemory", "1").Err(); err != nil {
			return err
		}
		defer redisClient.ConfigSet(ctx, "maxmemory", settings["maxmemory"])
	}
	return c.Cache.Create(ctx, sid, state, idle)
}

// Inject loss of the acknowledgement *after* PostgreSQL commits. This wraps
// only the test driver; the service and production transaction code are real.
type loseReplyConnector struct{ driver.Connector }
type loseReplyConn struct{ driver.Conn }
type loseReplyTx struct{ driver.Tx }

func (c loseReplyConnector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := c.Connector.Connect(ctx)
	if err != nil {
		return nil, err
	}
	return loseReplyConn{conn}, nil
}
func (c loseReplyConn) BeginTx(ctx context.Context, options driver.TxOptions) (driver.Tx, error) {
	tx, err := c.Conn.(driver.ConnBeginTx).BeginTx(ctx, options)
	if err != nil {
		return nil, err
	}
	if options.ReadOnly {
		return tx, nil
	}
	return loseReplyTx{tx}, nil
}
func (tx loseReplyTx) Commit() error {
	if err := tx.Tx.Commit(); err != nil {
		return err
	}
	return io.ErrUnexpectedEOF
}

func TestX10LoginDependencyFailures(t *testing.T) {
	f := d1(t)
	// Disconnect the primary pool and keep a working Redis session.
	offlineSQL := stdlib.OpenDB(*cfg)
	offline := openORM(offlineSQL)
	check(t, offlineSQL.Close())
	svc := f.makeService(offline, redisClient)
	_, err := svc.Authenticate(ctx, next(f.admin), in.GetMe, "")
	expect(t, err, "DEPENDENCY_UNAVAILABLE")
	_, err = svc.Login(ctx, meta(), f.u.Username, initialPassword)
	expect(t, err, "DEPENDENCY_UNAVAILABLE")
	f.auth(f.admin, in.GetMe, "")

	testLogin := func(service in.Service, cache *observedCache, want string, committed int64) {
		t.Helper()
		m := meta()
		session, err := service.Login(ctx, m, f.u.Username, initialPassword)
		expect(t, err, want)
		if session.SID != "" || cache.sid == "" {
			t.Fatal("incorrect cookie handling")
		}
		if redisClient.Exists(ctx, f.sessionKey(in.Meta{SID: cache.sid})).Val() != 0 {
			t.Fatal("orphan session")
		}
		f.expectCount(committed, "SELECT count(*) FROM audit_logs WHERE request_id=? AND result='SUCCESS'", m.RequestID)
		f.expectCount(committed, "SELECT count(*) FROM users WHERE id=? AND last_login_at IS NOT NULL", f.u.ID)
		t.Logf("login request=%s reason=%s cookie=no RedisKey=absent success=%d", m.RequestID, want, committed)
	}
	observed := &observedCache{Cache: f.cache, failNew: true}
	testLogin(f.withPorts(f.store, observed), observed, "DEPENDENCY_UNAVAILABLE", 0)
	observed = &observedCache{Cache: f.cache}
	func() {
		restore := f.reject("audit_logs", "WHEN (NEW.result='SUCCESS')")
		defer restore()
		testLogin(f.withPorts(f.store, observed), observed, "DEPENDENCY_UNAVAILABLE", 0)
	}()
	wrappedSQL := sql.OpenDB(loseReplyConnector{stdlib.GetConnector(*cfg)})
	defer wrappedSQL.Close()
	commitLoss := postgres.New(openORM(wrappedSQL), f.config.LockTimeout)
	observed = &observedCache{Cache: f.cache}
	testLogin(f.withPorts(commitLoss, observed), observed, "OUTCOME_UNKNOWN", 1)
	f.expectCount(1, "SELECT count(*) FROM audit_logs WHERE result='UNKNOWN' AND action='Login'")
}

func TestF07AuditFallback(t *testing.T) {
	f := d1(t)
	var buf bytes.Buffer
	service := application.New(f.store, f.cache, hasher, time.Now, slog.New(slog.NewJSONHandler(&buf, nil)), f.policy)
	restore := f.reject("audit_logs", "")
	defer restore()
	m := next(f.member)
	check(t, service.Logout(ctx, m))
	if redisClient.Exists(ctx, f.sessionKey(m)).Val() != 0 {
		t.Fatal("confirmed deletion lost")
	}
	line := buf.String()
	if !strings.Contains(line, m.RequestID) || !strings.Contains(line, "SUCCESS") || strings.Contains(line, m.SID) ||
		strings.Contains(line, m.CSRF) || strings.Contains(line, initialPassword) {
		t.Fatal("unsafe fallback log")
	}
}

func TestX10X11LostCommitReplyNoAutomaticReplay(t *testing.T) {
	f := d1(t)
	wrappedSQL := sql.OpenDB(loseReplyConnector{stdlib.GetConnector(*cfg)})
	defer wrappedSQL.Close()
	uncertain := f.makeService(openORM(wrappedSQL), redisClient)
	verify := func(m in.Meta, action, target string, err error) {
		t.Helper()
		expect(t, err, "OUTCOME_UNKNOWN")
		for _, result := range []string{"SUCCESS", "UNKNOWN"} {
			f.expectCount(1, `SELECT count(*) FROM audit_logs WHERE request_id=? AND client_request_id=?
                AND actor_id=? AND target_id=? AND action=? AND result=?`, m.RequestID, m.ClientRequestID,
				f.a.ID, target, action, result)
		}
		t.Logf("%s request=%s operation=%s committed=1 acknowledgement=unknown", action, m.RequestID, m.ClientRequestID)
	}
	m := next(f.admin)
	u, g, err := uncertain.CreateUser(ctx, m, in.Create{Username: "uncertain", DisplayName: "待核对"})
	if g.Token != "" || u.ID != "" {
		t.Fatal("revealed unconfirmed result")
	}
	found, readErr := f.store.ByName(ctx, "uncertain")
	check(t, readErr)
	verify(m, in.CreateUser, found.ID, err)
	f.versions(found.ID, 1, 1)
	f.expectCount(1, "SELECT count(*) FROM password_tokens WHERE user_id=?", found.ID)

	m = next(f.admin)
	_, err = uncertain.UpdateUser(ctx, m, f.u.ID, 1, in.Update{DisplayName: ptr("编辑待核对")})
	verify(m, in.UpdateUser, f.u.ID, err)
	f.versions(f.u.ID, 2, 1)

	m = next(f.admin)
	_, g, err = uncertain.ResetPassword(ctx, m, f.u.ID, 2)
	if g.Token != "" {
		t.Fatal("disclosed unconfirmed credential")
	}
	verify(m, in.ResetPassword, f.u.ID, err)
	f.versions(f.u.ID, 3, 2)
	f.expectCount(1, "SELECT count(*) FROM password_tokens WHERE user_id=?", f.u.ID)

	m = next(f.admin)
	_, err = uncertain.RevokeUserSessions(ctx, m, f.b.ID, 1)
	verify(m, in.RevokeUserSessions, f.b.ID, err)
	f.versions(f.b.ID, 2, 2)
	other := next(f.admin)
	_, err = f.service.RevokeUserSessions(ctx, other, f.b.ID, 2)
	check(t, err)
	f.versions(f.b.ID, 3, 3)
	f.expectCount(2, "SELECT count(DISTINCT client_request_id) FROM audit_logs WHERE action='RevokeUserSessions' AND target_id=? AND result='SUCCESS'", f.b.ID)
}

func TestAX12CommittedGrantWithoutReply(t *testing.T) {
	f := d1(t)
	role := f.role("待核对授权", access.UserRead)
	ticket := f.confirm(grantTo(role, f.u.ID, usersBy(access.UserRead, access.AllUsers)))
	config := cfg.Copy()
	config.RuntimeParams["role"] = "stone_app"
	wrapped := sql.OpenDB(loseReplyConnector{stdlib.GetConnector(*config)})
	defer wrapped.Close()
	uncertain := f.makeService(openORM(wrapped), redisClient)
	m := next(f.admin)
	reply, e := uncertain.Manage(ctx, m, ticket.Operation, ticket)
	expect(t, e, "OUTCOME_UNKNOWN")
	if reply.Grant != nil || len(reply.Grants) > 0 {
		t.Fatal("unconfirmed result released")
	}
	f.expectCount(1, "SELECT count(*) FROM grants WHERE user_id=? AND role_id=?", f.u.ID, role.ID)
	filter := in.Request{Category: "AUDIT_CATEGORY_AUTHORIZATION", Action: ticket.Operation, ActorKind: domain.UserKind, ActorIssuer: "identity", ActorID: f.a.ID, RequestID: m.RequestID, ClientRequestID: m.ClientRequestID, Result: "AUDIT_RESULT_SUCCESS"}
	unique := f.manage(f.admin, "ListAuthorizationAudits", filter, "")
	if unique.Total != 1 || unique.Events[0].Subject == nil || unique.Events[0].Subject.ID != f.u.ID || !strings.Contains(unique.Events[0].ChangeSummary, role.ID) {
		t.Fatal("no unique matching success event")
	}
	filter.ClientRequestID = meta().ClientRequestID
	if f.manage(f.admin, "ListAuthorizationAudits", filter, "").Total != 0 {
		t.Fatal("incorrect match")
	}
	// A second ambiguous event tests that the projection never silently
	// collapses multiple records with the same operation identifier.
	filter.ClientRequestID = m.ClientRequestID
	f.exec(`INSERT INTO audit_logs(request_id,client_request_id,actor_id,actor_kind,actor_issuer,action,result,reason,category,change_summary)
	SELECT request_id,client_request_id,actor_id,actor_kind,actor_issuer,action,result,reason,category,change_summary FROM audit_logs WHERE request_id=? AND result='SUCCESS'`, m.RequestID)
	if f.manage(f.admin, "ListAuthorizationAudits", filter, "").Total != 2 {
		t.Fatal("ambiguous matches collapsed")
	}
	t.Logf("AX12 commit reply lost request=%s client=%s committedRows=1 matched=1 mismatched=0 ambiguous=2", m.RequestID, m.ClientRequestID)
}
