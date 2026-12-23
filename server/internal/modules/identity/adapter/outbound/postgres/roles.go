package postgres

import (
	"slices"
	"strings"
	"time"

	"stone-links/server/internal/access"
	"stone-links/server/internal/modules/identity/domain"
	out "stone-links/server/internal/modules/identity/port/outbound"
)

func (t transaction) Roles(q out.RoleQuery) ([]domain.Role, int64, error) {
	where := " FROM roles r WHERE r.status<>'DELETED'"
	var args []any
	if q.ID != "" {
		where += " AND r.id=?"
		args = append(args, q.ID)
	}
	if q.Code != "" {
		where += " AND r.code=?"
		args = append(args, q.Code)
		if t.changes != nil {
			if err := t.db.Exec("SELECT id FROM roles WHERE code=? FOR UPDATE", q.Code).Error; err != nil {
				return nil, 0, dbError(err)
			}
		}
	}
	if q.EligibleKind != "" {
		// A role must be usable in its entirety, including permissions in
		// other selected modules and all of their same-role dependencies.
		where += ` AND r.status='ENABLED' AND NOT r.system_managed AND EXISTS(
     SELECT 1 FROM role_permissions rp WHERE rp.role_id=r.id AND rp.retired_at IS NULL)
   AND NOT EXISTS(
     SELECT 1 FROM role_permissions rp JOIN permissions p ON rp.permission_id=p.id
     WHERE rp.role_id=r.id AND rp.retired_at IS NULL AND
       (p.status<>'ACTIVE' OR NOT (?=ANY(p.subject_kinds)) OR (NOT ? AND p.risk_level='PROTECTED') OR EXISTS(
         SELECT 1 FROM permission_dependencies d WHERE d.permission_id=p.id AND NOT EXISTS(
           SELECT 1 FROM role_permissions dep WHERE dep.role_id=r.id AND dep.permission_id=d.requires_permission_id AND dep.retired_at IS NULL))))`
		args = append(args, strings.TrimPrefix(q.EligibleKind, "SUBJECT_KIND_"), q.Protected)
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
		args = append(args, access.RoleNameKey(q.Keyword))
	}
	var total int64
	if err := t.db.Raw("SELECT count(*)"+where, args...).Row().Scan(&total); err != nil {
		return nil, 0, dbError(err)
	}
	if total == 0 {
		return nil, 0, nil
	}
	// Apply the same protection as Grants to suspended and scheduled grants
	// too. Keep this distinct from the role's current definition so a new,
	// narrower grant can still be delegated after a role edit.
	sql := `WITH page AS (SELECT r.*` + where + ` ORDER BY created_at DESC,id DESC LIMIT ? OFFSET ?),
 protected_grants AS (
 SELECT x.grant_id FROM grant_scope_groups x JOIN page p ON p.id=x.role_id
 JOIN grant_scope_conditions c ON c.group_id=x.id WHERE c.scope_code=?
 UNION ALL
 SELECT g.id FROM grants g JOIN page p ON p.id=g.role_id
 JOIN role_permissions hp ON hp.role_id=g.role_id AND hp.retired_at>=g.created_at
  AND hp.introduced_version<=g.accepted_role_version
 JOIN permissions h ON h.id=hp.permission_id AND h.risk_level='PROTECTED'),
 stats AS (SELECT g.role_id,count(*) AS grants,count(DISTINCT(g.subject_kind,g.issuer,g.subject_id)) AS subjects,
 bool_or(g.id IN (SELECT grant_id FROM protected_grants)) AS protected
 FROM grants g JOIN page p ON p.id=g.role_id
 WHERE g.status<>'REVOKED' AND (g.valid_until IS NULL OR g.valid_until>?) GROUP BY g.role_id)
 SELECT p.id,p.code,p.name,p.system_managed,'ROLE_TYPE_'||p.type,'ROLE_STATUS_'||p.status,p.description,p.version,p.created_at,p.updated_at,
 coalesce(s.subjects,0),coalesce(s.grants,0),coalesce(s.protected,false),
 EXISTS(SELECT 1 FROM grants g WHERE g.role_id=p.id AND g.user_id=?::uuid
  AND g.status<>'REVOKED' AND (g.valid_until IS NULL OR g.valid_until>?)),
 EXISTS(SELECT 1 FROM grants g WHERE g.role_id=p.id)
 FROM page p LEFT JOIN stats s ON p.id=s.role_id ORDER BY p.created_at DESC,p.id DESC`
	if q.Limit <= 0 && (q.ID != "" || q.Code != "") {
		q.Limit = 1
	}
	rows, e := t.db.Raw(sql, append(args, q.Limit, q.Offset, access.AllAccounts, q.At, nullable(q.ActorID), q.At)...).Rows()
	if e != nil {
		return nil, 0, dbError(e)
	}
	defer rows.Close()
	var result []domain.Role
	var ids []string
	for rows.Next() {
		var r domain.Role
		if err := rows.Scan(&r.ID, &r.Code, &r.Name, &r.SystemManaged, &r.Type, &r.Status, &r.Description, &r.Version, &r.CreatedAt, &r.UpdatedAt, &r.SubjectCount, &r.GrantCount, &r.HasProtectedGrants, &r.HeldByActor, &r.Referenced); err != nil {
			return nil, 0, dbError(err)
		}
		ids = append(ids, r.ID)
		result = append(result, r)
	}
	if rows.Err() != nil {
		return nil, 0, dbError(rows.Err())
	}
	links, err := t.associations(ids)
	if err != nil {
		return nil, 0, err
	}
	for i := range result {
		a := links[result[i].ID]
		result[i].Associations = a.ids
		result[i].Introduced = a.versions
		result[i].GlobalPermissions = a.globals
		result[i].Protected = a.protected
		result[i].PermissionCount = int32(len(a.ids))
	}
	if q.ID != "" && len(result) > 0 {
		if err = t.db.Raw(`SELECT DISTINCT p.code FROM role_permissions rp JOIN permissions p ON p.id=rp.permission_id
    WHERE rp.role_id=? AND p.status='RETIRED' AND EXISTS(SELECT 1 FROM grants g WHERE g.role_id=rp.role_id AND g.accepted_role_version>=rp.introduced_version)
    AND NOT EXISTS(SELECT 1 FROM role_permissions live JOIN permissions cp ON cp.id=live.permission_id
        WHERE live.role_id=rp.role_id AND live.retired_at IS NULL AND cp.status='ACTIVE' AND cp.code=p.code)
    ORDER BY p.code`, q.ID).Scan(&result[0].Retired).Error; err != nil {
			return nil, 0, dbError(err)
		}
	}
	return result, total, nil
}

// roleCandidates supplies the ordinary resolver with the inputs for counting
// effective grants. Join scopes once, using the role links and status already
// read in this transaction. The left joins preserve global-only grants.
func (t transaction) roleCandidates(q out.GrantQuery) ([]domain.GrantRecord, int64, error) {
	ids := make([]string, 0, len(q.CountRoles))
	var estimate int64
	for id, role := range q.CountRoles {
		ids = append(ids, id)
		estimate += role.GrantCount
	}
	rows, err := t.db.Raw(`SELECT g.id,g.role_id,'SUBJECT_KIND_'||g.subject_kind,g.issuer,g.subject_id,
 coalesce(u.password_hash IS NOT NULL AND u.status='USER_STATUS_ENABLED',false),
 g.accepted_role_version,g.version,g.valid_from,g.valid_until,
 coalesce(x.id::text,''),coalesce(x.role_permission_id::text,''),coalesce(p.code,''),
 coalesce(c.scope_code,''),coalesce(c.scope_version,0),c.parameters
 FROM grants g LEFT JOIN users u ON g.user_id=u.id
 LEFT JOIN grant_scope_groups x ON x.grant_id=g.id
 LEFT JOIN permissions p ON x.permission_id=p.id
 LEFT JOIN grant_scope_conditions c ON c.group_id=x.id
 WHERE g.role_id=ANY(?::uuid[]) AND g.status='ACTIVE' AND (g.valid_until IS NULL OR g.valid_until>?)
 ORDER BY g.id,p.code,x.position,c.position`, "{"+strings.Join(ids, ",")+"}", q.At).Rows()
	if err != nil {
		return nil, 0, dbError(err)
	}
	defer rows.Close()
	records := make([]domain.GrantRecord, 0, min(estimate, 4096))
	var g domain.GrantRecord
	var roleID string
	for rows.Next() {
		var group, generation, code string
		var c domain.Condition
		var params []byte
		if err := rows.Scan(&g.ID, &roleID, &g.Subject.Kind, &g.Subject.Issuer, &g.Subject.ID, &g.Subject.Available,
			&g.AcceptedRoleVersion, &g.Version, &g.ValidFrom, &g.ValidUntil, &group, &generation, &code, &c.ScopeCode, &c.ScopeVersion, &params); err != nil {
			return nil, 0, dbError(err)
		}
		if n := len(records); n == 0 || records[n-1].ID != g.ID {
			r := q.CountRoles[roleID]
			g.Role, g.RoleStatus, g.CurrentRoleVersion, g.Status = r.RoleRef, r.Status, r.Version, domain.Active
			g.Current, g.Introduced = r.Associations, r.Introduced
			g.Bindings = nil
			applyGlobals(&g, r.GlobalPermissions)
			records = append(records, g)
		}
		if group != "" {
			if err := appendCondition(&records[len(records)-1], group, generation, code, c, params); err != nil {
				return nil, 0, dbError(err)
			}
		}
	}
	return records, int64(len(records)), dbError(rows.Err())
}

// One immutable association map per role can be shared by many grants.
type associations struct {
	ids       map[string]string
	versions  map[string]int64
	globals   []string
	protected bool
}

func (t transaction) associations(ids []string) (map[string]associations, error) {
	result := map[string]associations{}
	if len(ids) == 0 {
		return result, nil
	}
	var rows []struct {
		RoleID, Code, ID         string
		IntroducedVersion        int64
		ScopeRequired, Protected bool
	}
	err := t.db.Raw(`SELECT rp.role_id,p.code,rp.id,rp.introduced_version,p.scope_required,p.risk_level='PROTECTED' AS protected
 FROM role_permissions rp JOIN permissions p ON rp.permission_id=p.id
 WHERE rp.role_id=ANY(?::uuid[]) AND rp.retired_at IS NULL AND p.status='ACTIVE' ORDER BY p.code COLLATE "C"`, "{"+strings.Join(ids, ",")+"}").Scan(&rows).Error
	if err != nil {
		return nil, dbError(err)
	}
	for _, r := range rows {
		a := result[r.RoleID]
		if a.ids == nil {
			a.ids = map[string]string{}
			a.versions = map[string]int64{}
		}
		a.ids[r.Code] = r.ID
		a.versions[r.Code] = r.IntroducedVersion
		if !r.ScopeRequired {
			a.globals = append(a.globals, r.Code)
		}
		a.protected = a.protected || r.Protected
		result[r.RoleID] = a
	}
	return result, nil
}

func (t transaction) SaveRole(r domain.Role, actor string, added, removed []string) error {
	status := strings.TrimPrefix(r.Status, "ROLE_STATUS_")
	key := access.RoleNameKey(r.Name)
	if r.Version == 1 {
		e := t.db.Exec(`INSERT INTO roles(id,code,name,normalized_name,description,type,status,created_by,updated_by,created_at,updated_at)
 VALUES(?,?,?,?,?,'CUSTOM',?,?,?,?,?)`, r.ID, r.Code, r.Name, key, r.Description, status, actor, actor, r.CreatedAt, r.UpdatedAt).Error
		if e != nil {
			return dbError(e)
		}
	} else {
		if r.Status != domain.RoleEnabled || len(removed) > 0 {
			var ids []string
			if r.Status != domain.RoleEnabled || slices.Contains(removed, access.SelfRead) || slices.Contains(removed, access.SelfLogout) {
				if err := t.db.Raw(`SELECT DISTINCT user_id FROM grants WHERE user_id IS NOT NULL AND role_id=?
      AND status='ACTIVE' AND (valid_until IS NULL OR valid_until>statement_timestamp()) ORDER BY user_id`, r.ID).Scan(&ids).Error; err != nil {
					return dbError(err)
				}
			}
			if err := t.beforeChange(ids...); err != nil {
				return err
			}
		}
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
		res := t.db.Exec(`INSERT INTO role_permissions(role_id,permission_id,assigned_by,introduced_version) SELECT ?,id,?,? FROM permissions WHERE code IN ? AND status='ACTIVE' ORDER BY id`, r.ID, actor, r.Version, added)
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
