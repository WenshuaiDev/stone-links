package application

import (
	"slices"

	"stone-links/server/internal/access"
	d "stone-links/server/internal/modules/identity/domain"
)

type impactKey struct {
	subject d.Subject
	code    string
}
type coverageDelta struct {
	index         int
	code          string
	before, after d.Branch
	lost, gained  bool
	reference     bool
}

// A plan includes every surviving grant exactly once, plus the applicable
// side of each edit. Use the same compound predicate as the business list.
func (c *change) moduleImpact(changes map[impactKey][]*coverageDelta, checks []sourceCheck, survivors map[d.Subject]map[string][]d.Branch, warnings *[]string) error {
	unknown := map[string]bool{}
	sides := func(key impactKey) (d.Plan, d.Plan) {
		before := d.Plan{Subject: key.subject, PermissionCode: key.code, Branches: slices.Clone(survivors[key.subject][key.code])}
		after := before
		after.Branches = slices.Clone(before.Branches)
		for _, item := range changes[key] {
			if len(item.before.Required) > 0 {
				before.Branches = append(before.Branches, item.before)
			}
			if len(item.after.Required) > 0 {
				after.Branches = append(after.Branches, item.after)
			}
		}
		return before, after
	}
	for key, items := range changes {
		permission := c.policy.Catalog.Permissions[key.code]
		provider, ok := c.policy.Catalog.Providers[permission.Module].(d.CoverageProvider)
		if !ok {
			unknown[key.code] = true
			continue
		}
		before, after := sides(key)
		before.Related, after.Related = map[string]d.Plan{}, map[string]d.Plan{}
		for _, dep := range permission.ConditionalDependencies {
			if dep.Purpose != "" {
				before.Related[dep.PermissionCode], after.Related[dep.PermissionCode] = sides(impactKey{key.subject, dep.PermissionCode})
			}
		}
		if reference := c.reference(key.subject, permission, nil); reference != nil {
			before.Reference = func(scope, id string) (bool, []string, string, error) {
				blocked, actions, revision, err := reference(scope, id)
				if err == nil {
					c.facts["reference/"+d.Digest([]any{key.subject, key.code, scope, id})] = revision
				}
				return blocked, actions, revision, err
			}
		}
		after.Reference = c.projectedReference(key.subject, permission, checks)
		result, err := provider.CompareCoverage(c.ctx, c.tx, before, after)
		if err != nil {
			return d.Fail("DEPENDENCY_UNAVAILABLE")
		}
		stamp, e := c.moduleFacts(key.subject, permission.Module)
		if e != nil {
			return e
		}
		c.facts["effective/"+d.Digest(key.subject)+"/"+permission.Module] = d.Digest(stamp)
		if result.Uncertain {
			unknown[key.code] = true
			continue
		}
		if result.Notice != "" {
			*warnings = append(*warnings, key.code+" · "+result.Notice)
		}
		if result.SourcesReduced {
			*warnings = append(*warnings, key.code+" · 访问来源减少，仍可从其余有效来源重新申请")
		}
		if result.SourcesAdded {
			*warnings = append(*warnings, key.code+" · 可从新增的来源访问原有目标")
		}
		if result.Removed && result.Retained {
			*warnings = append(*warnings, key.code+" · 部分目标失去权限，其他目标仍有效")
		} else if !result.Removed && !result.Added && len(before.Branches) > len(after.Branches) {
			if result.Retained {
				*warnings = append(*warnings, key.code+" · 授权来源减少，当前目标仍由其他来源覆盖")
			} else {
				*warnings = append(*warnings, key.code+" · 当前范围没有目标，今后不再从已移除的来源获得权限")
			}
		} else if !result.Added && !result.Retained && !result.Removed && len(before.Branches) < len(after.Branches) {
			*warnings = append(*warnings, key.code+" · 当前范围没有目标，今后符合条件时可从新增来源获得权限")
		}
		for _, item := range items {
			item.lost = result.Removed && (item.reference || len(item.before.Required) > 0)
			item.gained = result.Added && (item.reference || len(item.after.Required) > 0)
		}
	}
	for code := range unknown {
		c.impact.UncertainActions = append(c.impact.UncertainActions, code)
	}
	slices.Sort(c.impact.UncertainActions)
	return nil
}

// Simulate self-reference after applying the entire change, including
// suspended and future grants. Disabling a role does not remove references.
func (c *change) projectedReference(subject d.Subject, permission access.Permission, checks []sourceCheck) d.Reference {
	if len(permission.ReferenceScopes) == 0 {
		return nil
	}
	var omit []string
	var pending []d.Binding
	for _, check := range checks {
		if check.record.Subject.Subject != subject {
			continue
		}
		switch c.req.Operation {
		case "SetRolePermissions":
			omit = append(omit, check.record.ID)
			for _, b := range check.record.Bindings {
				if !slices.Contains(c.impact.Removed, b.PermissionCode) {
					pending = append(pending, b)
				}
			}
		default:
			if check.next == nil {
				continue
			}
			omit = append(omit, check.record.ID)
			if check.next.Status != d.Revoked && (check.next.ValidUntil == nil || c.state.At.Before(*check.next.ValidUntil)) {
				pending = append(pending, check.next.Bindings...)
			}
		}
	}
	existing := c.reference(subject, permission, omit)
	return func(scope, id string) (bool, []string, string, error) {
		blocked, actions, stamp, e := existing(scope, id)
		if e != nil || blocked {
			return blocked, actions, stamp, e
		}
		for _, b := range pending {
			for _, g := range b.Groups {
				for _, cond := range g.Conditions {
					if cond.ScopeCode == scope && cond.Parameters.IdentifierList != nil && slices.Contains(cond.Parameters.IdentifierList.Values, id) {
						return true, actions, stamp, nil
					}
				}
			}
		}
		return false, actions, stamp, nil
	}
}

// Reference-only effects can change a retained operation. For example, a
// future data grant can immediately block a relationship change in another
// grant even though none of the data grant's own actions are effective yet.
func (c *change) referenceImpact(changes map[impactKey][]*coverageDelta, checks []sourceCheck, survivors map[d.Subject]map[string][]d.Branch) []*coverageDelta {
	switch c.req.Operation {
	case "SuspendGrant", "ResumeGrant", "DisableRole", "EnableRole":
		return nil
	}
	var indirect []*coverageDelta
	for index, check := range checks {
		subject := check.record.Subject.Subject
		for code, branches := range survivors[subject] {
			refs := c.policy.Catalog.Permissions[code].ReferenceScopes
			if len(refs) == 0 || len(branches) == 0 {
				continue
			}
			uses := func(g *d.GrantRecord) bool {
				if g == nil || g.Status == d.Revoked || (g.ValidUntil != nil && !c.state.At.Before(*g.ValidUntil)) {
					return false
				}
				for _, binding := range g.Bindings {
					if c.req.Operation == "SetRolePermissions" && !slices.Contains(c.impact.Removed, binding.PermissionCode) {
						continue
					}
					for _, group := range binding.Groups {
						for _, condition := range group.Conditions {
							if slices.Contains(refs, condition.ScopeCode) {
								return true
							}
						}
					}
				}
				return false
			}
			if !uses(&check.record) && !uses(check.next) {
				continue
			}
			key := impactKey{subject, code}
			if len(changes[key]) > 0 {
				changes[key][0].reference = true
				continue
			}
			delta := &coverageDelta{index: index, code: code, reference: true}
			changes[key] = []*coverageDelta{delta}
			indirect = append(indirect, delta)
		}
	}
	return indirect
}

func (c *change) removesReferences(removed []string) bool {
	for _, p := range c.policy.Catalog.Permissions {
		for _, scope := range p.ReferenceScopes {
			for _, code := range removed {
				if _, ok := c.policy.Catalog.Permissions[code].ScopeFor(c.policy.Catalog.Scopes[scope]); ok {
					return true
				}
			}
		}
	}
	return false
}

// Include the other surviving roles when explaining combinations. This
// warning is advisory and never substitutes for the single-branch decision.
func (c *change) combinationWarnings(checks []sourceCheck, survivors map[d.Subject]map[string][]d.Branch) {
	bindings := map[d.Subject][]d.Binding{}
	for _, check := range checks {
		subject := check.record.Subject.Subject
		if _, ok := bindings[subject]; !ok {
			bindings[subject] = nil
			for _, branches := range survivors[subject] {
				for _, b := range branches {
					bindings[subject] = append(bindings[subject], b.Required...)
				}
			}
		}
		var next *d.GrantRecord
		if check.addition {
			next = &check.record
		} else {
			next = check.next
		}
		if next != nil && next.RoleStatus == d.RoleEnabled {
			for _, b := range activeBindings(*next) {
				bindings[subject] = append(bindings[subject], b)
			}
		}
	}
	for _, combinations := range bindings {
		c.advise(combinations)
	}
}

func (c *change) advise(bindings []d.Binding) {
	for module, provider := range c.policy.Catalog.Providers {
		advisor, ok := provider.(d.CombinationAdvisor)
		if !ok {
			continue
		}
		codes, scopes := map[string]bool{}, map[string]bool{}
		for _, b := range bindings {
			if c.policy.Catalog.Permissions[b.PermissionCode].Module != module {
				continue
			}
			codes[b.PermissionCode] = true
			for _, group := range b.Groups {
				for _, condition := range group.Conditions {
					scopes[condition.ScopeCode] = true
				}
			}
		}
		if len(codes) == 0 {
			continue
		}
		for _, warning := range advisor.Notices(codes, scopes) {
			if !slices.Contains(c.impact.Warnings, warning) {
				c.impact.Warnings = append(c.impact.Warnings, warning)
			}
		}
	}
	slices.Sort(c.impact.Warnings)
}
