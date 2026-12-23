package application

import (
	"maps"
	"slices"
	"strings"
	"unicode/utf8"

	"stone-links/server/internal/access"
	d "stone-links/server/internal/modules/identity/domain"
	in "stone-links/server/internal/modules/identity/port/inbound"
)

func source(b d.Branch) in.Source {
	src := in.Source{Role: b.Role, GrantID: b.GrantID, ValidFrom: b.From, ValidUntil: b.Until}
	for _, binding := range b.Required {
		for _, g := range binding.Groups {
			src.GroupIDs = append(src.GroupIDs, g.ID)
		}
	}
	return src
}
func (c *change) inspect(r *in.Response) error {
	q := c.req
	ref := q.Subject
	if q.Operation == "GetMyPermissions" {
		ref = d.UserSubject(c.m.Principal.User.ID)
	}
	if q.Operation == "GetEffectivePermissions" {
		ref = d.Subject{Kind: q.Kind, Issuer: q.Issuer, ID: q.SubjectID}
	}
	sub, e := c.lookup(ref)
	if e != nil {
		return e
	}
	if sub.Label == "" && sub.AuthVersion == 0 {
		return d.Fail("TARGET_NOT_FOUND")
	}
	admin := false
	if ref.Kind == d.UserKind {
		u, e := c.tx.ReadUser(ref.ID)
		if e != nil {
			return e
		}
		admin = u.Admin()
	}
	effective, e := c.resolve(sub, admin)
	if e != nil {
		return e
	}
	if q.Operation == "InspectAccess" {
		return c.match(effective, admin, r)
	}
	a := in.Access{Subject: sub, AsOf: c.state.At, AuthorizationVersion: c.state.Revision, AccessRevision: effective.revision, NextChangeAt: effective.next}
	for _, code := range slices.Sorted(maps.Keys(effective.plans)) {
		plan := effective.plans[code]
		p := c.policy.Catalog.Permissions[code]
		item := in.AccessAction{Code: code, Domain: p.ScopeDomain, Decision: "DECISION_RESTRICTED"}
		if !p.ScopeRequired {
			item.Decision = "DECISION_ALLOW_ALL"
		}
		if p.ScopeDomain == access.UserDomain {
			item.Limitations = append(item.Limitations, "目标还须满足账号状态和自身操作限制")
		}
		for _, b := range plan.Branches {
			item.Sources = append(item.Sources, source(b))
			all := true
			for _, binding := range b.Required {
				if binding.Mode == d.Global {
					continue
				}
				unrestricted := false
				for _, g := range binding.Groups {
					group := in.AccessGroup{ID: g.ID, GrantID: b.GrantID, Dependencies: c.policy.Catalog.Permissions[binding.PermissionCode].Dependencies}
					var labels []string
					for _, condition := range g.Conditions {
						def := c.policy.Catalog.Scopes[condition.ScopeCode]
						if len(g.Conditions) == 1 && slices.Contains(def.Capabilities, "ALL") {
							unrestricted = true
						}
						labels = append(labels, def.Name)
					}
					group.Description = binding.PermissionCode + " · " + strings.Join(labels, " 且 ")
					if q.Operation != "GetMyPermissions" {
						group.Conditions = g.Conditions
					}
					item.Groups = append(item.Groups, group)
				}
				all = all && unrestricted
			}
			if all {
				item.Decision = "DECISION_ALLOW_ALL"
			}
		}
		a.Actions = append(a.Actions, item)
	}
	r.Access = &a
	return nil
}
func (c *change) match(a resolved, admin bool, r *in.Response) error {
	q := c.req
	p, ok := c.policy.Catalog.Permissions[q.PermissionCode]
	if !ok {
		return d.Invalid("permissionCode")
	}
	needTarget := p.InspectionMode == "INSPECTION_MODE_TARGET" || p.InspectionMode == "INSPECTION_MODE_TRANSFER"
	if needTarget != (q.TargetRef != nil) {
		return d.Invalid("targetRef")
	}
	var target d.TargetRef
	if needTarget {
		target = *q.TargetRef
		if target.Domain != p.ScopeDomain || strings.TrimSpace(target.ID) == "" || utf8.RuneCountInString(target.ID) > 128 || !d.ValidText(target.ID) || p.ScopeDomain == access.UserDomain && !d.ValidID(target.ID) {
			return d.Invalid("targetRef")
		}
	}
	fields := map[string]access.ContextField{}
	for _, f := range p.ContextFields {
		fields[f.Name] = f
	}
	for _, v := range q.Context {
		f, ok := fields[v.Name]
		if !ok {
			return d.Invalid("context")
		}
		if _, e := v.Value.Normalize(access.ScopeDefinition{ParameterType: f.ParameterType}); e != nil {
			return d.Invalid("context")
		}
		delete(fields, v.Name)
	}
	for _, f := range fields {
		if f.Required {
			return d.Invalid("context")
		}
	}
	inspect := in.Inspection{AsOf: c.state.At, Decision: "INSPECTION_DECISION_DENY", AccessRevision: a.revision}
	r.Inspection = &inspect
	plan, ok := a.plans[p.Code]
	if !ok {
		inspect.ReasonCodes = []string{"NO_EFFECTIVE_PERMISSION"}
		return nil
	}
	var user d.User
	if p.ScopeDomain == access.UserDomain {
		var e error
		user, e = c.tx.ReadUser(target.ID)
		if e != nil && failureReason(e) != "USER_NOT_FOUND" {
			return e
		}
		if !a.target(p.Code, user, admin, true) {
			inspect.ReasonCodes = []string{"TARGET_UNAVAILABLE"}
			inspect.FailedConditions = []string{"目标不可用或不在可操作范围内"}
			return nil
		}
	}
	for _, b := range plan.Branches {
		matched := true
		if p.ScopeRequired && len(b.Required) > 0 {
			one := plan
			one.Branches = []d.Branch{b}
			if p.ScopeDomain == access.UserDomain {
				matched = one.MatchesUser(user)
			} else {
				provider := c.policy.Catalog.Providers[p.Module]
				if provider == nil {
					return d.Fail("DEPENDENCY_UNAVAILABLE")
				}
				test := func(fields []d.ContextValue) (bool, error) {
					return d.Filter(one, func(condition d.Condition) (bool, error) {
						return provider.Match(c.ctx, c.tx, a.subject.Subject, condition, target, fields)
					}, func(v []bool) bool { return !slices.Contains(v, false) }, func(v []bool) bool { return slices.Contains(v, true) })
				}
				var e error
				matched, e = test(q.Context)
				if e != nil {
					return d.Fail("DEPENDENCY_UNAVAILABLE")
				}
				// A transfer must be legal at both ends of this same grant.
				if p.InspectionMode == "INSPECTION_MODE_TRANSFER" {
					original, e := test(nil)
					if e != nil {
						return d.Fail("DEPENDENCY_UNAVAILABLE")
					}
					matched = matched && original
				}
			}
		}
		if matched {
			inspect.MatchedSources = append(inspect.MatchedSources, source(b))
		} else {
			inspect.FailedConditions = append(inspect.FailedConditions, b.Role.Name+" 的条件或依赖不匹配")
		}
	}
	if len(inspect.MatchedSources) > 0 {
		inspect.Decision = "INSPECTION_DECISION_ALLOW"
		inspect.ReasonCodes = []string{"MATCHED"}
	} else {
		inspect.ReasonCodes = []string{"TARGET_UNAVAILABLE"}
	}
	return nil
}
