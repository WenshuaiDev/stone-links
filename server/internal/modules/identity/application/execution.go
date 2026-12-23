package application

import (
	"context"
	"errors"
	d "stone-links/server/internal/modules/identity/domain"
	in "stone-links/server/internal/modules/identity/port/inbound"
	out "stone-links/server/internal/modules/identity/port/outbound"
	"unicode/utf8"
)

func (s *Service) VerifyApplication(ctx context.Context, issuer, credential string) (in.Subject, int64, error) {
	p := s.policy.Providers[issuer]
	if p == nil || credential == "" {
		return in.Subject{}, 0, d.Fail("SESSION_INVALID")
	}
	sub, version, e := p.Verify(ctx, credential)
	if e != nil && failureReason(e) == "DEPENDENCY_UNAVAILABLE" {
		return in.Subject{}, 0, e
	}
	if e != nil || sub.Kind != d.ApplicationKind || sub.Issuer != issuer || !validSubject(sub) || version < 1 {
		return in.Subject{}, 0, d.Fail("SESSION_INVALID")
	}
	return sub, version, nil
}

type resolving struct{}

func (s *Service) Execute(ctx context.Context, principal in.Subject, authVersion int64, rpc string, write bool, fn func(in.View, in.Plan) error) (err error) {
	if ctx.Value(resolving{}) != nil || fn == nil {
		return d.Fail("FORBIDDEN")
	}
	ctx = context.WithValue(ctx, resolving{}, true)
	code, ok := s.policy.Catalog.RPCs[rpc]
	if !ok || !validSubject(principal) || authVersion < 1 {
		return d.Fail("FORBIDDEN")
	}
	info := in.AuditFrom(ctx)
	m := in.Meta{RequestID: info.RequestID, ClientRequestID: info.ClientRequestID}
	if !d.ValidID(m.RequestID) {
		m.RequestID = newID()
	}
	if principal.Kind == d.UserKind {
		m.Principal.User.ID = principal.ID
	}
	ev := event(m, code, info.TargetID)
	ev.Subject = principal
	ev.Actor = principal
	if info.TargetID != "" && ev.TargetID == "" {
		if !d.ValidText(info.TargetID) || utf8.RuneCountInString(info.TargetID) > 128 {
			return d.Invalid("targetId")
		}
		ev.TargetReference = info.TargetID
	}
	ev.TargetType = info.TargetType
	if ev.TargetType == "" {
		ev.TargetType = s.policy.Catalog.Permissions[code].ScopeDomain
	}
	ev.Source = "MODULE"
	run := s.store.View
	if write {
		run = s.store.Protected
	}
	err = run(ctx, func(tx out.Tx) error {
		if write && principal.Kind == d.UserKind {
			if _, e := tx.LockUsers(principal.ID); e != nil {
				return e
			}
		}
		v, e := s.open(ctx, tx)
		if e != nil {
			return e
		}
		sub, e := v.lookup(principal)
		if e != nil {
			return e
		}
		if !sub.Available || sub.AuthVersion != authVersion {
			return d.Fail("SESSION_INVALID")
		}
		sessionUser := principal.Kind == d.UserKind
		if p, ok := in.BrowserSession(ctx); sessionUser && ok && (p.User.ID != sub.ID || p.AuthVersion != authVersion || p.IssuedRevision < v.state.BrowserMinRevision || p.IssuedRevision > v.state.Revision || !v.state.At.Before(p.AbsoluteExpiresAt)) {
			return d.Fail("SESSION_INVALID")
		}
		r, e := v.resolveSelected(sub, s.policy.Catalog.Permissions[code].Module, sessionUser)
		if e != nil {
			return e
		}
		if sessionUser && !r.browserAllowed() {
			return d.Fail("SESSION_INVALID")
		}
		plan, ok := r.plans[code]
		if !ok {
			return d.Fail("FORBIDDEN")
		}
		scope := s.policy.Catalog.Permissions[code].ScopeDomain
		if scope != "" {
			plan.Related = map[string]in.Plan{}
			for permission, sibling := range r.plans {
				if permission != code && s.policy.Catalog.Permissions[permission].ScopeDomain == scope {
					plan.Related[permission] = sibling
				}
			}
		}
		if e = fn(tx, plan); e != nil {
			return e
		}
		if write {
			if r.next != nil {
				now, e := tx.Clock()
				if e != nil {
					return e
				}
				if !now.Before(*r.next) {
					return d.Fail("FORBIDDEN")
				}
			}
			ev.RevisionBefore = v.state.Revision
			ev.RevisionAfter = v.state.Revision
			return tx.Append(ctx, ev)
		}
		return nil
	})
	if err != nil {
		var issue *d.Error
		if !errors.As(err, &issue) {
			err = d.Fail("DEPENDENCY_UNAVAILABLE")
		}
		ev.Result = "FAILURE"
		ev.Reason = failureReason(err)
		if ev.Reason == "OUTCOME_UNKNOWN" {
			ev.Result = "UNKNOWN"
		}
		s.report(ctx, ev)
	}
	return err
}
