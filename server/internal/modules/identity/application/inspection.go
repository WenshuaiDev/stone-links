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
	effective, e := c.resolve(sub)
	if e != nil {
		return e
	}
	if q.Operation == "InspectAccess" {
		return c.match(effective, r)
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
			item.Limitations = append(item.Limitations, "目标还须满足账号状态、自身操作和托管账号保护规则")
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
					rule := c.policy.Catalog.Permissions[binding.PermissionCode]
					group := in.AccessGroup{ID: g.ID, GrantID: b.GrantID, Dependencies: slices.Clone(rule.Dependencies)}
					var labels []string
					complete := len(g.Conditions) > 0
					for _, condition := range g.Conditions {
						def := c.policy.Catalog.Scopes[condition.ScopeCode]
						if parent := rule.SourceRequirement(condition.ScopeCode); parent != "" {
							group.Dependencies = append(group.Dependencies, parent)
						}
						complete = complete && slices.Contains(def.Capabilities, "ALL") && condition.ScopeCode != access.AllUsers
						label := def.Name
						// Scope labels here are visible to the principal. Do not
						// ask a grant editor to rehydrate private target names.
						if def.Dynamic && def.Description != "" {
							label += " · " + def.Description
						}
						labels = append(labels, label)
					}
					unrestricted = unrestricted || complete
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
func (c *change) match(a resolved, r *in.Response) error {
	q := c.req
	p, ok := c.policy.Catalog.Permissions[q.PermissionCode]
	if !ok {
		return d.Invalid("permissionCode")
	}
	global := p.InspectionMode == "INSPECTION_MODE_GLOBAL"
	featureOnly := global && q.TargetRef == nil
	if featureOnly && len(q.Context) != 0 {
		return d.Invalid("context")
	}
	needTarget := p.InspectionMode == "INSPECTION_MODE_TARGET" || p.InspectionMode == "INSPECTION_MODE_TRANSFER" ||
		global && p.TargetDomain != "" && !featureOnly
	domain := p.ScopeDomain
	if global {
		domain = p.TargetDomain
	}
	if needTarget != (q.TargetRef != nil) {
		return d.Invalid("targetRef")
	}
	var target d.TargetRef
	if needTarget {
		target = *q.TargetRef
		if target.Domain != domain || strings.TrimSpace(target.ID) == "" || utf8.RuneCountInString(target.ID) > 128 || !d.ValidText(target.ID) || p.ScopeDomain == access.UserDomain && !d.ValidID(target.ID) {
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
		if f.Required && !featureOnly {
			return d.Invalid("context")
		}
	}
	inspector, custom := c.policy.Catalog.Providers[p.Module].(d.BranchInspector)
	if !featureOnly && global && !custom {
		return d.Fail("DEPENDENCY_UNAVAILABLE")
	}
	if custom && !featureOnly {
		if e := inspector.ValidateTarget(p.Code, target, q.Context); e != nil {
			return e
		}
	}
	inspect := in.Inspection{AsOf: c.state.At, Decision: "INSPECTION_DECISION_DENY", AccessRevision: a.revision}
	r.Inspection = &inspect
	plan, ok := a.plans[p.Code]
	if !ok {
		inspect.ReasonCodes = []string{"NO_EFFECTIVE_PERMISSION"}
		if featureOnly {
			inspect.ReasonCodes = append(inspect.ReasonCodes, "FEATURE_ONLY")
		}
		return nil
	}
	var user d.User
	if p.ScopeDomain == access.UserDomain {
		var e error
		user, e = c.tx.ReadUser(target.ID)
		if e != nil && failureReason(e) != "USER_NOT_FOUND" {
			return e
		}
		if !a.target(p.Code, user, true) {
			inspect.ReasonCodes = []string{"TARGET_UNAVAILABLE"}
			inspect.FailedConditions = []string{"目标不可用或不在可操作范围内"}
			return nil
		}
	}
	if custom && !featureOnly {
		plan.Related = c.related(a, p, true)
		// Read projections across multiple targets may use independent
		// complete branches. Keep the primary branch isolated for matching.
		if p.ReadOnly && p.ScopeRequired {
			plan.Related[p.Code] = a.plans[p.Code]
		}
	}
	for _, b := range plan.Branches {
		matched := true
		if !featureOnly && len(b.Required) > 0 {
			one := plan
			one.Branches = []d.Branch{b}
			if custom {
				one.Reference = c.reference(a.subject.Subject, p, nil)
				var err error
				matched, err = inspector.InspectBranch(c.ctx, c.tx, one, target, q.Context)
				if err != nil && failureReason(err) == "INVALID_ARGUMENT" {
					return d.Invalid("context")
				}
				if err != nil {
					return d.Fail("DEPENDENCY_UNAVAILABLE")
				}
			} else if p.ScopeDomain == access.UserDomain {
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
		} else if !custom {
			inspect.FailedConditions = append(inspect.FailedConditions, b.Role.Name+" 的条件或依赖不匹配")
		}
	}
	if len(inspect.MatchedSources) > 0 {
		inspect.Decision = "INSPECTION_DECISION_ALLOW"
		inspect.ReasonCodes = []string{"MATCHED"}
	} else {
		inspect.ReasonCodes = []string{"TARGET_UNAVAILABLE"}
		if custom {
			// Simulation alone does not grant access to unrelated sources,
			// nor may a missing target be distinguished from a hidden one.
			inspect.FailedConditions = []string{"目标不可用或不满足操作条件"}
		}
	}
	if featureOnly {
		inspect.ReasonCodes = append(inspect.ReasonCodes, "FEATURE_ONLY")
	}
	return nil
}
