package access

import (
	"maps"
	"slices"
	"testing"
)

func TestBuiltinRolesAndDependencies(t *testing.T) {
	c, err := Freeze(nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Roles) != 2 || len(c.Permissions) != 29 || len(c.Scopes) != 3 {
		t.Fatalf("got %d roles, %d actions and %d scopes", len(c.Roles), len(c.Permissions), len(c.Scopes))
	}
	member, admin := c.Roles[MemberRole], c.Roles[AdminRole]
	if member.Kind != MemberKind || admin.Kind != AdminKind || len(admin.Permissions) != 25 ||
		!slices.Equal(member.Permissions, []string{SelfRead, SelfPermissions, SelfChangePassword, SelfLogout}) {
		t.Fatalf("unexpected roles %+v", c.Roles)
	}
	assignable := []string{UserRead, UserUpdate, UserCreate, UserEnable, UserDisable, UserRevokeSessions}
	for code, p := range c.Permissions {
		if p.Assignable != slices.Contains(assignable, code) || len(c.Digests[code]) != 64 || admin.Allows(code) == member.Allows(code) {
			t.Fatalf("incorrect action %s", code)
		}
		if p.Assignable && code != UserRead && !slices.Equal(p.Dependencies, []string{UserRead}) {
			t.Fatalf("missing user.read dependency for %s", code)
		}
	}
}

func optionalModule(namespace string) Module {
	code := namespace + ".read"
	return Module{
		Module: namespace, Version: 1,
		Permissions: []Permission{{
			Code: code, Module: namespace, Name: "读取", Version: 1, Assignable: true, SubjectKinds: []string{UserKind},
		}},
		RPCs: map[string]string{"/" + namespace + ".v1.Data/Get": code},
	}
}

func TestSelectedModulesAreIsolated(t *testing.T) {
	a, b := optionalModule("alpha"), optionalModule("beta")
	first, err := Freeze([]Module{a, b})
	if err != nil {
		t.Fatal(err)
	}
	second, err := Freeze([]Module{b, a})
	if err != nil || first.Digest != second.Digest {
		t.Fatalf("assembly order changed the catalog: %v", err)
	}
	for _, r := range first.Roles {
		if r.Allows("alpha.read") || r.Allows("beta.read") {
			t.Fatal("optional action granted to built-in role")
		}
	}
	a.Permissions[0].SubjectKinds[0] = ApplicationKind
	a.RPCs["/alpha.v1.Data/Get"] = "beta.read"
	first.Roles[AdminRole].Permissions[0] = "alpha.read"
	if first.Permissions["alpha.read"].SubjectKinds[0] != UserKind || first.RPCs["/alpha.v1.Data/Get"] != "alpha.read" || second.Roles[AdminRole].Allows("alpha.read") {
		t.Fatal("mutable input or shared built-in definitions")
	}
	single, err := Freeze([]Module{b})
	if err != nil || len(single.Permissions) != 30 || single.Permissions["alpha.read"].Code != "" {
		t.Fatal("unselected module present", err)
	}
}

func TestInvalidBuiltinAssignments(t *testing.T) {
	for name, edit := range map[string]func([]Role){
		"duplicate role":            func(r []Role) { r[1] = r[0] },
		"duplicate name":            func(r []Role) { r[1].Name = r[0].Name },
		"mismatched kind":           func(r []Role) { r[0].Kind = AdminKind },
		"unknown permission":        func(r []Role) { r[1].Permissions = append(r[1].Permissions, "identity.unknown") },
		"missing action":            func(r []Role) { r[1].Permissions = r[1].Permissions[1:] },
		"duplicate action":          func(r []Role) { r[1].Permissions = append(r[1].Permissions, SelfRead) },
		"unrelated business action": func(r []Role) { r[1].Permissions = append(r[1].Permissions, "alpha.read") },
		"protected member action": func(r []Role) {
			i := slices.Index(r[1].Permissions, UserResetPassword)
			r[1].Permissions = slices.Delete(r[1].Permissions, i, i+1)
			r[0].Permissions = append(r[0].Permissions, UserResetPassword)
		},
	} {
		t.Run(name, func(t *testing.T) {
			roles := builtinRoles()
			edit(roles)
			if _, err := build([]Module{identityModule(), optionalModule("alpha")}, roles); err == nil {
				t.Fatal("unsafe role accepted")
			}
		})
	}
	if _, err := build([]Module{identityModule()}, builtinRoles()[:1]); err == nil {
		t.Fatal("missing administrator role accepted")
	}
}

func TestSemanticAndFullDigests(t *testing.T) {
	base, err := Freeze(nil)
	if err != nil {
		t.Fatal(err)
	}
	for name, edit := range map[string]func(Module, []Role){
		"name":        func(m Module, _ []Role) { m.Permissions[0].Name = "查看我的资料" },
		"description": func(m Module, _ []Role) { m.Permissions[1].Description = "本人现有权限" },
		"order":       func(m Module, _ []Role) { m.Permissions[2].SortOrder = 100 },
		"scope name":  func(m Module, _ []Role) { m.Scopes[0].Name = "所有目标" },
		"role":        func(_ Module, r []Role) { r[0].Name = "普通成员" },
		"assignment": func(_ Module, r []Role) {
			r[0].Permissions = r[0].Permissions[1:]
			r[1].Permissions = append(r[1].Permissions, SelfRead)
		},
	} {
		t.Run(name, func(t *testing.T) {
			m, roles := identityModule(), builtinRoles()
			edit(m, roles)
			updated, err := build([]Module{m}, roles)
			if err != nil || updated.Digest == base.Digest || !maps.Equal(base.Digests, updated.Digests) ||
				!maps.Equal(base.ScopeDigests, updated.ScopeDigests) {
				t.Fatal("catalog-only change mishandled", err)
			}
		})
	}
	for name, edit := range map[string]func(Module){
		"version":          func(m Module) { m.Permissions[0].Version++ },
		"dependency":       func(m Module) { m.Permissions[0].Dependencies = []string{SelfPermissions} },
		"scope constraint": func(m Module) { m.Scopes[1].Constraints.MaximumCount-- },
	} {
		t.Run(name, func(t *testing.T) {
			m := identityModule()
			edit(m)
			updated, err := build([]Module{m}, builtinRoles())
			if err != nil || updated.Digest == base.Digest || maps.Equal(base.Digests, updated.Digests) {
				t.Fatal("undetected semantic change", err)
			}
		})
	}
}

func TestDependencyUpgradeRequiresDependentVersions(t *testing.T) {
	m := optionalModule("records")
	// export -> update -> read, plus an unrelated action.
	for _, action := range []string{"update", "export", "count"} {
		p := m.Permissions[0]
		p.Code = m.Module + "." + action
		if action != "count" {
			p.Dependencies = []string{m.Permissions[len(m.Permissions)-1].Code}
		}
		m.Permissions = append(m.Permissions, p)
	}
	freeze := func() Catalog {
		c, err := Freeze([]Module{m})
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	before := freeze()
	for i, dependent := range []string{"records.update", "records.export"} {
		m.Permissions[i].Version++
		next := freeze()
		if next.Digests[dependent] == before.Digests[dependent] ||
			next.Permissions[dependent].Version != before.Permissions[dependent].Version {
			t.Fatalf("%s did not detect the upgrade of %s", dependent, m.Permissions[i].Code)
		}
		if next.Digests["records.count"] != before.Digests["records.count"] {
			t.Fatal("upgrade affected unrelated action")
		}
		before = next
	}
}

func TestScopeSemanticsIndependentOfPermissionVersions(t *testing.T) {
	m := optionalModule("records")
	const code = "records.item.status"
	m.Scopes = []ScopeDefinition{{
		Code: code, Module: m.Module, Domain: "records.item", Version: 1,
		Name: "状态", ParameterType: "PARAMETER_TYPE_ENUM", EditorKey: "identity.enum",
		Capabilities: []string{"MATCH", "FILTER"}, Options: []Option{{Value: "active", Label: "启用"}},
	}}
	p := &m.Permissions[0]
	p.ScopeDomain, p.ScopeRequired = m.Scopes[0].Domain, true
	freeze := func() Catalog {
		c, err := Freeze([]Module{m})
		if err != nil {
			t.Fatal(err)
		}
		if len(c.ScopeDigests) != len(c.Scopes) || len(c.ScopeDigests[code]) != 64 {
			t.Fatal("missing scope digest")
		}
		return c
	}
	base := freeze()
	m.Scopes[0].Options[0].Label = "启用中"
	display := freeze()
	if base.Digest == display.Digest || !maps.Equal(base.ScopeDigests, display.ScopeDigests) ||
		!maps.Equal(base.Digests, display.Digests) || display.Scopes[code].Options[0].Label != "启用中" {
		t.Fatal("display metadata must not affect semantic digests")
	}
	p.Version++
	upgraded := freeze()
	if !maps.Equal(base.ScopeDigests, upgraded.ScopeDigests) {
		t.Fatal("permission version changed the scope digest")
	}
	m.Scopes[0].Options[0].Value = "disabled"
	drifted := freeze()
	if upgraded.ScopeDigests[code] == drifted.ScopeDigests[code] || upgraded.Digests[p.Code] == drifted.Digests[p.Code] {
		t.Fatal("scope drift must be visible even after a permission upgrade")
	}
}
