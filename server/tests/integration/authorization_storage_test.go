//go:build integration

package integration

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"stone-links/server/internal/access"
	"stone-links/server/internal/modules/identity"
	d "stone-links/server/internal/modules/identity/domain"
	in "stone-links/server/internal/modules/identity/port/inbound"
	out "stone-links/server/internal/modules/identity/port/outbound"
)

func TestMG07AX10RuntimeStorageBoundary(t *testing.T) {
	f := d1(t)
	role := f.role("数据库边界", access.UserRead)
	other := f.role("另一个角色", access.UserRead)
	g := f.commit(grantTo(role, f.u.ID, usersBy(access.UserRead, access.AllUsers))).Grant
	cases := []struct {
		name, sql, state string
		args             []any
	}{
		{"read raw audit", "SELECT * FROM audit_logs LIMIT 0", "42501", nil},
		{"edit audit", "UPDATE audit_logs SET reason='x' WHERE FALSE", "42501", nil},
		{"delete audit", "DELETE FROM audit_logs WHERE FALSE", "42501", nil},
		{"edit projection", "UPDATE authorization_audits SET reason='x' WHERE FALSE", "42501", nil},
		{"edit catalog", "UPDATE permissions SET status='RETIRED' WHERE FALSE", "42501", nil},
		{"insert scope version", "INSERT INTO scope_versions(code,definition_version,definition_digest) VALUES('forged.scope',1,repeat('a',64))", "42501", nil},
		{"update scope version", "UPDATE scope_versions SET definition_version=2 WHERE FALSE", "42501", nil},
		{"insert authorization state", "INSERT INTO authorization_state(id,revision,catalog_digest) VALUES(1,1,repeat('a',64))", "42501", nil},
		{"delete authorization state", "DELETE FROM authorization_state WHERE id=1", "42501", nil},
		{"rewind authorization state", "UPDATE authorization_state SET revision=1 WHERE id=1", "23514", nil},
		{"insert built-in marker", "INSERT INTO roles(code,name,normalized_name,type,builtin_kind,status) VALUES('forged','forged','forged','BUILTIN','ADMIN','ENABLED')", "42501", nil},
		{"create built-in role", "INSERT INTO roles(code,name,normalized_name,type,status) VALUES('forged','forged','forged','BUILTIN','ENABLED')", "23514", nil},
		{"insert built-in link", "INSERT INTO role_permissions(role_id,permission_id) SELECT r.id,p.id FROM roles r CROSS JOIN permissions p WHERE r.builtin_kind='MEMBER' AND p.code='identity.user.read'", "23514", nil},
		{"retire built-in link", "UPDATE role_permissions SET retired_at=clock_timestamp() WHERE role_id IN (SELECT id FROM roles WHERE type='BUILTIN')", "23514", nil},
		{"role version", "UPDATE roles SET version=0 WHERE id=?", "23514", []any{role.ID}},
		{"role status", "UPDATE roles SET status='BAD',version=version+1 WHERE id=?", "23514", []any{role.ID}},
		{"role protected", "UPDATE roles SET name='x',version=version+1 WHERE code='identity.admin'", "23514", nil},
		{"grant status", "UPDATE grants SET status='BAD',version=version+1 WHERE id=?", "23514", []any{g.ID}},
		{"grant interval", "UPDATE grants SET valid_until=valid_from,version=version+1 WHERE id=?", "23514", []any{g.ID}},
		{"grant version", "UPDATE grants SET version=0 WHERE id=?", "23514", []any{g.ID}},
		{"grant terminal fields", "UPDATE grants SET status='REVOKED',version=version+1 WHERE id=?", "23514", []any{g.ID}},
		{"duplicate protected", "INSERT INTO grants(subject_kind,issuer,subject_id,user_id,role_id,kind,status) SELECT 'USER','identity',?,?,id,'ADMIN','ACTIVE' FROM roles WHERE code='identity.admin'", "23505", []any{f.a.ID, f.a.ID}},
		{"orphan grant", "INSERT INTO grants(subject_kind,issuer,subject_id,user_id,role_id,kind,status) SELECT 'USER','identity',?::text,?::uuid,id,'ADMIN','ACTIVE' FROM roles WHERE code='identity.admin'", "23503", []any{"aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa", "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa"}},
		{"cross-role group", "INSERT INTO grant_scope_groups(grant_id,role_id,role_permission_id,permission_id,mode,scope_domain,position) SELECT ?,role_id,id,permission_id,'SCOPED','identity.user',2 FROM role_permissions WHERE role_id=?", "23514", []any{g.ID, other.ID}},
		{"orphan leaf", "INSERT INTO grant_scope_conditions(group_id,scope_code,scope_version,parameters,position) VALUES(gen_random_uuid(),'identity.user.all',1,'{\"none\":{}}',1)", "23514", nil},
	}
	for _, tc := range cases {
		tx := app.Begin()
		err := tx.Exec(tc.sql, tc.args...).Error
		tx.Rollback()
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || pg.Code != tc.state {
			t.Fatalf("runtime constraint %s: expected SQLSTATE %s", tc.name, tc.state)
		}
		t.Logf("%s SQLSTATE=%s", tc.name, pg.Code)
	}
	f.expectCount(1, "SELECT count(*) FROM grants WHERE id=? AND version=1 AND status='ACTIVE'", g.ID)
	f.expectCount(role.Version, "SELECT version FROM roles WHERE id=?", role.ID)
	var rows int
	check(t, app.Raw("SELECT count(*) FROM authorization_audits").Row().Scan(&rows))
	if rows == 0 {
		t.Fatal("projection unavailable")
	}
}

func TestAX08AX09AX11AuditProjection(t *testing.T) {
	f := d1(t)
	actor := in.Subject{Kind: d.ApplicationKind, Issuer: "test_client", ID: "x/y+z%"}
	m := meta()
	now := time.Now().UTC().Truncate(time.Second)
	for range 3 {
		a := out.Audit{Actor: actor, Subject: actor, Action: "objects.update", Result: "SUCCESS", RequestID: m.RequestID, ClientRequestID: m.ClientRequestID, Category: "SECURITY", Source: "MODULE", TargetType: "objects.entry", TargetReference: "a/b+c%", Summary: map[string]any{"status": "ENABLED", "unregistered": "should not be exposed"}}
		check(t, f.store.Append(ctx, a))
	}
	f.exec("UPDATE audit_logs SET occurred_at=? WHERE request_id=?", now, m.RequestID)
	filter := in.Request{Category: "AUDIT_CATEGORY_SECURITY", ActorKind: actor.Kind, ActorIssuer: actor.Issuer, ActorID: actor.ID, SubjectKind: actor.Kind, SubjectIssuer: actor.Issuer, SubjectID: actor.ID, TargetType: "objects.entry", TargetID: "a/b+c%", RequestID: m.RequestID, ClientRequestID: m.ClientRequestID, PageSize: 2}
	count := f.count("SELECT count(*) FROM audit_logs")
	seen := map[string]bool{}
	for page, n := range []int{2, 1, 0} {
		filter.Page = int32(page + 1)
		list := f.manage(f.admin, "ListAuthorizationAudits", filter, "")
		if list.Total != 3 || len(list.Events) != n {
			t.Fatal("audit pagination")
		}
		for _, event := range list.Events {
			if seen[event.ID] || event.Actor == nil || *event.Actor != actor || event.Subject == nil || *event.Subject != actor || event.TargetID != filter.TargetID {
				t.Fatal("actor or target changed")
			}
			seen[event.ID] = true
			if strings.Contains(event.ChangeSummary, "unregistered") || !strings.Contains(event.ChangeSummary, "ENABLED") {
				t.Fatal("unexpected projection keys")
			}
			detail := f.manage(f.admin, "GetAuthorizationAudit", in.Request{ID: event.ID}, "").Event
			if detail.ChangeSummary != event.ChangeSummary || detail.RequestID != m.RequestID {
				t.Fatal("detail mismatch")
			}
		}
	}
	f.expectCount(count, "SELECT count(*) FROM audit_logs")
	filter.Page = 1
	filter.ActorIssuer = "other_client"
	if f.manage(f.admin, "ListAuthorizationAudits", filter, "").Total != 0 {
		t.Fatal("cross-issuer leak")
	}
	filter.ActorIssuer = ""
	f.manage(f.admin, "ListAuthorizationAudits", filter, "INVALID_ARGUMENT")
	filter.ActorIssuer = actor.Issuer
	start := now.Add(-91 * 24 * time.Hour)
	filter.From = &start
	filter.Until = &now
	f.manage(f.admin, "ListAuthorizationAudits", filter, "INVALID_ARGUMENT")
	f.manage(f.member, "GetAuthorizationAudit", in.Request{ID: uuid.NewString()}, "FORBIDDEN")
	f.manage(f.admin, "GetAuthorizationAudit", in.Request{ID: uuid.NewString()}, "TARGET_NOT_FOUND")
}

func TestXC10StorageMetrics(t *testing.T) {
	f := d1(t)
	beforeWait, beforeLock, beforeAudit := identity.StorageMetrics()
	restore := f.reject("audit_logs", "WHEN (NEW.result='SUCCESS')")
	service := next(f.admin)
	_, e := f.service.Manage(ctx, service, "CreateRole", in.Request{Name: ptr("被回滚的角色")})
	restore()
	expect(t, e, "DEPENDENCY_UNAVAILABLE")
	rollbacks, waitNanos, failures := identity.StorageMetrics()
	if rollbacks <= beforeWait || waitNanos <= beforeLock || failures != beforeAudit+1 {
		t.Fatal("storage observations missing")
	}
	f.expectCount(0, "SELECT count(*) FROM roles WHERE name='被回滚的角色'")
	f.expectCount(0, "SELECT count(*) FROM audit_logs WHERE request_id=? AND result='SUCCESS'", service.RequestID)
	t.Logf("rollbacks=%d lockNanos=%d auditFailures=%d", rollbacks-beforeWait, waitNanos-beforeLock, failures-beforeAudit)
}

func TestAX03AX04AX05UserSimulation(t *testing.T) {
	f := d1(t)
	x := f.seed("allowed", d.Member, d.Enabled, true)
	y := f.seed("outside", d.Member, d.Enabled, true)
	device := f.device(x)
	const force = "identity.user.revoke_sessions"
	role := f.role("检查权限", access.UserRead, updateCode, force)
	q := grantTo(role, f.u.ID, selected(access.UserRead, x.ID), selected(updateCode, x.ID), selected(force, x.ID))
	from := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	q.Draft.ValidFrom = &from
	g := f.commit(q).Grant
	start := f.revision()
	checkAccess := func(code, id, label string, allow bool) {
		m := next(f.admin)
		before := f.count("SELECT count(*) FROM audit_logs WHERE result='SUCCESS' AND action<>'InspectAccess'")
		request := in.Request{Subject: d.UserSubject(f.u.ID), PermissionCode: code, TargetRef: &d.TargetRef{Domain: access.UserDomain, ID: id}}
		reply, err := f.service.Manage(ctx, m, "InspectAccess", request)
		check(t, err)
		decision := reply.Inspection
		if (decision.Decision == "INSPECTION_DECISION_ALLOW") != allow || len(decision.ReasonCodes) == 0 {
			t.Fatal("wrong inspection", label, decision.Decision)
		}
		if allow && (len(decision.MatchedSources) != 1 || decision.MatchedSources[0].GrantID != g.ID) {
			t.Fatal("incorrect grant source")
		}
		f.expectCount(before, "SELECT count(*) FROM audit_logs WHERE result='SUCCESS' AND action<>'InspectAccess'")
		f.expectCount(1, "SELECT count(*) FROM audit_logs WHERE action='InspectAccess' AND result='SUCCESS' AND category='SECURITY' AND actor_id=? AND subject_id=? AND request_id=? AND change_summary->>'decision'=?", f.a.ID, f.u.ID, m.RequestID, decision.Decision)
		f.versions(x.ID, 1, 1)
		f.versions(y.ID, 1, 1)
		f.expectCount(1, "SELECT count(*) FROM password_tokens WHERE user_id=? AND consumed_at IS NULL AND revoked_at IS NULL", f.p.ID)
		f.auth(device, in.GetMe, "")
		real := false
		if actor, e := f.service.Authenticate(ctx, next(f.member), in.GetUser, id); e == nil {
			viewer := next(f.member)
			viewer.Principal = actor
			user, e := f.service.GetUser(ctx, viewer, id)
			if e == nil {
				for _, action := range user.AllowedActions {
					if action == code {
						real = true
					}
				}
			} else {
				expect(t, e, "TARGET_NOT_FOUND")
			}
		} else {
			expect(t, e, "FORBIDDEN")
		}
		if real != allow {
			t.Fatal("inspection disagrees with actual target actions", label)
		}
		t.Logf("AX03/04 label=%s code=%s decision=%s real=%t sources=%d request=%s", label, code, decision.Decision, real, len(decision.MatchedSources), m.RequestID)
	}
	checkAccess(updateCode, x.ID, "allowed", true)
	checkAccess(force, x.ID, "revoke_sessions", true)
	checkAccess(updateCode, y.ID, "outside", false)
	checkAccess(updateCode, uuid.NewString(), "absent", false)
	checkAccess("identity.user.disable", x.ID, "missing", false)
	f.manage(f.member, "InspectAccess", in.Request{Subject: d.UserSubject(f.u.ID), PermissionCode: updateCode, TargetRef: &d.TargetRef{Domain: access.UserDomain, ID: x.ID}}, "FORBIDDEN")
	f.manage(f.admin, "InspectAccess", in.Request{Subject: d.UserSubject(f.u.ID), PermissionCode: updateCode}, "INVALID_ARGUMENT")
	f.expectCount(start, "SELECT revision FROM authorization_state")
	f.commit(in.Request{Operation: "DisableRole", ID: role.ID, ExpectedVersion: role.Version})
	checkAccess(updateCode, x.ID, "role_disabled", false)
	f.commit(in.Request{Operation: "EnableRole", ID: role.ID, ExpectedVersion: role.Version + 1})
	f.exec("UPDATE grants SET valid_until=clock_timestamp()-interval '1 microsecond',version=version+1 WHERE id=?", g.ID)
	checkAccess(updateCode, x.ID, "expired", false)
	f.expectCount(0, "SELECT count(*) FROM audit_logs WHERE action IN ('UpdateUser','RevokeUserSessions') AND result='SUCCESS'")
}

func TestAX07ConfirmedChangeTrail(t *testing.T) {
	f := d1(t)
	name := "审计角色"
	created := f.manage(f.admin, "CreateRole", in.Request{Name: &name}, "").Role
	var grantID string
	for _, op := range []string{"SetRolePermissions", "CreateGrant", in.SetPlatformAdmin, "RevokeGrant"} {
		q := in.Request{ID: created.ID, Operation: op, ExpectedVersion: 1, Reason: "核对前后版本", PermissionCodes: []string{access.UserRead}}
		wantVersion := int64(2)
		switch op {
		case "CreateGrant":
			role := f.manage(f.admin, "GetRole", in.Request{ID: created.ID}, "").Role
			q = grantTo(*role, f.u.ID, usersBy(access.UserRead, access.AllUsers))
			wantVersion = 1
		case in.SetPlatformAdmin:
			q = in.Request{ID: f.u.ID, ExpectedVersion: 1, Operation: op, Enabled: true, Reason: "调整管理员"}
		case "RevokeGrant":
			q = in.Request{ID: grantID, ExpectedVersion: 1, Operation: op, Reason: "撤销"}
		}
		base := f.revision()
		pre := next(f.admin)
		response, err := f.service.Manage(ctx, pre, "PreviewChange", q)
		check(t, err)
		f.expectCount(0, "SELECT count(*) FROM audit_logs WHERE request_id=? AND result='SUCCESS'", pre.RequestID)
		f.expectCount(base, "SELECT revision FROM authorization_state")
		q.PreviewToken = response.Preview.PreviewToken
		m := next(f.admin)
		target := q.ID
		if op == in.SetPlatformAdmin {
			m.PreviewToken = q.PreviewToken
			m.Reason = q.Reason
			_, err = f.service.SetPlatformAdmin(ctx, m, q.ID, 1, true)
		} else {
			reply, e := f.service.Manage(ctx, m, op, q)
			err = e
			if op == "CreateGrant" && reply.Grant != nil {
				grantID = reply.Grant.ID
				target = grantID
			}
		}
		check(t, err)
		f.expectCount(1, `SELECT count(*) FROM audit_logs WHERE request_id=? AND client_request_id=? AND actor_id=? AND target_id=? AND action=? AND category='AUTHORIZATION' AND reason=? AND result='SUCCESS' AND revision_before=? AND revision_after=? AND version_after=?`, m.RequestID, m.ClientRequestID, f.a.ID, target, op, q.Reason, base, base+1, wantVersion)
		audit := f.manage(f.admin, "ListAuthorizationAudits", in.Request{Category: "AUDIT_CATEGORY_AUTHORIZATION", RequestID: m.RequestID, ClientRequestID: m.ClientRequestID}, "")
		if len(audit.Events) != 1 || audit.Events[0].TargetID != target || audit.Events[0].VersionAfter == nil || *audit.Events[0].VersionAfter != wantVersion || strings.Contains(audit.Events[0].ChangeSummary, q.PreviewToken) {
			t.Fatal("incomplete or unsafe audit")
		}
		for _, key := range map[string][]string{"SetRolePermissions": {"added", "roleName"}, "CreateGrant": {"bindingsAfter", "scopes"}, "RevokeGrant": {"removed", "scopes"}, in.SetPlatformAdmin: {"roleBefore", "roleAfter"}}[op] {
			if !strings.Contains(audit.Events[0].ChangeSummary, key) {
				t.Fatal("missing change field", op, key)
			}
		}
		t.Logf("AX07 action=%s target=%s revision=%d->%d version=%d previewSuccessEvents=0 request=%s client=%s", op, target, base, base+1, wantVersion, m.RequestID, m.ClientRequestID)
	}
}
