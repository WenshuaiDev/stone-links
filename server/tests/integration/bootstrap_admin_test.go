//go:build integration

package integration

import (
	"slices"
	"testing"
	"time"

	"stone-links/server/internal/access"
	"stone-links/server/internal/modules/identity"
	d "stone-links/server/internal/modules/identity/domain"
	in "stone-links/server/internal/modules/identity/port/inbound"
)

func TestBootstrapAdminFollowsProtectedGrant(t *testing.T) {
	f := newFixture(t)
	first, err := f.service.BootstrapAdmin(ctx, meta(), "ops.east", "首位管理员", initialPassword)
	check(t, err)
	f.admin = f.login(first.Username, initialPassword)
	initial := initialCatalog(t)
	f.expectCount(int64(len(initial.First)), "SELECT count(*) FROM grants WHERE user_id=? AND status='ACTIVE' AND valid_until IS NULL", first.ID)
	f.expectCount(1, `SELECT count(*) FROM audit_logs WHERE target_id=? AND action='BootstrapAdmin'
		AND result='SUCCESS' AND source='CLI' AND category='AUTHORIZATION'`, first.ID)

	user, token := f.create("admin")
	check(t, f.service.SetPassword(ctx, meta(), token, initialPassword))
	member := f.login(user.Username, initialPassword)
	if slices.Contains(member.Principal.Permissions, access.GrantCreate) {
		t.Fatal("username created permission")
	}
	old := f.grantOf(first.ID, access.GrantCreate)
	current := f.manage(f.admin, "GetGrant", in.Request{ID: old}, "").Grant
	role := f.manage(f.admin, "GetRole", in.Request{ID: current.Role.ID}, "").Role
	if !role.SystemManaged || !current.Role.SystemManaged || role.Code != access.SuperRole || len(role.AllowedActions)+len(current.AllowedActions) != 0 {
		t.Fatal("installation owner must have a read-only, managed role and grant")
	}
	f.manage(f.admin, "GetRolePermissions", in.Request{Intent: "INTENT_CREATE", ID: role.ID}, "TARGET_NOT_FOUND")
	f.manage(f.admin, "CopyRole", in.Request{ID: role.ID, ExpectedVersion: role.Version, Name: ptr("不可复制")}, "PROTECTED_OPERATION")
	request := grantTo(*role, user.ID, current.Bindings...)
	f.manage(f.admin, "PreviewChange", request, "PROTECTED_OPERATION")
	request.Operation, request.Subjects, request.Subject = "BatchCreateGrants", []in.Subject{request.Subject}, in.Subject{}
	f.manage(f.admin, "PreviewChange", request, "PROTECTED_OPERATION")
	delegate := f.seed("delegate", true, d.Enabled, true)
	second := f.device(delegate)
	expect(t, f.revokeAs(next(second), old), "PROTECTED_OPERATION")
	f.manage(second, "PreviewChange", in.Request{Operation: "BatchRevokeGrants", Items: []in.GrantVersion{{ID: old, ExpectedVersion: 1}}, Reason: "禁止批量撤销"}, "PROTECTED_OPERATION")
	f.manage(second, "PreviewChange", in.Request{Operation: "SuspendGrant", ID: old, ExpectedVersion: 1, Reason: "禁止暂停"}, "PROTECTED_OPERATION")
	until := time.Now().Add(time.Hour).UTC().Truncate(time.Microsecond)
	f.manage(second, "PreviewChange", in.Request{Operation: "ReplaceGrant", ID: old, ExpectedVersion: 1, Validity: &d.Validity{ValidUntil: &until}, Reason: "不得修改托管效期"}, "PROTECTED_OPERATION")
	for _, code := range []string{access.UserDisable, access.UserResetPassword} {
		q := in.Request{Subject: d.UserSubject(delegate.ID), PermissionCode: code, TargetRef: &d.TargetRef{Domain: access.UserDomain, ID: first.ID}}
		if r := f.manage(f.admin, "InspectAccess", q, ""); r.Inspection.Decision != "INSPECTION_DECISION_DENY" {
			t.Fatal("simulated operation bypassed managed account protection", code)
		}
	}
	target, err := f.service.GetUser(ctx, next(second), first.ID)
	check(t, err)
	if slices.Contains(target.AllowedActions, access.UserDisable) || slices.Contains(target.AllowedActions, access.UserResetPassword) {
		t.Fatal("managed account exposes unavailable actions")
	}
	_, err = f.service.DisableUser(ctx, next(second), first.ID, 1)
	expect(t, err, "PROTECTED_OPERATION")
	_, _, err = f.service.ResetPassword(ctx, next(second), first.ID, 1)
	expect(t, err, "PROTECTED_OPERATION")
	f.auth(f.admin, "CreateGrant", "")

	// Delegated platform administration remains assignable and revocable.
	standard := f.grantOf(delegate.ID, access.GrantCreate)
	binding := f.manage(f.admin, "GetGrant", in.Request{ID: standard}, "").Grant
	platform := f.manage(f.admin, "GetRole", in.Request{ID: binding.Role.ID}, "").Role
	handover := f.commit(grantTo(*platform, user.ID, binding.Bindings...)).Grant
	receiver := f.auth(member, "CreateGrant", "")
	check(t, f.revokeAs(next(receiver), standard))
	_, err = f.service.Authenticate(ctx, next(second), "CreateGrant", "")
	expect(t, err, "FORBIDDEN")
	f.auth(second, in.GetMe, "")
	expect(t, f.revokeAs(next(receiver), handover.ID), "SELF_OPERATION_FORBIDDEN")
	f.expectCount(1, "select count(*) from grants where id=? and status='REVOKED' and revoked_by=?", standard, user.ID)
}

func TestBootstrapAdminAtomicRetry(t *testing.T) {
	for _, fault := range []struct{ table, condition string }{
		{"grants", "WHEN (NEW.status='ACTIVE')"},
		{"audit_logs", "WHEN (NEW.result='SUCCESS')"},
	} {
		t.Run(fault.table, func(t *testing.T) {
			f := newFixture(t)
			restore := f.reject(fault.table, fault.condition)
			u, err := f.service.BootstrapAdmin(ctx, meta(), "ops.first", "运维", initialPassword)
			restore()
			expect(t, err, "DEPENDENCY_UNAVAILABLE")
			if u.ID != "" {
				t.Fatal("returned an uncommitted account")
			}
			f.expectCount(0, "SELECT count(*) FROM users")
			f.expectCount(0, "SELECT count(*) FROM grants")
			f.expectCount(0, "SELECT count(*) FROM audit_logs WHERE result='SUCCESS'")
			f.expectCount(1, "SELECT revision FROM authorization_state WHERE id=1")

			_, err = f.service.BootstrapAdmin(ctx, meta(), "ops.first", "运维", initialPassword)
			check(t, err)
			f.expectCount(1, "SELECT count(*) FROM users")
			f.expectCount(int64(len(initialCatalog(t).First)), "SELECT count(*) FROM grants WHERE status='ACTIVE'")
			f.expectCount(1, "SELECT count(*) FROM audit_logs WHERE action='BootstrapAdmin' AND result='SUCCESS'")
			f.expectCount(2, "SELECT revision FROM authorization_state WHERE id=1")
		})
	}
}

func TestManagedBindingStorageInvariant(t *testing.T) {
	f := newFixture(t)
	f.bootstrap()
	member := f.seed("replacement", false, d.Enabled, true)
	// An insert cannot bypass uniqueness by omitting the system flag.
	if err := f.maintenance.Exec(`INSERT INTO grants(subject_kind,issuer,subject_id,user_id,role_id,accepted_role_version,status,remark)
	 SELECT 'USER','identity',?, ?,id,version,'ACTIVE','duplicate' FROM roles WHERE system_managed`, member.ID, member.ID).Error; err == nil {
		t.Fatal("second owner committed")
	}
	f.expectCount(1, "SELECT count(*) FROM grants WHERE system_managed AND status='ACTIVE'")
	// Closing the managed grant without a complete successor fails at commit.
	tx := f.maintenance.Begin()
	defer tx.Rollback()
	check(t, tx.Exec(`UPDATE grants SET status='REVOKED', version=version+1,revoked_at=clock_timestamp(),revoked_by=user_id
	 WHERE system_managed AND status='ACTIVE'`).Error)
	if tx.Commit().Error == nil {
		t.Fatal("revoked the only owner without handover")
	}
	f.expectCount(1, "SELECT count(*) FROM grants WHERE system_managed AND status='ACTIVE' AND user_id=?", f.a.ID)
	if !f.service.CatalogReady(ctx) {
		t.Fatal("failed handover damaged installed catalog")
	}
}

func TestDelegatedAdministratorsCannotReplaceMissingOwner(t *testing.T) {
	db, runtime, installer := newMigratedSchema(t)
	f := newFixtureIn(t, db, runtime)
	u := f.seed("existing", true, d.Enabled, true)
	if f.service.CatalogReady(ctx) || identity.SyncCatalog(ctx, installer, nil, nil, nil) == nil {
		t.Fatal("populated store without managed binding became ready")
	}
	f.expectCount(0, "SELECT count(*) FROM grants WHERE system_managed")
	f.expectCount(2, "SELECT count(*) FROM grants WHERE user_id=? AND status='ACTIVE'", u.ID)
}
