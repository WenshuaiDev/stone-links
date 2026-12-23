package application

import (
	"context"
	"errors"
	"regexp"
	d "stone-links/server/internal/modules/identity/domain"
	in "stone-links/server/internal/modules/identity/port/inbound"
	out "stone-links/server/internal/modules/identity/port/outbound"
	"strings"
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
		permission := s.policy.Catalog.Permissions[code]
		module := permission.Module
		// A session-aware extension needs the same digest as GetMe. Resolve
		// once, then derive the module digest and expose only declared plans.
		if sessionUser && s.policy.Catalog.SessionRevisions[module] {
			module = ""
		}
		r, e := v.resolveSelected(sub, module, sessionUser)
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
		if module == "" {
			plan.SessionRevision = r.revision
			selected := map[string][]d.Branch{}
			for key, p := range r.plans {
				if s.policy.Catalog.Permissions[key].Module == permission.Module {
					selected[key] = p.Branches
				}
			}
			plan.AccessRevision = d.Digest([]any{sub.Subject, sub.AuthVersion, v.state.Revision, v.state.CatalogDigest, selected, r.facts[permission.Module]})
		}
		plan.AllowedActions = []string{permission.Code}
		for _, code := range permission.DisplayActions {
			if r.allows(code) {
				plan.AllowedActions = append(plan.AllowedActions, code)
			}
		}
		if permission.ScopeRequired || len(permission.Projections) > 0 || len(permission.ConditionalDependencies) > 0 {
			plan.Related = v.related(r, permission, true)
		}
		plan.Reference = v.reference(principal, permission, nil)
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
			if result := in.Result(ctx); result != nil {
				if result.SkipAudit {
					return nil
				}
				if err := moduleAudit(&ev, result); err != nil {
					return err
				}
			}
			return tx.Append(ctx, ev)
		}
		return nil
	})
	if err != nil {
		var issue *d.Error
		if !errors.As(err, &issue) {
			err = d.Fail("DEPENDENCY_UNAVAILABLE")
		}
		if result := in.Result(ctx); result != nil {
			// A rolled-back attempt is a security event, not a successful change.
			_ = moduleAudit(&ev, result)
			ev.Category = "SECURITY"
			ev.VersionAfter = 0
			ev.Summary = map[string]any{}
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

var moduleField = regexp.MustCompile("^[A-Za-z][A-Za-z0-9_.]{0,63}$")

func moduleAudit(ev *out.Audit, r *in.ModuleResult) error {
	for _, id := range []string{r.TargetID, r.BatchID, r.OperationID, r.ItemID} {
		if id != "" && !d.ValidID(id) {
			return d.Fail("INTERNAL")
		}
	}
	if r.Category != "" && r.Category != "AUTHORIZATION" && r.Category != "SECURITY" {
		return d.Fail("INTERNAL")
	}
	if r.TargetType != "" {
		if !moduleField.MatchString(r.TargetType) {
			return d.Fail("INTERNAL")
		}
		ev.TargetType = r.TargetType
	}
	if r.TargetID != "" {
		ev.TargetReference = ""
		ev.TargetID = r.TargetID
	}
	ev.BatchID, ev.OperationID, ev.ItemID = r.BatchID, r.OperationID, r.ItemID
	ev.Category = r.Category
	ev.VersionBefore, ev.VersionAfter = r.VersionBefore, r.VersionAfter
	if r.Count > 0 {
		ev.Summary["count"] = r.Count
	}
	if r.Summary != "" {
		fields := strings.Split(r.Summary, ",")
		for _, field := range fields {
			if !moduleField.MatchString(field) {
				return d.Fail("INTERNAL")
			}
		}
		ev.Summary["fields"] = fields
	}
	return nil
}

// RecordTask is a restricted security log sink for asynchronous failures.
// It cannot open a business transaction or record a successful operation.
func (s *Service) RecordTask(ctx context.Context, actor in.Subject, rpc string, r in.ModuleResult) {
	code, ok := s.policy.Catalog.RPCs[rpc]
	if !ok || !validSubject(actor) || s.policy.Catalog.Permissions[code].Module == "identity" ||
		(r.TargetID == "" && r.OperationID == "" && r.BatchID == "") {
		return
	}
	switch r.Summary {
	case "CANCELED", "FAILED", "DENIED":
	default:
		return
	}
	info := in.AuditFrom(ctx)
	m := in.Meta{RequestID: info.RequestID, ClientRequestID: info.ClientRequestID}
	if !d.ValidID(m.RequestID) {
		m.RequestID = newID()
	}
	if actor.Kind == d.UserKind {
		m.Principal.User.ID = actor.ID
	}
	ev := event(m, code, r.TargetID)
	ev.Actor, ev.Subject, ev.Source = actor, actor, "MODULE"
	ev.Result, ev.Reason = "FAILURE", r.Summary
	r.Category = "SECURITY"
	r.VersionBefore, r.VersionAfter = 0, 0
	if err := moduleAudit(&ev, &r); err != nil {
		return
	}
	s.report(ctx, ev)
}
