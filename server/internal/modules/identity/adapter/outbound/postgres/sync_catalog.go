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
func SyncCatalog(ctx context.Context, db *gorm.DB, c domain.Catalog, retireModules []string) error {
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
			if len(retireModules) != 0 {
				return errors.New("no module is pending retirement")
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
		scopes, err := pendingScopes(tx, c)
		if err != nil {
			return err
		}
		for _, code := range scopes {
			if err := tx.Exec(`INSERT INTO scope_versions(code,definition_version,definition_digest)
 VALUES(?,?,?)`, code, c.Scopes[code].Version, c.ScopeDigests[code]).Error; err != nil {
				return err
			}
		}
		if err := syncPermissions(tx, c, retired); err != nil {
			return err
		}
		if err := syncBuiltins(tx, c); err != nil {
			return err
		}
		if err := verifyCatalog(tx, c); err != nil {
			return err
		}
		// Fresh databases start at revision 1 without fabricated change history.
		if first {
			return tx.Exec("UPDATE authorization_state SET catalog_digest=?,updated_at=clock_timestamp() WHERE id=1", c.Digest).Error
		}
		if err := tx.Exec("UPDATE authorization_state SET revision=revision+1,catalog_digest=?,updated_at=clock_timestamp() WHERE id=1", c.Digest).Error; err != nil {
			return err
		}
		return tx.Exec(`INSERT INTO audit_logs(request_id,action,result,reason,source,category,change_summary,revision_before,revision_after)
 VALUES(gen_random_uuid()::text,'SyncCatalog','SUCCESS','CATALOG_CHANGED','MAINTENANCE','AUTHORIZATION',
 jsonb_build_object('retired',?::text,'count',?::int),?,?)`, strings.Join(retired, ","), len(c.Permissions), before, before+1).Error
	})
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
	// Retain the old (code, version) and all historical grant FKs. A reinstall
	// can reactivate a definition but must never reopen its retired links.
	for code, p := range c.Permissions {
		r := permissionRecord(p, c.Digests[code])
		err := tx.Exec(`INSERT INTO permissions(code,module,name,description,scope_domain,scope_required,assignable,subject_kinds,risk_level,sort_order,definition_version,status,definition_digest)
 VALUES(?,?,?,?,?,?,?,?::text[],?,?,?,'ACTIVE',?) ON CONFLICT(code,definition_version) DO UPDATE
 SET status='ACTIVE',name=excluded.name,description=excluded.description,sort_order=excluded.sort_order
 WHERE (permissions.status,permissions.name,permissions.description,permissions.sort_order)
 IS DISTINCT FROM ('ACTIVE',excluded.name,excluded.description,excluded.sort_order)`,
			r.Code, r.Module, r.Name, r.Description, r.ScopeDomain, r.ScopeRequired, r.Assignable,
			"{"+r.SubjectKinds+"}", r.RiskLevel, r.SortOrder, r.DefinitionVersion, r.DefinitionDigest).Error
		if err != nil {
			return err
		}
	}
	if err := tx.Exec("DELETE FROM permission_dependencies WHERE permission_id IN (SELECT id FROM permissions WHERE status='ACTIVE')").Error; err != nil {
		return err
	}
	for _, p := range c.Permissions {
		if len(p.Dependencies) == 0 {
			continue
		}
		if err := tx.Exec(`INSERT INTO permission_dependencies SELECT p.id,q.id FROM permissions p CROSS JOIN permissions q
 WHERE p.status='ACTIVE' AND q.status='ACTIVE' AND p.code=? AND q.code IN ?`, p.Code, p.Dependencies).Error; err != nil {
			return err
		}
	}
	return nil
}

func syncBuiltins(tx *gorm.DB, c domain.Catalog) error {
	rows, err := readBuiltins(tx)
	if err != nil {
		return err
	}
	for _, r := range c.Roles {
		row := builtinRecord(r)
		if slices.Contains(rows, row) {
			continue
		}
		if err := tx.Exec(`INSERT INTO roles(code,type,builtin_kind,status,name,normalized_name,description)
 VALUES(?,'BUILTIN',?,'ENABLED',?,?,?) ON CONFLICT(code) DO UPDATE
 SET name=excluded.name,normalized_name=excluded.normalized_name,description=excluded.description,
 version=roles.version+1,updated_at=clock_timestamp()`, row.Code, row.Kind, row.Name, row.NormalizedName, row.Description).Error; err != nil {
			return err
		}
		if err := tx.Exec(`UPDATE role_permissions SET retired_at=clock_timestamp()
 WHERE role_id=(SELECT id FROM roles WHERE type='BUILTIN' AND code=?) AND retired_at IS NULL
 AND permission_id NOT IN (SELECT id FROM permissions WHERE status='ACTIVE' AND code IN ?)`, row.Code, r.Permissions).Error; err != nil {
			return err
		}
		if err := tx.Exec(`INSERT INTO role_permissions(role_id,permission_id)
 SELECT r.id,p.id FROM roles r CROSS JOIN permissions p
 WHERE r.type='BUILTIN' AND r.code=? AND p.status='ACTIVE' AND p.code IN ?
 ON CONFLICT(role_id,permission_id) WHERE retired_at IS NULL DO NOTHING`, row.Code, r.Permissions).Error; err != nil {
			return err
		}
	}
	return nil
}
