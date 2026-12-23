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
	syncCatalog := func() error { return identity.SyncCatalog(ctx, installer, nil, nil, nil) }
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
			{Module: "library", Code: code, Name: "查阅", Version: 1, SubjectKinds: []string{access.UserKind}},
		},
		RPCs: map[string]string{"/library.v1.Items/List": code},
	}}
	syncCatalog := func() error { return identity.SyncCatalog(ctx, installer, []in.Extension{ext}, nil, nil) }
	install := func() {
		t.Helper()
		check(t, syncCatalog())
		f.config.Extensions = []in.Extension{ext}
		f.service = f.makeService(runtime, redisClient)
		if !f.service.CatalogReady(ctx) {
			t.Fatal("catalog not ready after sync")
		}
	}
	f.bootstrap()
	holder := f.admin
	managedID := f.grantOf(f.a.ID, access.GrantCreate)
	install()
	assertOwner := func(want bool) {
		t.Helper()
		if slices.Contains(f.auth(holder, in.GetMe, "").Principal.Permissions, code) != want {
			t.Fatalf("existing owner permission did not follow catalog, want %t", want)
		}
		f.expectCount(1, "SELECT count(*) FROM grants g JOIN roles r ON r.id=g.role_id WHERE g.id=? AND g.status='ACTIVE' AND g.accepted_role_version=r.version", managedID)
	}
	assertOwner(true)
	f.a = f.seed("catalog-admin", true, domain.Enabled, true)
	f.u = f.seed("catalog-user", false, domain.Enabled, true)
	f.admin, f.member = f.device(f.a), f.device(f.u)
	if slices.Contains(f.admin.Principal.Permissions, code) || slices.Contains(f.member.Principal.Permissions, code) || !slices.Contains(f.admin.Principal.Permissions, access.GrantCreate) {
		t.Fatal("business permission leaked into a delegate or ordinary account")
	}
	role := f.role("查阅员", code)
	g := f.commit(grantTo(role, f.u.ID)).Grant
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
		"SELECT * FROM users LIMIT 0", "SELECT * FROM grants LIMIT 0", "SELECT * FROM password_tokens LIMIT 0", "SELECT * FROM grant_scope_groups LIMIT 0",
		"UPDATE roles SET name='forged',version=version+1 WHERE type='CUSTOM'",
		"INSERT INTO role_permissions(role_id,permission_id,introduced_version) SELECT r.id,p.id,r.version FROM roles r CROSS JOIN permissions p WHERE r.type='CUSTOM' AND p.code='identity.user.read'",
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
		if err := identity.SyncCatalog(ctx, installer, nil, modules, nil); err == nil {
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
	assertOwner(true)
	assertAccess(false)
	f.expectCount(0, "SELECT count(*) FROM grant_scope_groups WHERE grant_id=?", g.ID)
	f.expectCount(1, `SELECT count(*) FROM role_permissions rp JOIN permissions p ON p.id=rp.permission_id
 WHERE rp.role_id=? AND rp.retired_at IS NOT NULL AND p.status='RETIRED' AND p.definition_version=1`, role.ID)
	f.expectCount(1, "SELECT count(*) FROM permissions WHERE code=? AND status='ACTIVE' AND definition_version=2", code)
	p.Version--
	if syncCatalog() == nil {
		t.Fatal("downgrade accepted")
	}
	p.Version++
	check(t, identity.SyncCatalog(ctx, installer, nil, []string{"library"}, nil))
	f.config.Extensions = nil
	f.service = f.makeService(runtime, redisClient)
	assertOwner(false)
	install()
	assertOwner(true)
	assertAccess(false)
	// The old generation stays retired across an uninstall and reinstall.
	configured := f.commit(in.Request{Operation: "SetRolePermissions", ID: role.ID, ExpectedVersion: role.Version, PermissionCodes: []string{code}}).Role
	if configured.Associations[code] == role.Associations[code] {
		t.Fatal("reopened an old generation")
	}
	if slices.Contains(f.auth(f.member, in.GetMe, "").Principal.Permissions, code) {
		t.Fatal("role reconfiguration revived a grant")
	}
	rebind := grantTo(*configured, f.u.ID)
	rebind.Operation = "ReplaceGrant"
	rebind.ID = g.ID
	rebind.ExpectedVersion = g.Version
	result := f.commit(rebind).Grant
	if result.AcceptedRoleVersion != configured.Version || !slices.Contains(f.auth(f.member, in.GetMe, "").Principal.Permissions, code) {
		t.Fatal("whole role confirmation did not restore access")
	}
}

func TestCatalogBuiltinPermissionRemoval(t *testing.T) {
	db, runtime, installer := newMigratedSchema(t)
	f := &fixture{maintenance: db, t: t}
	// Simulate the next build dropping one protected action, with no role
	// rename or other addition to force an update of the built-in role.
	next, err := domain.Freeze(nil)
	check(t, err)
	const removed = access.AuditSecurityRead
	r := next.Roles["identity.admin"]
	changed := r.Code
	r.Permissions = slices.DeleteFunc(r.Permissions, func(code string) bool { return code == removed })
	next.Roles[changed] = r
	next.Digest = domain.Digest(next.Catalog)

	for range 2 {
		check(t, postgres.SyncCatalog(ctx, installer, next, nil, nil))
		f.expectCount(2, "SELECT version FROM roles WHERE code=?", changed)
		f.expectCount(0, "SELECT count(*) FROM roles WHERE code<>? AND version<>1", changed)
		f.expectCount(1, "SELECT count(*) FROM role_permissions rp JOIN permissions p ON p.id=rp.permission_id JOIN roles r ON r.id=rp.role_id WHERE p.code=? AND r.code=? AND p.status='ACTIVE' AND rp.retired_at IS NOT NULL", removed, changed)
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
			{Module: "library", Code: read, Name: "查看", Version: 1, SubjectKinds: []string{access.UserKind}},
			{Module: "library", Code: edit, Name: "编辑", Version: 1, SubjectKinds: []string{access.UserKind}, Dependencies: []string{read}},
		}, RPCs: map[string]string{"/library.v1.Items/List": read, "/library.v1.Items/Update": edit},
	}}}
	syncCatalog := func() error { return identity.SyncCatalog(ctx, installer, f.config.Extensions, nil, nil) }
	check(t, syncCatalog())
	f.service = f.makeService(runtime, redisClient)
	f.bootstrap()
	f.u = f.seed("dependency-user", false, domain.Enabled, true)
	f.admin, f.member = f.device(f.a), f.device(f.u)
	role := f.role("查阅编辑", read, edit)
	grant := f.commit(grantTo(role, f.u.ID)).Grant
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
	syncCatalog := func() error { return identity.SyncCatalog(ctx, installer, f.config.Extensions, nil, nil) }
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
	check(t, identity.SyncCatalog(ctx, installer, nil, []string{"capacity"}, nil))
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

// A role name cannot make an omitted permission effective. Materialize two
// role sets in isolation while keeping the very same session and user rows.
func TestCatalogA03PermissionSources(t *testing.T) {
	db, runtime, installer := newMigratedSchema(t)
	f := newFixtureIn(t, db, runtime)
	f.bootstrap()
	holder := f.admin
	f.a = f.seed("delegate-auditor", true, domain.Enabled, true)
	f.admin = f.device(f.a)
	f.u = f.seed("catalog-auditor", false, domain.Enabled, true)
	f.member = f.device(f.u)
	const audit = access.AuditAuthorizationRead
	auditRole := f.role("独立授权审计", audit)
	f.commit(grantTo(auditRole, f.u.ID))
	trimmed, err := domain.Freeze(nil)
	check(t, err)
	r := trimmed.Roles["identity.admin"]
	r.Permissions = slices.DeleteFunc(r.Permissions, func(code string) bool { return code == audit })
	trimmed.Roles[r.Code] = r
	trimmed.Digest = domain.Digest(trimmed.Catalog)
	check(t, postgres.SyncCatalog(ctx, installer, trimmed, nil, nil))
	f.policy.Catalog = trimmed
	f.service = f.withPorts(f.store, f.cache)
	query := in.Request{Category: "AUDIT_CATEGORY_AUTHORIZATION"}
	f.manage(holder, "ListAuthorizationAudits", query, "")
	f.manage(f.admin, "ListAuthorizationAudits", query, "FORBIDDEN")
	rows := f.manage(f.member, "ListAuthorizationAudits", query, "")
	if len(rows.Events) == 0 {
		t.Fatal("audit source lost")
	}
	f.manage(f.member, "GetAuthorizationAudit", in.Request{ID: rows.Events[0].ID}, "")
	f.manage(f.member, "ListAuthorizationAudits", in.Request{Category: "AUDIT_CATEGORY_SECURITY"}, "FORBIDDEN")
	// A reintroduced global action is pending confirmation for older ordinary grants.
	check(t, identity.SyncCatalog(ctx, installer, nil, nil, nil))
	f.service = f.makeService(runtime, redisClient)
	f.manage(holder, "ListAuthorizationAudits", query, "")
	f.manage(f.admin, "ListAuthorizationAudits", query, "FORBIDDEN")
	f.manage(f.member, "ListAuthorizationAudits", query, "")
}

func TestCatalogA02ReplaceCodeKeepingDisplayName(t *testing.T) {
	db, runtime, installer := newMigratedSchema(t)
	f := newFixtureIn(t, db, runtime)
	f.bootstrap()
	f.u = f.seed("replacement-reader", false, domain.Enabled, true)
	f.member = f.device(f.u)
	c, err := domain.Freeze(nil)
	check(t, err)
	role := access.Role{Code: "identity.first_reader", Name: "目录校核员", Permissions: []string{access.AuditSecurityRead}}
	install := func(retire ...string) domain.Role {
		t.Helper()
		c.Roles[role.Code] = role
		c.Digest = domain.Digest(c.Catalog)
		check(t, postgres.SyncCatalog(ctx, installer, c, nil, retire))
		f.policy.Catalog = c
		f.service = f.withPorts(f.store, f.cache)
		roles := f.manage(f.admin, "ListRoles", in.Request{Keyword: role.Name, Status: domain.RoleEnabled}, "").Roles
		if len(roles) != 1 || roles[0].Code != role.Code {
			t.Fatal("expected one current role with the original display name")
		}
		return roles[0]
	}
	old := install()
	grant := f.commit(grantTo(old, f.u.ID)).Grant
	canRead := func() bool {
		return slices.Contains(f.auth(f.member, in.GetMe, "").Principal.Permissions, access.AuditSecurityRead)
	}
	if !canRead() {
		t.Fatal("old grant unavailable")
	}
	delete(c.Roles, old.Code)
	role.Code = "identity.replacement_reader"
	next := install(old.Code)
	if old.ID == next.ID || old.Associations[access.AuditSecurityRead] == next.Associations[access.AuditSecurityRead] || canRead() {
		t.Fatal("a new role code must have independent associations and grants")
	}
	f.expectCount(1, "SELECT count(*) FROM roles WHERE id=? AND name=? AND status='DISABLED'", old.ID, role.Name)
	f.expectCount(1, "SELECT count(*) FROM grants WHERE id=? AND role_id=?", grant.ID, old.ID)
	f.commit(grantTo(next, f.u.ID))
	if !canRead() {
		t.Fatal("explicit grant of replacement failed")
	}
	check(t, identity.SyncCatalog(ctx, installer, nil, nil, []string{next.Code}))
	f.service = f.makeService(runtime, redisClient)
	f.manage(f.admin, "CreateRole", in.Request{Name: &role.Name}, "ROLE_NAME_TAKEN")
}

func TestCatalogA12PermanentCoverage(t *testing.T) {
	db, runtime, installer := newMigratedSchema(t)
	f := newFixtureIn(t, db, runtime)
	f.bootstrap()
	before := f.revision()
	weakened, err := domain.Freeze(nil)
	check(t, err)
	// Changing the initial account template cannot grant the replacement role
	// to existing users. The sole maintenance holder would lose the action.
	const key = "identity.maintenance_handoff"
	for _, template := range weakened.First {
		r := weakened.Roles[template.RoleCode]
		r.Permissions = slices.DeleteFunc(r.Permissions, func(code string) bool { return code == access.GrantRevoke })
		weakened.Roles[r.Code] = r
	}
	weakened.Roles[key] = access.Role{Code: key, Name: "交接", Permissions: []string{access.GrantRevoke}}
	weakened.First = append(weakened.First, access.InitialGrant{RoleCode: key})
	weakened.Digest = domain.Digest(weakened.Catalog)
	expect(t, postgres.SyncCatalog(ctx, installer, weakened, nil, nil), "LAST_MAINTAINER")
	f.expectCount(before, "SELECT revision FROM authorization_state")
	f.expectCount(0, "SELECT count(*) FROM roles WHERE code=?", key)
	f.expectCount(0, "SELECT count(*) FROM audit_logs WHERE action='SyncCatalog'")
	if !f.service.CatalogReady(ctx) {
		t.Fatal("rejected transition changed readiness")
	}
}

func TestCatalogA18RetirementAndReinstall(t *testing.T) {
	db, runtime, installer := newMigratedSchema(t)
	f := newFixtureIn(t, db, runtime)
	f.bootstrap()
	f.u = f.seed("catalog-reader", false, domain.Enabled, true)
	f.member = f.device(f.u)
	before := f.revision()
	c, err := domain.Freeze(nil)
	check(t, err)
	const key = "identity.retirement_check"
	c.Roles[key] = access.Role{Code: key, Name: "退役检查", Permissions: []string{access.SelfRead, access.AuditSecurityRead}}
	c.Digest = domain.Digest(c.Catalog)
	// A role-only addition must reuse the installed permissions and their
	// dependencies, not delete and recreate them behind stable IDs.
	restore := f.reject("permissions", "")
	f.exec("CREATE TRIGGER forbid_dependency_write BEFORE INSERT OR UPDATE OR DELETE ON permission_dependencies FOR EACH ROW EXECUTE FUNCTION test_fault()")
	for range 2 {
		check(t, postgres.SyncCatalog(ctx, installer, c, nil, nil))
	}
	f.exec("DROP TRIGGER forbid_dependency_write ON permission_dependencies")
	restore()
	f.expectCount(0, "SELECT count(*) FROM grants WHERE role_id=(SELECT id FROM roles WHERE code=?)", key)
	f.expectCount(before+1, "SELECT revision FROM authorization_state")
	f.expectCount(1, "SELECT browser_min_revision FROM authorization_state")
	f.policy.Catalog = c
	f.service = f.withPorts(f.store, f.cache)
	items := f.manage(f.admin, "ListRoles", in.Request{Keyword: "退役检查"}, "").Roles
	if len(items) != 1 {
		t.Fatal("new role not available")
	}
	role := items[0]
	g := f.commit(grantTo(role, f.u.ID)).Grant
	if !slices.Contains(f.auth(f.member, in.GetMe, "").Principal.Permissions, access.AuditSecurityRead) {
		t.Fatal("new role not effective")
	}
	rev := f.revision()
	for _, bad := range [][]string{nil, {"identity.missing"}, {key, key}, {key, "identity.missing"}} {
		if err := identity.SyncCatalog(ctx, installer, nil, nil, bad); err == nil {
			t.Fatal("incorrect retirement set", bad)
		}
		f.expectCount(rev, "SELECT revision FROM authorization_state")
	}
	check(t, identity.SyncCatalog(ctx, installer, nil, nil, []string{key}))
	f.expectCount(rev+1, "SELECT browser_min_revision FROM authorization_state")
	f.expectCount(1, "SELECT count(*) FROM roles WHERE id=? AND status='DISABLED' AND version=?", role.ID, role.Version+1)
	f.expectCount(0, "SELECT count(*) FROM role_permissions WHERE role_id=? AND retired_at IS NULL", role.ID)
	f.service = f.makeService(runtime, redisClient)
	f.invalid(f.admin)
	f.invalid(f.member)
	f.admin = f.device(f.a)
	f.member = f.device(f.u)
	check(t, postgres.SyncCatalog(ctx, installer, c, nil, nil))
	f.expectCount(rev+1, "SELECT browser_min_revision FROM authorization_state")
	f.service = f.withPorts(f.store, f.cache)
	f.expectCount(1, "SELECT count(*) FROM roles WHERE id=? AND status='ENABLED' AND version=?", role.ID, role.Version+2)
	f.expectCount(int64(len(role.Associations)), "SELECT count(*) FROM role_permissions WHERE role_id=? AND introduced_version=? AND retired_at IS NULL", role.ID, role.Version+2)
	if slices.Contains(f.auth(f.member, in.GetMe, "").Principal.Permissions, access.AuditSecurityRead) {
		t.Fatal("reinstalled role revived an old grant")
	}
	detail := f.manage(f.admin, "GetGrant", in.Request{ID: g.ID}, "").Grant
	if detail.EffectiveState != "EFFECTIVE_STATE_INCOMPLETE" || detail.AcceptedRoleVersion != role.Version {
		t.Fatal("old grant not marked incomplete")
	}
	f.commit(in.Request{Operation: "RevokeGrant", ID: g.ID, ExpectedVersion: g.Version})
}

func TestManagedCatalogReadinessAndRollback(t *testing.T) {
	f, installer, runtime := isolatedCatalog(t)
	const code = "capacity.item.all"
	grant := f.grantOf(f.a.ID, subjectAction)
	version := f.count("SELECT version FROM grants WHERE id=?", grant)
	rev := f.revision()
	syncCatalog := func() error { return identity.SyncCatalog(ctx, installer, f.config.Extensions, nil, nil) }
	check(t, syncCatalog())
	f.expectCount(version, "SELECT version FROM grants WHERE id=?", grant)
	f.expectCount(rev, "SELECT revision FROM authorization_state")
	if runtime.Exec("SELECT refresh_managed_binding()").Error == nil {
		t.Fatal("request processing has catalog privileges")
	}
	// Change the definition generation without changing its code. A failed
	// scope write must preserve the previous grant and authorization state.
	m := &f.config.Extensions[0].Definition
	m.Scopes[len(m.Scopes)-1].Version++
	for i := range m.Permissions {
		m.Permissions[i].Version++
	}
	restore := f.reject("grant_scope_conditions", "WHEN (NEW.scope_version=2 AND NEW.scope_code='capacity.item.all')")
	err := syncCatalog()
	restore()
	if err == nil || !f.service.CatalogReady(ctx) {
		t.Fatal("incomplete catalog change committed")
	}
	f.expectCount(version, "SELECT version FROM grants WHERE id=?", grant)
	f.expectCount(rev, "SELECT revision FROM authorization_state")
	f.expectCount(101, "SELECT count(*) FROM grant_scope_conditions WHERE scope_code=? AND scope_version=1", code)
	check(t, syncCatalog())
	f.service = f.makeService(runtime, redisClient)
	f.expectCount(101, "SELECT count(*) FROM grant_scope_conditions WHERE scope_code=? AND scope_version=2", code)
	f.expectCount(version+1, "SELECT version FROM grants WHERE id=?", grant)
	f.expectCount(rev+1, "SELECT revision FROM authorization_state")
	f.expectCount(1, `SELECT count(*) FROM audit_logs WHERE action='SyncCatalog' AND revision_after=?
		AND change_summary->>'managedGrantUpdated'='true'
		AND (change_summary->>'roleVersion')::bigint=(change_summary->>'previousRoleVersion')::bigint+1
		AND jsonb_array_length(change_summary->'added')=101 AND jsonb_array_length(change_summary->'removed')=101
		AND change_summary#>>'{added,0,code}'=? AND change_summary#>>'{removed,0,code}'=?
		AND change_summary#>>'{added,0,version}'='2' AND change_summary#>>'{removed,0,version}'='1'
		AND change_summary#>>'{added,0,fullScope,0}'=?`, rev+1, subjectAction, subjectAction, code)
	if !f.service.CatalogReady(ctx) || !slices.Contains(f.auth(f.admin, in.GetMe, "").Principal.Permissions, subjectAction) {
		t.Fatal("upgraded scope not effective")
	}
	// A matching digest and an intact platform maintainer cannot hide an
	// incomplete business scope. No sync may choose a new user to elevate.
	f.exec("DELETE FROM grant_scope_conditions WHERE group_id=(SELECT group_id FROM grant_scope_conditions WHERE scope_code=? LIMIT 1)", code)
	if f.service.CatalogReady(ctx) || syncCatalog() == nil {
		t.Fatal("catalog accepted missing full scope")
	}
	f.expectCount(rev+1, "SELECT revision FROM authorization_state")
	f.expectCount(0, "SELECT count(*) FROM grants WHERE system_managed AND user_id<>?", f.a.ID)
}
