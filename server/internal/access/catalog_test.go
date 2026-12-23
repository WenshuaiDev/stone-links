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
	for _, role := range c.Roles {
		if !slices.IsSorted(role.Permissions) {
			t.Fatal("unnormalized role")
		}
		for _, code := range role.Permissions {
			for _, dep := range c.Permissions[code].Dependencies {
				if !slices.Contains(role.Permissions, dep) {
					t.Fatal("dependency missing", code)
				}
			}
		}
	}
	if c.Permissions[AuditAuthorizationRead].ProtectTarget || !c.Permissions[GrantCreate].ProtectTarget ||
		!slices.Equal(c.Permissions[UserResetPassword].Dependencies, []string{UserRead}) {
		t.Fatal("account-control semantics")
	}
	for code := range c.Permissions {
		if len(c.Digests[code]) != 64 {
			t.Fatal("missing semantic digest", code)
		}
	}
}

func TestSharedAndUnassignedActions(t *testing.T) {
	m := optionalModule("alpha")
	roles := append(builtinRoles(), Role{Code: "alpha.reader", Name: "读者", Permissions: []string{AuditAuthorizationRead, "alpha.read"}},
		Role{Code: "alpha.audit", Name: "审查员", Permissions: []string{AuditAuthorizationRead}})
	m.Permissions = append(m.Permissions, Permission{Code: "alpha.unused", Name: "未分配", Module: "alpha", Version: 1, SubjectKinds: []string{UserKind}})
	c, err := build([]Module{identityModule(), m}, roles)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range c.Roles {
		if slices.Contains(r.Permissions, "alpha.unused") != r.SystemManaged {
			t.Fatal("unused permission assigned")
		}
	}
	for _, r := range roles {
		slices.Reverse(r.Permissions)
	}
	slices.Reverse(roles)
	reordered, err := build([]Module{identityModule(), m}, roles)
	if err != nil || reordered.Digest != c.Digest {
		t.Fatal("ordering changed catalog", err)
	}
	m.Roles = []Role{{Code: "alpha.chosen", Name: "按模块装配", Permissions: []string{"alpha.read"}}}
	selected, err := Freeze([]Module{m})
	if err != nil || selected.Roles["alpha.chosen"].Code == "" {
		t.Fatal("missing selected role", err)
	}
	m.Roles[0].Permissions = append(m.Roles[0].Permissions, "alpha.unknown")
	if _, err := Freeze([]Module{m}); err == nil {
		t.Fatal("truncated optional role")
	}
	m.Roles = nil
	m.Permissions[0].SubjectKinds = []string{ApplicationKind}
	if _, err := build([]Module{identityModule(), m}, roles); err == nil {
		t.Fatal("disjoint subject kinds")
	}
	m.Permissions[0].Dependencies = []string{"alpha.read"}
	if _, err := Freeze([]Module{m}); err == nil {
		t.Fatal("cycle")
	}
}

func optionalModule(namespace string) Module {
	code := namespace + ".read"
	return Module{
		Module: namespace, Version: 1,
		Permissions: []Permission{{
			Code: code, Module: namespace, Name: "读取", Version: 1, SubjectKinds: []string{UserKind},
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
		if slices.Contains(r.Permissions, "alpha.read") != r.SystemManaged || slices.Contains(r.Permissions, "beta.read") != r.SystemManaged {
			t.Fatal("optional action granted to built-in role")
		}
	}
	a.Permissions[0].SubjectKinds[0] = ApplicationKind
	a.RPCs["/alpha.v1.Data/Get"] = "beta.read"
	first.Roles[maintenanceRole].Permissions[0] = "alpha.read"
	if first.Permissions["alpha.read"].SubjectKinds[0] != UserKind || first.RPCs["/alpha.v1.Data/Get"] != "alpha.read" || slices.Contains(second.Roles[maintenanceRole].Permissions, "alpha.read") {
		t.Fatal("mutable input or shared built-in definitions")
	}
	single, err := Freeze([]Module{b})
	if err != nil || single.Permissions["alpha.read"].Code != "" {
		t.Fatal("unselected module present", err)
	}
}

func TestInvalidBuiltinAssignments(t *testing.T) {
	for name, edit := range map[string]func(*Role){
		"duplicate role":     func(r *Role) { r.Code = "alpha.sample" },
		"duplicate name":     func(r *Role) { r.Name = "Cafe\u0301  Reader" },
		"reserved namespace": func(r *Role) { r.Code = "custom.forged" },
		"unknown permission": func(r *Role) { r.Permissions = []string{"identity.unknown"} },
		"missing dependency": func(r *Role) { r.Permissions = []string{UserUpdate} },
		"duplicate action":   func(r *Role) { r.Permissions = []string{UserRead, UserRead} },
	} {
		t.Run(name, func(t *testing.T) {
			role := Role{Code: "alpha.reader", Name: "数据查阅", Permissions: []string{UserRead}}
			edit(&role)
			roles := append(builtinRoles(), Role{Code: "alpha.sample", Name: "Café reader", Permissions: []string{UserRead}}, role)
			if _, err := build([]Module{identityModule(), optionalModule("alpha")}, roles); err == nil {
				t.Fatal("unsafe role accepted")
			}
		})
	}
	ordinary, _ := initialGrants()
	roles := builtinRoles()
	m := identityModule()
	m.Permissions = slices.DeleteFunc(m.Permissions, func(p Permission) bool { return p.Code == GrantCreate })
	for i := range roles {
		roles[i].Permissions = slices.DeleteFunc(roles[i].Permissions, func(k string) bool { return k == GrantCreate })
	}
	if _, err := build([]Module{m}, roles); err == nil {
		t.Fatal("missing maintenance action accepted")
	}
	roles = builtinRoles()
	idx := slices.IndexFunc(roles, func(r Role) bool { return r.Code == ordinary[0].RoleCode })
	roles[idx].Permissions = append(roles[idx].Permissions, AuditAuthorizationRead)
	if _, err := build([]Module{identityModule()}, roles); err == nil {
		t.Fatal("protected ordinary grant accepted")
	}
	if _, err := build([]Module{identityModule()}, slices.Delete(roles, idx, idx+1)); err == nil {
		t.Fatal("incomplete initial roles accepted")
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
		"role":        func(_ Module, r []Role) { r[0].Name = "重命名样例" },
		"assignment": func(_ Module, r []Role) {
			idx := slices.IndexFunc(r, func(role Role) bool { return role.Code == maintenanceRole })
			r[idx].Permissions = append(r[idx].Permissions, SelfRead)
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
	m.Scopes = append(m.Scopes, ScopeDefinition{Code: "records.item.all", Domain: p.ScopeDomain, Module: m.Module, Version: 1, Name: "全部", ParameterType: ParameterType("none"), EditorKey: "identity.none", Capabilities: []string{"MATCH", "FILTER", "ALL"}})
	p.FullScope = []string{"records.item.all"}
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

func TestManagedRoleFollowsOnlyHumanActions(t *testing.T) {
	m := optionalModule("library")
	m.Permissions[0].SubjectKinds = []string{UserKind, ApplicationKind}
	m.Permissions = append(m.Permissions, Permission{
		Code: "library.worker", Module: m.Module, Name: "后台任务", Version: 1, SubjectKinds: []string{ApplicationKind},
	})
	c, err := Freeze([]Module{m})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(c.First, []InitialGrant{{RoleCode: personalRole}, {RoleCode: SuperRole}}) ||
		!slices.Equal(c.Ordinary, []InitialGrant{{RoleCode: personalRole}}) {
		t.Fatal("incorrect initial bindings")
	}
	r := c.Roles[SuperRole]
	if !r.SystemManaged || !slices.Contains(r.Permissions, "library.read") ||
		slices.Contains(r.Permissions, "library.worker") || len(r.Permissions) != len(c.Permissions)-1 {
		t.Fatal("managed role did not cover exactly the human catalog")
	}
	m.Roles = []Role{{Code: "library.manager", Name: "图书管理", SystemManaged: true, Permissions: []string{"library.read"}}}
	if _, err := Freeze([]Module{m}); err == nil {
		t.Fatal("module registered a second managed role")
	}
}

func TestManagedFullScopesRequired(t *testing.T) {
	for _, invalid := range [][]string{nil, {"unknown.scope"}, {AllUsers}, {SelectedUsers}, {CreatedUsers}, {AllAccounts, AllAccounts}} {
		m := identityModule()
		for i, p := range m.Permissions {
			if p.Code == UserRead {
				m.Permissions[i].FullScope = invalid
			}
		}
		if _, err := build([]Module{m}, builtinRoles()); err == nil {
			t.Fatal("accepted incomplete account coverage", invalid)
		}
	}
}
