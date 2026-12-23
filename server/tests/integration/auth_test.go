//go:build integration

package integration

import (
	"crypto/sha256"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"stone-links/server/internal/modules/identity/application"
	"stone-links/server/internal/modules/identity/domain"
	in "stone-links/server/internal/modules/identity/port/inbound"
	out "stone-links/server/internal/modules/identity/port/outbound"
)

func TestA01BootstrapRace(t *testing.T) {
	f := newFixture(t)
	ready := sync.WaitGroup{}
	ready.Add(2)
	start := make(chan struct{})
	results := make(chan error, 2)
	for _, username := range []string{"first", "second"} {
		go func() {
			ready.Done()
			<-start
			_, err := f.service.BootstrapAdmin(ctx, meta(), username, "首位管理员", initialPassword)
			results <- err
		}()
	}
	ready.Wait()
	close(start)
	got := map[string]int{}
	for range 2 {
		got[reasonOf(<-results)]++
	}
	if got["SUCCESS"] != 1 || got["INVALID_USER_STATE"] != 1 {
		t.Fatalf("unexpected counts %v", got)
	}
	for _, name := range []string{"first", "second", "other"} {
		_, err := f.service.BootstrapAdmin(ctx, meta(), name, "重复", random())
		expect(t, err, "INVALID_USER_STATE")
	}
	f.expectCount(1, "SELECT count(*) FROM users WHERE EXISTS(SELECT 1 FROM grants WHERE user_id=users.id AND status='ACTIVE') AND status=? AND password_hash IS NOT NULL AND version=1 AND auth_version=1", domain.Enabled)
	f.expectCount(1, "SELECT count(*) FROM audit_logs WHERE result='SUCCESS' AND action='BootstrapAdmin'")
}

func TestA02Recovery(t *testing.T) {
	f := newFixture(t)
	f.bootstrap()
	replacement := random()
	recovered, err := f.service.RecoverAdmin(ctx, meta(), f.config.Env, f.a.ID, f.a.ID, "受控维护工单", replacement)
	check(t, err)
	if recovered.Status != domain.Enabled {
		t.Fatal("role/status changed")
	}
	f.versions(f.a.ID, 2, 2)
	f.invalid(f.admin)
	_, err = f.service.Login(ctx, meta(), f.a.Username, initialPassword)
	expect(t, err, "INVALID_CREDENTIALS")
	f.login(f.a.Username, replacement)
	f.expectCount(1, `SELECT count(*) FROM audit_logs WHERE action='RecoverAdmin' AND result='SUCCESS' AND change_summary->>'source'='cli'`)
	f = d1(t)
	for _, id := range []string{f.u.ID, f.d.ID, f.h.ID, uuid.NewString()} {
		_, err = f.service.RecoverAdmin(ctx, meta(), f.config.Env, id, id, "不可变更", random())
		if err == nil {
			t.Fatal("recovery of ineligible account")
		}
	}
	for _, args := range [][3]string{{"", f.a.ID, "reason"}, {f.config.Env, "", "reason"}, {f.config.Env, f.a.ID, " "}} {
		_, err = f.service.RecoverAdmin(ctx, meta(), args[0], f.a.ID, args[1], args[2], random())
		expect(t, err, "INVALID_ARGUMENT")
	}
	f.expectCount(0, "SELECT count(*) FROM users WHERE version<>1 OR auth_version<>1")
	f.expectCount(0, "SELECT count(*) FROM audit_logs WHERE action='RecoverAdmin' AND result='SUCCESS'")
}

func TestA03PasswordPolicyAllEntries(t *testing.T) {
	name := "test-account-with-long-login"
	for _, v := range []struct {
		label, password string
		ok              bool
	}{
		{"14", strings.Repeat("文", 14), false}, {"15", strings.Repeat("文", 15), true},
		{"128", strings.Repeat("文", 128), true}, {"129", strings.Repeat("文", 129), false},
		{"NFC", strings.Repeat("e\u0301", 15), true}, {"spaces", " " + strings.Repeat("x", 13) + " ", true},
		{"blank", strings.Repeat(" ", 16), false}, {"deny", denied, false}, {"username", name, false},
	} {
		t.Run(v.label, func(t *testing.T) {
			want := "PASSWORD_POLICY"
			if v.ok {
				want = ""
			}
			f := newFixture(t)
			_, err := f.service.BootstrapAdmin(ctx, meta(), name, name, v.password)
			expect(t, err, want)
			if v.ok {
				f.login(name, hasher.Normalize(v.password))
				if v.label == "spaces" {
					_, err = f.service.Login(ctx, meta(), name, strings.TrimSpace(v.password))
					expect(t, err, "INVALID_CREDENTIALS")
				}
			}
			f = newFixture(t)
			a, err := f.service.BootstrapAdmin(ctx, meta(), name, name, initialPassword)
			check(t, err)
			_, err = f.service.RecoverAdmin(ctx, meta(), f.config.Env, a.ID, a.ID, "维护", v.password)
			expect(t, err, want)
			f = newFixture(t)
			f.bootstrap()
			user, token := f.create(name)
			expect(t, f.service.SetPassword(ctx, meta(), token, v.password), want)
			if !v.ok {
				f.versions(user.ID, 1, 1)
				f.expectCount(1, "SELECT count(*) FROM password_tokens WHERE consumed_at IS NULL AND revoked_at IS NULL")
			}
			f = newFixture(t)
			_, err = f.service.BootstrapAdmin(ctx, meta(), name, name, initialPassword)
			check(t, err)
			browser := f.login(name, initialPassword)
			expect(t, f.service.ChangePassword(ctx, f.auth(browser, in.ChangePassword, ""), initialPassword, v.password), want)
			if v.ok {
				f.invalid(browser)
				f.login(name, hasher.Normalize(v.password))
			}
		})
	}
}

func TestA04A05A09A10SessionsAndEvents(t *testing.T) {
	f := d1(t)
	for _, name := range []string{"unknown", f.u.Username, f.d.Username, f.p.Username, f.n.Username} {
		_, err := f.service.Login(ctx, meta(), name, random())
		expect(t, err, "INVALID_CREDENTIALS")
	}
	f.expectCount(5, "SELECT count(*) FROM audit_logs WHERE action='Login' AND reason='INVALID_CREDENTIALS'")
	f.expectCount(0, "SELECT count(*) FROM users WHERE last_login_at IS NOT NULL")
	before := f.state(f.u.ID)
	first := f.login(f.u.Username, initialPassword)
	s, err := f.cache.Read(ctx, first.SID)
	check(t, err)
	if s.AuthVersion != before.AuthVersion || s.CSRF != first.CSRF || s.UserID != f.u.ID {
		t.Fatal("wrong session binding")
	}
	after := f.state(f.u.ID)
	if after.LastLoginAt == nil || !after.UpdatedAt.Equal(before.UpdatedAt) {
		t.Fatal("incorrect login timestamps")
	}
	f.expectCount(1, "SELECT count(*) FROM audit_logs WHERE action='Login' AND result='SUCCESS' AND target_id=?", f.u.ID)
	_, err = f.service.Login(ctx, next(first), f.a.Username, initialPassword)
	expect(t, err, "ALREADY_SIGNED_IN")
	expect(t, f.service.SetPassword(ctx, next(first), f.grant, random()), "ALREADY_SIGNED_IN")
	other := f.login(f.u.Username, initialPassword)
	if first.SID == other.SID || first.CSRF == other.CSRF {
		t.Fatal("session reused")
	}
	check(t, f.service.Logout(ctx, f.auth(first, in.Logout, "")))
	f.invalid(first)
	_, err = f.service.Authenticate(ctx, next(first), in.Logout, "")
	expect(t, err, "SESSION_INVALID")
	f.auth(other, in.GetMe, "")
	f.versions(f.u.ID, 1, 1)
	renewed, err := f.service.Login(ctx, next(first), f.u.Username, initialPassword)
	check(t, err)
	if renewed.SID == first.SID || renewed.CSRF == first.CSRF {
		t.Fatal("stale cookie reused")
	}
}

func TestA06A08LoginWindow(t *testing.T) {
	f := d1(t)
	m := meta()
	attempt := func(input, pass string) error { _, err := f.service.Login(ctx, next(m), input, pass); return err }
	for _, input := range []string{"member", " Member", "MEMBER ", "member"} {
		expect(t, attempt(input, random()), "INVALID_CREDENTIALS")
	}
	check(t, attempt("member", initialPassword))
	expect(t, attempt("member", random()), "INVALID_CREDENTIALS")
	err := attempt("member", initialPassword)
	expect(t, err, "RATE_LIMITED")
	var e *in.Error
	if !errors.As(err, &e) || e.RetryAfter < 890 || e.RetryAfter > 900 {
		t.Fatal("missing or invalid retry delay")
	}
	// Overlap ten in-flight attempts against a fresh account.
	start := make(chan struct{})
	results := make(chan error, 10)
	for range 10 {
		go func() { <-start; results <- attempt("Admin-B", random()) }()
	}
	close(start)
	counts := map[string]int{}
	for range 10 {
		counts[reasonOf(<-results)]++
	}
	if counts["RATE_LIMITED"] != 5 || counts["INVALID_CREDENTIALS"] != 5 {
		t.Fatalf("window counts %v", counts)
	}
	// Accelerate a real Redis expiry and release an old completion into the next window.
	old, err := f.cache.Reserve(ctx, "login", "other", 5, 900*time.Second)
	check(t, err)
	ttl := redisClient.PTTL(ctx, old.Key).Val()
	if ttl > 900*time.Second || ttl < 899*time.Second {
		t.Fatal("wrong initial TTL")
	}
	check(t, redisClient.PExpire(ctx, old.Key, 250*time.Millisecond).Err())
	for range 4 {
		_, err = f.cache.Reserve(ctx, "login", "other", 5, 900*time.Second)
		check(t, err)
	}
	_, err = f.cache.Reserve(ctx, "login", "other", 5, 900*time.Second)
	expect(t, err, "RATE_LIMITED")
	if redisClient.PTTL(ctx, old.Key).Val() > 250*time.Millisecond {
		t.Fatal("denial extended fixed window")
	}
	waitUntil(t, func() bool { return redisClient.Exists(ctx, old.Key).Val() == 0 })
	current, err := f.cache.Reserve(ctx, "login", "other", 5, 900*time.Second)
	check(t, err)
	check(t, f.cache.Release(ctx, old))
	if old.Window == current.Window || redisClient.HGet(ctx, current.Key, "count").Val() != "1" {
		t.Fatal("stale release altered new window")
	}
	check(t, f.cache.Release(ctx, current))
	check(t, f.cache.Release(ctx, current))
	if redisClient.HGet(ctx, current.Key, "count").Val() != "0" {
		t.Fatal("negative reservations")
	}
	t.Logf("A08 correct=%v TTL=%s", counts, ttl)
}

func TestA07IPQuotas(t *testing.T) {
	f := d1(t)
	m := f.member
	for i := 0; i < 31; i++ {
		want := "INVALID_CREDENTIALS"
		if i == 30 {
			want = "RATE_LIMITED"
		}
		_, err := f.service.Login(ctx, next(mWithoutSession(m)), "u"+uuid.NewString()[:8], random())
		expect(t, err, want)
		want = "INVALID_PASSWORD_TOKEN"
		if i == 30 {
			want = "RATE_LIMITED"
		}
		expect(t, f.service.SetPassword(ctx, next(mWithoutSession(m)), random(), random()), want)
		want = "PASSWORD_POLICY"
		if i == 30 {
			want = "RATE_LIMITED"
		}
		expect(t, f.service.ChangePassword(ctx, next(m), initialPassword, initialPassword), want)
	}
	f.login(f.u.Username, initialPassword)
	expect(t, f.service.SetPassword(ctx, meta(), random(), random()), "INVALID_PASSWORD_TOKEN")
	m.IP = meta().IP
	expect(t, f.service.ChangePassword(ctx, next(m), initialPassword, initialPassword), "PASSWORD_POLICY")
}
func mWithoutSession(m in.Meta) in.Meta { return in.Meta{IP: m.IP} }

func TestA11A12ChangePassword(t *testing.T) {
	f := d1(t)
	other := f.device(f.u)
	for _, v := range []struct{ current, next, want string }{
		{initialPassword, initialPassword, "PASSWORD_POLICY"}, {random(), random(), "CURRENT_PASSWORD_INVALID"}, {initialPassword, "bad", "PASSWORD_POLICY"},
	} {
		expect(t, f.service.ChangePassword(ctx, f.auth(f.member, in.ChangePassword, ""), v.current, v.next), v.want)
	}
	f.versions(f.u.ID, 1, 1)
	replacement := random()
	check(t, f.service.ChangePassword(ctx, f.auth(f.member, in.ChangePassword, ""), initialPassword, replacement))
	f.versions(f.u.ID, 2, 2)
	f.invalid(f.member)
	f.invalid(other)
	_, err := f.service.Login(ctx, meta(), f.u.Username, initialPassword)
	expect(t, err, "INVALID_CREDENTIALS")
	f.member = f.login(f.u.Username, replacement)
	f.expectCount(1, "SELECT count(*) FROM audit_logs WHERE action='ChangePassword' AND result='SUCCESS'")
	f = d1(t)
	for range 5 {
		expect(t, f.service.ChangePassword(ctx, next(f.member), random(), random()), "CURRENT_PASSWORD_INVALID")
	}
	expect(t, f.service.ChangePassword(ctx, next(f.member), initialPassword, random()), "RATE_LIMITED")
	f.login(f.u.Username, initialPassword)
}

func waitUntil(t *testing.T, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !condition() {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for observable condition")
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func TestA13A14SessionBoundaries(t *testing.T) {
	f := d1(t)
	now := time.Now().Truncate(time.Millisecond)
	for _, elapsed := range []int{28799, 28800, 28801} {
		m := meta()
		m.SID, m.CSRF = random(), random()
		state := out.Session{IssuedRevision: f.revision(), UserID: f.u.ID, AuthVersion: 1, CSRF: m.CSRF, IssuedAt: now.UnixMilli(), AbsoluteExpiresAt: now.Add(8 * time.Hour).UnixMilli()}
		check(t, f.cache.Create(ctx, m.SID, state, f.config.IdleTTL))
		clock := now
		service := application.New(f.store, f.cache, hasher, func() time.Time { return clock }, log, f.policy)
		for step := 900; step < min(elapsed, 28800); step += 900 {
			clock = now.Add(time.Duration(step) * time.Second)
			_, err := service.Authenticate(ctx, next(m), in.GetMe, "")
			check(t, err)
		}
		clock = now.Add(time.Duration(elapsed) * time.Second)
		_, err := service.Authenticate(ctx, next(m), in.GetMe, "")
		if elapsed < 28800 {
			check(t, err)
		} else {
			expect(t, err, "SESSION_INVALID")
		}
	}
	// Check actual Redis wall clock boundaries and the absolute cap.
	for _, remaining := range []int{1, 0, -1} {
		m := f.device(f.u)
		key := f.sessionKey(m)
		cutoff := time.Now().Add(time.Duration(remaining) * time.Second)
		check(t, redisClient.PExpireAt(ctx, key, cutoff).Err())
		_, err := f.service.Authenticate(ctx, next(m), in.GetMe, "")
		if remaining <= 0 {
			expect(t, err, "SESSION_INVALID")
			continue
		}
		check(t, err)
		ttl := redisClient.PTTL(ctx, key).Val()
		if ttl <= 1799*time.Second || ttl > 1800*time.Second {
			t.Fatal("idle TTL not refreshed")
		}
		t.Logf("elapsed=%ds refreshed TTL=%s", 1800-remaining, ttl)
	}
	m := meta()
	m.SID, m.CSRF = random(), random()
	state := out.Session{IssuedRevision: f.revision(), UserID: f.u.ID, AuthVersion: 1, CSRF: m.CSRF, IssuedAt: time.Now().Add(-28799 * time.Second).UnixMilli(), AbsoluteExpiresAt: time.Now().Add(time.Second).UnixMilli()}
	check(t, f.cache.Create(ctx, m.SID, state, f.config.IdleTTL))
	f.auth(m, in.GetMe, "")
	ttl := redisClient.PTTL(ctx, f.sessionKey(m)).Val()
	if ttl <= 0 || ttl > time.Second {
		t.Fatal("renew exceeded 8h")
	}
	waitUntil(t, func() bool { return redisClient.Exists(ctx, f.sessionKey(m)).Val() == 0 })
	f.invalid(m)
	t.Logf("absolute remaining TTL=%s", ttl)
}

func TestS07S08S12SecretBoundaries(t *testing.T) {
	f := d1(t)
	marker := random()
	phone := "+0000000001"
	email := "marker@example.test"
	_, err := f.service.UpdateUser(ctx, next(f.admin), f.u.ID, 1, in.Update{DisplayName: &marker, Phone: &phone, Email: &email})
	check(t, err)
	check(t, f.service.SetPassword(ctx, meta(), f.grant, initialPassword))
	session := f.login(f.p.Username, initialPassword)
	check(t, f.service.Logout(ctx, f.auth(session, in.Logout, "")))
	var events string
	check(t, owner.Raw("SELECT json_agg(a.*)::text FROM audit_logs a").Row().Scan(&events))
	for _, v := range []string{marker, email, phone, initialPassword, initialHash, f.grant, session.SID, session.CSRF} {
		if strings.Contains(events, v) {
			t.Fatal("sensitive value in audit")
		}
	}
	hash := sha256.Sum256([]byte(f.grant))
	f.expectCount(1, "SELECT count(*) FROM password_tokens WHERE digest=? AND consumed_at IS NOT NULL", hash[:])
	if strings.Contains(f.sessionKey(session), session.SID) {
		t.Fatal("raw SID in key")
	}
	f.expectCount(0, "SELECT count(*) FROM audit_logs WHERE request_id='' OR client_request_id IS NULL")
	f.expectCount(0, "SELECT count(*) FROM (SELECT request_id FROM audit_logs WHERE result='SUCCESS' GROUP BY request_id HAVING count(*)<>1) x")
}

func TestA13RealShortIdleAndMissingExpiry(t *testing.T) {
	f := d1(t)
	f.config.IdleTTL = 250 * time.Millisecond
	f.config.AbsoluteTTL = 16 * f.config.IdleTTL
	f.service = f.makeService(app, redisClient)
	m := f.login(f.u.Username, initialPassword)
	key := f.sessionKey(m)
	ttl, err := redisClient.PTTL(ctx, key).Result()
	check(t, err)
	if ttl <= 0 || ttl > f.config.IdleTTL {
		t.Fatal("invalid scaled idle expiry")
	}
	waitUntil(t, func() bool { return redisClient.Exists(ctx, key).Val() == 0 })
	f.invalid(m)
	m = f.login(f.u.Username, initialPassword)
	key = f.sessionKey(m)
	check(t, redisClient.Persist(ctx, key).Err())
	f.invalid(m)
	check(t, redisClient.Del(ctx, key).Err())
	t.Logf("scaled idle=%s absolute=%s observed TTL=%s", f.config.IdleTTL, f.config.AbsoluteTTL, ttl)
}

func TestS12AuditTrail(t *testing.T) {
	f := newFixture(t)
	audit := func(m in.Meta, action, actor, target, result string, before, after int) {
		t.Helper()
		f.expectCount(1, `SELECT count(*) FROM audit_logs WHERE request_id=? AND client_request_id=? AND action=?
            AND coalesce(actor_id::text,'')=? AND target_id=? AND result=? AND occurred_at IS NOT NULL`,
			m.RequestID, m.ClientRequestID, action, actor, target, result)
		if after > 0 {
			f.expectCount(1, `SELECT count(*) FROM audit_logs WHERE request_id=? AND (change_summary->>'versionBefore')::int=?
                AND (change_summary->>'versionAfter')::int=? AND jsonb_typeof(change_summary->'fields')='array'`, m.RequestID, before, after)
		}
		t.Logf("%s request=%s operation=%s result=%s version=%d/%d", action, m.RequestID, m.ClientRequestID, result, before, after)
	}
	m := meta()
	a, err := f.service.BootstrapAdmin(ctx, m, "auditadmin", "审计管理员", initialPassword)
	check(t, err)
	audit(m, in.BootstrapAdmin, "", a.ID, "SUCCESS", 0, 1)
	m = meta()
	_, err = f.service.RecoverAdmin(ctx, m, f.config.Env, a.ID, a.ID, "受控演练", initialPassword)
	check(t, err)
	audit(m, in.RecoverAdmin, "", a.ID, "SUCCESS", 1, 2)
	m = meta()
	_, err = f.service.Login(ctx, m, a.Username, random())
	expect(t, err, "INVALID_CREDENTIALS")
	audit(m, in.Login, "", a.ID, "FAILURE", 0, 0)
	m = meta()
	login, err := f.service.Login(ctx, m, a.Username, initialPassword)
	check(t, err)
	audit(m, in.Login, a.ID, a.ID, "SUCCESS", 0, 0)
	m.SID, m.CSRF = login.SID, login.CSRF
	admin := f.auth(m, in.CreateUser, "")
	u, g, err := f.service.CreateUser(ctx, admin, in.Create{Username: "auditmember", DisplayName: "审计用户"})
	check(t, err)
	audit(admin, in.CreateUser, a.ID, u.ID, "SUCCESS", 0, 1)
	m = meta()
	check(t, f.service.SetPassword(ctx, m, g.Token, initialPassword))
	audit(m, in.SetPassword, u.ID, u.ID, "SUCCESS", 1, 2)
	member := f.login(u.Username, initialPassword)
	m = f.auth(member, in.ChangePassword, "")
	check(t, f.service.ChangePassword(ctx, m, initialPassword, random()))
	audit(m, in.ChangePassword, u.ID, u.ID, "SUCCESS", 2, 3)
	m = next(admin)
	_, err = f.service.UpdateUser(ctx, m, u.ID, 3, in.Update{DisplayName: ptr("完成交接")})
	check(t, err)
	audit(m, in.UpdateUser, a.ID, u.ID, "SUCCESS", 3, 4)
	m = next(admin)
	_, err = f.service.RevokeUserSessions(ctx, m, u.ID, 4)
	check(t, err)
	audit(m, in.RevokeUserSessions, a.ID, u.ID, "SUCCESS", 4, 5)
	m = next(admin)
	_, _, err = f.service.ResetPassword(ctx, m, u.ID, 5)
	check(t, err)
	audit(m, in.ResetPassword, a.ID, u.ID, "SUCCESS", 5, 6)
	m = next(admin)
	_, err = f.service.DisableUser(ctx, m, u.ID, 6)
	check(t, err)
	audit(m, in.DisableUser, a.ID, u.ID, "SUCCESS", 6, 7)
	m = next(admin)
	m.PreviewToken = random()
	_, err = f.service.EnableUser(ctx, m, u.ID, 6)
	expect(t, err, "VERSION_CONFLICT")
	audit(m, in.EnableUser, a.ID, u.ID, "FAILURE", 0, 0)
	m = f.auth(admin, in.Logout, "")
	check(t, f.service.Logout(ctx, m))
	audit(m, in.Logout, a.ID, a.ID, "SUCCESS", 0, 0)
	f.expectCount(0, "SELECT count(*) FROM (SELECT request_id FROM audit_logs GROUP BY request_id HAVING count(*) <> 1) d")
	f.versions(u.ID, 7, 6)
}
