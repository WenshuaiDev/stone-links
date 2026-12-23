package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"gorm.io/gorm"

	"stone-links/server/internal/access"
	"stone-links/server/internal/modules/identity/domain"
)

// Compare the metadata and all links from one snapshot. A digest alone cannot
// detect missing, modified or incorrectly restored rows.
func (s *Store) CatalogReady(ctx context.Context, c domain.Catalog) bool {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var digest string
		if err := tx.Raw("SELECT catalog_digest FROM authorization_state WHERE id=1").Row().Scan(&digest); err != nil {
			return err
		}
		if digest == "" || digest != c.Digest {
			return errors.New("access catalog is not installed for this build")
		}
		return verifyCatalog(tx, c)
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true}) == nil
}

type permissionRow struct {
	Code, Module, Name, Description, ScopeDomain string
	ScopeRequired, Assignable                    bool
	SubjectKinds, RiskLevel                      string
	SortOrder, DefinitionVersion                 int32
	DefinitionDigest, Dependencies               string
}

func sortedCodes(codes []string) string {
	keys := slices.Clone(codes)
	slices.Sort(keys)
	return strings.Join(keys, ",")
}

func permissionRecord(p access.Permission, digest string) permissionRow {
	kinds := make([]string, len(p.SubjectKinds))
	for i, k := range p.SubjectKinds {
		kinds[i] = strings.TrimPrefix(k, "SUBJECT_KIND_")
	}
	return permissionRow{
		Code: p.Code, Module: p.Module, Name: p.Name, Description: p.Description,
		ScopeDomain: p.ScopeDomain, ScopeRequired: p.ScopeRequired, Assignable: p.Assignable,
		SubjectKinds: strings.Join(kinds, ","), RiskLevel: strings.TrimPrefix(p.RiskLevel, "RISK_LEVEL_"),
		SortOrder: p.SortOrder, DefinitionVersion: p.Version, DefinitionDigest: digest,
		Dependencies: sortedCodes(p.Dependencies),
	}
}

type builtinRow struct {
	Code, Name, NormalizedName, Description, Kind, Status, Permissions string
}

func builtinRecord(r access.Role) builtinRow {
	return builtinRow{Code: r.Code, Name: r.Name, NormalizedName: roleNameKey(r.Name),
		Description: r.Description, Kind: r.Kind, Status: "ENABLED", Permissions: sortedCodes(r.Permissions)}
}

// A dangling link to an older version must fail comparison even if a new
// permission with the same code exists. '!' cannot occur in a permission code.
func readBuiltins(db *gorm.DB) ([]builtinRow, error) {
	var rows []builtinRow
	err := db.Raw(`SELECT r.code,r.name,r.normalized_name,r.description,r.builtin_kind AS kind,r.status,
 coalesce((SELECT string_agg(CASE WHEN p.status='ACTIVE' THEN p.code ELSE '!' END,',' ORDER BY p.code COLLATE "C")
 FROM role_permissions rp JOIN permissions p ON p.id=rp.permission_id
 WHERE rp.role_id=r.id AND rp.retired_at IS NULL),'') AS permissions
 FROM roles r WHERE r.type='BUILTIN'`).Scan(&rows).Error
	return rows, err
}

// Scope history survives module retirement. Compare only the selected codes,
// but always use their highest installed versions, including prior installs.
func pendingScopes(db *gorm.DB, c domain.Catalog) ([]string, error) {
	codes := slices.Sorted(maps.Keys(c.Scopes))
	var rows []struct {
		Code, DefinitionDigest string
		DefinitionVersion      int32
	}
	if err := db.Raw(`SELECT DISTINCT ON (code) code,definition_version,definition_digest
 FROM scope_versions WHERE code IN ? ORDER BY code,definition_version DESC`, codes).Scan(&rows).Error; err != nil {
		return nil, err
	}
	current := map[string]bool{}
	for _, r := range rows {
		version := c.Scopes[r.Code].Version
		if r.DefinitionVersion > version || r.DefinitionVersion == version && r.DefinitionDigest != c.ScopeDigests[r.Code] {
			return nil, fmt.Errorf("scope version conflict: %s", r.Code)
		}
		current[r.Code] = r.DefinitionVersion == version
	}
	return slices.DeleteFunc(codes, func(code string) bool { return current[code] }), nil
}

func verifyCatalog(db *gorm.DB, c domain.Catalog) error {
	missing, err := pendingScopes(db, c)
	if err != nil {
		return err
	}
	if len(missing) != 0 {
		return fmt.Errorf("missing scope version: %s", missing[0])
	}
	var rows []permissionRow
	if err := db.Raw(`SELECT p.code,p.module,p.name,p.description,p.scope_domain,p.scope_required,p.assignable,
 array_to_string(p.subject_kinds,',') AS subject_kinds,p.risk_level,p.sort_order,p.definition_version,p.definition_digest,
 coalesce((SELECT string_agg(CASE WHEN x.status='ACTIVE' THEN x.code ELSE '!' END,',' ORDER BY x.code COLLATE "C")
 FROM permission_dependencies deps JOIN permissions x ON x.id=deps.requires_permission_id
 WHERE deps.permission_id=p.id),'') AS dependencies
 FROM permissions p WHERE p.status='ACTIVE'`).Scan(&rows).Error; err != nil {
		return err
	}
	if len(rows) != len(c.Permissions) {
		return errors.New("active permission count mismatch")
	}
	for _, row := range rows {
		p, ok := c.Permissions[row.Code]
		if !ok || row != permissionRecord(p, c.Digests[row.Code]) {
			return fmt.Errorf("permission or dependency mismatch: %s", row.Code)
		}
	}
	roles, err := readBuiltins(db)
	if err != nil {
		return err
	}
	if len(roles) != len(c.Roles) {
		return errors.New("built-in role count mismatch")
	}
	for _, row := range roles {
		r, ok := c.Roles[row.Code]
		if !ok || row != builtinRecord(r) {
			return fmt.Errorf("built-in role or permission link mismatch: %s", row.Code)
		}
	}
	return nil
}
