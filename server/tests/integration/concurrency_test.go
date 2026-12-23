//go:build integration

package integration

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"stone-links/server/internal/modules/identity/domain"
	in "stone-links/server/internal/modules/identity/port/inbound"
	out "stone-links/server/internal/modules/identity/port/outbound"
)

type request func() error

func async(run request) <-chan error {
	ch := make(chan error, 1)
	go func() { ch <- run() }()
	return ch
}

// Observe actual backend PIDs and blocked lock acquisitions. No wall-clock
// delay determines which transaction enters the critical section first.
func lockWaiters(t *testing.T) []int {
	t.Helper()
	var pids []int
	check(t, owner.Raw(`SELECT pid FROM pg_stat_activity
        WHERE application_name='identity-test' AND wait_event_type='Lock'
        AND cardinality(pg_blocking_pids(pid))>0 ORDER BY xact_start,pid`).Scan(&pids).Error)
	return pids
}

func ordered(t *testing.T, first, second request, loser string) {
	t.Helper()
	blocker := owner.Begin()
	defer blocker.Rollback()
	check(t, blocker.Exec("SELECT id FROM identity_guard WHERE id=1 FOR UPDATE").Error)
	a := async(first)
	waitUntil(t, func() bool { return len(lockWaiters(t)) == 1 })
	pid := lockWaiters(t)[0]
	b := async(second)
	var pair []int
	waitUntil(t, func() bool { pair = lockWaiters(t); return len(pair) == 2 })
	if pair[0] != pid || pair[0] == pair[1] {
		t.Fatal("unexpected database wait order")
	}
	check(t, blocker.Commit().Error)
	firstErr, secondErr := <-a, <-b
	t.Logf("guard waiters=%v commit order=%s then %s", pair, reasonOf(firstErr), reasonOf(secondErr))
	check(t, firstErr)
	expect(t, secondErr, loser)
}

func TestX01UniqueCreate(t *testing.T) {
	f := d1(t)
	const attempts = 20
	barrier := sync.WaitGroup{}
	barrier.Add(attempts)
	begin := make(chan struct{})
	results := make(chan error, attempts)
	for i := range attempts {
		go func() {
			name := " Duplicate "
			if i%2 == 0 {
				name = "duplicate"
			}
			barrier.Done()
			<-begin
			_, _, err := f.service.CreateUser(ctx, next(f.admin), in.Create{Username: name, DisplayName: "重复"})
			results <- err
		}()
	}
	barrier.Wait()
	close(begin)
	counts := map[string]int{}
	for range attempts {
		counts[reasonOf(<-results)]++
	}
	if counts["SUCCESS"] != 1 || counts["USERNAME_TAKEN"] != 19 {
		t.Fatalf("unexpected winners: %v", counts)
	}
	f.expectCount(1, "SELECT count(*) FROM users WHERE username='duplicate'")
	f.expectCount(1, "SELECT count(*) FROM password_tokens t JOIN users u ON t.user_id=u.id WHERE username='duplicate'")
	f.expectCount(1, "SELECT count(*) FROM audit_logs a JOIN users u ON a.target_id=u.id WHERE username='duplicate' AND result='SUCCESS'")
	t.Logf("20 concurrent requests results=%v", counts)
}

func TestX02SameVersion(t *testing.T) {
	for round := range 10 {
		for _, scenario := range []string{"edit-edit", "edit-disable", "reset-disable"} {
			for _, swap := range []bool{false, true} {
				f := d1(t)
				target := f.u.ID
				a, b := next(f.admin), next(f.second)
				first := func() error {
					_, err := f.service.UpdateUser(ctx, a, target, 1, in.Update{DisplayName: ptr("甲")})
					return err
				}
				second := func() error {
					_, err := f.service.UpdateUser(ctx, b, target, 1, in.Update{DisplayName: ptr("乙")})
					return err
				}
				if scenario == "edit-disable" {
					second = func() error { _, err := f.service.DisableUser(ctx, b, target, 1); return err }
				}
				if scenario == "reset-disable" {
					first = func() error { _, _, err := f.service.ResetPassword(ctx, a, target, 1); return err }
					second = func() error { _, err := f.service.DisableUser(ctx, b, target, 1); return err }
				}
				winner, loser := a, b
				if swap {
					first, second = second, first
					winner, loser = b, a
				}
				t.Logf("round=%d scenario=%s swapped=%v winner=%s", round, scenario, swap, winner.RequestID)
				ordered(t, first, second, "VERSION_CONFLICT")
				f.expectCount(1, "SELECT count(*) FROM audit_logs WHERE request_id=? AND target_id=? AND result='SUCCESS'", winner.RequestID, target)
				f.expectCount(1, "SELECT count(*) FROM audit_logs WHERE request_id=? AND target_id=? AND reason='VERSION_CONFLICT'", loser.RequestID, target)
				expectedAuth := int64(1)
				if scenario == "reset-disable" || scenario == "edit-disable" && swap {
					expectedAuth = 2
				}
				f.versions(target, 2, expectedAuth)
				expectedGrants := int64(0)
				if scenario == "reset-disable" && !swap {
					expectedGrants = 1
				}
				f.expectCount(expectedGrants, "SELECT count(*) FROM password_tokens WHERE user_id=?", target)
				u := f.state(target)
				switch scenario {
				case "edit-edit":
					if (!swap && u.DisplayName != "甲") || (swap && u.DisplayName != "乙") {
						t.Fatal("lost update")
					}
				case "edit-disable":
					if (swap && u.Status != domain.Disabled) || (!swap && u.DisplayName != "甲") {
						t.Fatal("unexpected edit/status")
					}
				case "reset-disable":
					if (swap && u.Status != domain.Disabled) || (!swap && u.PasswordHash != "") {
						t.Fatal("unexpected status/hash")
					}
				}
			}
		}
	}
}

func TestX03MaintainerGuard(t *testing.T) {
	for round := range 10 {
		for _, action := range []string{in.DisableUser, in.ResetPassword} {
			for _, swap := range []bool{false, true} {
				f := d1(t)
				winner, loser := f.a, f.b
				a, b := next(f.admin), next(f.second)
				if swap {
					winner, loser = loser, winner
					a, b = b, a
				}
				run := func(m in.Meta, target string) request {
					return func() error {
						var err error
						switch action {
						case in.DisableUser:
							_, err = f.service.DisableUser(ctx, m, target, 1)
						case in.ResetPassword:
							_, _, err = f.service.ResetPassword(ctx, m, target, 1)
						}
						return err
					}
				}
				t.Logf("round=%d action=%s swapped=%v winner=%s", round, action, swap, a.RequestID)
				ordered(t, run(a, loser.ID), run(b, winner.ID), "SESSION_INVALID")
				f.expectCount(1, "SELECT count(*) FROM users WHERE EXISTS(SELECT 1 FROM grants WHERE user_id=users.id AND status='ACTIVE' AND role_id IN (select rp.role_id from role_permissions rp join permissions p on p.id=rp.permission_id where p.protect_target)) AND status=? AND password_hash IS NOT NULL", domain.Enabled)
				f.expectCount(1, "SELECT count(*) FROM audit_logs WHERE action=? AND result='SUCCESS'", action)
				f.versions(loser.ID, 2, 2)
				f.versions(winner.ID, 1, 1)
				f.invalid(b)
				f.login(winner.Username, initialPassword)
			}
		}
	}
}

func TestX04Reauthorization(t *testing.T) {
	for round := range 10 {
		for _, action := range []string{"RevokeGrant", in.RevokeUserSessions} {
			for _, revokeFirst := range []bool{false, true} {
				f := d1(t)
				a := f.auth(f.admin, in.UpdateUser, f.u.ID)
				b := f.auth(f.second, action, f.a.ID)
				edit := func() error {
					_, err := f.service.UpdateUser(ctx, a, f.u.ID, 1, in.Update{DisplayName: ptr("本次编辑")})
					return err
				}
				revoke := func() error {
					if action == "RevokeGrant" {
						return f.revokeAs(b, f.grantOf(f.a.ID, "identity.user.update"))
					}
					_, err := f.service.RevokeUserSessions(ctx, b, f.a.ID, 1)
					return err
				}
				t.Logf("round=%d action=%s revoke first=%v", round, action, revokeFirst)
				if revokeFirst {
					reason := "SESSION_INVALID"
					if action == "RevokeGrant" {
						reason = "FORBIDDEN"
					}
					ordered(t, revoke, edit, reason)
					f.versions(f.u.ID, 1, 1)
				} else {
					ordered(t, edit, revoke, "")
					f.versions(f.u.ID, 2, 1)
				}
				if action == "RevokeGrant" {
					f.versions(f.a.ID, 1, 1)
					f.auth(a, in.GetMe, "")
				} else {
					f.versions(f.a.ID, 2, 2)
					f.invalid(a)
				}
			}
		}
	}
}

func TestX05GrantRace(t *testing.T) {
	for round := range 10 {
		for _, scenario := range []string{"consume", "reset", "disable"} {
			for _, swap := range []bool{false, true} {
				f := d1(t)
				passwordA, passwordB := random(), random()
				first := func() error { return f.service.SetPassword(ctx, meta(), f.grant, passwordA) }
				second := func() error { return f.service.SetPassword(ctx, meta(), f.grant, passwordB) }
				switch scenario {
				case "reset":
					second = func() error { _, _, err := f.service.ResetPassword(ctx, next(f.admin), f.p.ID, 1); return err }
				case "disable":
					second = func() error { _, err := f.service.DisableUser(ctx, next(f.admin), f.p.ID, 1); return err }
				}
				want := "INVALID_PASSWORD_TOKEN"
				if !swap && scenario != "consume" {
					want = "VERSION_CONFLICT"
				}
				if swap {
					first, second = second, first
				}
				t.Logf("round=%d scenario=%s swapped=%v", round, scenario, swap)
				ordered(t, first, second, want)
				f.versions(f.p.ID, 2, 2)
				f.expectCount(1, "SELECT count(*) FROM audit_logs WHERE action<>'CreateUser' AND target_id=? AND result='SUCCESS'", f.p.ID)
				if scenario == "consume" || !swap {
					winning := passwordA
					if swap {
						winning = passwordB
					}
					f.login(f.p.Username, winning)
					f.expectCount(1, "SELECT count(*) FROM password_tokens WHERE user_id=? AND consumed_at IS NOT NULL", f.p.ID)
				} else {
					expect(t, f.service.SetPassword(ctx, meta(), f.grant, random()), "INVALID_PASSWORD_TOKEN")
					f.expectCount(1, "SELECT count(*) FROM password_tokens WHERE user_id=? AND revoked_at IS NOT NULL", f.p.ID)
				}
			}
		}
	}
}

type pausedLogin struct {
	out.Store
	started, release chan struct{}
}

func (s pausedLogin) LoginTx(ctx context.Context, fn func(out.Tx) error) error {
	close(s.started)
	<-s.release
	return s.Store.LoginTx(ctx, fn)
}

func TestX06LoginRecheck(t *testing.T) {
	for round := range 10 {
		for _, action := range []string{in.DisableUser, in.ChangePassword, in.RevokeUserSessions} {
			for _, revokeFirst := range []bool{false, true} {
				f := d1(t)
				gate := pausedLogin{f.store, make(chan struct{}), make(chan struct{})}
				service := f.withPorts(gate, f.cache)
				var session in.Session
				login := async(func() error {
					var err error
					session, err = service.Login(ctx, meta(), f.u.Username, initialPassword)
					return err
				})
				<-gate.started
				if !revokeFirst {
					close(gate.release)
					check(t, <-login)
				}
				var err error
				switch action {
				case in.DisableUser:
					_, err = f.service.DisableUser(ctx, next(f.admin), f.u.ID, 1)
				case in.ChangePassword:
					err = f.service.ChangePassword(ctx, next(f.member), initialPassword, random())
				case in.RevokeUserSessions:
					_, err = f.service.RevokeUserSessions(ctx, next(f.admin), f.u.ID, 1)
				}
				check(t, err)
				if revokeFirst {
					close(gate.release)
					expect(t, <-login, "INVALID_CREDENTIALS")
					if session.SID != "" {
						t.Fatal("stale credential issued a cookie")
					}
					f.expectCount(0, "SELECT count(*) FROM audit_logs WHERE action='Login' AND result='SUCCESS'")
				} else {
					f.invalid(in.Meta{SID: session.SID})
				}
				t.Logf("round=%d LoginTx paused after password check, action=%s revoke first=%v", round, action, revokeFirst)
				f.versions(f.u.ID, 2, 2)
			}
		}
		for _, swap := range []bool{false, true} {
			f := d1(t)
			change := func() error { return f.service.ChangePassword(ctx, next(f.member), initialPassword, random()) }
			reset := func() error { _, _, err := f.service.ResetPassword(ctx, next(f.admin), f.u.ID, 1); return err }
			if swap {
				ordered(t, reset, change, "SESSION_INVALID")
			} else {
				ordered(t, change, reset, "VERSION_CONFLICT")
			}
			f.versions(f.u.ID, 2, 2)
		}
	}
}

type pausedRenew struct {
	out.Cache
	started, release chan struct{}
}

func (c pausedRenew) Renew(ctx context.Context, sid string, s out.Session, idle time.Duration) error {
	close(c.started)
	<-c.release
	return c.Cache.Renew(ctx, sid, s, idle)
}

func TestX07NoSessionResurrection(t *testing.T) {
	for round := range 10 {
		for _, scenario := range []string{"logout-first", "renew-first", "expire"} {
			f := d1(t)
			other := f.device(f.u)
			gate := pausedRenew{f.cache, make(chan struct{}), make(chan struct{})}
			service := f.withPorts(f.store, gate)
			renewed := async(func() error { _, err := service.Authenticate(ctx, next(f.member), in.GetMe, ""); return err })
			<-gate.started
			key := f.sessionKey(f.member)
			ttl := redisClient.PTTL(ctx, key).Val()
			if ttl <= 0 {
				t.Fatal("missing TTL")
			}
			if scenario == "renew-first" {
				close(gate.release)
				check(t, <-renewed)
			}
			if scenario == "expire" {
				check(t, redisClient.PExpire(ctx, key, 0).Err())
			} else {
				check(t, f.service.Logout(ctx, f.auth(f.member, in.Logout, "")))
			}
			if scenario != "renew-first" {
				close(gate.release)
				expect(t, <-renewed, "SESSION_INVALID")
			}
			if redisClient.Exists(ctx, key).Val() != 0 {
				t.Fatal("session resurrected")
			}
			f.auth(other, in.GetMe, "")
			t.Logf("round=%d order=%s initialTTL=%s finalExists=0", round, scenario, ttl)
		}
	}
}

func TestX12Snapshot(t *testing.T) {
	for round := range 10 {
		f := newFixture(t)
		f.a = f.seed("testadmin", true, domain.Enabled, true)
		f.admin = f.device(f.a)
		f.exec(`INSERT INTO users(username,display_name,status)
            SELECT 'sample-'||i, '样本', ? FROM generate_series(1,40) i`, domain.Enabled)
		db := openORM(appSQL)
		started, release := make(chan struct{}), make(chan struct{})
		check(t, db.Callback().Row().After("gorm:row").Register("pause-list-snapshot", func(tx *gorm.DB) {
			if strings.HasPrefix(tx.Statement.SQL.String(), "SELECT count(*) FROM users WHERE ") {
				close(started)
				<-release
			}
		}))
		service := f.makeService(db, redisClient)
		var list in.List
		read := async(func() error {
			var err error
			list, err = service.ListUsers(ctx, next(f.admin), in.Query{Page: 1, PageSize: 100})
			return err
		})
		select {
		case <-started:
		case <-time.After(2 * time.Second):
			t.Fatal("failed to observe count barrier")
		}
		f.seed("member-"+uuid.NewString()[:8], false, domain.Enabled, true)
		close(release)
		check(t, <-read)
		if list.Total != 41 || len(list.Users) != 41 {
			t.Fatal("mixed snapshots")
		}
		latest, err := f.service.ListUsers(ctx, next(f.admin), in.Query{Page: 1, PageSize: 100})
		check(t, err)
		if latest.Total != 42 || len(latest.Users) != 42 {
			t.Fatal("new snapshot not visible")
		}
		t.Log(fmt.Sprintf("round=%d first=41 next=42", round))
	}
}
