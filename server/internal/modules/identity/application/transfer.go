package application

import (
	"context"
	"fmt"
	"math"

	"stone-links/server/internal/access"
	d "stone-links/server/internal/modules/identity/domain"
	in "stone-links/server/internal/modules/identity/port/inbound"
	out "stone-links/server/internal/modules/identity/port/outbound"
)

// TransferAdmin is a maintenance operation. Verify the holder's password
// outside the database transaction, then recheck both accounts under lock.
func (s *Service) TransferAdmin(ctx context.Context, m in.Meta, q in.Handover, current string) (err error) {
	m.Principal = in.Principal{}
	defer func() { s.failed(ctx, m, in.TransferAdmin, q.ToID, &err) }()
	if q.Environment == "" || q.Environment != s.policy.Env || !d.ValidID(q.FromID) ||
		!d.ValidID(q.ToID) || q.FromID == q.ToID || q.ConfirmID != q.ToID || !validReason(q.Reason) {
		return d.Invalid("confirmation")
	}
	current = s.passwords.Normalize(current)
	if err = d.Password(current, "currentPassword"); err != nil {
		return err
	}
	before, err := s.check(ctx, m, "transfer-admin", q.FromID, current)
	if err != nil {
		return err
	}
	m.Principal.User.ID = before.ID
	recipient, err := s.store.ByID(ctx, q.ToID)
	if err != nil {
		return err
	}
	if !recipient.Ready() {
		return d.Fail("INVALID_USER_STATE")
	}
	return s.store.Guarded(ctx, func(tx out.Tx) error {
		users, e := tx.LockUsers(q.FromID, q.ToID)
		if e != nil {
			return e
		}
		for _, u := range []d.User{before, recipient} {
			locked := users[u.ID]
			if !locked.Ready() || locked.Version != u.Version || locked.AuthVersion != u.AuthVersion {
				return d.Fail("INVALID_USER_STATE")
			}
		}
		v, e := s.open(ctx, tx)
		if e != nil {
			return e
		}
		return v.handover(m, users[q.FromID], users[q.ToID], q.Reason)
	})
}

func (v *view) heldGrant(holder string) (d.GrantRecord, error) {
	rows, _, err := v.tx.Grants(out.GrantQuery{UserIDs: []string{holder}, Current: true, At: v.state.At})
	if err != nil {
		return d.GrantRecord{}, err
	}
	for _, g := range rows {
		if !g.Role.SystemManaged || g.Role.Code != access.SuperRole || g.Status != d.Active || g.ValidUntil != nil {
			continue
		}
		// The transfer must be backed by the live, complete authorization.
		branches, err := v.evaluate(&g)
		if err != nil {
			return d.GrantRecord{}, err
		}
		if len(g.Causes) != 0 || len(branches) != len(v.policy.Catalog.Roles[access.SuperRole].Permissions) {
			return d.GrantRecord{}, d.Fail("INVALID_GRANT_STATE")
		}
		return g, nil
	}
	return d.GrantRecord{}, d.Fail("FORBIDDEN")
}

func (v *view) handover(m in.Meta, from, to d.User, reason string) error {
	old, err := v.heldGrant(from.ID)
	if err != nil {
		return err
	}
	if old.Version == math.MaxInt64 {
		return d.Fail("VERSION_EXHAUSTED")
	}
	// Preserve all independently issued grants. The old managed record stays
	// available for audit; the new one is built from the current catalog.
	at := v.state.At
	old.Status, old.RevokedAt, old.RevokedBy = d.Revoked, &at, from.ID
	old.UpdatedAt = at
	old.Version++
	if err = v.tx.SaveGrant(old, from.ID, false); err != nil {
		return err
	}
	for _, u := range []*d.User{&from, &to} {
		if err = u.Bump(true, at); err != nil {
			return err
		}
		if err = v.tx.Update(*u); err != nil {
			return err
		}
		if err = v.tx.Revoke(u.ID); err != nil {
			return err
		}
	}
	issued, err := v.issueManaged(to, from.ID, at)
	if err != nil {
		return err
	}
	qualified, err := v.tx.Maintainer(to.ID)
	if err != nil {
		return err
	}
	if !qualified {
		return d.Fail("LAST_MAINTAINER")
	}
	if err = v.tx.Advance(); err != nil {
		return err
	}
	audit := event(m, in.TransferAdmin, to.ID)
	audit.Category, audit.Reason = "AUTHORIZATION", "ADMIN_TRANSFERRED"
	audit.RoleID, audit.GrantID = issued.Role.ID, issued.ID
	audit.RevisionBefore, audit.RevisionAfter = v.state.Revision, v.state.Revision+1
	audit.Summary["roleId"] = issued.Role.ID
	audit.Summary["previousGrantId"], audit.Summary["grantId"] = old.ID, issued.ID
	audit.Summary["affectedSubjects"], audit.Summary["affectedGrants"] = 2, 2
	audit.Summary["revisionBefore"], audit.Summary["revisionAfter"] = audit.RevisionBefore, audit.RevisionAfter
	audit.Summary["reasonFingerprint"] = fmt.Sprintf("%x", digest(reason))
	return v.tx.Append(v.ctx, audit)
}
