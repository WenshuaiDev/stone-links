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
	cause(g.RoleStatus != RoleEnabled || g.Kind == CustomGrant && len(g.Current) == 0, "ROLE_UNAVAILABLE")
	available := len(g.Causes) == 0 && g.Status == Active
	cause(invalidScope, "INVALID_SCOPE")
	if g.Kind == CustomGrant {
		for code, assoc := range g.Current {
			if !slices.ContainsFunc(g.Bindings, func(b Binding) bool { return b.PermissionCode == code && b.Generation == assoc }) {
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
	if !available || g.Kind != CustomGrant {
		return branches
	}
	for code := range valid {
		b := Branch{Role: g.Role, GrantID: g.ID, From: &g.ValidFrom, Until: g.ValidUntil}
		used := map[string]bool{}
		var add func(string) bool
		add = func(k string) bool {
			if used[k] {
				return true
			}
			op, ok := c.Permissions[k]
			if !ok || !op.Assignable || !slices.Contains(op.SubjectKinds, g.Subject.Kind) {
				return false
			}
			binding, ok := valid[k]
			if !ok || binding.Generation == "" || g.Current[k] != binding.Generation {
				return false
			}
			used[k] = true
			b.Required = append(b.Required, binding)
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
	if p.Subject.Kind != UserKind || p.Subject.ID == u.ID || u.Role != Member {
		return false
	}
	ok, err := Filter(p, func(c Condition) (bool, error) {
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
