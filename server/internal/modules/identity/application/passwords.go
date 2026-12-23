package application

import (
	"context"
	"fmt"
	"strings"

	"stone-links/server/internal/modules/identity/domain"
	in "stone-links/server/internal/modules/identity/port/inbound"
	out "stone-links/server/internal/modules/identity/port/outbound"
)

func (s *Service) newHash(ctx context.Context, next, username string) (string, error) {
	next = s.passwords.Normalize(next)
	if err := domain.NewPassword(next, username, s.passwords.Denied(next)); err != nil {
		return "", err
	}
	return s.passwords.Hash(ctx, next)
}

func (s *Service) BootstrapAdmin(ctx context.Context, m in.Meta, username, displayName, password string) (result in.User, err error) {
	var target string
	defer func() { s.failed(ctx, m, in.BootstrapAdmin, target, &err) }()
	u := domain.User{ID: newID(), Status: domain.Enabled, Version: 1, AuthVersion: 1}
	if u.Username, err = domain.Username(username); err != nil {
		return result, err
	}
	if u.DisplayName, err = domain.DisplayName(displayName); err != nil {
		return result, err
	}
	if u.PasswordHash, err = s.newHash(ctx, password, u.Username); err != nil {
		return result, err
	}
	err = s.store.Guarded(ctx, func(tx out.Tx) error {
		v, e := s.open(ctx, tx)
		if e != nil {
			return e
		}
		empty, e := tx.Empty()
		if e != nil {
			return e
		}
		if !empty {
			return domain.Fail("INVALID_USER_STATE")
		}
		if u.CreatedAt, e = tx.Clock(); e != nil {
			return e
		}
		u.UpdatedAt = u.CreatedAt
		if e = tx.Insert(u, ""); e != nil {
			return e
		}
		audit := success(m, in.BootstrapAdmin, domain.User{}, u)
		if e = v.initial(u, u.ID, v.policy.Catalog.First, &audit); e != nil {
			return e
		}
		if e = tx.Advance(); e != nil {
			return e
		}
		target = u.ID
		return tx.Append(ctx, audit)
	})
	if err != nil {
		return result, err
	}
	return public(u), nil
}

func (s *Service) RecoverAdmin(ctx context.Context, m in.Meta, env, id, confirmID, reason, password string) (result in.User, err error) {
	defer s.failed(ctx, m, in.RecoverAdmin, id, &err)
	if env == "" || env != s.policy.Env || !domain.ValidID(id) || id != confirmID ||
		strings.TrimSpace(reason) == "" || !domain.ValidText(reason) {
		return result, domain.Invalid("confirmation")
	}
	snapshot, err := s.store.ByID(ctx, id)
	if err != nil {
		return result, err
	}
	if !snapshot.Ready() {
		return result, domain.Fail("INVALID_USER_STATE")
	}
	hash, err := s.newHash(ctx, password, snapshot.Username)
	if err != nil {
		return result, err
	}
	err = s.store.Guarded(ctx, func(tx out.Tx) error {
		users, e := tx.LockUsers(id)
		if e != nil {
			return e
		}
		before := users[id]
		if _, e = s.open(ctx, tx); e != nil {
			return e
		}
		qualified, e := tx.Maintainer(id)
		if e != nil {
			return e
		}
		if !qualified || !before.Ready() || before.AuthVersion != snapshot.AuthVersion {
			return domain.Fail("INVALID_USER_STATE")
		}
		after, e := changeHash(tx, before, hash)
		if e != nil {
			return e
		}
		result = public(after)
		audit := success(m, in.RecoverAdmin, before, after)
		// Cross-check the private maintenance ticket without persisting its text.
		audit.Summary["reasonFingerprint"] = fmt.Sprintf("%x", digest(reason))
		return tx.Append(ctx, audit)
	})
	if err != nil {
		return in.User{}, err
	}
	return result, nil
}

func (s *Service) SetPassword(ctx context.Context, m in.Meta, token, next string) (err error) {
	var id string
	defer func() { s.failed(ctx, m, in.SetPassword, id, &err) }()
	if !validSecret(token) {
		return domain.InvalidToken()
	}
	if err = s.signedOut(ctx, m); err != nil {
		return err
	}
	if err = s.useIP(ctx, "set-password", m.IP); err != nil {
		return err
	}
	d := digest(token)
	id, err = s.store.Locate(ctx, d)
	if err != nil {
		return err
	}
	// Never return username-specific feedback for an invalid grant. Perform
	// credential checks again under lock before binding to the actual account.
	next = s.passwords.Normalize(next)
	hash, err := s.newHash(ctx, next, "")
	if err != nil {
		return err
	}
	return s.store.Guarded(ctx, func(tx out.Tx) error {
		users, e := tx.LockUsers(id)
		if e != nil {
			return e
		}
		before := users[id]
		if before.Status != domain.Enabled || before.PasswordHash != "" {
			return domain.InvalidToken()
		}
		if e = tx.Consume(before, d); e != nil {
			return e
		}
		if e = domain.NewPassword(next, before.Username, false); e != nil {
			return e
		}
		after, e := changeHash(tx, before, hash)
		if e != nil {
			return e
		}
		if e = tx.Advance(); e != nil {
			return e
		}
		return tx.Append(ctx, success(m, in.SetPassword, before, after))
	})
}

func (s *Service) ChangePassword(ctx context.Context, m in.Meta, current, next string) (err error) {
	id := m.Principal.User.ID
	defer s.failed(ctx, m, in.ChangePassword, id, &err)
	if err = checkPrincipal(m.Principal, in.ChangePassword); err != nil {
		return err
	}
	current = s.passwords.Normalize(current)
	if err = domain.Password(current, "currentPassword"); err != nil {
		return err
	}
	if err = s.useIP(ctx, "change-password", m.IP); err != nil {
		return err
	}
	snapshot, err := s.check(ctx, m, "change-password", id, current)
	if err != nil {
		return err
	}
	next = s.passwords.Normalize(next)
	if next == current {
		return &domain.Error{Reason: "PASSWORD_POLICY", Field: "newPassword"}
	}
	hash, err := s.newHash(ctx, next, snapshot.Username)
	if err != nil {
		return err
	}
	return s.store.Guarded(ctx, func(tx out.Tx) error {
		users, e := tx.LockUsers(id)
		if e != nil {
			return e
		}
		v, e := s.open(ctx, tx)
		if e != nil {
			return e
		}
		r, e := v.browser(m.Principal, users[id])
		if e == nil && !r.allows(methodPermissions[in.ChangePassword]) {
			return domain.Fail("FORBIDDEN")
		}
		if e != nil {
			return e
		}
		before := users[id]
		if before.AuthVersion != snapshot.AuthVersion {
			return domain.Fail("SESSION_INVALID")
		}
		after, e := changeHash(tx, before, hash)
		if e != nil {
			return e
		}
		return tx.Append(ctx, success(m, in.ChangePassword, before, after))
	})
}

func changeHash(tx out.Tx, before domain.User, hash string) (domain.User, error) {
	after := before
	after.PasswordHash = hash
	at, err := tx.Clock()
	if err != nil {
		return after, err
	}
	if err = after.Bump(true, at); err != nil {
		return after, err
	}
	if err = tx.Update(after); err != nil {
		return after, err
	}
	if err = tx.Revoke(after.ID); err != nil {
		return after, err
	}
	return after, nil
}
