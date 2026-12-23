//go:build integration

package integration

import (
	"database/sql"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"gorm.io/gorm"

	"stone-links/server/internal/access"
	"stone-links/server/internal/modules/identity"
	"stone-links/server/internal/modules/identity/domain"
	in "stone-links/server/internal/modules/identity/port/inbound"
	"stone-links/server/internal/platform/database"
	"stone-links/server/migrations"
)

func newEmptySchema(t *testing.T) (*gorm.DB, *gorm.DB, *gorm.DB) {
	t.Helper()
	schema := "identity_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	check(t, owner.Exec("CREATE SCHEMA "+schema).Error)
	t.Cleanup(func() { check(t, owner.Exec("DROP SCHEMA "+schema+" CASCADE").Error) })
	check(t, owner.Exec("GRANT USAGE ON SCHEMA "+schema+" TO stone_app, stone_catalog").Error)

	newPool := func(role string) *sql.DB {
		config := cfg.Copy()
		config.RuntimeParams["search_path"] = schema
		config.RuntimeParams["application_name"] = "identity-test"
		if role != "" {
			config.RuntimeParams["role"] = role
		}
		pool := stdlib.OpenDB(*config)
		t.Cleanup(func() { check(t, pool.Close()) })
		return pool
	}
	maintenance := newPool("")
	check(t, database.Migrate(ctx, maintenance))
	runtime, catalog := newPool("stone_app"), newPool("stone_catalog")
	for _, pool := range []*sql.DB{runtime, catalog} {
		if !database.Ready(ctx, pool) {
			t.Fatal("application and catalog roles must be able to verify the schema")
		}
		if _, err := pool.ExecContext(ctx, "SELECT * FROM goose_db_version LIMIT 0"); err == nil {
			t.Fatal("unexpected access to the full migration ledger")
		}
	}
	return openORM(maintenance), openORM(runtime), openORM(catalog)
}

func newMigratedSchema(t *testing.T) (*gorm.DB, *gorm.DB, *gorm.DB) {
	t.Helper()
	db, runtime, catalog := newEmptySchema(t)
	check(t, identity.SyncCatalog(ctx, catalog, nil, nil, nil))
	return db, runtime, catalog
}

func TestG06FreshIdentitySchema(t *testing.T) {
	db, runtime, catalog := newEmptySchema(t)
	f := &fixture{maintenance: db, t: t}
	for _, table := range []string{"roles", "permissions", "role_permissions", "permission_dependencies", "scope_versions"} {
		f.expectCount(0, "SELECT count(*) FROM "+table)
	}
	if err := identity.SyncCatalog(ctx, runtime, nil, nil, nil); err == nil {
		t.Fatal("application connection installed a catalog")
	}
	check(t, identity.SyncCatalog(ctx, catalog, nil, nil, nil))
	check(t, identity.SyncCatalog(ctx, catalog, nil, nil, nil))
	f.expectCount(1, "SELECT count(*) FROM goose_db_version WHERE version_id>0")
	f.expectCount(1, "SELECT count(*) FROM goose_db_version WHERE version_id=1 AND is_applied")
	f.expectCount(0, "SELECT count(*) FROM pg_attribute WHERE attrelid='users'::regclass AND (attname='role' OR attisdropped)")
	f.expectCount(0, "SELECT count(*) FROM users")
	f.expectCount(0, "SELECT count(*) FROM grants")
	f.expectCount(0, "SELECT count(*) FROM audit_logs")
	f.expectCount(0, "SELECT count(*) FROM password_tokens")
	f.expectCount(1, "SELECT revision FROM authorization_state WHERE id=1")
	expected, err := access.Freeze(nil)
	check(t, err)
	f.expectCount(int64(len(expected.Roles)), "SELECT count(*) FROM roles WHERE type='BUILTIN' AND status='ENABLED'")
	f.expectCount(int64(len(expected.Permissions)), "SELECT count(*) FROM permissions WHERE status='ACTIVE'")
	var edges, dependencies int64
	for _, p := range expected.Permissions {
		dependencies += int64(len(p.Dependencies))
	}
	for _, r := range expected.Roles {
		edges += int64(len(r.Permissions))
	}
	f.expectCount(edges, "SELECT count(*) FROM role_permissions")
	f.expectCount(dependencies, "SELECT count(*) FROM permission_dependencies")
	f.expectCount(1, "SELECT browser_min_revision FROM authorization_state")
	for _, role := range expected.Roles {
		f.expectCount(int64(len(role.Permissions)), `SELECT count(DISTINCT p.id) FROM permissions p
			JOIN role_permissions rp ON rp.permission_id=p.id JOIN roles r ON r.id=rp.role_id
			WHERE r.code=? AND r.name=? AND rp.introduced_version=1 AND rp.retired_at IS NULL AND p.code IN ?`, role.Code, role.Name, role.Permissions)
	}
	f.expectCount(1, "SELECT count(*) FROM authorization_state WHERE catalog_digest=?", expected.Digest)
}

func TestG06IdentityMigrationRoundTrip(t *testing.T) {
	// This provider only sees a disposable test schema, never the shared
	// integration schema or a developer installation.
	db, runtime, catalog := newMigratedSchema(t)
	pool, err := db.DB()
	check(t, err)
	provider, err := goose.NewProvider(goose.DialectPostgres, pool, migrations.FS)
	check(t, err)
	_, err = provider.Down(ctx)
	if err != nil {
		t.Fatalf("identity migration down: %v", err)
	}
	f := &fixture{maintenance: db, t: t}
	f.expectCount(0, `SELECT count(*) FROM pg_proc WHERE pronamespace=current_schema()::regnamespace
	 AND proname IN ('refresh_managed_binding','require_managed_binding','protect_access_records','module_change_audited')`)
	if database.Ready(ctx, pool) {
		t.Fatal("uninstalled schema still ready")
	}
	check(t, database.Migrate(ctx, pool))
	check(t, identity.SyncCatalog(ctx, catalog, nil, nil, nil))
	installed := newFixtureIn(t, db, runtime)
	installed.bootstrap()
	if !installed.service.CatalogReady(ctx) {
		t.Fatal("reinstalled catalog unavailable after bootstrap")
	}
}

func TestG06MigrateTwice(t *testing.T) {
	f := newFixture(t)
	for round := 0; round < 2; round++ {
		applied, err := migrationsProvider.Up(ctx)
		check(t, err)
		if len(applied) != 0 {
			t.Fatal("a migration ran twice")
		}
		f.expectCount(1, "SELECT count(*) FROM identity_guard WHERE id=1")
		f.expectCount(0, "SELECT count(*) FROM information_schema.tables WHERE table_name='user_sessions'")
		if round == 0 {
			f.bootstrap()
			f.p, f.grant = f.create("pending")
		}
	}
	f.expectCount(1, "SELECT count(*) FROM users WHERE id=? AND created_by=?", f.p.ID, f.a.ID)
	c, err := access.Freeze(nil)
	check(t, err)
	for id, initial := range map[string][]access.InitialGrant{f.a.ID: c.First, f.p.ID: c.Ordinary} {
		f.expectCount(int64(len(initial)), "SELECT count(*) FROM grants WHERE user_id=? AND status='ACTIVE'", id)
		for _, g := range initial {
			f.expectCount(1, `SELECT count(*) FROM grants g JOIN roles r ON r.id=g.role_id
     WHERE g.user_id=? AND r.code=? AND g.accepted_role_version=r.version`, id, g.RoleCode)
		}
		f.expectCount(1, `SELECT count(*) FROM audit_logs WHERE target_id=? AND result='SUCCESS'
   AND jsonb_array_length(change_summary->'initialGrants')=?`, id, len(initial))
	}
	f.expectCount(3, "SELECT count(*) FROM audit_logs WHERE result='SUCCESS'")
	check(t, f.service.SetPassword(ctx, meta(), f.grant, initialPassword))
	f.login(f.a.Username, initialPassword)
}

func TestA13OrdinaryGrantRollback(t *testing.T) {
	f := newFixture(t)
	f.bootstrap()
	rev := f.revision()
	grants := f.count("SELECT count(*) FROM grants")
	tokens := f.count("SELECT count(*) FROM password_tokens")
	m := next(f.admin)
	restore := f.reject("grants", "")
	user, secret, err := f.service.CreateUser(ctx, m, in.Create{Username: "failed-initial-grant", DisplayName: "初始绑定失败"})
	restore()
	expect(t, err, "DEPENDENCY_UNAVAILABLE")
	if user.ID != "" || secret.Token != "" {
		t.Fatal("account or credential returned after a failed initial grant")
	}
	f.expectCount(rev, "SELECT revision FROM authorization_state")
	f.expectCount(1, "SELECT count(*) FROM users")
	f.expectCount(grants, "SELECT count(*) FROM grants")
	f.expectCount(tokens, "SELECT count(*) FROM password_tokens")
	f.expectCount(0, "SELECT count(*) FROM audit_logs WHERE request_id=? AND result='SUCCESS'", m.RequestID)
	f.expectCount(1, "SELECT count(*) FROM audit_logs WHERE request_id=? AND result='FAILURE'", m.RequestID)
	f.create("failed-initial-grant")
}

func TestG07StorageConstraintsAndS12AppendOnly(t *testing.T) {
	f := d1(t)
	for _, s := range []string{
		"UPDATE users SET username='admin-a' WHERE username='member'",
		"UPDATE users SET username='MixedCase' WHERE username='member'",
		"UPDATE users SET status='on'",
		"UPDATE users SET version=0", "UPDATE users SET auth_version=-1",
		"UPDATE password_tokens SET user_id=gen_random_uuid()",
		"UPDATE password_tokens SET expires_at=issued_at",
		"UPDATE password_tokens SET consumed_at=clock_timestamp(),revoked_at=clock_timestamp()",
		"INSERT INTO password_tokens(user_id,digest,purpose,auth_version,issued_at,expires_at) SELECT user_id,sha256(digest),purpose,auth_version,issued_at,expires_at FROM password_tokens",
	} {
		if owner.Exec(s).Error == nil {
			t.Fatalf("constraint accepted %s", s)
		}
	}
	for _, s := range []string{"UPDATE audit_logs SET reason='test'", "DELETE FROM audit_logs", "TRUNCATE audit_logs", "DELETE FROM identity_guard"} {
		if app.Exec(s).Error == nil {
			t.Fatalf("unexpected privilege: %s", s)
		}
	}
	f.exec("DELETE FROM identity_guard")
	_, err := f.service.DisableUser(ctx, next(f.admin), f.u.ID, 1)
	expect(t, err, "DEPENDENCY_UNAVAILABLE")
	f.versions(f.u.ID, 1, 1)
	f.exec("INSERT INTO identity_guard VALUES(1)")
	_, err = f.service.DisableUser(ctx, next(f.admin), f.u.ID, 1)
	check(t, err)
	f.versions(f.u.ID, 2, 2)
}

func TestF07CleanupAndAudit(t *testing.T) {
	f := d1(t)
	for _, age := range []string{"26 hours", "1 hour"} {
		for _, state := range []string{"expired", "consumed", "revoked"} {
			u := f.seed("cleanup-"+uuid.NewString()[:8], false, domain.Enabled, false)
			f.exec(`INSERT INTO password_tokens(user_id,digest,purpose,auth_version,issued_at,expires_at,consumed_at,revoked_at)
                SELECT ?,sha256(gen_random_uuid()::text::bytea),'SET_PASSWORD',1,stamp-interval '1 hour',
                CASE WHEN ?='expired' THEN stamp ELSE stamp+interval '30 minutes' END,
                CASE WHEN ?='consumed' THEN stamp END,CASE WHEN ?='revoked' THEN stamp END
                FROM (SELECT clock_timestamp()-?::interval stamp) t`, u.ID, state, state, state, age)
		}
	}
	before := f.count("SELECT count(*) FROM audit_logs")
	for _, want := range []int64{3, 0} {
		n, err := f.service.Cleanup(ctx)
		check(t, err)
		if n != want {
			t.Fatalf("cleaned %d records, expected %d", n, want)
		}
	}
	f.expectCount(before, "SELECT count(*) FROM audit_logs")
	f.expectCount(4, "SELECT count(*) FROM password_tokens")
	check(t, f.service.SetPassword(ctx, meta(), f.grant, initialPassword))
}

func TestQ01ToQ05D2(t *testing.T) {
	f := newFixture(t)
	f.bootstrap()
	specials := []string{"同名", "同名", "aBc", "李%", "王_", "孙+", "张\\", "杨'", "<script>text</script>"}
	for i := 0; i < 40; i++ {
		name := fmt.Sprintf("sample-%02d", i)
		if i < len(specials) {
			name = specials[i]
		}
		role, status := false, domain.Enabled
		if i%2 == 0 {
			role = true
		}
		if i%3 == 0 {
			status = domain.Disabled
		}
		u := f.seed(fmt.Sprintf("q%02d", i), role, status, i%4 < 2)
		f.exec("UPDATE users SET display_name=? WHERE id=?", name, u.ID)
	}
	f.exec("UPDATE users SET created_at='2026-12-20T12:30:00Z'")
	var ordered []string
	check(t, owner.Raw("SELECT id FROM users ORDER BY id DESC").Scan(&ordered).Error)
	read := func(q in.Query, want string) in.List {
		result, err := f.service.ListUsers(ctx, next(f.admin), q)
		expect(t, err, want)
		return result
	}
	seen := 0
	for i, size := range []int{20, 20, 1, 0} {
		page := read(in.Query{Page: int32(i + 1), PageSize: 20}, "")
		if len(page.Users) != size || page.Total != 41 || page.Page != int32(i+1) {
			t.Fatal("wrong page")
		}
		for _, u := range page.Users {
			if u.ID != ordered[seen] {
				t.Fatal("same-time order broken")
			}
			detail, err := f.service.GetUser(ctx, next(f.admin), u.ID)
			check(t, err)
			if detail.ID != u.ID || u.Status != detail.Status || u.PasswordSet != detail.PasswordSet {
				t.Fatal("inconsistent detail")
			}
			seen++
		}
	}
	for keyword, count := range map[string]int64{
		"  ": 41, "同名": 2, " ABC ": 1, "%": 1, "_": 1, "+": 1, "\\": 1, "'": 1, "<script>": 1, "ADMIN-A": 1, strings.Repeat("中", 64): 0,
	} {
		if got := read(in.Query{Page: 1, PageSize: 100, Keyword: keyword}, "").Total; got != count {
			t.Fatalf("keyword=%q got=%d want=%d", keyword, got, count)
		}
	}
	var roleID string
	check(t, owner.Raw(`SELECT g.role_id FROM grants g JOIN users u ON u.id=g.user_id WHERE u.username='q16' LIMIT 1`).Row().Scan(&roleID))
	combo := read(in.Query{Page: 1, PageSize: 1, Keyword: "sample-16", RoleID: roleID, Status: domain.Enabled}, "")
	if combo.Total != 1 {
		t.Fatal("filters must intersect")
	}
	read(in.Query{Page: 1000000, PageSize: 100}, "")
	for _, q := range []in.Query{
		{Page: 0, PageSize: 1}, {Page: 1000001, PageSize: 1}, {Page: 1, PageSize: -1}, {Page: 1, PageSize: 101},
		{Page: 1, PageSize: 1, Keyword: strings.Repeat("中", 65)}, {Page: 1, PageSize: 1, RoleID: "malformed-id"},
		{Page: 1, PageSize: 1, Status: "1"},
	} {
		read(q, "INVALID_ARGUMENT")
	}
	_, err := f.service.GetUser(ctx, next(f.admin), uuid.NewString())
	expect(t, err, "TARGET_NOT_FOUND")
	_, err = f.service.GetUser(ctx, next(f.admin), "invalid")
	expect(t, err, "INVALID_ARGUMENT")
}

func TestStatusCountsPermanentMaintainers(t *testing.T) {
	f := newFixture(t)
	assert := func(wantUsers, wantMaintainers int64) {
		t.Helper()
		users, maintainers, err := f.service.Status(ctx)
		check(t, err)
		if users != wantUsers || maintainers != wantMaintainers {
			t.Fatalf("status users=%d maintainers=%d", users, maintainers)
		}
	}
	assert(0, 0)
	f.seed("pending-admin", true, domain.Enabled, false)
	f.seed("disabled-admin", true, domain.Disabled, true)
	f.seed("ordinary", false, domain.Enabled, true)
	assert(3, 0)
	_, err := f.service.BootstrapAdmin(ctx, meta(), "other", "其他人", random())
	expect(t, err, "INVALID_USER_STATE")
	for _, bad := range []string{"", "malformed", initialHash[:len(initialHash)-1] + "B", strings.Replace(initialHash, "19456", "1", 1)} {
		if owner.Exec("UPDATE users SET password_hash=? WHERE username='pending-admin'", bad).Error == nil {
			t.Fatal("unusable credential counted as a maintainer")
		}
	}
	assert(3, 0)
	f.seed("real-admin", true, domain.Enabled, true)
	assert(4, 1)
}
