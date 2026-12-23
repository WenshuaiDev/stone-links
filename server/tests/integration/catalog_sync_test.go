//go:build integration

package integration

import (
	"slices"
	"testing"
	"time"

	"stone-links/server/internal/access"
	"stone-links/server/internal/modules/identity"
	"stone-links/server/internal/modules/identity/adapter/outbound/postgres"
	"stone-links/server/internal/modules/identity/domain"
	in "stone-links/server/internal/modules/identity/port/inbound"
)

func TestCatalogAtomicInstallAndReadiness(t *testing.T) {
	db, runtime, installer := newEmptySchema(t)
	f := &fixture{maintenance: db, t: t}
	def, err := domain.Freeze(nil)
	check(t, err)
	store := postgres.New(runtime, time.Second)
	syncCatalog := func() error { return identity.SyncCatalog(ctx, installer, nil, nil) }
	if store.CatalogReady(ctx, def) {
		t.Fatal("schema without catalog became ready")
	}
	restore := f.reject("role_permissions", "")
	err = syncCatalog()
	restore()
	if err == nil {
		t.Fatal("faulted installation succeeded")
	}
	for _, table := range []string{"permissions", "permission_dependencies", "scope_versions", "roles", "role_permissions", "audit_logs"} {
		f.expectCount(0, "SELECT count(*) FROM "+table)
	}
	f.expectCount(1, "SELECT count(*) FROM authorization_state WHERE revision=1 AND catalog_digest=''")
	results := make(chan error, 4)
	for range cap(results) {
		go func() { results <- syncCatalog() }()
	}
	for range cap(results) {
		check(t, <-results)
	}
	f.expectCount(1, "SELECT revision FROM authorization_state")
	f.expectCount(0, "SELECT count(*) FROM audit_logs")
	if !store.CatalogReady(ctx, def) {
		t.Fatal("concurrent installation did not converge")
	}
	// A matching digest must never hide a missing built-in association.
	f.exec("DELETE FROM role_permissions WHERE permission_id=(SELECT id FROM permissions WHERE code=?)", access.SelfRead)
	if store.CatalogReady(ctx, def) || syncCatalog() == nil {
		t.Fatal("missing built-in association accepted")
	}
	f.expectCount(1, "SELECT revision FROM authorization_state")
}

func TestCatalogLifecycleAndCustomGrants(t *testing.T) {
	db, runtime, installer := newMigratedSchema(t)
	f := newFixtureIn(t, db, runtime)
	const code = "library.item.read"
	ext := in.Extension{Definition: access.Module{
		Module: "library", Version: 1,
		Permissions: []access.Permission{
			{Module: "library", Code: code, Name: "查阅", Version: 1, SubjectKinds: []string{access.UserKind}, Assignable: true},
		},
		RPCs: map[string]string{"/library.v1.Items/List": code},
	}}
	syncCatalog := func() error { return identity.SyncCatalog(ctx, installer, []in.Extension{ext}, nil) }
	install := func() {
		t.Helper()
		check(t, syncCatalog())
		f.config.Extensions = []in.Extension{ext}
		f.service = f.makeService(runtime, redisClient)
		if !f.service.CatalogReady(ctx) {
			t.Fatal("catalog not ready after sync")
		}
	}
	install()
	f.a = f.seed("catalog-admin", domain.Admin, domain.Enabled, true)
	f.u = f.seed("catalog-user", domain.Member, domain.Enabled, true)
	f.admin, f.member = f.device(f.a), f.device(f.u)
	if slices.Contains(f.admin.Principal.Permissions, code) || len(f.admin.Principal.Permissions) != 29 || len(f.member.Principal.Permissions) != 4 {
		t.Fatal("business permission leaked into a built-in role")
	}
	role := f.role("查阅员", code)
	g := f.commit(grantTo(role, f.u.ID, domain.Binding{PermissionCode: code, Mode: domain.Global})).Grant
	assertAccess := func(want bool) {
		t.Helper()
		got := slices.Contains(f.auth(f.member, in.GetMe, "").Principal.Permissions, code)
		if got != want {
			t.Fatalf("custom permission got=%t want=%t", got, want)
		}
		f.expectCount(role.Version, "SELECT version FROM roles WHERE id=?", role.ID)
		f.expectCount(1, "SELECT count(*) FROM grants WHERE id=? AND status='ACTIVE' AND version=1", g.ID)
	}
	assertAccess(true)
	// Even a legitimate catalog update cannot edit a custom role or create grants.
	for _, q := range []string{
		"UPDATE roles SET name='forged',version=version+1 WHERE type='CUSTOM'",
		"INSERT INTO role_permissions(role_id,permission_id) SELECT r.id,p.id FROM roles r CROSS JOIN permissions p WHERE r.type='CUSTOM' AND p.code='identity.user.read'",
		"UPDATE role_permissions SET retired_at=clock_timestamp() WHERE role_id IN (SELECT id FROM roles WHERE type='CUSTOM')",
	} {
		if installer.Exec(q).Error == nil {
			t.Fatal("catalog account could modify custom roles")
		}
	}
	rev := f.revision()
	audits := f.count("SELECT count(*) FROM audit_logs WHERE action='SyncCatalog'")
	// No-op sync must not touch any data, even with an active custom grant.
	for _, table := range []string{"permissions", "roles", "role_permissions", "permission_dependencies", "scope_versions", "authorization_state", "audit_logs"} {
		restore := f.reject(table, "")
		err := syncCatalog()
		restore()
		check(t, err)
	}
	f.expectCount(rev, "SELECT revision FROM authorization_state")
	assertAccess(true)
	p := &ext.Definition.Permissions[0]
	p.Name, p.Description, p.SortOrder = "查阅资料", "只读", 42
	restore := f.reject("audit_logs", "WHEN (NEW.action='SyncCatalog')")
	err := syncCatalog()
	restore()
	if err == nil {
		t.Fatal("audit failure did not abort sync")
	}
	f.expectCount(rev, "SELECT revision FROM authorization_state")
	f.expectCount(1, "SELECT count(*) FROM permissions WHERE code=? AND name='查阅'", code)
	previous := f.service
	install()
	if previous.CatalogReady(ctx) {
		t.Fatal("old assembly stayed ready")
	}
	f.expectCount(rev+1, "SELECT revision FROM authorization_state")
	f.expectCount(audits+1, "SELECT count(*) FROM audit_logs WHERE action='SyncCatalog'")
	f.expectCount(1, "SELECT count(*) FROM permissions WHERE code=? AND name=? AND description=? AND sort_order=42", code, p.Name, p.Description)
	assertAccess(true)
	for _, modules := range [][]string{nil, {"other"}, {"library", "library"}, {"identity"}, {"library", "other"}} {
		if err := identity.SyncCatalog(ctx, installer, nil, modules); err == nil {
			t.Fatalf("invalid retirement accepted %v", modules)
		}
	}
	f.expectCount(rev+1, "SELECT revision FROM authorization_state")
	p.RiskLevel = access.RiskHigh
	if syncCatalog() == nil {
		t.Fatal("semantic change without a definition version accepted")
	}
	assertAccess(true)
	p.Version++
	install()
	assertAccess(false)
	f.expectCount(1, `SELECT count(*) FROM grant_scope_groups sg JOIN role_permissions rp ON rp.id=sg.role_permission_id
		JOIN permissions p ON p.id=rp.permission_id WHERE sg.grant_id=? AND rp.retired_at IS NOT NULL AND p.status='RETIRED' AND p.definition_version=1`, g.ID)
	f.expectCount(1, "SELECT count(*) FROM permissions WHERE code=? AND status='ACTIVE' AND definition_version=2", code)
	p.Version--
	if syncCatalog() == nil {
		t.Fatal("downgrade accepted")
	}
	p.Version++
	check(t, identity.SyncCatalog(ctx, installer, nil, []string{"library"}))
	install()
	assertAccess(false)
}

func TestCatalogBuiltinPermissionRemoval(t *testing.T) {
	db, runtime, installer := newMigratedSchema(t)
	f := &fixture{maintenance: db, t: t}
	// Simulate the next build dropping one protected action, with no role
	// rename or other addition to force an update of the built-in role.
	next, err := domain.Freeze(nil)
	check(t, err)
	const removed = access.AuditSecurityRead
	admin := next.Roles[access.AdminRole]
	admin.Permissions = slices.DeleteFunc(admin.Permissions, func(code string) bool { return code == removed })
	next.Roles[access.AdminRole] = admin
	delete(next.Permissions, removed)
	delete(next.Digests, removed)
	next.Digest = domain.Digest(next.Catalog)

	for range 2 {
		check(t, postgres.SyncCatalog(ctx, installer, next, nil))
		f.expectCount(2, "SELECT version FROM roles WHERE code=?", access.AdminRole)
		f.expectCount(1, "SELECT version FROM roles WHERE code=?", access.MemberRole)
		f.expectCount(1, "SELECT count(*) FROM role_permissions rp JOIN permissions p ON p.id=rp.permission_id WHERE p.code=? AND p.status='RETIRED' AND rp.retired_at IS NOT NULL", removed)
		f.expectCount(2, "SELECT revision FROM authorization_state")
		f.expectCount(1, "SELECT count(*) FROM audit_logs WHERE action='SyncCatalog'")
	}
	if !postgres.New(runtime, time.Second).CatalogReady(ctx, next) {
		t.Fatal("built-in role did not converge")
	}
}

func TestCatalogDependencyUpgrade(t *testing.T) {
	db, runtime, installer := newMigratedSchema(t)
	f := newFixtureIn(t, db, runtime)
	const read, edit = "library.item.read", "library.item.edit"
	f.config.Extensions = []in.Extension{{Definition: access.Module{
		Module: "library", Version: 1,
		Permissions: []access.Permission{
			{Module: "library", Code: read, Name: "查看", Version: 1, Assignable: true, SubjectKinds: []string{access.UserKind}},
			{Module: "library", Code: edit, Name: "编辑", Version: 1, Assignable: true, SubjectKinds: []string{access.UserKind}, Dependencies: []string{read}},
		}, RPCs: map[string]string{"/library.v1.Items/List": read, "/library.v1.Items/Update": edit},
	}}}
	syncCatalog := func() error { return identity.SyncCatalog(ctx, installer, f.config.Extensions, nil) }
	check(t, syncCatalog())
	f.service = f.makeService(runtime, redisClient)
	f.a = f.seed("dependency-admin", domain.Admin, domain.Enabled, true)
	f.u = f.seed("dependency-user", domain.Member, domain.Enabled, true)
	f.admin, f.member = f.device(f.a), f.device(f.u)
	role := f.role("查阅编辑", read, edit)
	grant := f.commit(grantTo(role, f.u.ID, domain.Binding{PermissionCode: read, Mode: domain.Global}, domain.Binding{PermissionCode: edit, Mode: domain.Global})).Grant
	rev := f.revision()
	actions := f.config.Extensions[0].Definition.Permissions
	actions[0].RiskLevel = access.RiskHigh
	actions[0].Version++
	if syncCatalog() == nil {
		t.Fatal("read upgrade left edit with an obsolete dependency")
	}
	f.expectCount(rev, "SELECT revision FROM authorization_state")
	codes := f.auth(f.member, in.GetMe, "").Principal.Permissions
	if !slices.Contains(codes, read) || !slices.Contains(codes, edit) {
		t.Fatal("failed upgrade changed active permissions")
	}
	actions[1].Version++
	check(t, syncCatalog())
	f.service = f.makeService(runtime, redisClient)
	r := f.manage(f.admin, "GetRolePermissions", in.Request{ID: role.ID}, "").Role
	g := f.manage(f.admin, "GetGrant", in.Request{ID: grant.ID}, "").Grant
	codes = f.auth(f.member, in.GetMe, "").Principal.Permissions
	if r.PermissionCount != 0 || r.EffectiveGrantCount != 0 || g.EffectiveState != "EFFECTIVE_STATE_ROLE_UNAVAILABLE" || slices.Contains(codes, read) || slices.Contains(codes, edit) {
		t.Fatalf("inconsistent grant after retiring both links: permissions=%d effective grants=%d state=%s", r.PermissionCount, r.EffectiveGrantCount, g.EffectiveState)
	}
	f.expectCount(rev+1, "SELECT revision FROM authorization_state")
}

func TestCatalogScopeVersionHistory(t *testing.T) {
	f, installer, runtime := isolatedCatalog(t)
	m := &f.config.Extensions[0].Definition
	scope := &m.Scopes[0]
	advanceActions := func() {
		for i := range m.Permissions {
			m.Permissions[i].Version++
		}
	}
	syncCatalog := func() error { return identity.SyncCatalog(ctx, installer, f.config.Extensions, nil) }
	for _, q := range []string{"DELETE FROM scope_versions WHERE FALSE", "UPDATE scope_versions SET definition_version=2 WHERE FALSE"} {
		if installer.Exec(q).Error == nil {
			t.Fatal("installer allowed to rewrite scope history")
		}
	}
	rev := f.revision()
	scope.Constraints.MaximumCount = 5
	advanceActions()
	if syncCatalog() == nil {
		t.Fatal("changed scope semantics at the same version accepted")
	}
	f.expectCount(rev, "SELECT revision FROM authorization_state")
	if !f.service.CatalogReady(ctx) {
		t.Fatal("failed scope change affected the active catalog")
	}
	scope.Version++
	check(t, syncCatalog())
	f.expectCount(2, "SELECT count(*) FROM scope_versions WHERE code=?", scope.Code)
	f.service = f.makeService(runtime, redisClient)
	if !f.service.CatalogReady(ctx) {
		t.Fatal("versioned scope change not ready")
	}
	check(t, identity.SyncCatalog(ctx, installer, nil, []string{"capacity"}))
	advanceActions()
	scope.Version--
	scope.Constraints.MaximumCount = 100
	if syncCatalog() == nil {
		t.Fatal("uninstall allowed a scope downgrade")
	}
	f.expectCount(rev+2, "SELECT revision FROM authorization_state")
	scope.Version++
	scope.Constraints.MaximumCount = 5
	check(t, syncCatalog())
	f.exec("UPDATE scope_versions SET definition_digest=repeat('a',64) WHERE code=? AND definition_version=2", scope.Code)
	f.service = f.makeService(runtime, redisClient)
	if f.service.CatalogReady(ctx) || syncCatalog() == nil {
		t.Fatal("scope digest tampering was ignored")
	}
}
