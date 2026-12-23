//go:build integration

package integration

import (
	"slices"
	"testing"

	"stone-links/server/internal/access"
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
	handover := f.commit(grantTo(*role, user.ID, current.Bindings...)).Grant
	second := f.auth(member, "CreateGrant", "")
	check(t, f.revokeAs(next(second), old))
	_, err = f.service.Authenticate(ctx, next(f.admin), "CreateGrant", "")
	expect(t, err, "FORBIDDEN")
	f.auth(f.admin, in.GetMe, "")
	expect(t, f.revokeAs(next(second), handover.ID), "SELF_OPERATION_FORBIDDEN")
	f.expectCount(1, "select count(*) from grants where id=? and status='REVOKED' and revoked_by=?", old, user.ID)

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
