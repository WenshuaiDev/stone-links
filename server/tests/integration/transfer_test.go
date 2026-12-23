//go:build integration

package integration

import (
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"stone-links/server/internal/access"
	"stone-links/server/internal/modules/identity/domain"
	in "stone-links/server/internal/modules/identity/port/inbound"
)

func handoverFixture(t *testing.T) (*fixture, in.Handover) {
	t.Helper()
	f := newFixture(t)
	f.bootstrap()
	user, token := f.create("successor")
	check(t, f.service.SetPassword(ctx, meta(), token, initialPassword))
	f.b, f.second = user, f.login(user.Username, initialPassword)
	return f, in.Handover{Environment: f.config.Env, FromID: f.a.ID, ToID: user.ID, ConfirmID: user.ID, Reason: random()}
}

func TestTransferAdminRoundTrip(t *testing.T) {
	f, q := handoverFixture(t)
	read := f.role("交接保留的独立授权", access.RoleRead)
	extra := f.commit(grantTo(read, q.ToID)).Grant
	old := f.grantOf(q.FromID, access.GrantCreate)
	revision := f.count("SELECT revision FROM authorization_state")
	f.exec(`INSERT INTO password_tokens(user_id,digest,purpose,auth_version,issued_at,expires_at)
	SELECT id,sha256(id::text::bytea),'SET_PASSWORD',auth_version,now(),now()+interval '2 minutes' FROM users`)
	m := meta()
	check(t, f.service.TransferAdmin(ctx, m, q, initialPassword))
	f.expectCount(revision+1, "SELECT revision FROM authorization_state")
	f.expectCount(1, "SELECT count(*) FROM grants WHERE id=? AND status='REVOKED' AND revoked_by=?", old, q.FromID)
	f.expectCount(1, "SELECT count(*) FROM grants WHERE system_managed AND status='ACTIVE' AND valid_until IS NULL AND user_id=?", q.ToID)
	f.expectCount(2, "SELECT count(*) FROM password_tokens WHERE revoked_at IS NOT NULL")
	nextID := f.grantOf(q.ToID, access.GrantCreate)
	f.expectCount(1, `SELECT count(*) FROM audit_logs WHERE request_id=? AND action='TransferAdmin'
	    AND source='CLI' AND category='AUTHORIZATION' AND result='SUCCESS' AND actor_id=? AND target_id=?
	    AND revision_before=? AND revision_after=? AND grant_id=? AND change_summary->>'previousGrantId'=?
	    AND length(change_summary->>'reasonFingerprint')=64
	    AND strpos(change_summary::text||reason,?)=0 AND strpos(change_summary::text||reason,?)=0`,
		m.RequestID, q.FromID, q.ToID, revision, revision+1, nextID, old, q.Reason, initialPassword)
	f.versions(q.FromID, 2, 2)
	f.versions(q.ToID, 3, 3)
	f.invalid(f.admin)
	f.invalid(f.second)
	oldLogin := f.login(f.a.Username, initialPassword)
	newLogin := f.login(f.b.Username, initialPassword)
	if len(oldLogin.Principal.Permissions) != 4 || !slices.Contains(newLogin.Principal.Permissions, access.GrantCreate) {
		t.Fatal("incorrect post-handover permissions")
	}
	_, e := f.service.RecoverAdmin(ctx, meta(), q.Environment, q.FromID, q.FromID, "交接后原持有人恢复应拒绝", random())
	expect(t, e, "INVALID_USER_STATE")
	q.FromID, q.ToID, q.ConfirmID = q.ToID, q.FromID, q.FromID
	check(t, f.service.TransferAdmin(ctx, meta(), q, initialPassword))
	f.invalid(oldLogin)
	f.invalid(newLogin)
	f.expectCount(1, "SELECT count(*) FROM grants WHERE id=? AND status='ACTIVE' AND version=1", extra.ID)
	f.expectCount(2, "SELECT count(*) FROM grants WHERE system_managed AND status='REVOKED'")
	f.expectCount(1, "SELECT count(*) FROM grants WHERE system_managed AND status='ACTIVE'")
	if p := f.login(f.b.Username, initialPassword).Principal.Permissions; len(p) != 5 || !slices.Contains(p, access.RoleRead) {
		t.Fatal("ordinary grants lost or managed permissions retained")
	}
}

func TestTransferAdminRejectsInvalidRequests(t *testing.T) {
	f, q := handoverFixture(t)
	delegate := f.seed("delegate", true, domain.Enabled, true)
	disabled := f.seed("disabled", false, domain.Disabled, true)
	pending, _ := f.create("pending")
	revision := f.count("SELECT revision FROM authorization_state")
	try := func(input in.Handover, password, reason string) {
		t.Helper()
		m := meta()
		expect(t, f.service.TransferAdmin(ctx, m, input, password), reason)
		f.expectCount(1, "SELECT count(*) FROM audit_logs WHERE request_id=? AND action='TransferAdmin' AND source='CLI' AND result='FAILURE' AND reason=?", m.RequestID, reason)
	}
	for _, mutate := range []func(*in.Handover){
		func(h *in.Handover) { h.Environment = "other" },
		func(h *in.Handover) { h.ConfirmID = uuid.NewString() },
		func(h *in.Handover) { h.FromID = h.ToID },
		func(h *in.Handover) { h.Reason = " " },
		func(h *in.Handover) { h.Reason = strings.Repeat("交", 257) },
	} {
		input := q
		mutate(&input)
		try(input, initialPassword, "INVALID_ARGUMENT")
	}
	for _, id := range []string{disabled.ID, pending.ID} {
		input := q
		input.ToID, input.ConfirmID = id, id
		try(input, initialPassword, "INVALID_USER_STATE")
	}
	wrongHolder := q
	wrongHolder.FromID = delegate.ID
	try(wrongHolder, initialPassword, "FORBIDDEN")
	for range f.config.FailureLimit {
		try(q, random(), "CURRENT_PASSWORD_INVALID")
	}
	try(q, initialPassword, "RATE_LIMITED")
	f.expectCount(revision, "SELECT revision FROM authorization_state")
	f.expectCount(1, "SELECT count(*) FROM grants WHERE system_managed AND user_id=? AND status='ACTIVE'", q.FromID)
	f.auth(f.admin, in.GetMe, "")
	f.auth(f.second, in.GetMe, "")
}

func TestTransferAdminRollback(t *testing.T) {
	for _, failure := range []struct{ table, when string }{
		{"grants", "WHEN (NEW.status='ACTIVE')"},
		{"users", ""},
		{"audit_logs", "WHEN (NEW.result='SUCCESS')"},
	} {
		t.Run(failure.table, func(t *testing.T) {
			f, q := handoverFixture(t)
			revision := f.count("SELECT revision FROM authorization_state")
			restore := f.reject(failure.table, failure.when)
			defer restore()
			expect(t, f.service.TransferAdmin(ctx, meta(), q, initialPassword), "DEPENDENCY_UNAVAILABLE")
			f.expectCount(revision, "SELECT revision FROM authorization_state")
			f.expectCount(1, "SELECT count(*) FROM grants WHERE system_managed")
			f.expectCount(1, "SELECT count(*) FROM grants WHERE system_managed AND user_id=? AND status='ACTIVE'", q.FromID)
			f.expectCount(1, "SELECT count(*) FROM audit_logs WHERE action='TransferAdmin' AND result='FAILURE'")
			f.expectCount(0, "SELECT count(*) FROM audit_logs WHERE action='TransferAdmin' AND result='SUCCESS'")
			f.versions(q.FromID, 1, 1)
			f.versions(q.ToID, 2, 2)
			f.auth(f.admin, in.GetMe, "")
			f.auth(f.second, in.GetMe, "")
		})
	}
}

func TestTransferAdminRechecksAfterLock(t *testing.T) {
	for _, op := range []string{"competing-transfer", "reset-recipient", "recover-holder"} {
		t.Run(op, func(t *testing.T) {
			f, q := handoverFixture(t)
			other := f.seed("another", false, domain.Enabled, true)
			first := func() error {
				switch op {
				case "reset-recipient":
					_, _, err := f.service.ResetPassword(ctx, next(f.admin), q.ToID, 2)
					return err
				case "recover-holder":
					_, err := f.service.RecoverAdmin(ctx, meta(), q.Environment, q.FromID, q.FromID, "受控恢复测试", random())
					return err
				default:
					otherQ := q
					otherQ.ToID, otherQ.ConfirmID = other.ID, other.ID
					return f.service.TransferAdmin(ctx, meta(), otherQ, initialPassword)
				}
			}
			ordered(t, first, func() error { return f.service.TransferAdmin(ctx, meta(), q, initialPassword) }, "INVALID_USER_STATE")
			f.expectCount(1, "SELECT count(*) FROM grants WHERE system_managed AND status='ACTIVE'")
			f.expectCount(0, "SELECT count(*) FROM grants WHERE system_managed AND user_id=?", q.ToID)
			f.expectCount(1, "SELECT count(*) FROM audit_logs WHERE action='TransferAdmin' AND result='FAILURE'")
		})
	}
}

func TestTransferAdminProtectsSuccessorFromPendingChanges(t *testing.T) {
	for _, action := range []string{in.DisableUser, in.ResetPassword} {
		t.Run(action, func(t *testing.T) {
			f, q := handoverFixture(t)
			delegate := f.device(f.seed("delegate", true, domain.Enabled, true))
			// The delegate was authorized before the transfer got the guard.
			// A waiting operation must recheck the recipient's new protection.
			authorized := f.auth(delegate, action, q.ToID)
			ordered(t, func() error {
				return f.service.TransferAdmin(ctx, meta(), q, initialPassword)
			}, func() error {
				if action == in.DisableUser {
					_, err := f.service.DisableUser(ctx, authorized, q.ToID, 2)
					return err
				}
				_, _, err := f.service.ResetPassword(ctx, authorized, q.ToID, 2)
				return err
			}, "PROTECTED_OPERATION")
			f.versions(q.ToID, 3, 3)
			f.expectCount(1, "SELECT count(*) FROM grants WHERE system_managed AND status='ACTIVE' AND user_id=?", q.ToID)
			f.expectCount(0, "SELECT count(*) FROM password_tokens WHERE user_id=? AND consumed_at IS NULL AND revoked_at IS NULL", q.ToID)
			f.auth(f.login(f.b.Username, initialPassword), in.CreateUser, "")
		})
	}
}
