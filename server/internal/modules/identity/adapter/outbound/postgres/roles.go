package postgres

import (
	"strings"
	"time"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"

	"stone-links/server/internal/access"
	"stone-links/server/internal/modules/identity/domain"
	out "stone-links/server/internal/modules/identity/port/outbound"
)

func (s *Store) NormalizeRoleName(name string) string { return norm.NFC.String(name) }
func roleNameKey(name string) string                  { return cases.Fold().String(norm.NFC.String(name)) }

func (t transaction) Roles(q out.RoleQuery) ([]domain.Role, int64, error) {
	where := " FROM roles r WHERE r.status<>'DELETED'"
	var args []any
	if q.ID != "" {
		where += " AND r.id=?"
		args = append(args, q.ID)
	}
	if q.Type != "" {
		where += " AND r.type=?"
		args = append(args, strings.TrimPrefix(q.Type, "ROLE_TYPE_"))
	}
	if q.Status != "" {
		where += " AND r.status=?"
		args = append(args, strings.TrimPrefix(q.Status, "ROLE_STATUS_"))
	}
	if q.Keyword != "" {
		where += " AND strpos(r.normalized_name,?)>0"
		args = append(args, roleNameKey(q.Keyword))
	}
	var total int64
	if err := t.db.Raw("SELECT count(*)"+where, args...).Row().Scan(&total); err != nil {
		return nil, 0, dbError(err)
	}
	if total == 0 {
		return nil, 0, nil
	}
	sql := `WITH page AS (SELECT r.*` + where + ` ORDER BY created_at DESC,id DESC LIMIT ? OFFSET ?),
 stats AS (SELECT g.role_id,count(*) AS grants,count(DISTINCT(g.subject_kind,g.issuer,g.subject_id)) AS subjects,
 count(*) FILTER (WHERE g.status='ACTIVE' AND g.valid_from<=? AND
 (g.subject_kind='APPLICATION' OR u.status='USER_STATUS_ENABLED' AND u.password_hash IS NOT NULL) AND
 (g.kind='ADMIN' OR EXISTS (
    SELECT 1 FROM grant_scope_groups x
    JOIN role_permissions a ON a.id=x.role_permission_id AND a.retired_at IS NULL
    JOIN permissions p ON p.id=x.permission_id AND p.code=? AND p.status='ACTIVE'
    WHERE x.grant_id=g.id AND x.mode='SCOPED'
    AND EXISTS (SELECT 1 FROM grant_scope_conditions c WHERE c.group_id=x.id)
    AND NOT EXISTS (
        SELECT 1 FROM grant_scope_conditions c WHERE c.group_id=x.id AND NOT (
          c.scope_version=1 AND (
            (c.scope_code IN (?,?) AND c.parameters='{"none":{}}'::jsonb)
            OR (c.scope_code=? AND EXISTS (
              SELECT 1 FROM jsonb_array_elements_text(c.parameters->'identifierList'->'values') AS allowed(id)
              JOIN users subject ON subject.id=allowed.id::uuid
              WHERE subject.id<>g.user_id AND NOT EXISTS (
                SELECT 1 FROM grants adm WHERE adm.user_id=subject.id AND adm.kind='ADMIN' AND adm.status='ACTIVE'
              )
            ))
          )
        )
    )
  ))) AS effective
 FROM grants g JOIN page p ON p.id=g.role_id LEFT JOIN users u ON u.id=g.user_id
 WHERE g.status<>'REVOKED' AND (g.valid_until IS NULL OR g.valid_until>?) GROUP BY g.role_id)
 SELECT p.id,p.code,p.name,'ROLE_TYPE_'||p.type AS type,'ROLE_STATUS_'||p.status AS status,p.description,p.version,p.created_at,p.updated_at,
 (SELECT count(*) FROM role_permissions WHERE role_id=p.id AND retired_at IS NULL) AS permission_count,
 CASE WHEN p.code=? THEN (SELECT count(*) FROM users WHERE status='USER_STATUS_ENABLED' AND password_hash IS NOT NULL)
 ELSE coalesce(s.subjects,0) END AS subject_count,coalesce(s.grants,0) AS grant_count,
 CASE WHEN p.status='ENABLED' THEN coalesce(s.effective,0) ELSE 0 END AS effective_grant_count
 FROM page p LEFT JOIN stats s ON p.id=s.role_id ORDER BY p.created_at DESC,p.id DESC`
	rows, e := t.db.Raw(sql, append(args, q.Limit, q.Offset, q.At, access.UserRead, access.AllUsers, access.CreatedUsers, access.SelectedUsers, q.At, access.MemberRole)...).Rows()
	if e != nil {
		return nil, 0, dbError(e)
	}
	defer rows.Close()
	var result []domain.Role
	for rows.Next() {
		var r domain.Role
		if err := rows.Scan(&r.ID, &r.Code, &r.Name, &r.Type, &r.Status, &r.Description, &r.Version, &r.CreatedAt, &r.UpdatedAt, &r.PermissionCount, &r.SubjectCount, &r.GrantCount, &r.EffectiveGrantCount); err != nil {
			return nil, 0, dbError(err)
		}
		result = append(result, r)
	}
	if rows.Err() != nil {
		return nil, 0, dbError(rows.Err())
	}
	if q.ID != "" && len(result) > 0 {
		links, err := t.Associations([]string{q.ID})
		if err != nil {
			return nil, 0, err
		}
		result[0].Associations = links[q.ID]
		if err = t.db.Raw(`SELECT DISTINCT p.code FROM role_permissions rp JOIN permissions p ON p.id=rp.permission_id
    WHERE rp.role_id=? AND p.status='RETIRED' AND EXISTS(SELECT 1 FROM grant_scope_groups sg WHERE sg.role_permission_id=rp.id)
    AND NOT EXISTS(SELECT 1 FROM role_permissions live JOIN permissions cp ON cp.id=live.permission_id
        WHERE live.role_id=rp.role_id AND live.retired_at IS NULL AND cp.status='ACTIVE' AND cp.code=p.code)
    ORDER BY p.code`, q.ID).Scan(&result[0].Retired).Error; err != nil {
			return nil, 0, dbError(err)
		}
	}
	return result, total, nil
}
func (t transaction) Associations(ids []string) (map[string]map[string]string, error) {
	result := map[string]map[string]string{}
	if len(ids) == 0 {
		return result, nil
	}
	var rows []struct{ RoleID, Code, ID string }
	err := t.db.Raw(`SELECT rp.role_id,p.code,rp.id FROM role_permissions rp JOIN permissions p ON rp.permission_id=p.id
 JOIN roles r ON r.id=rp.role_id WHERE rp.role_id IN ? AND rp.retired_at IS NULL AND p.status='ACTIVE'`, ids).Scan(&rows).Error
	for _, v := range rows {
		if result[v.RoleID] == nil {
			result[v.RoleID] = map[string]string{}
		}
		result[v.RoleID][v.Code] = v.ID
	}
	return result, dbError(err)
}
func (t transaction) SaveRole(r domain.Role, actor string, added, removed []string) error {
	status := strings.TrimPrefix(r.Status, "ROLE_STATUS_")
	key := roleNameKey(r.Name)
	if r.Version == 1 {
		e := t.db.Exec(`INSERT INTO roles(id,code,name,normalized_name,description,type,status,created_by,updated_by,created_at,updated_at)
 VALUES(?,?,?,?,?,'CUSTOM',?,?,?,?,?)`, r.ID, r.Code, r.Name, key, r.Description, status, actor, actor, r.CreatedAt, r.UpdatedAt).Error
		if e != nil {
			return dbError(e)
		}
	} else {
		res := t.db.Exec(`UPDATE roles SET name=?,normalized_name=?,description=?,status=?,version=?,updated_by=?,updated_at=?,deleted_at=CASE WHEN ?='DELETED' THEN clock_timestamp() END
 WHERE id=? AND version=? AND type='CUSTOM' AND status<>'DELETED'`, r.Name, key, r.Description, status, r.Version, actor, r.UpdatedAt, status, r.ID, r.Version-1)
		if res.Error != nil {
			return dbError(res.Error)
		}
		if res.RowsAffected != 1 {
			return domain.Fail("VERSION_CONFLICT")
		}
	}
	if len(removed) > 0 {
		res := t.db.Exec(`UPDATE role_permissions SET retired_at=clock_timestamp() WHERE role_id=? AND retired_at IS NULL AND permission_id IN (SELECT id FROM permissions WHERE status='ACTIVE' AND code IN ?)`, r.ID, removed)
		if res.Error != nil || int(res.RowsAffected) != len(removed) {
			return domain.Fail("DEPENDENCY_UNAVAILABLE")
		}
	}
	if len(added) > 0 {
		res := t.db.Exec(`INSERT INTO role_permissions(role_id,permission_id,assigned_by) SELECT ?,id,? FROM permissions WHERE code IN ? AND status='ACTIVE' AND assignable ORDER BY id`, r.ID, actor, added)
		if res.Error != nil || int(res.RowsAffected) != len(added) {
			return domain.Fail("DEPENDENCY_UNAVAILABLE")
		}
	}
	return nil
}
func (t transaction) OwnsRole(user, role string, at time.Time) (bool, error) {
	var yes bool
	err := t.db.Raw("SELECT EXISTS(SELECT 1 FROM grants WHERE user_id=? AND role_id=? AND status<>'REVOKED' AND (valid_until IS NULL OR valid_until>?))", user, role, at).Row().Scan(&yes)
	return yes, dbError(err)
}
func (t transaction) RoleReferenced(id string) (bool, error) {
	var yes bool
	err := t.db.Raw("SELECT EXISTS(SELECT 1 FROM grants WHERE role_id=?)", id).Row().Scan(&yes)
	return yes, dbError(err)
}
