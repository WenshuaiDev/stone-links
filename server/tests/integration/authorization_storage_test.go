//go:build integration

package integration

import (
	"errors"
	"slices"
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
		{"browser floor", "UPDATE authorization_state SET browser_min_revision=1 WHERE id=1", "42501", nil},
		{"create built-in role", "INSERT INTO roles(code,name,normalized_name,type,status) VALUES('forged','forged','forged','BUILTIN','ENABLED')", "23514", nil},
		{"insert built-in link", "INSERT INTO role_permissions(role_id,permission_id,introduced_version) SELECT r.id,p.id,r.version FROM roles r CROSS JOIN permissions p WHERE r.type='BUILTIN' AND p.code='identity.user.read'", "23514", nil},
		{"retire built-in link", "UPDATE role_permissions SET retired_at=clock_timestamp() WHERE role_id IN (SELECT id FROM roles WHERE type='BUILTIN')", "23514", nil},
		{"role version", "UPDATE roles SET version=0 WHERE id=?", "23514", []any{role.ID}},
		{"role status", "UPDATE roles SET status='BAD',version=version+1 WHERE id=?", "23514", []any{role.ID}},
		{"role protected", "UPDATE roles SET name='x',version=version+1 WHERE type='BUILTIN'", "23514", nil},
		{"grant status", "UPDATE grants SET status='BAD',version=version+1 WHERE id=?", "23514", []any{g.ID}},
		{"grant interval", "UPDATE grants SET valid_until=valid_from,version=version+1 WHERE id=?", "23514", []any{g.ID}},
		{"grant version", "UPDATE grants SET version=0 WHERE id=?", "23514", []any{g.ID}},
		{"grant terminal fields", "UPDATE grants SET status='REVOKED',version=version+1 WHERE id=?", "23514", []any{g.ID}},
		{"unconfirmed version", "UPDATE grants SET accepted_role_version=accepted_role_version+1,version=version+1 WHERE id=?", "23514", []any{g.ID}},
		{"orphan grant", "INSERT INTO grants(subject_kind,issuer,subject_id,user_id,role_id,accepted_role_version,status,remark) SELECT 'USER','identity',?::text,?::uuid,id,version,'ACTIVE','orphan' FROM roles WHERE id=?", "23503", []any{"aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa", "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa", role.ID}},
		{"cross-role group", "INSERT INTO grant_scope_groups(grant_id,role_id,role_permission_id,permission_id,scope_domain,position) SELECT ?,role_id,id,permission_id,'identity.user',2 FROM role_permissions WHERE role_id=?", "23514", []any{g.ID, other.ID}},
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

func TestA14AuthorizationTargetLocks(t *testing.T) {
	f := d1(t)
	role := f.role("行锁核对", access.UserRead)
	grant := f.commit(grantTo(role, f.u.ID, usersBy(access.UserRead, access.AllUsers))).Grant
	probe := func(table, id string, locked bool) {
		t.Helper()
		err := owner.Exec("SELECT id FROM "+table+" WHERE id=? FOR UPDATE NOWAIT", id).Error
		if !locked {
			check(t, err)
			return
		}
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || pg.Code != "55P03" {
			t.Fatalf("expected row lock on %s", table)
		}
	}
	for _, change := range []struct {
		roles, grants []string
		editRole      bool
	}{
		{roles: []string{role.ID}, editRole: true},
		{grants: []string{grant.ID}},
		{roles: []string{role.ID}},
	} {
		check(t, f.store.Guarded(ctx, func(tx out.Tx) error {
			actor, err := tx.LockAuthorization(f.a.ID, nil, change.roles, change.grants, change.editRole)
			if err != nil {
				return err
			}
			if actor.ID != f.a.ID {
				t.Fatal("wrong authorization actor")
			}
			existing := change.editRole || len(change.grants) != 0
			probe("users", f.a.ID, true)
			probe("users", f.u.ID, existing)
			probe("roles", role.ID, true)
			probe("grants", grant.ID, existing)
			return nil
		}))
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
	x := f.seed("allowed", false, d.Enabled, true)
	y := f.seed("outside", false, d.Enabled, true)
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
	for _, op := range []string{"SetRolePermissions", "CreateGrant", "RevokeGrant"} {
		q := in.Request{ID: created.ID, Operation: op, ExpectedVersion: 1, Reason: "核对前后版本", PermissionCodes: []string{access.UserRead}}
		wantVersion := int64(2)
		switch op {
		case "CreateGrant":
			role := f.manage(f.admin, "GetRole", in.Request{ID: created.ID}, "").Role
			q = grantTo(*role, f.u.ID, usersBy(access.UserRead, access.AllUsers))
			wantVersion = 1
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
		reply, e := f.service.Manage(ctx, m, op, q)
		err = e
		if op == "CreateGrant" && reply.Grant != nil {
			grantID = reply.Grant.ID
			target = grantID
		}
		check(t, err)
		f.expectCount(1, `SELECT count(*) FROM audit_logs WHERE request_id=? AND client_request_id=? AND actor_id=? AND target_id=? AND action=? AND category='AUTHORIZATION' AND reason=? AND result='SUCCESS' AND revision_before=? AND revision_after=? AND version_after=?`, m.RequestID, m.ClientRequestID, f.a.ID, target, op, q.Reason, base, base+1, wantVersion)
		audit := f.manage(f.admin, "ListAuthorizationAudits", in.Request{Category: "AUDIT_CATEGORY_AUTHORIZATION", RequestID: m.RequestID, ClientRequestID: m.ClientRequestID}, "")
		if len(audit.Events) != 1 || audit.Events[0].TargetID != target || audit.Events[0].VersionAfter == nil || *audit.Events[0].VersionAfter != wantVersion || strings.Contains(audit.Events[0].ChangeSummary, q.PreviewToken) {
			t.Fatal("incomplete or unsafe audit")
		}
		for _, key := range map[string][]string{"SetRolePermissions": {"added", "roleName"}, "CreateGrant": {"bindingsAfter", "scopes"}, "RevokeGrant": {"removed", "scopes"}}[op] {
			if !strings.Contains(audit.Events[0].ChangeSummary, key) {
				t.Fatal("missing change field", op, key)
			}
		}
		t.Logf("AX07 action=%s target=%s revision=%d->%d version=%d previewSuccessEvents=0 request=%s client=%s", op, target, base, base+1, wantVersion, m.RequestID, m.ClientRequestID)
	}
}

func TestA05ScopedHistoryRemainsReadOnly(t *testing.T) {
	f := d1(t)
	role := f.role("范围代次", access.UserRead, access.RoleRead)
	grant := f.commit(grantTo(role, f.u.ID, usersBy(access.UserRead, access.AllUsers))).Grant
	checkRejected := func(query string, args ...any) {
		t.Helper()
		tx := app.Begin()
		err := tx.Exec(query, args...).Error
		tx.Rollback()
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || pg.Code != "23514" {
			t.Fatal("scope generation guard failed")
		}
	}
	checkRejected(`INSERT INTO grant_scope_groups(grant_id,role_id,role_permission_id,permission_id,scope_domain,position)
  SELECT ?,role_id,id,permission_id,'',1 FROM role_permissions WHERE id=?`, grant.ID, role.Associations[access.RoleRead])
	f.commit(in.Request{Operation: "SetRolePermissions", ID: role.ID, ExpectedVersion: role.Version, PermissionCodes: []string{access.RoleRead}})
	f.expectCount(1, `SELECT count(*) FROM grant_scope_groups x
  JOIN role_permissions rp ON x.role_permission_id=rp.id JOIN grant_scope_conditions c ON c.group_id=x.id
  WHERE x.grant_id=? AND rp.retired_at IS NOT NULL AND c.scope_code=?`, grant.ID, access.AllUsers)
	checkRejected(`INSERT INTO grant_scope_conditions(group_id,scope_code,scope_version,parameters,position)
  SELECT id,?,2,'{"none":{}}',2 FROM grant_scope_groups WHERE grant_id=?`, access.CreatedUsers, grant.ID)
	checkRejected(`INSERT INTO grant_scope_groups(grant_id,role_id,role_permission_id,permission_id,scope_domain,position)
  SELECT ?,role_id,id,permission_id,?,2 FROM role_permissions WHERE id=?`, grant.ID, access.UserDomain, role.Associations[access.UserRead])
	live := f.manage(f.admin, "GetGrant", in.Request{ID: grant.ID}, "").Grant
	if len(live.Bindings) != 1 || live.Bindings[0].PermissionCode != access.RoleRead {
		t.Fatal("retired scope exposed as an accepted association")
	}
}

func TestA07UncoveredDynamicUserScopes(t *testing.T) {
	f := d1(t)
	plan := func(bindings ...d.Binding) d.Plan {
		p := d.Plan{Subject: d.UserSubject(f.a.ID), PermissionCode: access.UserRead}
		for _, b := range bindings {
			p.Branches = append(p.Branches, d.Branch{Required: []d.Binding{b}})
		}
		return p
	}
	created := usersBy(access.UserRead, access.CreatedUsers)
	unowned := selected(access.UserRead, f.u.ID)
	assigned := selected(access.UserRead, f.p.ID, f.u.ID)
	check(t, f.store.View(ctx, func(tx out.Tx) error {
		if _, err := tx.State(); err != nil {
			return err
		}
		cases := []out.CoverageComparison{
			{From: plan(assigned), Other: plan(created)}, // f.u.created_by is NULL.
			{From: plan(assigned), Other: plan(created, unowned)},
			{From: plan(created, unowned), Other: plan(assigned)},
			{From: plan(created)},
			{From: plan(selected(access.UserRead, f.b.ID))}, // sensitive
		}
		expected := []bool{true, false, false, true, false}
		for _, n := range []int{0, 50, 133} {
			// Deliberately cross a batch boundary mid-pattern.
			in := make([]out.CoverageComparison, n)
			want := make([]bool, n)
			for i := range in {
				in[i], want[i] = cases[i%len(cases)], expected[i%len(expected)]
			}
			got, err := tx.Uncovered(in)
			if err != nil {
				return err
			}
			if !slices.Equal(got, want) {
				t.Fatalf("user scope differences got %v, want %v", got, want)
			}
		}
		wrongSubject := plan(created)
		wrongSubject.Subject = d.UserSubject(f.u.ID)
		wrongAction := plan(usersBy(access.UserUpdate, access.AllUsers))
		wrongAction.PermissionCode = access.UserUpdate
		for _, invalid := range []out.CoverageComparison{
			{From: plan()},
			{From: plan(assigned), Other: wrongSubject},
			{From: plan(assigned), Other: wrongAction},
			{From: plan(assigned), Other: plan(d.Binding{PermissionCode: access.UserRead, Mode: d.Scoped})},
		} {
			got, err := tx.Uncovered([]out.CoverageComparison{cases[0], invalid})
			expect(t, err, "FORBIDDEN")
			if got != nil {
				t.Fatal("partial coverage returned for an invalid comparison")
			}
		}
		return nil
	}))
}

func TestA11SensitiveExpiryAndBatchReads(t *testing.T) {
	f := d1(t)
	at := time.Now().UTC().Truncate(time.Second)
	from, until := at.Add(time.Hour), at.Add(2*time.Hour)
	sooner := at.Add(30 * time.Minute)
	control := f.role("限时控制授权", access.RoleConfigure)
	future := grantTo(control, f.u.ID)
	future.Draft.ValidFrom, future.Draft.ValidUntil = &from, &until
	full := f.commit(future).Grant
	ordinary := grantTo(f.role("限时查看", access.AuditAuthorizationRead), f.u.ID)
	ordinary.Draft.ValidUntil = &sooner
	read := f.commit(ordinary).Grant
	assert := func(when *time.Time) {
		t.Helper()
		check(t, f.store.View(ctx, func(tx out.Tx) error {
			state, err := tx.State()
			if err != nil {
				return err
			}
			if (when == nil) != (state.SensitiveUntil == nil) || when != nil && !state.SensitiveUntil.Equal(*when) {
				t.Fatalf("sensitive expiry got %v, want %v", state.SensitiveUntil, when)
			}
			users, err := tx.ReadUsers(f.u.ID, f.b.ID)
			if err != nil {
				return err
			}
			if len(users) != 2 || users[f.u.ID].Sensitive != (when != nil) {
				t.Fatal("sensitive flag disagrees with the remaining control grant")
			}
			grants, _, err := tx.Grants(out.GrantQuery{IDs: []string{full.ID, read.ID}, Subjects: []d.Subject{d.UserSubject(f.u.ID), d.UserSubject(f.b.ID)}})
			if err != nil {
				return err
			}
			if len(grants) != 2 {
				t.Fatal("batched grant selection")
			}
			return nil
		}))
	}
	assert(&until)
	f.commit(in.Request{Operation: "SuspendGrant", ID: full.ID, ExpectedVersion: full.Version})
	assert(&until)
	f.commit(in.Request{Operation: "RevokeGrant", ID: full.ID, ExpectedVersion: full.Version + 1})
	assert(nil)
}

func TestA11RoleChangesRespectProtectedGrants(t *testing.T) {
	f := d1(t)
	f.commit(grantTo(f.role("仅停用角色", access.RoleDisable), f.u.ID))
	reader := f.role("分范围查阅", access.UserRead)
	full := f.commit(grantTo(reader, f.b.ID, usersBy(access.UserRead, access.AllAccounts))).Grant
	disable := in.Request{Operation: "DisableRole", ID: reader.ID, ExpectedVersion: reader.Version, Reason: "停用查阅"}
	rev := f.revision()
	f.manage(f.member, "PreviewChange", disable, "PROTECTED_OPERATION")
	f.expectCount(rev, "SELECT revision FROM authorization_state")

	// A protected grant to another person must not make the definition
	// itself protected or prevent delegation with ordinary restrictions.
	f.commit(grantTo(f.role("查阅与委派", access.RoleRead, access.GrantCreate, access.RoleConfigure, access.RoleEnable), f.u.ID))
	rows := f.manage(f.member, "ListRoles", in.Request{Keyword: reader.Name}, "").Roles
	if len(rows) != 1 || rows[0].Protected || !rows[0].HasProtectedGrants ||
		!slices.Contains(rows[0].AllowedActions, access.GrantCreate) || slices.Contains(rows[0].AllowedActions, access.RoleDisable) ||
		slices.Contains(rows[0].AllowedActions, access.RoleConfigure) {
		t.Fatal("role actions did not distinguish grant protection from definition protection")
	}
	recipient := f.seed("restricted-reader", false, d.Enabled, true)
	draft := grantTo(reader, recipient.ID, usersBy(access.UserRead, access.AllUsers))
	draft.PreviewToken = f.manage(f.member, "PreviewChange", draft, "").Preview.PreviewToken
	f.manage(f.member, draft.Operation, draft, "")
	f.manage(f.member, "PreviewChange", grantTo(reader, recipient.ID, usersBy(access.UserRead, access.AllAccounts)), "PROTECTED_OPERATION")

	f.commit(in.Request{Operation: "SuspendGrant", ID: full.ID, ExpectedVersion: full.Version})
	f.manage(f.member, "PreviewChange", disable, "PROTECTED_OPERATION")
	disabled := f.commit(disable).Role
	enable := in.Request{Operation: "EnableRole", ID: reader.ID, ExpectedVersion: disabled.Version, Reason: "恢复查阅"}
	f.manage(f.member, "PreviewChange", enable, "PROTECTED_OPERATION")
	enabled := f.commit(enable).Role
	edit := in.Request{Operation: "SetRolePermissions", ID: reader.ID, ExpectedVersion: enabled.Version, Reason: "替换权限", PermissionCodes: []string{access.SelfPermissions}}
	f.manage(f.member, "PreviewChange", edit, "PROTECTED_OPERATION")
	disable.ExpectedVersion = f.commit(edit).Role.Version
	f.manage(f.member, "PreviewChange", disable, "PROTECTED_OPERATION")
	f.commit(in.Request{Operation: "RevokeGrant", ID: full.ID, ExpectedVersion: full.Version + 1})
	disable.PreviewToken = f.manage(f.member, "PreviewChange", disable, "").Preview.PreviewToken
	f.manage(f.member, disable.Operation, disable, "")
}

func TestA11RoleProtectionWindowAndRetiredAction(t *testing.T) {
	f := d1(t)
	reader := f.role("定时完整目录", access.UserRead)
	auditor := f.role("历史敏感关联", access.AuditAuthorizationRead, access.SelfPermissions)
	from := time.Now().UTC().Add(time.Hour).Truncate(time.Second)
	until := from.Add(time.Hour)
	for _, draft := range []in.Request{grantTo(reader, f.b.ID, usersBy(access.UserRead, access.AllAccounts)), grantTo(auditor, f.b.ID)} {
		draft.Draft.ValidFrom, draft.Draft.ValidUntil = &from, &until
		f.commit(draft)
	}
	f.commit(in.Request{Operation: "SetRolePermissions", ID: auditor.ID, ExpectedVersion: auditor.Version, PermissionCodes: []string{access.SelfPermissions}})
	check(t, f.store.View(ctx, func(tx out.Tx) error {
		for _, at := range []time.Time{from.Add(-time.Minute), from, until} {
			roles, _, err := tx.Roles(out.RoleQuery{Page: out.Page{Limit: 20}, Type: d.Custom, At: at})
			if err != nil {
				return err
			}
			if len(roles) != 2 {
				t.Fatal("expected both custom roles")
			}
			for _, role := range roles {
				if role.Protected || role.HasProtectedGrants != at.Before(until) {
					t.Fatalf("incorrect grant protection for role %s at %s", role.Name, at)
				}
			}
		}
		return nil
	}))
}

func TestA12SplitPermanentCoverage(t *testing.T) {
	f := newFixture(t)
	f.a = f.seed("delegate", true, d.Enabled, true)
	f.admin = f.device(f.a)
	x := f.seed("candidate-x", false, d.Enabled, true)
	y := f.seed("candidate-y", false, d.Enabled, true)
	user := f.role("建立接替账号", access.UserCreate, access.UserRead)
	controls := f.role("交接权限", access.RoleRead, access.GrantRead, access.GrantCreate, access.GrantUpdate, access.GrantRevoke, access.GrantManageProtected)
	assert := func(want ...string) {
		t.Helper()
		_, n, err := f.service.Status(ctx)
		check(t, err)
		if n != int64(len(want)) {
			t.Fatalf("qualified count %d, expected %d", n, len(want))
		}
		check(t, f.store.View(ctx, func(tx out.Tx) error {
			for _, id := range []string{f.a.ID, x.ID, y.ID} {
				ok, err := tx.Maintainer(id)
				if err != nil {
					return err
				}
				if ok != slices.Contains(want, id) {
					t.Fatalf("unexpected maintenance qualification for %s", id)
				}
			}
			return nil
		}))
	}
	f.commit(grantTo(user, x.ID, usersBy(access.UserRead, access.AllUsers)))
	f.commit(grantTo(controls, y.ID))
	assert(f.a.ID) // Different people cannot pool permissions.
	until := time.Now().UTC().Add(time.Hour).Truncate(time.Second)
	temp := grantTo(user, y.ID, usersBy(access.UserRead, access.AllAccounts))
	temp.Draft.ValidUntil = &until
	f.commit(temp)
	assert(f.a.ID) // The recipient has all actions, but only temporarily.
	f.commit(grantTo(controls, x.ID))
	assert(f.a.ID) // A permanent restricted directory still does not suffice.
	full := f.commit(grantTo(user, x.ID, usersBy(access.UserRead, access.AllAccounts))).Grant
	assert(f.a.ID, x.ID)
	// Remove one necessary source of the first account. Only the recipient with
	// a complete set of permanent grants can now keep the system maintainable.
	var source string
	check(t, owner.Raw(`SELECT g.id FROM grants g JOIN role_permissions rp ON rp.role_id=g.role_id
  JOIN permissions p ON p.id=rp.permission_id WHERE g.user_id=? AND p.code=? AND rp.retired_at IS NULL LIMIT 1`, f.a.ID, access.GrantRevoke).Row().Scan(&source))
	f.admin = f.device(y)
	f.commit(in.Request{ID: source, Operation: "RevokeGrant", ExpectedVersion: 1})
	assert(x.ID)
	replacement := grantTo(user, x.ID, usersBy(access.UserRead, access.CreatedUsers))
	for _, q := range []in.Request{
		{ID: full.ID, Operation: "RevokeGrant", ExpectedVersion: 1},
		{ID: full.ID, Operation: "ReplaceGrant", ExpectedVersion: 1, Validity: &d.Validity{ValidUntil: &until}},
		{ID: full.ID, Operation: "ReplaceGrant", ExpectedVersion: 1, Draft: replacement.Draft},
	} {
		revision := f.revision()
		ticket := f.confirm(q)
		f.manage(f.admin, q.Operation, ticket, "LAST_MAINTAINER")
		assert(x.ID)
		f.expectCount(revision, "SELECT revision FROM authorization_state")
		f.expectCount(1, "SELECT version FROM grants WHERE id=? AND status='ACTIVE' AND valid_until IS NULL", full.ID)
	}
}
