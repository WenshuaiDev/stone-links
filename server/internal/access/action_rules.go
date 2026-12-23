package access

import "slices"

func (c Catalog) validRules(p Permission) bool {
	if p.MaxGroups < 0 || p.MaxGroups > 10 || !p.ScopeRequired && (len(p.ScopeRules) > 0 || p.MaxGroups != 0) {
		return false
	}
	seen := map[string]bool{}
	slots := map[string]bool{}
	for _, r := range p.ScopeRules {
		s := c.Scopes[r.Code]
		if seen[r.Code] || s.Module != p.Module || s.Domain != p.ScopeDomain || r.GroupSlot != "" && !validLabel(r.GroupSlot) {
			return false
		}
		seen[r.Code] = true
		slots[r.GroupSlot] = true
	}
	if len(slots) > 8 || slots[""] && len(slots) > 1 || !slots[""] && slices.ContainsFunc(p.ScopeRules, func(r ScopeRule) bool { return r.Standalone }) {
		return false
	}
	for _, codes := range [][]string{p.Projections, p.ReferenceScopes, p.DisplayActions} {
		clear(seen)
		for _, code := range codes {
			if seen[code] {
				return false
			}
			seen[code] = true
		}
	}
	for _, code := range p.ReferenceScopes {
		s := c.Scopes[code]
		if s.Module != p.Module || s.ParameterType != ParameterType("identifierList") {
			return false
		}
	}
	return true
}

// ScopeFor is used by the catalog, draft validation and runtime resolver.
func (p Permission) ScopeFor(s ScopeDefinition) (ScopeDefinition, bool) {
	if !p.ScopeRequired || s.Domain != p.ScopeDomain || s.Module != p.Module {
		return ScopeDefinition{}, false
	}
	if len(p.ScopeRules) == 0 {
		s.MaxGroups = p.MaxGroups
		return s, true
	}
	for _, rule := range p.ScopeRules {
		if rule.Code == s.Code {
			s.GroupSlot = rule.GroupSlot
			s.Standalone = rule.Standalone
			s.RequiresPermission = p.SourceRequirement(s.Code)
			s.MaxGroups = p.MaxGroups
			if s.MaxGroups == 0 {
				s.MaxGroups = 10
			}
			return s, true
		}
	}
	return ScopeDefinition{}, false
}

func (p Permission) ValidGroup(codes map[string]bool) bool {
	if len(codes) == 0 || len(codes) > 8 {
		return false
	}
	if len(p.ScopeRules) == 0 {
		return true
	}
	slots := map[string]int{}
	found := 0
	for _, r := range p.ScopeRules {
		if _, seen := slots[r.GroupSlot]; r.GroupSlot != "" && !seen {
			slots[r.GroupSlot] = 0
		}
		if !codes[r.Code] {
			continue
		}
		if r.Standalone && len(codes) > 1 {
			return false
		}
		found++
		if r.GroupSlot != "" {
			slots[r.GroupSlot]++
		}
	}
	for _, n := range slots {
		if n != 1 {
			return false
		}
	}
	return found == len(codes)
}

func supportsKinds(from, to Permission) bool {
	return !slices.ContainsFunc(from.SubjectKinds, func(kind string) bool { return !slices.Contains(to.SubjectKinds, kind) })
}

// Source dependencies are alternatives at role-configuration time. At
// grant time exactly one standalone condition chooses the prerequisite.
func (p Permission) AllowsRole(has func(string) bool) bool {
	for _, code := range p.Dependencies {
		if !has(code) {
			return false
		}
	}
	conditional := false
	for _, dep := range p.ConditionalDependencies {
		if dep.ScopeCode != "" {
			conditional = true
			if has(dep.PermissionCode) {
				return true
			}
		}
	}
	return !conditional
}

func (p Permission) SourceRequirement(scope string) string {
	for _, dep := range p.ConditionalDependencies {
		if dep.ScopeCode != "" && dep.ScopeCode == scope {
			return dep.PermissionCode
		}
	}
	return ""
}
func (p Permission) UsesPurpose(code string) bool {
	return slices.ContainsFunc(p.ConditionalDependencies, func(d ConditionalDependency) bool { return d.Purpose != "" && d.PermissionCode == code })
}

func (c Catalog) validConditional(p Permission, seen map[string]bool, visit func(string) bool) bool {
	sources, purposes := map[string]bool{}, map[string]bool{}
	for _, dep := range p.ConditionalDependencies {
		q := c.Permissions[dep.PermissionCode]
		if !dep.SameGrant || seen[dep.PermissionCode] || q.Module != p.Module || q.ScopeDomain != dep.Domain ||
			!supportsKinds(p, q) || (dep.ScopeCode == "") == (dep.Purpose == "") || !visit(dep.PermissionCode) {
			return false
		}
		seen[dep.PermissionCode] = true
		if dep.ScopeCode != "" {
			if p.MaxGroups != 1 || sources[dep.ScopeCode] || !slices.ContainsFunc(p.ScopeRules, func(r ScopeRule) bool { return r.Standalone && r.Code == dep.ScopeCode }) {
				return false
			}
			sources[dep.ScopeCode] = true
		} else {
			if !validLabel(dep.Purpose) || purposes[dep.Purpose] || q.ScopeDomain != p.ScopeDomain {
				return false
			}
			purposes[dep.Purpose] = true
		}
	}
	// An unaccounted source must never degrade to unconditional access.
	if len(sources) > 0 && len(sources) != len(p.ScopeRules) {
		return false
	}
	for _, rule := range p.ScopeRules {
		if rule.RequiresSource != sources[rule.Code] {
			return false
		}
	}
	return true
}

// A module must explicitly describe complete coverage. Never infer it from
// a label, the first scope in a list, or the existence of an unfiltered API.
func (c Catalog) validFullScope(p Permission) bool {
	if !p.ScopeRequired || !slices.Contains(p.SubjectKinds, UserKind) {
		return len(p.FullScope) == 0
	}
	seen := map[string]bool{}
	for _, code := range p.FullScope {
		scope, ok := p.ScopeFor(c.Scopes[code])
		if !ok || seen[code] || code == AllUsers || scope.ParameterType != ParameterType("none") {
			return false
		}
		// On create the scope describes the newly created record, not a
		// subset of pre-existing targets.
		soleCreationRule := p.InspectionMode == "INSPECTION_MODE_CREATE" && len(p.ScopeRules) == 1
		if !soleCreationRule && !slices.Contains(scope.Capabilities, "ALL") {
			return false
		}
		seen[code] = true
	}
	return p.ValidGroup(seen)
}
