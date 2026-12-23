package access

import (
	"slices"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

// Role is a catalog definition. IDs and association generations live in the database.
type Role struct {
	Code, Name, Description string
	Permissions             []string
	SystemManaged           bool
}

// InitialGrant is consumed only at account creation.
type InitialGrant struct {
	RoleCode string
}

func NormalizeRoleName(name string) string {
	return norm.NFC.String(strings.Join(strings.Fields(name), " "))
}

func RoleNameKey(name string) string {
	return cases.Fold().String(NormalizeRoleName(name))
}

// HumanPermissions includes shared actions and excludes application-only ones.
// It is also the completeness check for an installed managed role.
func (c Catalog) HumanPermissions() []string {
	var codes []string
	for code, p := range c.Permissions {
		if slices.Contains(p.SubjectKinds, UserKind) {
			codes = append(codes, code)
		}
	}
	slices.Sort(codes)
	return codes
}

func (c Catalog) registerRoles(roles []Role) error {
	names := map[string]bool{}
	for _, r := range roles {
		module, _, _ := strings.Cut(r.Code, ".")
		if !validLabel(r.Name) {
			return invalid(r.Code)
		}
		r.Name = NormalizeRoleName(r.Name)
		name := RoleNameKey(r.Name)
		if !validCode(r.Code, module) || module == "custom" || c.Roles[r.Code].Code != "" ||
			len(r.Permissions) == 0 || (!r.SystemManaged && len(r.Permissions) > 100) || names[name] ||
			utf8.RuneCountInString(r.Name) > 64 || utf8.RuneCountInString(r.Description) > 256 ||
			r.Description != "" && !validLabel(r.Description) {
			return invalid(r.Code)
		}
		names[name] = true
		r.Permissions = slices.Clone(r.Permissions)
		slices.Sort(r.Permissions)
		human, app := true, true
		for i, code := range r.Permissions {
			p, ok := c.Permissions[code]
			if !ok || i > 0 && code == r.Permissions[i-1] {
				return invalid(code)
			}
			human = human && slices.Contains(p.SubjectKinds, UserKind)
			app = app && slices.Contains(p.SubjectKinds, ApplicationKind)
			if !p.AllowsRole(func(required string) bool { return slices.Contains(r.Permissions, required) }) {
				return invalid(code)
			}
		}
		if !human && !app {
			return invalid(r.Code)
		}
		c.Roles[r.Code] = r
	}
	return nil
}

func (c Catalog) validateInitial(grants []InitialGrant, required []string, exact bool) error {
	roles, actions := map[string]bool{}, map[string]bool{}
	for _, g := range grants {
		role, ok := c.Roles[g.RoleCode]
		if !ok || roles[g.RoleCode] {
			return invalid(g.RoleCode)
		}
		roles[g.RoleCode] = true

		for _, code := range role.Permissions {
			p := c.Permissions[code]
			if !slices.Contains(p.SubjectKinds, UserKind) || p.ScopeRequired && !role.SystemManaged ||
				exact && (p.RiskLevel == RiskProtected || p.Module != "identity") {
				return invalid(code)
			}

			actions[code] = true
		}
		if role.SystemManaged && exact {
			return invalid(g.RoleCode)
		}
	}
	for _, code := range required {
		if !actions[code] {
			return invalid(code)
		}
	}
	if exact && len(actions) != len(required) {
		return invalid("ordinary initial permissions")
	}
	return nil
}
