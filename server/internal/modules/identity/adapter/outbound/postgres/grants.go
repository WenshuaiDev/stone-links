package postgres

import (
	"encoding/json"
	"stone-links/server/internal/modules/identity/domain"
	out "stone-links/server/internal/modules/identity/port/outbound"
	"strings"
)

func (t transaction) Grants(q out.GrantQuery) ([]domain.GrantRecord, int64, error) {
	sql := " FROM grants g JOIN roles r ON r.id=g.role_id LEFT JOIN users u ON g.user_id=u.id WHERE TRUE"
	args := []any{}
	add := func(expr string, v any) { sql += " AND " + expr; args = append(args, v) }
	if q.ID != "" {
		add("g.id=?", q.ID)
	}
	if q.RoleID != "" {
		add("g.role_id=?", q.RoleID)
	}
	if q.UserIDs != nil {
		add("g.user_id=ANY(?::uuid[])", "{"+strings.Join(q.UserIDs, ",")+"}")
	}
	if q.RoleIDs != nil {
		add("g.role_id=ANY(?::uuid[])", "{"+strings.Join(q.RoleIDs, ",")+"}")
	}
	if q.Status != "" {
		add("g.status=?", strings.TrimPrefix(q.Status, "GRANT_STATUS_"))
	}
	if q.Subject.Kind != "" {
		add("g.subject_kind=?", strings.TrimPrefix(q.Subject.Kind, "SUBJECT_KIND_"))
	}
	if q.Subject.Issuer != "" {
		add("g.issuer=?", q.Subject.Issuer)
	}
	if q.Subject.ID != "" {
		add("g.subject_id=?", q.Subject.ID)
	}
	if q.From != nil {
		add("g.created_at>=?", *q.From)
	}
	if q.Until != nil {
		add("g.created_at<?", *q.Until)
	}
	if q.ExpiresBefore != nil {
		add("g.valid_until>?", q.At)
		add("g.valid_until<?", *q.ExpiresBefore)
	}
	if q.Current {
		add("g.status='ACTIVE' AND (g.valid_until IS NULL OR g.valid_until>?)", q.At)
	}
	if q.Module != "" {
		add("EXISTS (SELECT 1 FROM grant_scope_groups x JOIN permissions p ON p.id=x.permission_id WHERE x.grant_id=g.id AND p.module=?)", q.Module)
	}
	if q.ScopeCode != "" {
		add("EXISTS (SELECT 1 FROM grant_scope_groups x JOIN grant_scope_conditions c ON x.id=c.group_id WHERE x.grant_id=g.id AND c.scope_code=?)", q.ScopeCode)
	}
	if q.Keyword != "" {
		add("strpos(lower(concat_ws(' ',r.name,u.username,u.display_name,g.subject_id,g.remark)),lower(?))>0", q.Keyword)
	}
	var total int64
	if q.Limit > 0 {
		if err := t.db.Raw("SELECT count(*)"+sql, args...).Row().Scan(&total); err != nil {
			return nil, 0, dbError(err)
		}
		if total == 0 {
			return nil, 0, nil
		}
	}
	sql += " ORDER BY g.created_at DESC,g.id DESC"
	if q.Limit > 0 {
		sql += " LIMIT ? OFFSET ?"
		args = append(args, q.Limit, q.Offset)
	}
	columns := `SELECT g.id,'SUBJECT_KIND_'||g.subject_kind,g.issuer,g.subject_id,coalesce(u.display_name||'（'||u.username||'）',''),
 coalesce(u.password_hash IS NOT NULL AND u.status='USER_STATUS_ENABLED',false),coalesce(u.auth_version,0),r.id,r.code,r.name,'ROLE_STATUS_'||r.status,
 'GRANT_KIND_'||g.kind,'GRANT_STATUS_'||g.status,g.version,g.valid_from,g.valid_until,coalesce(g.created_by::text,''),g.created_at,g.updated_at,coalesce(g.revoked_by::text,''),g.revoked_at,g.remark,coalesce(g.batch_id::text,'')`
	rows, err := t.db.Raw(columns+sql, args...).Rows()
	if err != nil {
		return nil, 0, dbError(err)
	}
	defer rows.Close()
	var records []domain.GrantRecord
	indexes := map[string]int{}
	var ids, roles []string
	seen := map[string]bool{}
	for rows.Next() {
		var g domain.GrantRecord
		err = rows.Scan(&g.ID, &g.Subject.Kind, &g.Subject.Issuer, &g.Subject.ID, &g.Subject.Label, &g.Subject.Available, &g.Subject.AuthVersion, &g.Role.ID, &g.Role.Code, &g.Role.Name, &g.RoleStatus, &g.Kind, &g.Status, &g.Version, &g.ValidFrom, &g.ValidUntil, &g.CreatedBy, &g.CreatedAt, &g.UpdatedAt, &g.RevokedBy, &g.RevokedAt, &g.Remark, &g.BatchID)
		if err != nil {
			return nil, 0, dbError(err)
		}
		if !seen[g.Role.ID] {
			roles = append(roles, g.Role.ID)
			seen[g.Role.ID] = true
		}
		if g.Kind == domain.CustomGrant {
			indexes[g.ID] = len(records)
			ids = append(ids, g.ID)
		}
		records = append(records, g)
	}
	if rows.Err() != nil {
		return nil, 0, dbError(rows.Err())
	}
	if q.Limit == 0 {
		total = int64(len(records))
	}
	if len(ids) == 0 {
		return records, total, nil
	}
	links, e := t.Associations(roles)
	if e != nil {
		return nil, 0, e
	}
	for i := range records {
		records[i].Current = links[records[i].Role.ID]
	}
	rows, err = t.db.Raw(`SELECT x.grant_id,x.id,x.role_permission_id,p.code,'BINDING_MODE_'||x.mode,coalesce(c.scope_code,''),coalesce(c.scope_version,0),coalesce(c.parameters,'{}'::jsonb)
 FROM grant_scope_groups x JOIN permissions p ON x.permission_id=p.id LEFT JOIN grant_scope_conditions c ON c.group_id=x.id
 WHERE x.grant_id=ANY(?::uuid[]) ORDER BY x.grant_id,p.code,x.position,c.position`, "{"+strings.Join(ids, ",")+"}").Rows()
	if err != nil {
		return nil, 0, dbError(err)
	}
	defer rows.Close()
	for rows.Next() {
		var grant, group, generation, code, mode string
		var c domain.Condition
		var params []byte
		if err = rows.Scan(&grant, &group, &generation, &code, &mode, &c.ScopeCode, &c.ScopeVersion, &params); err != nil {
			return nil, 0, dbError(err)
		}
		g := &records[indexes[grant]]
		if n := len(g.Bindings); n == 0 || g.Bindings[n-1].PermissionCode != code {
			g.Bindings = append(g.Bindings, domain.Binding{PermissionCode: code, Generation: generation, Mode: mode})
		}
		if mode == domain.Global {
			g.Bindings[len(g.Bindings)-1].Groups = []domain.Group{}
			continue
		}
		b := &g.Bindings[len(g.Bindings)-1]
		if n := len(b.Groups); n == 0 || b.Groups[n-1].ID != group {
			b.Groups = append(b.Groups, domain.Group{ID: group})
		}
		if c.ScopeCode != "" {
			if err = json.Unmarshal(params, &c.Parameters); err != nil {
				return nil, 0, dbError(err)
			}
			v := &b.Groups[len(b.Groups)-1]
			v.Conditions = append(v.Conditions, c)
		}
	}
	return records, total, dbError(rows.Err())
}
func bindingDigest(bindings []domain.Binding) string {
	var gens []string
	for _, b := range bindings {
		gens = append(gens, b.Generation)
	}
	return domain.Digest([]any{bindings, gens})
}
func (t transaction) Duplicate(g domain.GrantRecord) (bool, error) {
	var ids []string
	err := t.db.Raw(`SELECT id FROM grants WHERE subject_kind=? AND issuer=? AND subject_id=? AND role_id=? AND
 id<>? AND status<>'REVOKED' AND normalized_binding_digest=? AND
 tstzrange(valid_from,valid_until,'[)') && tstzrange(?,?,'[)')`,
		strings.TrimPrefix(g.Subject.Kind, "SUBJECT_KIND_"), g.Subject.Issuer, g.Subject.ID, g.Role.ID, g.ID, bindingDigest(g.Bindings), g.ValidFrom, g.ValidUntil).Scan(&ids).Error
	if err != nil {
		return false, dbError(err)
	}
	for _, id := range ids {
		rows, _, err := t.Grants(out.GrantQuery{ID: id})
		if err != nil {
			return false, err
		}
		if len(rows) != 1 {
			return false, domain.Fail("DEPENDENCY_UNAVAILABLE")
		}
		old := rows[0].Bindings
		if len(old) != len(g.Bindings) {
			continue
		}
		equal := true
		for i, v := range old {
			a, _ := json.Marshal(v)
			b, _ := json.Marshal(g.Bindings[i])
			if v.Generation != g.Bindings[i].Generation || string(a) != string(b) {
				equal = false
				break
			}
		}
		if equal {
			return true, nil
		}
	}
	return false, nil
}
func (t transaction) SaveGrant(g domain.GrantRecord, actor string, rebind bool) error {
	status := strings.TrimPrefix(g.Status, "GRANT_STATUS_")
	if g.Version == 1 {
		var user any
		if g.Subject.Kind == domain.UserKind {
			user = g.Subject.ID
		}
		e := t.db.Exec(`INSERT INTO grants(id,subject_kind,issuer,subject_id,user_id,role_id,kind,status,valid_from,valid_until,created_by,created_at,updated_by,updated_at,remark,normalized_binding_digest,batch_id)
 VALUES(?,?,?,?,?,?,'CUSTOM',?,?,?,?,?,?,?,?,?,?)`, g.ID, strings.TrimPrefix(g.Subject.Kind, "SUBJECT_KIND_"), g.Subject.Issuer, g.Subject.ID, user, g.Role.ID, status, g.ValidFrom, g.ValidUntil, actor, g.CreatedAt, actor, g.UpdatedAt, g.Remark, bindingDigest(g.Bindings), nullable(g.BatchID)).Error
		if e != nil {
			return dbError(e)
		}
	} else {
		r := t.db.Exec(`UPDATE grants SET status=?,valid_from=?,valid_until=?,version=?,updated_by=?,updated_at=?,remark=?,normalized_binding_digest=?,revoked_by=?,revoked_at=?,batch_id=coalesce(?,batch_id)
 WHERE id=? AND version=? AND kind='CUSTOM' AND status<>'REVOKED'`, status, g.ValidFrom, g.ValidUntil, g.Version, actor, g.UpdatedAt, g.Remark, bindingDigest(g.Bindings), nullable(g.RevokedBy), g.RevokedAt, nullable(g.BatchID), g.ID, g.Version-1)
		if r.Error != nil {
			return dbError(r.Error)
		}
		if r.RowsAffected != 1 {
			return domain.Fail("VERSION_CONFLICT")
		}
		if !rebind {
			return nil
		}
		if e := t.db.Exec("DELETE FROM grant_scope_conditions WHERE group_id IN (SELECT id FROM grant_scope_groups WHERE grant_id=?)", g.ID).Error; e != nil {
			return dbError(e)
		}
		if e := t.db.Exec("DELETE FROM grant_scope_groups WHERE grant_id=?", g.ID).Error; e != nil {
			return dbError(e)
		}
	}
	for _, b := range g.Bindings {
		groups := b.Groups
		if b.Mode == domain.Global {
			groups = []domain.Group{{}}
		}
		for i, group := range groups {
			var id string
			err := t.db.Raw(`INSERT INTO grant_scope_groups(grant_id,role_id,role_permission_id,permission_id,mode,scope_domain,position)
 SELECT ?,rp.role_id,rp.id,rp.permission_id,?,p.scope_domain,? FROM role_permissions rp JOIN permissions p ON p.id=rp.permission_id
 WHERE rp.id=? AND rp.role_id=? AND rp.retired_at IS NULL AND p.status='ACTIVE' AND p.code=? RETURNING id`, g.ID, strings.TrimPrefix(b.Mode, "BINDING_MODE_"), i+1, b.Generation, g.Role.ID, b.PermissionCode).Row().Scan(&id)
			if err != nil {
				return dbError(err)
			}
			for j, c := range group.Conditions {
				params, err := json.Marshal(c.Parameters)
				if err != nil {
					return err
				}
				if err = t.db.Exec("INSERT INTO grant_scope_conditions(group_id,scope_code,scope_version,parameters,position) VALUES(?,?,?,?::jsonb,?)", id, c.ScopeCode, c.ScopeVersion, string(params), j+1).Error; err != nil {
					return dbError(err)
				}
			}
		}
	}
	return nil
}
