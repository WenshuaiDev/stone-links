package postgres

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"

	"gorm.io/gorm"

	"stone-links/server/internal/access"
	"stone-links/server/internal/modules/identity/domain"
)

// SyncCatalog runs under the isolated catalog account after schema migration.
// Take the same locks, in the same order, as a protected authorization change.
func SyncCatalog(ctx context.Context, db *gorm.DB, c domain.Catalog, retireModules, retireRoles []string) error {
	if c.Digest == "" || len(c.Permissions) == 0 || len(c.Roles) == 0 {
		return errors.New("cannot synchronize an empty access catalog")
	}
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var account string
		if err := tx.Raw("SELECT current_user FROM identity_guard WHERE id=1 FOR UPDATE").Row().Scan(&account); err != nil {
			return err
		}
		if account != "stone_catalog" {
			return errors.New("permission synchronization requires stone_catalog")
		}
		var before int64
		var digest string
		if err := tx.Raw("SELECT revision,catalog_digest FROM authorization_state WHERE id=1 FOR UPDATE").Row().Scan(&before, &digest); err != nil {
			return err
		}
		if digest == c.Digest {
			if len(retireModules)+len(retireRoles) != 0 {
				return errors.New("no module or role is pending retirement")
			}
			return verifyCatalog(tx, c)
		}
		first := digest == ""
		if first {
			var populated bool
			if err := tx.Raw(`SELECT EXISTS(SELECT 1 FROM roles) OR EXISTS(SELECT 1 FROM permissions)
 OR EXISTS(SELECT 1 FROM scope_versions)`).Row().Scan(&populated); err != nil {
				return err
			}
			if before != 1 || populated {
				return errors.New("uninitialized catalog is not empty")
			}
		} else if before == math.MaxInt64 {
			return errors.New("authorization revision exhausted")
		}

		retired, err := planRetirement(tx, c, retireModules)
		if err != nil {
			return err
		}
		removed, err := pendingRoles(tx, c, retireModules, retireRoles)
		if err != nil {
			return err
		}
		if err := lockCatalogRoles(tx, c, retired, removed); err != nil {
			return err
		}
		signOut, err := invalidatesSessions(tx, c, retired)
		if err != nil {
			return err
		}
		if signOut {
			fmt.Println("catalog change retires a browser session permission, all existing browser sessions will require sign-in")
		}
		scopes, err := pendingScopes(tx, c)
		if err != nil {
			return err
		}
		for _, code := range scopes {
			if err := tx.Exec(`INSERT INTO scope_versions(code,scope_domain,definition_version,definition_digest)
 VALUES(?,?,?,?)`, code, c.Scopes[code].Domain, c.Scopes[code].Version, c.ScopeDigests[code]).Error; err != nil {
				return err
			}
		}
		if err := syncPermissions(tx, c, retired); err != nil {
			return err
		}
		if err := syncBuiltins(tx, c, removed); err != nil {
			return err
		}
		var managedChanges string
		if err := tx.Raw("SELECT refresh_managed_binding()::text").Row().Scan(&managedChanges); err != nil {
			return err
		}
		if err := verifyCatalog(tx, c); err != nil {
			return err
		}
		// Fresh databases start at revision 1 without fabricated change history.
		if first {
			return tx.Exec("UPDATE authorization_state SET catalog_digest=?,updated_at=clock_timestamp() WHERE id=1", c.Digest).Error
		}
		if err := tx.Exec("UPDATE authorization_state SET revision=revision+1,catalog_digest=?,browser_min_revision=CASE WHEN ? THEN revision+1 ELSE browser_min_revision END,updated_at=clock_timestamp() WHERE id=1", c.Digest, signOut).Error; err != nil {
			return err
		}
		return tx.Exec(`INSERT INTO audit_logs(request_id,action,result,reason,source,category,change_summary,revision_before,revision_after)
 VALUES(gen_random_uuid()::text,'SyncCatalog','SUCCESS','CATALOG_CHANGED','MAINTENANCE','AUTHORIZATION',
 jsonb_build_object('retired',?::text,'retiredRoles',?::text,'browserSessionsInvalidated',?::boolean,'count',?::int) || ?::jsonb,?,?)`,
			strings.Join(retired, ","), strings.Join(removed, ","), signOut, len(c.Permissions), managedChanges, before, before+1).Error
	})
}

// The catalog job never has direct access to account or grant rows. Under
// the common guard, lock the roles whose definitions or links may change.
func lockCatalogRoles(tx *gorm.DB, c domain.Catalog, retired, removed []string) error {
	rows, err := readBuiltins(tx)
	if err != nil {
		return err
	}
	changed := slices.Clone(removed)
	for _, row := range rows {
		if def, ok := c.Roles[row.Code]; ok && row != builtinRecord(def) {
			changed = append(changed, row.Code)
		}
	}
	if len(changed)+len(retired) == 0 {
		return nil
	}
	return tx.Exec(`SELECT r.id FROM roles r WHERE (r.type='BUILTIN' AND r.code IN ?)
 OR EXISTS (SELECT 1 FROM role_permissions rp JOIN permissions p ON p.id=rp.permission_id
   WHERE rp.role_id=r.id AND rp.retired_at IS NULL AND p.status='ACTIVE' AND p.code IN ?)
 ORDER BY r.id FOR UPDATE`, changed, retired).Error
}

// A missing action belongs to a known module. A missing module, on the other
// hand, may simply mean the wrong executable was deployed.
func planRetirement(tx *gorm.DB, c domain.Catalog, retireModules []string) ([]string, error) {
	selected := map[string]bool{}
	for _, p := range c.Permissions {
		selected[p.Module] = true
	}
	var rows []struct {
		Code, Module, Status, DefinitionDigest string
		DefinitionVersion                      int32
	}
	if err := tx.Raw("SELECT code,module,status,definition_version,definition_digest FROM permissions ORDER BY code").Scan(&rows).Error; err != nil {
		return nil, err
	}
	missing := map[string]bool{}
	var retired []string
	for _, r := range rows {
		p, present := c.Permissions[r.Code]
		if present && (r.DefinitionVersion > p.Version || r.DefinitionVersion == p.Version && r.DefinitionDigest != c.Digests[r.Code]) {
			return nil, fmt.Errorf("permission version conflict: %s", r.Code)
		}
		if r.Status != "ACTIVE" {
			continue
		}
		if !selected[r.Module] {
			missing[r.Module] = true
		}
		if !present || p.Version != r.DefinitionVersion {
			retired = append(retired, r.Code)
		}
	}
	for _, m := range retireModules {
		if !access.ValidModule(m) || !missing[m] {
			return nil, fmt.Errorf("invalid or unexpected module retirement: %s", m)
		}
		delete(missing, m)
	}
	if len(missing) != 0 {
		return nil, fmt.Errorf("missing modules require explicit retirement: %s", strings.Join(slices.Sorted(maps.Keys(missing)), ","))
	}
	return retired, nil
}

func syncPermissions(tx *gorm.DB, c domain.Catalog, retired []string) error {
	if len(retired) > 0 {
		if err := tx.Exec("UPDATE permissions SET status='RETIRED' WHERE status='ACTIVE' AND code IN ?", retired).Error; err != nil {
			return err
		}
		// Leave built-in links visible to syncBuiltins. A removal alone must
		// advance that role's version exactly once, like any other change.
		if err := tx.Exec(`UPDATE role_permissions SET retired_at=clock_timestamp() WHERE retired_at IS NULL
 AND role_id IN (SELECT id FROM roles WHERE type='CUSTOM')
 AND permission_id IN (SELECT id FROM permissions WHERE status='RETIRED' AND code IN ?)`, retired).Error; err != nil {
			return err
		}
	}
	rows, err := readPermissions(tx)
	if err != nil {
		return err
	}
	current := make(map[string]permissionRow, len(rows))
	for _, row := range rows {
		current[row.Code] = row
	}
	// Semantic changes require a new version. Never rewrite an existing
	// dependency edge, even on reinstallation or a display-only change.
	var newDefinitions []access.Permission
	for _, code := range slices.Sorted(maps.Keys(c.Permissions)) {
		p := c.Permissions[code]
		r := permissionRecord(p, c.Digests[code])
		if current[code] == r {
			continue
		}
		if _, active := current[code]; !active && len(p.Dependencies) != 0 {
			newDefinitions = append(newDefinitions, p)
		}
		err := tx.Exec(`INSERT INTO permissions(code,module,name,description,scope_domain,scope_required,protect_target,full_scope,subject_kinds,risk_level,sort_order,definition_version,status,definition_digest)
 VALUES(?,?,?,?,?,?,?,?::text[],?::text[],?,?,?,'ACTIVE',?) ON CONFLICT(code,definition_version) DO UPDATE
 SET status='ACTIVE',name=excluded.name,description=excluded.description,sort_order=excluded.sort_order
 WHERE (permissions.status,permissions.name,permissions.description,permissions.sort_order)
 IS DISTINCT FROM ('ACTIVE',excluded.name,excluded.description,excluded.sort_order)`,
			r.Code, r.Module, r.Name, r.Description, r.ScopeDomain, r.ScopeRequired, r.ProtectTarget,
			"{"+r.FullScope+"}", "{"+r.SubjectKinds+"}", r.RiskLevel, r.SortOrder, r.DefinitionVersion, r.DefinitionDigest).Error
		if err != nil {
			return err
		}
	}
	for _, p := range newDefinitions {
		if err := tx.Exec(`INSERT INTO permission_dependencies SELECT p.id,q.id FROM permissions p CROSS JOIN permissions q
 WHERE p.status='ACTIVE' AND q.status='ACTIVE' AND p.code=? AND q.code IN ?
 ON CONFLICT DO NOTHING`, p.Code, p.Dependencies).Error; err != nil {
			return err
		}
	}
	return nil
}

// Removing a selected module also removes its own optional roles. All other
// absent roles require an exact, explicit set of codes, including on a rename.
func pendingRoles(tx *gorm.DB, c domain.Catalog, modules, confirmed []string) ([]string, error) {
	var active []string
	if err := tx.Raw("SELECT code FROM roles WHERE type='BUILTIN' AND status='ENABLED' ORDER BY code").Scan(&active).Error; err != nil {
		return nil, err
	}
	missing := map[string]bool{}
	var removed []string
	for _, code := range active {
		if _, ok := c.Roles[code]; ok {
			continue
		}
		removed = append(removed, code)
		owner, _, _ := strings.Cut(code, ".")
		if !slices.Contains(modules, owner) {
			missing[code] = true
		}
	}
	for _, code := range confirmed {
		if !missing[code] {
			return nil, fmt.Errorf("invalid or unexpected role retirement: %s", code)
		}
		delete(missing, code)
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("missing roles require explicit retirement: %s", strings.Join(slices.Sorted(maps.Keys(missing)), ","))
	}
	return removed, nil
}

func invalidatesSessions(tx *gorm.DB, c domain.Catalog, retired []string) (bool, error) {
	var rows []struct{ Code, Type, Permission string }
	if err := tx.Raw(`SELECT r.code,r.type,p.code AS permission FROM role_permissions rp
 JOIN permissions p ON p.id=rp.permission_id JOIN roles r ON r.id=rp.role_id
 WHERE rp.retired_at IS NULL AND p.code IN ?`, []string{access.SelfRead, access.SelfLogout}).Scan(&rows).Error; err != nil {
		return false, err
	}
	for _, r := range rows {
		if slices.Contains(retired, r.Permission) || r.Type == "BUILTIN" && !slices.Contains(c.Roles[r.Code].Permissions, r.Permission) {
			return true, nil
		}
	}
	return false, nil
}

func syncBuiltins(tx *gorm.DB, c domain.Catalog, removed []string) error {
	if len(removed) > 0 {
		if err := tx.Exec(`UPDATE roles SET status='DISABLED',version=version+1,updated_at=clock_timestamp()
   WHERE type='BUILTIN' AND code IN ?`, removed).Error; err != nil {
			return err
		}
		if err := tx.Exec(`UPDATE role_permissions SET retired_at=clock_timestamp() WHERE retired_at IS NULL
   AND role_id IN (SELECT id FROM roles WHERE type='BUILTIN' AND code IN ?)`, removed).Error; err != nil {
			return err
		}
	}

	rows, err := readBuiltins(tx)
	if err != nil {
		return err
	}
	for _, code := range slices.Sorted(maps.Keys(c.Roles)) {
		r := c.Roles[code]
		row := builtinRecord(r)
		if slices.Contains(rows, row) {
			continue
		}
		if err := tx.Exec(`INSERT INTO roles(code,type,status,name,normalized_name,description,system_managed)
 VALUES(?,'BUILTIN','ENABLED',?,?,?,?) ON CONFLICT(code) DO UPDATE
 SET status=excluded.status,name=excluded.name,normalized_name=excluded.normalized_name,description=excluded.description,
 version=roles.version+1,updated_at=clock_timestamp()`, row.Code, row.Name, row.NormalizedName, row.Description, row.SystemManaged).Error; err != nil {
			return err
		}
		if err := tx.Exec(`UPDATE role_permissions SET retired_at=clock_timestamp()
 WHERE role_id=(SELECT id FROM roles WHERE type='BUILTIN' AND code=?) AND retired_at IS NULL
 AND permission_id NOT IN (SELECT id FROM permissions WHERE status='ACTIVE' AND code IN ?)`, row.Code, r.Permissions).Error; err != nil {
			return err
		}
		if err := tx.Exec(`INSERT INTO role_permissions(role_id,permission_id,introduced_version)
 SELECT r.id,p.id,r.version FROM roles r CROSS JOIN permissions p
 WHERE r.type='BUILTIN' AND r.code=? AND p.status='ACTIVE' AND p.code IN ?
 AND NOT EXISTS(SELECT 1 FROM role_permissions rp WHERE rp.role_id=r.id AND rp.permission_id=p.id AND rp.retired_at IS NULL)`, row.Code, r.Permissions).Error; err != nil {
			return err
		}
	}
	return nil
}
