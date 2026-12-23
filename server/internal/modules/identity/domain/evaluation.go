package domain

import (
	"slices"
	"time"

	"stone-links/server/internal/access"
)

// Evaluate assembles dependencies before unioning across grants. valid
// contains only normalized, complete groups from this association generation.
func (c Catalog) Evaluate(g *GrantRecord, at time.Time, valid map[string]Binding, invalidScope bool) map[string]Branch {
	branches := map[string]Branch{}
	g.Causes = nil
	g.MissingPermissions = nil
	cause := func(condition bool, code string) {
		if condition {
			g.Causes = append(g.Causes, code)
		}
	}
	cause(g.Status == Revoked, "REVOKED")
	cause(g.ValidUntil != nil && !at.Before(*g.ValidUntil), "EXPIRED")
	cause(g.Status == Suspended, "SUSPENDED")
	cause(at.Before(g.ValidFrom), "SCHEDULED")
	cause(!g.Subject.Available, "SUBJECT_UNAVAILABLE")
	cause(g.RoleStatus != RoleEnabled || len(g.Current) == 0, "ROLE_UNAVAILABLE")
	available := len(g.Causes) == 0 && g.Status == Active
	cause(invalidScope, "INVALID_SCOPE")
	{
		for code, assoc := range g.Current {
			if g.Introduced[code] < 1 || g.Introduced[code] > g.AcceptedRoleVersion || valid[code].Generation != assoc || assoc == "" {
				g.MissingPermissions = append(g.MissingPermissions, code)
			}
		}
		slices.Sort(g.MissingPermissions)
		cause(len(g.MissingPermissions) > 0, "INCOMPLETE")
	}
	g.EffectiveState = "EFFECTIVE_STATE_EFFECTIVE"
	if len(g.Causes) > 0 {
		g.EffectiveState = "EFFECTIVE_STATE_" + g.Causes[0]
	}
	if !available {
		return branches
	}
	for code := range valid {
		b := Branch{Role: g.Role, GrantID: g.ID, GrantVersion: g.Version, RoleVersion: g.CurrentRoleVersion, From: &g.ValidFrom, Until: g.ValidUntil}
		used := map[string]bool{}
		var add func(string) bool
		add = func(k string) bool {
			if used[k] {
				return true
			}
			op, ok := c.Permissions[k]
			if !ok || !slices.Contains(op.SubjectKinds, g.Subject.Kind) {
				return false
			}
			binding, ok := valid[k]
			if !ok || binding.Generation == "" || g.Current[k] != binding.Generation || g.Introduced[k] < 1 || g.Introduced[k] > g.AcceptedRoleVersion {
				return false
			}
			used[k] = true
			b.Required = append(b.Required, binding)
			if len(op.ScopeRules) > 0 && op.ScopeRules[0].RequiresSource {
				if binding.Mode != Scoped || len(binding.Groups) != 1 || len(binding.Groups[0].Conditions) != 1 {
					return false
				}
				required := op.SourceRequirement(binding.Groups[0].Conditions[0].ScopeCode)
				if required == "" || !add(required) {
					return false
				}
			}
			for _, parent := range op.Dependencies {
				if k == access.UserCreate && !HasCreateRead(valid[parent]) {
					return false
				}
				if !add(parent) {
					return false
				}
			}
			return true
		}
		if add(code) {
			branches[code] = b
		}
	}
	if len(branches) == 0 && len(g.Causes) == 0 {
		g.Causes = []string{"INCOMPLETE"}
		g.EffectiveState = "EFFECTIVE_STATE_INCOMPLETE"
	}
	return branches
}
func Overlap(a, b []Binding) bool {
	if len(a) != len(b) {
		return false
	}
	for i, v := range a {
		if v.Generation != b[i].Generation || Digest(v) != Digest(b[i]) {
			return false
		}
	}
	return true
}
func (p Plan) MatchesUser(u User) bool {
	if p.Subject.Kind != UserKind || u.ID == "" {
		return false
	}
	ok, err := Filter(p, func(c Condition) (bool, error) {
		if c.ScopeCode == access.AllAccounts {
			return true, nil
		}
		if p.Subject.ID == u.ID || u.Sensitive {
			return false, nil
		}
		switch c.ScopeCode {
		case access.AllUsers:
			return true, nil
		case access.CreatedUsers:
			return u.CreatedBy == p.Subject.ID, nil
		case access.SelectedUsers:
			if c.Parameters.IdentifierList != nil {
				return slices.Contains(c.Parameters.IdentifierList.Values, u.ID), nil
			}
		}
		return false, Fail("DEPENDENCY_UNAVAILABLE")
	}, func(v []bool) bool { return !slices.Contains(v, false) }, func(v []bool) bool { return slices.Contains(v, true) })
	return err == nil && ok
}
