//go:build integration

package integration

import (
	"slices"
	"testing"

	"stone-links/server/internal/modules/identity/domain"
	in "stone-links/server/internal/modules/identity/port/inbound"
)

func TestBootstrapAdminFollowsProtectedGrant(t *testing.T) {
	f := newFixture(t)
	first, err := f.service.BootstrapAdmin(ctx, meta(), "ops.east", "首位管理员", initialPassword)
	check(t, err)
	f.admin = f.login(first.Username, initialPassword)
	f.expectCount(1, `SELECT count(*) FROM grants g JOIN roles r ON r.id=g.role_id
		WHERE g.user_id=? AND g.kind='ADMIN' AND g.status='ACTIVE' AND g.valid_until IS NULL
		AND r.type='BUILTIN' AND r.code='identity.admin'`, first.ID)
	f.expectCount(1, `SELECT count(*) FROM audit_logs WHERE target_id=? AND action='BootstrapAdmin'
		AND result='SUCCESS' AND source='CLI' AND category='AUTHORIZATION'`, first.ID)

	// The literal username "admin" has only member capabilities until promoted.
	user, token := f.create("admin", domain.Member)
	check(t, f.service.SetPassword(ctx, meta(), token, initialPassword))
	member := f.login(user.Username, initialPassword)
	if member.Principal.User.Role != domain.Member || slices.Contains(member.Principal.Permissions, "identity.user.manage_admin") {
		t.Fatal("username granted administrative access")
	}
	_, err = f.service.Authenticate(ctx, next(member), in.SetPlatformAdmin, first.ID)
	expect(t, err, "FORBIDDEN")

	promoted, err := f.setAdmin(next(f.admin), user.ID, member.Principal.User.Version, domain.Admin)
	check(t, err)
	f.invalid(member)
	second := f.login(user.Username, initialPassword)
	if !slices.Equal(second.Principal.User.Roles, f.admin.Principal.User.Roles) ||
		!slices.Equal(second.Principal.Permissions, f.admin.Principal.Permissions) {
		t.Fatal("bootstrap and promoted administrators have different roles or permissions")
	}

	_, err = f.setAdmin(next(second), first.ID, first.Version, domain.Member)
	check(t, err)
	f.invalid(f.admin)
	demoted := f.login(first.Username, initialPassword)
	if demoted.Principal.User.Role != domain.Member || !slices.Equal(demoted.Principal.Permissions, member.Principal.Permissions) {
		t.Fatal("bootstrap account retained privileges after grant revocation")
	}
	_, err = f.service.Authenticate(ctx, next(demoted), in.SetPlatformAdmin, promoted.ID)
	expect(t, err, "FORBIDDEN")
	_, err = f.setAdmin(next(second), promoted.ID, promoted.Version, domain.Member)
	expect(t, err, "SELF_OPERATION_FORBIDDEN")
	f.expectCount(1, "SELECT count(*) FROM grants WHERE user_id=? AND kind='ADMIN' AND status='REVOKED' AND revoked_by=?", first.ID, promoted.ID)
	f.expectCount(1, "SELECT count(*) FROM grants WHERE user_id=? AND kind='ADMIN' AND status='ACTIVE'", promoted.ID)
}

func TestBootstrapAdminAtomicRetry(t *testing.T) {
	for _, fault := range []struct{ table, condition string }{
		{"grants", "WHEN (NEW.kind='ADMIN')"},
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
			f.expectCount(1, "SELECT count(*) FROM grants WHERE kind='ADMIN' AND status='ACTIVE'")
			f.expectCount(1, "SELECT count(*) FROM audit_logs WHERE action='BootstrapAdmin' AND result='SUCCESS'")
			f.expectCount(2, "SELECT revision FROM authorization_state WHERE id=1")
		})
	}
}
