//go:build integration

package integration

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"gorm.io/gorm"

	"stone-links/server/internal/access"
	d "stone-links/server/internal/modules/identity/domain"
	in "stone-links/server/internal/modules/identity/port/inbound"
)

func (f *fixture) writeRequest(m in.Meta, q in.Request) request {
	return func() error { _, e := f.service.Manage(ctx, m, q.Operation, q); return e }
}
func (f *fixture) revision() int64 {
	return f.count("SELECT revision FROM authorization_state WHERE id=1")
}
func TestXC01ConcurrentRoleAndGrant(t *testing.T) {
	f := d1(t)
	role := f.role("双重授权", access.UserRead)
	q := f.confirm(grantTo(role, f.u.ID, usersBy(access.UserRead, access.AllUsers)))
	rev := f.revision()
	for _, op := range []string{"CreateRole", "CreateGrant"} {
		var pending sync.WaitGroup
		start := make(chan struct{})
		done := make(chan string, 20)
		pending.Add(20)
		for i := range 20 {
			go func() {
				item := q
				if op == "CreateRole" {
					name := []string{"É  Name", " e\u0301 name "}[i%2]
					item = in.Request{Operation: op, Name: &name}
				}
				m := next(f.admin)
				pending.Done()
				<-start
				done <- reasonOf(f.writeRequest(m, item)())
			}()
		}
		pending.Wait()
		close(start)
		results := map[string]int{}
		for range 20 {
			results[<-done]++
		}
		if results["SUCCESS"] != 1 || results["ROLE_NAME_TAKEN"]+results["PREVIEW_STALE"]+results["DUPLICATE_GRANT"] != 19 {
			t.Fatal("incorrect concurrent result", op, results)
		}
		t.Logf("%s winners=%v", op, results)
	}
	f.expectCount(1, "SELECT count(*) FROM grants WHERE role_id IN (SELECT id FROM roles WHERE type='CUSTOM')")
	f.expectCount(rev+1, "SELECT revision FROM authorization_state")
}
func TestXC02SameVersionRoleGrant(t *testing.T) {
	for _, swap := range []bool{false, true} {
		f := d1(t)
		role := f.role("基本资料", access.UserRead)
		a := f.writeRequest(next(f.admin), in.Request{Operation: "UpdateRole", ID: role.ID, ExpectedVersion: 2, Name: ptr("改名")})
		b := f.writeRequest(next(f.admin), f.confirm(in.Request{Operation: "SetRolePermissions", ID: role.ID, ExpectedVersion: 2, PermissionCodes: []string{access.UserRead, updateCode}}))
		if swap {
			a, b = b, a
		}
		ordered(t, a, b, "VERSION_CONFLICT")
		f.expectCount(3, "SELECT version FROM roles WHERE id=?", role.ID)
		ro := f.role("记录竞争", access.UserRead)
		g := f.commit(grantTo(ro, f.u.ID, usersBy(access.UserRead, access.AllUsers))).Grant
		a = f.writeRequest(next(f.admin), f.confirm(in.Request{Operation: "ReplaceGrant", ID: g.ID, ExpectedVersion: 1, Draft: d.Draft{RoleID: ro.ID, ExpectedRoleVersion: 2, ValidFrom: &g.ValidFrom, Scopes: scopesFor(ro, usersBy(access.UserRead, access.CreatedUsers))}}))
		b = f.writeRequest(next(f.admin), f.confirm(in.Request{Operation: "RevokeGrant", ID: g.ID, ExpectedVersion: 1}))
		if swap {
			a, b = b, a
		}
		ordered(t, a, b, "VERSION_CONFLICT")
		f.expectCount(2, "SELECT version FROM grants WHERE id=?", g.ID)
	}
}
func TestXC04XC05XC06LockOrder(t *testing.T) {
	for _, first := range []bool{false, true} {
		f := d1(t)
		rw := f.role("并发编辑", access.UserRead, updateCode)
		x := f.seed("target", false, d.Enabled, true)
		g := f.commit(grantTo(rw, f.u.ID, selected(access.UserRead, x.ID), selected(updateCode, x.ID))).Grant
		actor := f.auth(f.member, in.UpdateUser, x.ID)
		edit := func() error {
			_, e := f.service.UpdateUser(ctx, actor, x.ID, 1, in.Update{DisplayName: ptr("更改")})
			return e
		}
		revoke := f.writeRequest(next(f.admin), f.confirm(in.Request{Operation: "RevokeGrant", ID: g.ID, ExpectedVersion: 1}))
		if first {
			ordered(t, revoke, edit, "FORBIDDEN")
			f.versions(x.ID, 1, 1)
		} else {
			ordered(t, edit, revoke, "")
			f.versions(x.ID, 2, 1)
		}
		if redisClient.Exists(ctx, f.sessionKey(f.member)).Val() != 1 {
			t.Fatal("ordinary revocation terminated session")
		}
		f.list(f.member, in.Query{Page: 1, PageSize: 20}, "FORBIDDEN")
	}
	for _, change := range []string{"expiry", "disable", "role", "target"} {
		f := d1(t)
		rw := f.role("锁后重读", access.UserRead, updateCode)
		x := f.seed("target", false, d.Enabled, true)
		g := f.commit(grantTo(rw, f.u.ID, selected(access.UserRead, x.ID), selected(updateCode, x.ID))).Grant
		actor := f.auth(f.member, in.UpdateUser, x.ID)
		blocker := owner.Begin()
		defer blocker.Rollback()
		check(t, blocker.Exec("SELECT id FROM identity_guard WHERE id=1 FOR UPDATE").Error)
		done := async(func() error {
			_, e := f.service.UpdateUser(ctx, actor, x.ID, 1, in.Update{DisplayName: ptr("不得提交")})
			return e
		})
		waitUntil(t, func() bool { return len(lockWaiters(t)) == 1 })
		t.Logf("waiting PID=%v change=%s", lockWaiters(t), change)
		want := "FORBIDDEN"
		switch change {
		case "expiry":
			check(t, blocker.Exec("UPDATE grants SET valid_until=clock_timestamp()+interval '50 milliseconds',version=version+1 WHERE id=?", g.ID).Error)
			var crossed bool
			waitUntil(t, func() bool {
				check(t, blocker.Raw("SELECT clock_timestamp()>=valid_until FROM grants WHERE id=?", g.ID).Row().Scan(&crossed))
				return crossed
			})
		case "disable":
			check(t, blocker.Exec("UPDATE users SET status='USER_STATUS_DISABLED',auth_version=auth_version+1,version=version+1 WHERE id=?", f.u.ID).Error)
			want = "SESSION_INVALID"
		case "role":
			check(t, blocker.Exec("UPDATE roles SET status='DISABLED',version=version+1 WHERE id=?", rw.ID).Error)
		case "target":
			check(t, blocker.Exec("INSERT INTO grants(subject_kind,issuer,subject_id,user_id,role_id,accepted_role_version,status,remark) SELECT 'USER','identity',?,?,r.id,r.version,'ACTIVE','目标保护' FROM roles r JOIN role_permissions rp ON rp.role_id=r.id JOIN permissions p ON p.id=rp.permission_id WHERE p.protect_target AND rp.retired_at IS NULL LIMIT 1", x.ID, x.ID).Error)
		}
		check(t, blocker.Commit().Error)
		expect(t, <-done, want)
		f.versions(x.ID, 1, 1)
		f.expectCount(0, "SELECT count(*) FROM audit_logs WHERE request_id=? AND result='SUCCESS'", actor.RequestID)
	}
}
func TestXC09VersionsAndCatalogReadiness(t *testing.T) {
	f := installed(t)
	role := f.role("版本上限", access.UserRead)
	g := f.commit(grantTo(role, f.u.ID, usersBy(access.UserRead, access.AllUsers))).Grant
	rev := f.revision()
	for _, obj := range []struct{ table, id, action string }{{"roles", role.ID, "UpdateRole"}, {"grants", g.ID, "RevokeGrant"}} {
		// An owner fixture simulates an exhausted counter. Normal connections
		// lack DDL privileges and may increase these counters by one only.
		tx := owner.Begin()
		defer tx.Rollback()
		check(t, tx.Exec("SET LOCAL session_replication_role = replica").Error)
		check(t, tx.Exec("UPDATE "+obj.table+" SET version=? WHERE id=?", int64(math.MaxInt64), obj.id).Error)
		check(t, tx.Commit().Error)
		q := in.Request{ID: obj.id, ExpectedVersion: math.MaxInt64, Name: ptr("版本"), Operation: obj.action, Reason: "版本上限"}
		op := obj.action
		if op == "RevokeGrant" {
			op = "PreviewChange"
		}
		f.manage(f.admin, op, q, "VERSION_EXHAUSTED")
		f.expectCount(rev, "SELECT revision FROM authorization_state")
	}
	if !f.service.CatalogReady(ctx) {
		t.Fatal("catalog not ready")
	}
	tx := owner.Begin()
	defer tx.Rollback()
	var digest string
	check(t, tx.Raw("SELECT definition_digest FROM permissions WHERE code='identity.user.read'").Row().Scan(&digest))
	check(t, tx.Exec("UPDATE permissions SET definition_digest=repeat('0',64) WHERE code='identity.user.read'").Error)
	check(t, tx.Commit().Error)
	defer f.exec("UPDATE permissions SET definition_digest=? WHERE code='identity.user.read'", digest)
	if f.service.CatalogReady(ctx) {
		t.Fatal("catalog drift accepted")
	}
}
func TestXC10FaultsAndGR11GR12Batch(t *testing.T) {
	f := d1(t)
	ro := f.role("批量测试", access.UserRead)
	var subjects []in.Subject
	for i := range 50 {
		u := f.seed(fmt.Sprintf("batch-%03d", i), false, d.Enabled, true)
		subjects = append(subjects, d.UserSubject(u.ID))
	}
	q := grantTo(ro, f.u.ID, usersBy(access.UserRead, access.AllUsers))
	q.Subject = in.Subject{}
	q.Operation = "BatchCreateGrants"
	q.Subjects = subjects
	for _, extra := range [][]in.Subject{append(slices.Clone(subjects), d.UserSubject(f.u.ID)), {subjects[1], subjects[1]}} {
		bad := q
		bad.Subjects = extra
		f.manage(f.admin, "PreviewChange", bad, "INVALID_ARGUMENT")
	}
	bad := q
	bad.Subjects = []in.Subject{subjects[0], d.UserSubject(f.p.ID)}
	f.manage(f.admin, "PreviewChange", bad, "FORBIDDEN")
	start := f.revision()
	for _, fault := range []struct{ table, clause string }{
		{"grants", "WHEN (NEW.subject_id='" + subjects[49].ID + "')"},
		{"grant_scope_groups", ""}, {"grant_scope_conditions", ""}, {"authorization_state", ""}, {"audit_logs", "WHEN (NEW.result='SUCCESS')"},
	} {
		ticket := f.confirm(q)
		restore := f.reject(fault.table, fault.clause)
		_, e := f.service.Manage(ctx, next(f.admin), q.Operation, ticket)
		restore()
		expect(t, e, "DEPENDENCY_UNAVAILABLE")
		f.expectCount(0, "SELECT count(*) FROM grants WHERE role_id IN (SELECT id FROM roles WHERE type='CUSTOM')")
		f.expectCount(0, "SELECT count(*) FROM grant_scope_groups x JOIN roles r ON r.id=x.role_id WHERE r.type='CUSTOM'")
		f.expectCount(0, "SELECT count(*) FROM audit_logs WHERE action='BatchCreateGrants' AND result='SUCCESS'")
		f.expectCount(start, "SELECT revision FROM authorization_state")
		t.Logf("fault=%s all rows rolled back revision=%d", fault.table, start)
	}
	applied := f.commit(q)
	if len(applied.Grants) != 50 || !d.ValidID(applied.BatchID) {
		t.Fatal("batch size or id")
	}
	items := []in.GrantVersion{}
	for i, g := range applied.Grants {
		if g.Subject.Subject != subjects[i] || g.Version != 1 {
			t.Fatal("order")
		}
		items = append(items, in.GrantVersion{ID: g.ID, ExpectedVersion: g.Version})
	}
	f.expectCount(50, "SELECT count(*) FROM audit_logs WHERE batch_id=?", applied.BatchID)
	f.expectCount(start+1, "SELECT revision FROM authorization_state")
	audit := f.manage(f.admin, "ListAuthorizationAudits", in.Request{Category: "AUDIT_CATEGORY_AUTHORIZATION", BatchID: applied.BatchID, PageSize: 100}, "")
	if audit.Total != 50 || len(audit.Events) != 50 {
		t.Fatal("batch audit projection")
	}
	for _, event := range audit.Events {
		if event.VersionAfter == nil || *event.VersionAfter != 1 || event.Subject == nil || event.Actor == nil || event.Actor.ID != f.a.ID {
			t.Fatal("missing attribution")
		}
	}
	revoke := in.Request{Operation: "BatchRevokeGrants", Items: items, Reason: "撤销测试"}
	revoke.Items[49].ExpectedVersion = 2
	f.manage(f.admin, "PreviewChange", revoke, "VERSION_CONFLICT")
	f.expectCount(50, "SELECT count(*) FROM grants WHERE role_id IN (SELECT id FROM roles WHERE type='CUSTOM') AND status='ACTIVE'")
	revoke.Items[49].ExpectedVersion = 1
	result := f.commit(revoke)
	f.expectCount(50, "SELECT count(*) FROM grants WHERE role_id IN (SELECT id FROM roles WHERE type='CUSTOM') AND status='REVOKED' AND version=2")
	f.expectCount(50, "SELECT count(*) FROM audit_logs WHERE batch_id=?", result.BatchID)
	f.expectCount(start+2, "SELECT revision FROM authorization_state")
}
func TestXC10RoleAndRetirementRollback(t *testing.T) {
	f := d1(t)
	role := f.role("退役异常", access.UserRead)
	rev := f.revision()
	for _, table := range []string{"roles", "role_permissions", "authorization_state", "audit_logs"} {
		ticket := f.confirm(in.Request{Operation: "SetRolePermissions", ID: role.ID, ExpectedVersion: role.Version, PermissionCodes: []string{}})
		clause := ""
		if table == "audit_logs" {
			clause = "WHEN (NEW.result='SUCCESS')"
		}
		restore := f.reject(table, clause)
		_, e := f.service.Manage(ctx, next(f.admin), ticket.Operation, ticket)
		restore()
		expect(t, e, "DEPENDENCY_UNAVAILABLE")
		f.expectCount(role.Version, "SELECT version FROM roles WHERE id=?", role.ID)
		f.expectCount(1, "SELECT count(*) FROM role_permissions WHERE role_id=? AND retired_at IS NULL", role.ID)
		f.expectCount(rev, "SELECT revision FROM authorization_state")
	}
}
func TestXC11PreviewLossAndPassiveTTL(t *testing.T) {
	f := d1(t)
	role := f.role("短期确认", access.UserRead)
	ticket := f.confirm(grantTo(role, f.u.ID, usersBy(access.UserRead, access.AllUsers)))
	keys, _, e := redisClient.Scan(ctx, 0, "admin:"+f.config.Env+":identity:v1:preview:*", 10000).Result()
	check(t, e)
	if len(keys) == 0 {
		t.Fatal("preview storage missing")
	}
	for _, key := range keys {
		ttl, e := redisClient.PTTL(ctx, key).Result()
		check(t, e)
		if ttl <= 0 || ttl > 5*time.Minute {
			t.Fatal("incorrect preview TTL")
		}
		check(t, redisClient.Del(ctx, key).Err())
	}
	f.manage(f.admin, ticket.Operation, ticket, "PREVIEW_STALE")
	f.expectCount(0, "SELECT count(*) FROM grants WHERE role_id IN (SELECT id FROM roles WHERE type='CUSTOM')")
	key := f.sessionKey(f.member)
	check(t, redisClient.PExpire(ctx, key, 5*time.Second).Err())
	m := next(f.member)
	m.Passive = true
	f.auth(m, in.GetMe, "")
	if ttl := redisClient.PTTL(ctx, key).Val(); ttl > 5*time.Second || ttl <= 0 {
		t.Fatal("passive request refreshed idle deadline")
	}
	f.auth(f.member, in.GetMe, "")
	if redisClient.PTTL(ctx, key).Val() <= 5*time.Second {
		t.Fatal("active request did not refresh")
	}
}

func TestXC06XC07RevocationInsideReadSnapshot(t *testing.T) {
	f := d1(t)
	role := f.role("读快照", access.UserRead, updateCode)
	x := f.seed("snapshot", false, d.Enabled, true)
	g := f.commit(grantTo(role, f.u.ID, selected(access.UserRead, x.ID), selected(updateCode, x.ID))).Grant
	actor := f.auth(f.member, in.ListUsers, "")
	db := openORM(appSQL)
	started, release := make(chan struct{}), make(chan struct{})
	check(t, db.Callback().Row().After("gorm:row").Register("hold-count-before-revocation", func(tx *gorm.DB) {
		if strings.HasPrefix(tx.Statement.SQL.String(), "SELECT count(*) FROM users WHERE TRUE AND") {
			close(started)
			<-release
		}
	}))
	svc := f.makeService(db, redisClient)
	var list in.List
	page := in.Query{Page: 1, PageSize: 100}
	read := async(func() error {
		var e error
		list, e = svc.ListUsers(ctx, actor, page)
		return e
	})
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		close(release)
		t.Fatal("count barrier not reached")
	}
	f.commit(in.Request{Operation: "RevokeGrant", ID: g.ID, ExpectedVersion: 1})
	close(release)
	check(t, <-read)
	if list.Total != 1 || len(list.Users) != 1 || list.Users[0].ID != x.ID || !slices.Contains(list.Users[0].AllowedActions, updateCode) {
		t.Fatal("mixed authorization snapshots")
	}
	_, err := f.service.ListUsers(ctx, next(actor), page)
	expect(t, err, "FORBIDDEN")
	f.auth(f.member, in.GetMe, "")
	check(t, f.service.SetPassword(ctx, meta(), f.grant, initialPassword))
	t.Log("count and row actions agree before revocation, next read denied with same session, pending credential consumed")
}
func TestXC08ConcurrentLoginAndPrivilegeChange(t *testing.T) {
	for _, action := range []string{"CreateGrant", "RevokeGrant", in.ResetPassword, in.RevokeUserSessions} {
		f := d1(t)
		role := f.role("登录竞争", access.UserRead)
		user := f.u
		var old *d.GrantRecord
		if action == "RevokeGrant" {
			old = f.commit(grantTo(role, user.ID, usersBy(access.UserRead, access.AllUsers))).Grant
		}
		gate := pausedLogin{f.store, make(chan struct{}), make(chan struct{})}
		svc := f.withPorts(gate, f.cache)
		var session in.Session
		done := async(func() error {
			var e error
			session, e = svc.Login(ctx, meta(), user.Username, initialPassword)
			return e
		})
		select {
		case <-gate.started:
		case <-time.After(3 * time.Second):
			close(gate.release)
			t.Fatal("verified login not paused")
		}
		var err error
		switch action {
		case "CreateGrant":
			f.commit(grantTo(role, user.ID, usersBy(access.UserRead, access.AllUsers)))
		case "RevokeGrant":
			f.commit(in.Request{Operation: "RevokeGrant", ID: old.ID, ExpectedVersion: 1})
		case in.RevokeUserSessions:
			_, err = f.service.RevokeUserSessions(ctx, next(f.admin), user.ID, 1)
		case in.ResetPassword:
			_, _, err = f.service.ResetPassword(ctx, next(f.admin), user.ID, 1)
		}
		close(gate.release)
		check(t, err)
		result := <-done
		if action == "CreateGrant" || action == "RevokeGrant" {
			check(t, result)
			if session.SID == "" || slices.Contains(session.Permissions, access.UserRead) != (action == "CreateGrant") || session.AuthorizationVersion != f.revision() {
				t.Fatal("stale role snapshot on login")
			}
			f.versions(user.ID, 1, 1)
		} else {
			expect(t, result, "INVALID_CREDENTIALS")
			if session.SID != "" {
				t.Fatal("old credential gained new identity")
			}
			f.versions(user.ID, 2, 2)
		}
		t.Logf("login after %s result=%s", action, reasonOf(result))
	}
}
