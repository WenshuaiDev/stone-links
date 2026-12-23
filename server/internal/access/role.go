package access

import (
	"slices"
	"strings"
	"unicode/utf8"
)

const (
	MemberKind = "MEMBER"
	AdminKind  = "ADMIN"
)

// Role is a protected role definition. The database owns IDs and user grants.
type Role struct {
	Code, Kind, Name, Description string
	Permissions                   []string
}

// Every built-in action has one explicit owner. Optional modules require
// separate grants, including when the user is a platform administrator.
func (c Catalog) registerRoles(roles []Role) error {
	kinds := map[string]string{MemberRole: MemberKind, AdminRole: AdminKind}
	if len(roles) != len(kinds) {
		return invalid("built-in roles")
	}
	assigned := map[string]string{}
	names := map[string]bool{}
	for _, r := range roles {
		name := strings.ToLower(strings.TrimSpace(r.Name))
		if r.Kind == "" || kinds[r.Code] != r.Kind || c.Roles[r.Code].Code != "" ||
			len(r.Permissions) == 0 || !validLabel(r.Name) || names[name] ||
			utf8.RuneCountInString(r.Name) > 64 || utf8.RuneCountInString(r.Description) > 256 {
			return invalid(r.Code)
		}
		names[name] = true
		for _, code := range r.Permissions {
			p, ok := c.Permissions[code]
			if !ok || p.Module != "identity" || assigned[code] != "" || !slices.Contains(p.SubjectKinds, UserKind) {
				return invalid(code)
			}
			if r.Kind == MemberKind && (p.RiskLevel != RiskNormal || p.Assignable || p.ScopeRequired) {
				return invalid(code)
			}
			for _, required := range p.Dependencies {
				if !slices.Contains(r.Permissions, required) {
					return invalid(code)
				}
			}
			assigned[code] = r.Code
		}
		r.Permissions = slices.Clone(r.Permissions)
		c.Roles[r.Code] = r
	}
	for code, p := range c.Permissions {
		if p.Module == "identity" && assigned[code] == "" {
			return invalid(code)
		}
	}
	return nil
}

func (r Role) Allows(code string) bool {
	return slices.Contains(r.Permissions, code)
}
