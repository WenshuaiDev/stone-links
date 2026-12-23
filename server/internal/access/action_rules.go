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
	for _, codes := range [][]string{p.Projections, p.ReferenceScopes} {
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
