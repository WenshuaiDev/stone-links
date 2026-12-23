package postgres

import (
	"encoding/json"
	"slices"
	"strings"

	"stone-links/server/internal/access"
	"stone-links/server/internal/modules/identity/domain"
	out "stone-links/server/internal/modules/identity/port/outbound"
)

func (t transaction) Grants(q out.GrantQuery) ([]domain.GrantRecord, int64, error) {
	if q.CountRoles != nil {
		return t.roleCandidates(q)
	}
	return t.readGrants(q, nil)
}

func (t transaction) readGrants(q out.GrantQuery, candidates []domain.GrantRecord) ([]domain.GrantRecord, int64, error) {
	if q.Subjects != nil && len(q.Subjects) == 0 {
		return nil, 0, nil
	}
	sql := " FROM grants g JOIN roles r ON r.id=g.role_id LEFT JOIN users u ON g.user_id=u.id WHERE TRUE"
	args := []any{}
	add := func(expr string, v any) { sql += " AND " + expr; args = append(args, v) }
	if len(candidates) != 0 {
		keys := make([][]any, len(candidates))
		for i, g := range candidates {
			keys[i] = []any{g.Role.ID, strings.TrimPrefix(g.Subject.Kind, "SUBJECT_KIND_"), g.Subject.Issuer, g.Subject.ID}
		}
		add("g.status<>'REVOKED' AND (g.role_id,g.subject_kind,g.issuer,g.subject_id) IN ?", keys)
	}
	if q.ID != "" {
		add("g.id=?", q.ID)
	}
	if q.IDs != nil {
		add("g.id=ANY(?::uuid[])", "{"+strings.Join(q.IDs, ",")+"}")
	}
	if q.RoleID != "" {
		add("g.role_id=?", q.RoleID)
	}
	if q.UserIDs != nil {
		add("g.user_id=ANY(?::uuid[])", "{"+strings.Join(q.UserIDs, ",")+"}")
	}
	if q.Subjects != nil {
		keys := make([][]any, len(q.Subjects))
		for i, s := range q.Subjects {
			keys[i] = []any{strings.TrimPrefix(s.Kind, "SUBJECT_KIND_"), s.Issuer, s.ID}
		}
		add("(g.subject_kind,g.issuer,g.subject_id) IN ?", keys)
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
		add("EXISTS (SELECT 1 FROM role_permissions x JOIN permissions p ON p.id=x.permission_id WHERE x.role_id=g.role_id AND x.introduced_version<=g.accepted_role_version AND x.retired_at IS NULL AND p.status='ACTIVE' AND p.module=?)", q.Module)
	}
	if q.ScopeCode != "" {
		add(`EXISTS (SELECT 1 FROM grant_scope_groups x JOIN grant_scope_conditions c ON x.id=c.group_id
 JOIN role_permissions rp ON rp.id=x.role_permission_id AND rp.retired_at IS NULL AND rp.introduced_version<=g.accepted_role_version
 JOIN permissions p ON p.id=rp.permission_id AND p.status='ACTIVE'
 WHERE x.grant_id=g.id AND c.scope_code=?)`, q.ScopeCode)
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
 coalesce(u.password_hash IS NOT NULL AND u.status='USER_STATUS_ENABLED',false),coalesce(u.auth_version,0),r.id,r.code,r.name,r.system_managed,'ROLE_STATUS_'||r.status,
 g.accepted_role_version,r.version,'GRANT_STATUS_'||g.status,g.version,g.valid_from,g.valid_until,coalesce(g.created_by::text,''),g.created_at,g.updated_at,coalesce(g.revoked_by::text,''),g.revoked_at,g.remark,coalesce(g.batch_id::text,'')`
	if q.Current {
		columns += ",false"
	} else {
		columns += `,EXISTS(SELECT 1 FROM role_permissions hp JOIN permissions h ON h.id=hp.permission_id
   WHERE hp.role_id=g.role_id AND hp.retired_at>=g.created_at AND hp.introduced_version<=g.accepted_role_version AND h.risk_level='PROTECTED')`
	}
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
		err = rows.Scan(&g.ID, &g.Subject.Kind, &g.Subject.Issuer, &g.Subject.ID, &g.Subject.Label, &g.Subject.Available, &g.Subject.AuthVersion, &g.Role.ID, &g.Role.Code, &g.Role.Name, &g.Role.SystemManaged, &g.RoleStatus, &g.AcceptedRoleVersion, &g.CurrentRoleVersion, &g.Status, &g.Version, &g.ValidFrom, &g.ValidUntil, &g.CreatedBy, &g.CreatedAt, &g.UpdatedAt, &g.RevokedBy, &g.RevokedAt, &g.Remark, &g.BatchID, &g.Protected)
		if err != nil {
			return nil, 0, dbError(err)
		}
		if !seen[g.Role.ID] {
			roles = append(roles, g.Role.ID)
			seen[g.Role.ID] = true
		}
		indexes[g.ID] = len(records)
		ids = append(ids, g.ID)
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
	links, e := t.associations(roles)
	if e != nil {
		return nil, 0, e
	}
	for i := range records {
		g := &records[i]
		a := links[g.Role.ID]
		g.Current = a.ids
		g.Introduced = a.versions
		g.Protected = g.Protected || a.protected
		applyGlobals(g, a.globals)
	}
	rows, err = t.db.Raw(`SELECT x.grant_id,x.id,x.role_permission_id,p.code,coalesce(c.scope_code,''),coalesce(c.scope_version,0),coalesce(c.parameters,'{}'::jsonb)
 FROM grant_scope_groups x JOIN permissions p ON x.permission_id=p.id LEFT JOIN grant_scope_conditions c ON c.group_id=x.id
 WHERE x.grant_id=ANY(?::uuid[]) ORDER BY x.grant_id,p.code,x.position,c.position`, "{"+strings.Join(ids, ",")+"}").Rows()
	if err != nil {
		return nil, 0, dbError(err)
	}
	defer rows.Close()
	for rows.Next() {
		var grant, group, generation, code string
		var c domain.Condition
		var params []byte
		if err = rows.Scan(&grant, &group, &generation, &code, &c.ScopeCode, &c.ScopeVersion, &params); err != nil {
			return nil, 0, dbError(err)
		}
		g := &records[indexes[grant]]
		if err = appendCondition(g, group, generation, code, c, params); err != nil {
			return nil, 0, dbError(err)
		}
	}
	for i := range records {
		sortBindings(records[i].Bindings)
	}
	return records, total, dbError(rows.Err())
}

func applyGlobals(g *domain.GrantRecord, globals []string) {
	for _, code := range globals {
		if g.Introduced[code] <= g.AcceptedRoleVersion {
			g.Bindings = append(g.Bindings, domain.Binding{PermissionCode: code, Generation: g.Current[code], Mode: domain.Global, Groups: []domain.Group{}})
		}
	}
}

func appendCondition(g *domain.GrantRecord, group, generation, code string, c domain.Condition, params []byte) error {
	g.Protected = g.Protected || c.ScopeCode == access.AllAccounts
	if g.Current[code] != generation || g.Introduced[code] > g.AcceptedRoleVersion {
		return nil
	}
	if n := len(g.Bindings); n == 0 || g.Bindings[n-1].Generation != generation {
		g.Bindings = append(g.Bindings, domain.Binding{PermissionCode: code, Generation: generation, Mode: domain.Scoped})
	}
	b := &g.Bindings[len(g.Bindings)-1]
	if n := len(b.Groups); n == 0 || b.Groups[n-1].ID != group {
		b.Groups = append(b.Groups, domain.Group{ID: group})
	}
	if c.ScopeCode != "" {
		if err := json.Unmarshal(params, &c.Parameters); err != nil {
			return err
		}
		v := &b.Groups[len(b.Groups)-1]
		v.Conditions = append(v.Conditions, c)
	}
	return nil
}
func sortBindings(bindings []domain.Binding) {
	slices.SortFunc(bindings, func(a, b domain.Binding) int { return strings.Compare(a.PermissionCode, b.PermissionCode) })
}

// Never compare a stored fingerprint of a superseded role. Locking the
// authorization state serializes inserts. Read the actual surviving generations
// in bulk and compare their already normalized conditions and half-open windows.
func (t transaction) Duplicate(grants []domain.GrantRecord) (bool, error) {
	if len(grants) == 0 {
		return false, nil
	}
	records, _, err := t.readGrants(out.GrantQuery{}, grants)
	if err != nil {
		return false, err
	}
	grouped := make(map[domain.Subject][]domain.GrantRecord)
	for _, g := range records {
		grouped[g.Subject.Subject] = append(grouped[g.Subject.Subject], g)
	}
	for _, g := range grants {
		bindings := slices.Clone(g.Bindings)
		sortBindings(bindings)
		for _, other := range grouped[g.Subject.Subject] {
			if other.ID == g.ID || other.Role.ID != g.Role.ID ||
				other.ValidUntil != nil && !g.ValidFrom.Before(*other.ValidUntil) ||
				g.ValidUntil != nil && !other.ValidFrom.Before(*g.ValidUntil) {
				continue
			}
			if domain.Overlap(bindings, other.Bindings) {
				return true, nil
			}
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
		e := t.db.Exec(`INSERT INTO grants(id,subject_kind,issuer,subject_id,user_id,role_id,accepted_role_version,status,valid_from,valid_until,created_by,created_at,updated_by,updated_at,remark,batch_id)
 VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, g.ID, strings.TrimPrefix(g.Subject.Kind, "SUBJECT_KIND_"), g.Subject.Issuer, g.Subject.ID, user, g.Role.ID, g.AcceptedRoleVersion, status, g.ValidFrom, g.ValidUntil, nullable(actor), g.CreatedAt, nullable(actor), g.UpdatedAt, g.Remark, nullable(g.BatchID)).Error
		if e != nil {
			return dbError(e)
		}
	} else {
		if g.Subject.Kind == domain.UserKind {
			if err := t.beforeChange(g.Subject.ID); err != nil {
				return err
			}
		}
		r := t.db.Exec(`UPDATE grants SET status=?,valid_from=?,valid_until=?,version=?,updated_by=?,updated_at=?,remark=?,accepted_role_version=CASE WHEN ? THEN ? ELSE accepted_role_version END,revoked_by=?,revoked_at=?,batch_id=coalesce(?,batch_id)
 WHERE id=? AND version=? AND status<>'REVOKED'`, status, g.ValidFrom, g.ValidUntil, g.Version, actor, g.UpdatedAt, g.Remark, rebind, g.AcceptedRoleVersion, nullable(g.RevokedBy), g.RevokedAt, nullable(g.BatchID), g.ID, g.Version-1)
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
		if b.Mode == domain.Global {
			continue
		}
		for i, group := range b.Groups {
			var id string
			err := t.db.Raw(`INSERT INTO grant_scope_groups(grant_id,role_id,role_permission_id,permission_id,scope_domain,position)
 SELECT ?,rp.role_id,rp.id,rp.permission_id,p.scope_domain,? FROM role_permissions rp JOIN permissions p ON p.id=rp.permission_id
 WHERE rp.id=? AND rp.role_id=? AND rp.retired_at IS NULL AND p.status='ACTIVE' AND p.code=? RETURNING id`, g.ID, i+1, b.Generation, g.Role.ID, b.PermissionCode).Row().Scan(&id)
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

// References is deliberately independent of the currently active branches.
// Suspended, scheduled and temporarily disabled roles can be reactivated.
// Only the caller's own reference flag, categories and a change digest escape.
func (t transaction) References(subject domain.Subject, scopeCode, id string, exclude []string) (bool, []string, string, error) {
	if subject.Kind != domain.UserKind || !domain.ValidID(subject.ID) || !domain.ValidID(id) {
		return false, nil, "", domain.Fail("FORBIDDEN")
	}
	rows, e := t.db.Raw(`SELECT p.code, g.user_id=?::uuid, g.id, g.version, rp.id, c.id
 FROM grant_scope_conditions c
 JOIN grant_scope_groups sg ON sg.id=c.group_id
 JOIN grants g ON g.id=sg.grant_id
 JOIN role_permissions rp ON rp.id=sg.role_permission_id AND rp.retired_at IS NULL AND rp.introduced_version<=g.accepted_role_version
 JOIN permissions p ON p.id=rp.permission_id AND p.status='ACTIVE'
 WHERE c.scope_code=? AND c.parameters->'identifierList'->'values' @> jsonb_build_array(?::text)
 AND g.status<>'REVOKED' AND (g.valid_until IS NULL OR g.valid_until>?)
 AND g.id<>ALL(?::uuid[]) ORDER BY p.code, g.id, c.id`, subject.ID, scopeCode, id, t.asOf(), "{"+strings.Join(exclude, ",")+"}").Rows()
	if e != nil {
		return false, nil, "", dbError(e)
	}
	defer rows.Close()
	var blocked bool
	var actions []string
	var facts []any
	for rows.Next() {
		var code, grant, association, condition string
		var self bool
		var version int64
		if e = rows.Scan(&code, &self, &grant, &version, &association, &condition); e != nil {
			return false, nil, "", dbError(e)
		}
		blocked = blocked || self
		facts = append(facts, []any{grant, version, association, condition})
		if len(actions) == 0 || actions[len(actions)-1] != code {
			actions = append(actions, code)
		}
	}
	if rows.Err() != nil {
		return false, nil, "", dbError(rows.Err())
	}
	return blocked, actions, domain.Digest(facts), nil
}
