//go:build integration

package integration

import (
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"stone-links/server/internal/modules/identity/domain"
	in "stone-links/server/internal/modules/identity/port/inbound"
)

func TestU01U02U03U05Users(t *testing.T) {
	f := newFixture(t)
	f.bootstrap()
	for _, role := range []string{domain.Member, domain.Admin} {
		name := "member"
		if role == domain.Admin {
			name = "other-admin"
		}
		u, token := f.create("  "+strings.ToUpper(name)+"  ", role)
		if u.Username != name || u.Role != role || u.Status != domain.Enabled || u.PasswordSet || u.Email != "" || u.Phone != "" || len(token) != 43 {
			t.Fatal("wrong create state")
		}
		f.versions(u.ID, 1, 1)
		f.expectCount(1, "SELECT count(*) FROM users WHERE id=? AND created_by=?", u.ID, f.a.ID)
		f.expectCount(1, `SELECT count(*) FROM password_tokens WHERE user_id=? AND auth_version=1
            AND consumed_at IS NULL AND revoked_at IS NULL AND expires_at-issued_at=interval '30 minutes'`, u.ID)
		_, err := f.service.Login(ctx, meta(), name, initialPassword)
		expect(t, err, "INVALID_CREDENTIALS")
		expect(t, f.service.SetPassword(ctx, meta(), token, "weak"), "PASSWORD_POLICY")
		f.versions(u.ID, 1, 1)
		check(t, f.service.SetPassword(ctx, meta(), token, initialPassword))
		f.versions(u.ID, 2, 2)
		expect(t, f.service.SetPassword(ctx, meta(), token, initialPassword), "INVALID_PASSWORD_TOKEN")
		expect(t, f.service.SetPassword(ctx, meta(), token, "weak"), "INVALID_PASSWORD_TOKEN")
		f.expectCount(1, "SELECT count(*) FROM password_tokens WHERE user_id=? AND consumed_at IS NOT NULL", u.ID)
		f.login(name, initialPassword)
		_, err = f.service.DisableUser(ctx, next(f.admin), u.ID, 2)
		check(t, err)
		_, grant, err := f.createWithIdentity(next(f.admin), in.Create{Username: strings.ToUpper(name), DisplayName: "重复", Role: role})
		expect(t, err, "USERNAME_TAKEN")
		if grant.Token != "" {
			t.Fatal("duplicate issued token")
		}
		f.expectCount(1, "SELECT count(*) FROM password_tokens WHERE user_id=?", u.ID)
	}
	for _, v := range []struct{ name, display, want string }{
		{"xx", "甲", "INVALID_ARGUMENT"}, {"a-b", "甲", ""}, {"a.b_c", strings.Repeat("李", 64), ""},
		{strings.Repeat("b", 32), "乙", ""}, {strings.Repeat("c", 33), "丙", "INVALID_ARGUMENT"},
		{"1xx", "甲", "INVALID_ARGUMENT"}, {"中文名字", "甲", "INVALID_ARGUMENT"}, {" a b ", "甲", "INVALID_ARGUMENT"},
		{"    ", "甲", "INVALID_ARGUMENT"}, {"empty", "", "INVALID_ARGUMENT"}, {"long", strings.Repeat("李", 65), "INVALID_ARGUMENT"},
		{"bad", "王\n", "INVALID_ARGUMENT"},
	} {
		_, _, err := f.service.CreateUser(ctx, next(f.admin), in.Create{Username: v.name, DisplayName: v.display, Role: domain.Member})
		expect(t, err, v.want)
	}
}

func TestU04GrantBoundaries(t *testing.T) {
	for _, seconds := range []int{1799, 1800, 1801} {
		f := d1(t)
		f.exec(`UPDATE password_tokens SET issued_at=clock_timestamp()-make_interval(secs=>?),
            expires_at=clock_timestamp()+make_interval(secs=>?)`, seconds, 1800-seconds)
		err := f.service.SetPassword(ctx, meta(), f.grant, initialPassword)
		if seconds == 1799 {
			check(t, err)
		} else {
			expect(t, err, "INVALID_PASSWORD_TOKEN")
		}
	}
	f := d1(t)
	f.exec("UPDATE password_tokens SET auth_version=9")
	expect(t, f.service.SetPassword(ctx, meta(), f.grant, initialPassword), "INVALID_PASSWORD_TOKEN")
	expect(t, f.service.SetPassword(ctx, meta(), random(), initialPassword), "INVALID_PASSWORD_TOKEN")
	f.versions(f.p.ID, 1, 1)

	// Lock the credential itself until the DB clock crosses expiry. Sampling
	// pg_stat_activity proves the request began before expiry and blocked.
	f = d1(t)
	blocker := owner.Begin()
	defer blocker.Rollback()
	check(t, blocker.Exec("UPDATE password_tokens SET expires_at=clock_timestamp()+interval '0.5 seconds'").Error)
	done := async(func() error { return f.service.SetPassword(ctx, meta(), f.grant, initialPassword) })
	waitUntil(t, func() bool { return len(lockWaiters(t)) == 1 })
	var startedBefore int
	check(t, blocker.Raw(`SELECT count(*) FROM pg_stat_activity,password_tokens
        WHERE application_name='identity-test' AND wait_event_type='Lock' AND xact_start < expires_at`).Row().Scan(&startedBefore))
	if startedBefore != 1 {
		t.Fatal("credential check did not overlap expiry")
	}
	check(t, blocker.Exec("SELECT pg_sleep(greatest(0,extract(epoch FROM expires_at-clock_timestamp())+0.5)) FROM password_tokens").Error)
	check(t, blocker.Commit().Error)
	expect(t, <-done, "INVALID_PASSWORD_TOKEN")
	f.versions(f.p.ID, 1, 1)
	f.expectCount(0, "SELECT count(*) FROM password_tokens WHERE consumed_at IS NOT NULL")
}

func TestU06U07U08ProfileAndC06C08(t *testing.T) {
	f := d1(t)
	host := strings.Repeat("b", 63) + "." + strings.Repeat("c", 63) + "." + strings.Repeat("d", 61)
	longest := strings.Repeat("a", 64) + "@" + host
	if len(longest) != 254 {
		t.Fatal("invalid fixture")
	}
	current := f.u
	for _, v := range []struct{ email, phone, want string }{
		{longest, "0000000", ""}, {longest + "d", "", "INVALID_ARGUMENT"},
		{strings.Repeat("a", 65) + "@a.b", "", "INVALID_ARGUMENT"},
		{"test..test@domain.test", "", "INVALID_ARGUMENT"}, {"x@-domain.test", "", "INVALID_ARGUMENT"},
		{"Person@EXAMPLE.Test", "+012345678901234", ""},
		{"", "012345", "INVALID_ARGUMENT"}, {"", "0123456789012345", "INVALID_ARGUMENT"},
		{"", "", ""},
	} {
		u, err := f.service.UpdateUser(ctx, next(f.admin), current.ID, current.Version, in.Update{Email: &v.email, Phone: &v.phone})
		expect(t, err, v.want)
		if err == nil {
			current = u
			if u.Email != strings.Replace(v.email, "EXAMPLE.Test", "example.test", 1) || u.Phone != v.phone {
				t.Fatal("contact normalization")
			}
		}
		f.versions(current.ID, current.Version, 1)
	}
	for _, u := range []in.User{f.a, current, f.d, f.p} {
		updated, err := f.service.UpdateUser(ctx, next(f.admin), u.ID, u.Version, in.Update{DisplayName: ptr("新名"), Phone: ptr("0123456")})
		check(t, err)
		f.versions(u.ID, u.Version+1, 1)
		if updated.Username != u.Username || updated.Email != u.Email {
			t.Fatal("omitted field overwritten")
		}
		for _, patch := range []in.Update{{}, {DisplayName: ptr(" 新名 ")}, {DisplayName: ptr(" ")}} {
			_, err = f.service.UpdateUser(ctx, next(f.admin), u.ID, updated.Version, patch)
			expect(t, err, "INVALID_ARGUMENT")
		}
		_, err = f.service.UpdateUser(ctx, next(f.admin), u.ID, u.Version, in.Update{Phone: ptr("")})
		expect(t, err, "VERSION_CONFLICT")
		f.versions(u.ID, u.Version+1, 1)
	}
	f.auth(f.member, in.GetMe, "")
	f.exec("UPDATE users SET version=9007199254740993 WHERE id=?", current.ID)
	u, err := f.service.UpdateUser(ctx, next(f.admin), current.ID, 9007199254740993, in.Update{Email: ptr("a@b.c")})
	check(t, err)
	f.versions(u.ID, 9007199254740994, 1)
	for _, v := range [][2]int64{{math.MaxInt64, 1}, {1, math.MaxInt64}} {
		f.exec("UPDATE users SET version=?,auth_version=? WHERE id=?", v[0], v[1], u.ID)
		_, err = f.service.DisableUser(ctx, next(f.admin), u.ID, v[0])
		expect(t, err, "VERSION_EXHAUSTED")
		f.versions(u.ID, v[0], v[1])
	}
}

func TestU09U10U11StatusAndRoles(t *testing.T) {
	f := d1(t)
	_, err := f.service.DisableUser(ctx, next(f.admin), f.u.ID, 1)
	check(t, err)
	f.versions(f.u.ID, 2, 2)
	f.invalid(f.member)
	_, err = f.service.Login(ctx, meta(), f.u.Username, initialPassword)
	expect(t, err, "INVALID_CREDENTIALS")
	_, err = f.enable(next(f.admin), f.u.ID, 2)
	check(t, err)
	f.versions(f.u.ID, 3, 2)
	f.invalid(f.member)
	f.member = f.login(f.u.Username, initialPassword)
	for i, role := range []string{domain.Admin, domain.Member} {
		_, err = f.setAdmin(next(f.admin), f.u.ID, int64(i+3), role)
		check(t, err)
		f.versions(f.u.ID, int64(i+4), int64(i+3))
		f.invalid(f.member)
		f.member = f.login(f.u.Username, initialPassword)
		if f.member.Principal.User.Role != role {
			t.Fatal("wrong role")
		}
		_, err = f.service.Authenticate(ctx, f.member, in.ListUsers, "")
		if i == 0 {
			check(t, err)
		} else {
			expect(t, err, "FORBIDDEN")
		}
	}
	_, err = f.service.DisableUser(ctx, next(f.admin), f.p.ID, 1)
	check(t, err)
	expect(t, f.service.SetPassword(ctx, meta(), f.grant, initialPassword), "INVALID_PASSWORD_TOKEN")
	_, err = f.enable(next(f.admin), f.p.ID, 2)
	check(t, err)
	f.versions(f.p.ID, 3, 2)
	expect(t, f.service.SetPassword(ctx, meta(), f.grant, initialPassword), "INVALID_PASSWORD_TOKEN")
	_, g, err := f.service.ResetPassword(ctx, next(f.admin), f.p.ID, 3)
	check(t, err)
	check(t, f.service.SetPassword(ctx, meta(), g.Token, initialPassword))
	f.versions(f.p.ID, 5, 4)
}

func TestU12S01S02S03S11Authorization(t *testing.T) {
	f := d1(t)
	for _, target := range []string{f.a.ID, f.d.ID, f.u.ID, uuid.NewString()} {
		for _, action := range []string{in.GetUser, in.ListUsers, in.CreateUser, in.UpdateUser, in.ResetPassword, in.SetPlatformAdmin, in.EnableUser, in.DisableUser, in.RevokeUserSessions, "Unregistered"} {
			for _, m := range []in.Meta{meta(), {SID: random()}} {
				_, err := f.service.Authenticate(ctx, m, action, target)
				expect(t, err, "SESSION_INVALID")
			}
			_, err := f.service.Authenticate(ctx, next(f.member), action, target)
			expect(t, err, "FORBIDDEN")
			if action == "Unregistered" {
				_, err = f.service.Authenticate(ctx, next(f.admin), action, target)
				expect(t, err, "FORBIDDEN")
			}
		}
	}
	for _, action := range []string{in.ResetPassword, in.SetPlatformAdmin, in.EnableUser, in.DisableUser} {
		_, err := f.service.Authenticate(ctx, next(f.admin), action, f.a.ID)
		expect(t, err, "SELF_OPERATION_FORBIDDEN")
	}
	_, err := f.enable(next(f.admin), f.u.ID, 1)
	expect(t, err, "INVALID_USER_STATE")
	_, err = f.service.DisableUser(ctx, next(f.admin), f.d.ID, 1)
	expect(t, err, "INVALID_USER_STATE")
	_, err = f.service.DisableUser(ctx, next(f.admin), f.d.ID, 2)
	expect(t, err, "VERSION_CONFLICT")
	_, err = f.setAdmin(next(f.admin), f.u.ID, 1, domain.Member)
	expect(t, err, "INVALID_USER_STATE")
	for _, u := range []in.User{f.p, f.h, f.d, f.n} {
		_, err = f.setAdmin(next(f.admin), u.ID, 1, domain.Admin)
		expect(t, err, "INVALID_USER_STATE")
		_, err = f.service.RevokeUserSessions(ctx, next(f.admin), u.ID, 1)
		expect(t, err, "INVALID_USER_STATE")
		if u.Status == domain.Disabled {
			_, _, err = f.service.ResetPassword(ctx, next(f.admin), u.ID, 1)
			expect(t, err, "INVALID_USER_STATE")
		}
		f.versions(u.ID, 1, 1)
	}
	expect(t, domain.ProtectAdmins(0), "LAST_ADMIN")
	f.expectCount(0, "SELECT count(*) FROM users WHERE version<>1 OR auth_version<>1")
}

func TestU13U14U15U16ResetAndRevocation(t *testing.T) {
	f := d1(t)
	other := f.device(f.u)
	_, grant, err := f.service.ResetPassword(ctx, next(f.admin), f.u.ID, 1)
	check(t, err)
	f.versions(f.u.ID, 2, 2)
	if f.state(f.u.ID).PasswordHash != "" {
		t.Fatal("hash retained")
	}
	f.invalid(f.member)
	f.invalid(other)
	_, err = f.service.Login(ctx, meta(), f.u.Username, initialPassword)
	expect(t, err, "INVALID_CREDENTIALS")
	replacement := random()
	check(t, f.service.SetPassword(ctx, meta(), grant.Token, replacement))
	f.versions(f.u.ID, 3, 3)
	f.member = f.login(f.u.Username, replacement)
	other = f.login(f.u.Username, replacement)
	previous := f.grant
	for v := int64(1); v <= 2; v++ {
		_, g, err := f.service.ResetPassword(ctx, next(f.admin), f.p.ID, v)
		check(t, err)
		expect(t, f.service.SetPassword(ctx, meta(), previous, initialPassword), "INVALID_PASSWORD_TOKEN")
		previous = g.Token
		f.versions(f.p.ID, v+1, v+1)
	}
	check(t, f.service.SetPassword(ctx, meta(), previous, initialPassword))
	_, _, err = f.service.ResetPassword(ctx, next(f.admin), f.p.ID, 2)
	expect(t, err, "VERSION_CONFLICT")
	f.expectCount(3, "SELECT count(*) FROM password_tokens WHERE user_id=?", f.p.ID)
	for v := int64(3); v <= 4; v++ {
		_, err = f.service.RevokeUserSessions(ctx, next(f.admin), f.u.ID, v)
		check(t, err)
		f.invalid(f.member)
		f.invalid(other)
		f.versions(f.u.ID, v+1, v+1)
	}
	f.member = f.login(f.u.Username, replacement)
	adminOther := f.device(f.a)
	_, err = f.service.RevokeUserSessions(ctx, f.auth(f.admin, in.RevokeUserSessions, f.a.ID), f.a.ID, 1)
	check(t, err)
	f.versions(f.a.ID, 2, 2)
	f.invalid(f.admin)
	f.invalid(adminOther)
	f.auth(f.member, in.GetMe, "")
	f.login(f.a.Username, initialPassword)
	f.expectCount(3, "SELECT count(*) FROM audit_logs WHERE action='RevokeUserSessions' AND result='SUCCESS'")
}

func TestU02InvisibleDisplayNames(t *testing.T) {
	f := d1(t)
	original := f.state(f.u.ID)
	successes := f.count("SELECT count(*) FROM audit_logs WHERE result='SUCCESS'")
	invalid := []string{"\u034f", "\ufe0f", "\u0301", "\u115f", "\u1160", "\u3164", "\uffa0", "\u2800", "\u034f \ufe0f"}
	for _, name := range invalid {
		created, g, err := f.service.CreateUser(ctx, next(f.admin), in.Create{Username: "visible", DisplayName: name, Role: domain.Member})
		expect(t, err, "INVALID_ARGUMENT")
		if created.ID != "" || g.Token != "" {
			t.Fatal("rejected name returned a user or credential")
		}
		_, err = f.service.UpdateUser(ctx, next(f.admin), f.u.ID, 1, in.Update{DisplayName: &name, Phone: ptr("0123456")})
		expect(t, err, "INVALID_ARGUMENT")
	}
	f.expectCount(0, "SELECT count(*) FROM users WHERE username='visible'")
	f.expectCount(1, "SELECT count(*) FROM password_tokens")
	f.expectCount(successes, "SELECT count(*) FROM audit_logs WHERE result='SUCCESS'")
	f.expectCount(int64(2*len(invalid)), "SELECT count(*) FROM audit_logs WHERE result='FAILURE' AND reason='INVALID_ARGUMENT'")
	f.versions(f.u.ID, 1, 1)
	if got := f.state(f.u.ID); got.DisplayName != original.DisplayName || got.Phone != original.Phone || !got.UpdatedAt.Equal(original.UpdatedAt) {
		t.Fatal("invalid name changed profile")
	}
	f.auth(f.member, in.GetMe, "")
	created, g, err := f.service.CreateUser(ctx, next(f.admin), in.Create{Username: "visible", DisplayName: "e\u0301", Role: domain.Member})
	check(t, err)
	if created.DisplayName != "e\u0301" || g.Token == "" {
		t.Fatal("valid combining sequence rejected")
	}
	updated, err := f.service.UpdateUser(ctx, next(f.admin), f.u.ID, 1, in.Update{DisplayName: ptr("✈\ufe0f")})
	check(t, err)
	if updated.DisplayName != "✈\ufe0f" {
		t.Fatal("valid variation selector discarded")
	}
	f.versions(created.ID, 1, 1)
	f.versions(f.u.ID, 2, 1)
	f.expectCount(successes+2, "SELECT count(*) FROM audit_logs WHERE result='SUCCESS'")
	t.Logf("R08/R09 invalid pairs=%d no writes, valid combining characters retained", len(invalid))
}

func TestUS07R10ProjectedIdentity(t *testing.T) {
	f := d1(t)
	for _, u := range []in.User{f.u, f.b} {
		disabled, e := f.service.DisableUser(ctx, next(f.admin), u.ID, 1)
		check(t, e)
		p, e := f.service.Manage(ctx, next(f.admin), "PreviewChange", in.Request{Operation: in.EnableUser, ID: u.ID, ExpectedVersion: disabled.Version})
		check(t, e)
		if p.Preview == nil || !slices.Contains(p.Preview.Added, "identity.self.read") || slices.Contains(p.Preview.Added, "identity.user.manage_admin") != (u.Role == domain.Admin) {
			t.Fatal("prospective privileges are incorrect")
		}
		f.versions(u.ID, 2, 2)
		m := next(f.admin)
		m.PreviewToken = p.Preview.PreviewToken
		enabled, e := f.service.EnableUser(ctx, m, u.ID, disabled.Version)
		check(t, e)
		if enabled.Role != u.Role || enabled.Status != domain.Enabled {
			t.Fatal("identity changed on enable")
		}
		f.versions(u.ID, 3, 2)
	}
}
