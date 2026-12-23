package application

import (
	"context"
	"time"

	"stone-links/server/internal/modules/identity/domain"
	in "stone-links/server/internal/modules/identity/port/inbound"
	out "stone-links/server/internal/modules/identity/port/outbound"
)

func (s *Service) useIP(ctx context.Context, action, ip string) error {
	return s.cache.IP(ctx, action, ip, s.policy.IPLimit, s.policy.IPWindow)
}

// Reserve before lookup/hash, and only retain a failed credential check.
// Internal failures and successful checks release their own reservation.
func (s *Service) check(ctx context.Context, m in.Meta, action, key, password string) (domain.User, error) {
	var u domain.User
	slot, err := s.cache.Reserve(ctx, action, key, s.policy.FailureLimit, s.policy.FailureWindow)
	if err != nil {
		return u, err
	}
	retain := false
	defer func() {
		if retain {
			return
		}
		if releaseErr := s.cache.Release(context.WithoutCancel(ctx), slot); releaseErr != nil {
			s.log.Error("rate slot release failed", "requestId", m.RequestID, "action", action)
		}
	}()
	if action == "login" {
		u, err = s.store.ByName(ctx, key)
	} else {
		u, err = s.store.ByID(ctx, key)
	}
	if err != nil && failureReason(err) != "USER_NOT_FOUND" {
		return u, err
	}
	match, err := s.passwords.Verify(ctx, password, u.PasswordHash)
	if err != nil {
		return u, err
	}
	if action == "change-password" && (!u.Ready() || u.AuthVersion != m.Principal.AuthVersion) {
		return u, domain.Fail("SESSION_INVALID")
	}
	if !match || !u.Ready() {
		retain = true
		if action == "login" {
			return u, domain.Fail("INVALID_CREDENTIALS")
		}
		return u, &domain.Error{Reason: "CURRENT_PASSWORD_INVALID", Field: "currentPassword"}
	}
	return u, nil
}

func (s *Service) Login(ctx context.Context, m in.Meta, username, password string) (session in.Session, err error) {
	var target string
	defer func() { s.failed(ctx, m, in.Login, target, &err) }()
	username, err = domain.Username(username)
	if err != nil {
		return session, err
	}
	password = s.passwords.Normalize(password)
	if err = domain.Password(password, "password"); err != nil {
		return session, err
	}
	if err = s.signedOut(ctx, m); err != nil {
		return session, err
	}
	if err = s.useIP(ctx, "login", m.IP); err != nil {
		return session, err
	}
	snapshot, err := s.check(ctx, m, "login", username, password)
	target = snapshot.ID
	if err != nil {
		return session, err
	}
	sid := secret()
	// Reserve a bounded SID before acquiring write locks. A failed write
	// cannot expose the SID and cleanup never deletes an unowned key.
	state := out.Session{UserID: snapshot.ID, AuthVersion: snapshot.AuthVersion, CSRF: secret()}
	err = s.store.View(ctx, func(tx out.Tx) error {
		v, e := s.open(ctx, tx)
		if e != nil {
			return e
		}
		r, e := v.resolveModule(summary(snapshot), "identity")
		if e != nil {
			return e
		}
		provisional := in.Session{AbsoluteExpiresAt: v.state.At.Add(s.policy.AbsoluteTTL)}
		if e = v.projectSession(snapshot, r, &provisional); e != nil {
			return e
		}
		state.IssuedAt = v.state.At.UnixMilli()
		state.IssuedRevision = v.state.Revision
		state.AbsoluteExpiresAt = provisional.AbsoluteExpiresAt.UnixMilli()
		return nil
	})
	if err != nil {
		return in.Session{}, err
	}
	if err = s.cache.Create(ctx, sid, state, s.policy.IdleTTL); err != nil {
		return in.Session{}, err
	}
	err = s.store.LoginTx(ctx, func(tx out.Tx) error {
		users, e := tx.LockUsers(snapshot.ID)
		if e != nil {
			return e
		}
		u := users[snapshot.ID]
		if !u.Ready() || u.AuthVersion != snapshot.AuthVersion {
			return domain.Fail("INVALID_CREDENTIALS")
		}
		at, e := tx.Login(u.ID)
		if e != nil {
			return e
		}
		u.LastLoginAt = &at
		v, e := s.open(ctx, tx)
		if e != nil {
			return e
		}
		if state.IssuedRevision < v.state.BrowserMinRevision || v.state.At.UnixMilli() >= state.AbsoluteExpiresAt {
			return domain.Fail("SESSION_INVALID")
		}
		session.AbsoluteExpiresAt = time.UnixMilli(state.AbsoluteExpiresAt).UTC()
		if e = v.session(u, &session); e != nil {
			return e
		}
		if session.AbsoluteExpiresAt.UnixMilli() != state.AbsoluteExpiresAt {
			return domain.Fail("SESSION_INVALID")
		}
		audit := event(m, in.Login, u.ID)
		audit.ActorID = u.ID
		audit.Summary["fields"] = []string{"lastLoginAt"}
		return tx.Append(ctx, audit)
	})
	if err != nil {
		if cleanup := s.cache.Delete(context.WithoutCancel(ctx), sid); cleanup != nil {
			s.log.Error("orphan session awaiting expiry", "requestId", m.RequestID)
		}
		return in.Session{}, err
	}
	session.SID = sid
	session.CSRF = state.CSRF
	session.AbsoluteExpiresAt = time.UnixMilli(state.AbsoluteExpiresAt).UTC()
	return session, nil
}
