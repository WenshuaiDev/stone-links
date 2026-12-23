package postgres

import (
	"strings"
	"time"

	"stone-links/server/internal/access"
	"stone-links/server/internal/modules/identity/domain"
	"stone-links/server/internal/modules/identity/port/outbound"
)

type predicate struct {
	expr string
	args []any
}

func join(op string) func([]predicate) predicate {
	return func(parts []predicate) predicate {
		var terms []string
		var args []any
		for _, p := range parts {
			terms = append(terms, p.expr)
			args = append(args, p.args...)
		}
		return predicate{"(" + strings.Join(terms, op) + ")", args}
	}
}
func userPredicate(p domain.Plan) (predicate, error) {
	if p.Subject.Kind != domain.UserKind || !strings.HasPrefix(p.PermissionCode, access.UserDomain+".") {
		return predicate{}, domain.Fail("FORBIDDEN")
	}
	pred, err := domain.Filter(p, func(c domain.Condition) (predicate, error) {
		switch c.ScopeCode {
		case access.AllUsers:
			return predicate{expr: "TRUE"}, nil
		case access.CreatedUsers:
			return predicate{"users.created_by=?", []any{p.Subject.ID}}, nil
		case access.SelectedUsers:
			if c.Parameters.IdentifierList != nil && len(c.Parameters.IdentifierList.Values) > 0 {
				return predicate{"users.id=ANY(?::uuid[])", []any{"{" + strings.Join(c.Parameters.IdentifierList.Values, ",") + "}"}}, nil
			}
		}
		return predicate{}, domain.Fail("DEPENDENCY_UNAVAILABLE")
	}, join(" AND "), join(" OR "))
	if err != nil {
		return pred, err
	}
	return predicate{"(users.id<>? AND NOT " + adminExists + " AND " + pred.expr + ")", append([]any{p.Subject.ID}, pred.args...)}, nil
}
func (t transaction) ReadUser(id string) (domain.User, error) {
	return one(t.db.Raw("SELECT "+columns+" FROM users WHERE id=?", id))
}
func (t transaction) UserExists(name string) (bool, error) {
	var yes bool
	err := t.db.Raw("SELECT EXISTS(SELECT 1 FROM users WHERE username=?)", name).Row().Scan(&yes)
	return yes, dbError(err)
}
func (t transaction) SetAdmin(id, actor string, enabled bool, reason string) error {
	if enabled {
		r := t.db.Exec(`INSERT INTO grants(subject_kind,issuer,subject_id,user_id,role_id,kind,status,created_by,updated_by,remark)
 SELECT 'USER','identity',?,?,id,'ADMIN','ACTIVE',?,?,? FROM roles WHERE code=?`, id, id, nullable(actor), nullable(actor), reason, access.AdminRole)
		if r.Error != nil || r.RowsAffected != 1 {
			return domain.Fail("DEPENDENCY_UNAVAILABLE")
		}
		return nil
	}
	r := t.db.Exec(`UPDATE grants SET status='REVOKED',revoked_at=clock_timestamp(),revoked_by=?,updated_at=clock_timestamp(),updated_by=?,version=version+1
 WHERE user_id=? AND kind='ADMIN' AND status='ACTIVE' AND version<9223372036854775807`, actor, actor, id)
	if r.Error != nil {
		return dbError(r.Error)
	}
	if r.RowsAffected != 1 {
		return domain.Fail("VERSION_EXHAUSTED")
	}
	return nil
}

// The SQL path projects only protected, built-in roles. Dynamic grants
// are resolved in bulk against the same read view as other access checks.
const activeRole = `r.status='ENABLED' AND ((r.code='` + access.MemberRole + `' AND users.status='USER_STATUS_ENABLED' AND users.password_hash IS NOT NULL)
 OR (r.code='` + access.AdminRole + `' AND ` + adminExists + `))`
const hasRole = "EXISTS(SELECT 1 FROM roles r WHERE r.id=? AND " + activeRole + ")"

func (t transaction) UserRoles(ids []string, at time.Time) (map[string][]domain.RoleRef, error) {
	result := map[string][]domain.RoleRef{}
	if len(ids) == 0 {
		return result, nil
	}
	var rows []struct{ UserID, ID, Code, Name string }
	err := t.db.Raw("SELECT users.id AS user_id,r.id,r.code,r.name FROM users CROSS JOIN roles r WHERE users.id IN ? AND "+activeRole+" ORDER BY r.type,r.code", ids).Scan(&rows).Error
	for _, x := range rows {
		result[x.UserID] = append(result[x.UserID], domain.RoleRef{ID: x.ID, Code: x.Code, Name: x.Name})
	}
	return result, dbError(err)
}
func (t transaction) VisibleUsers(ids []string) (map[string]bool, error) {
	valid := map[string]bool{}
	if len(ids) == 0 {
		return valid, nil
	}
	var found []string
	err := t.db.Raw("SELECT id FROM users WHERE id=ANY(?::uuid[]) AND NOT "+adminExists, "{"+strings.Join(ids, ",")+"}").Scan(&found).Error
	for _, id := range found {
		valid[id] = true
	}
	return valid, dbError(err)
}
func (t transaction) Subjects(q outbound.Page, actor string, options, inspect bool) ([]domain.SubjectSummary, int64, error) {
	where := " FROM users WHERE TRUE"
	var args []any
	if options {
		where += " AND NOT " + adminExists
	}
	if q.Keyword != "" {
		where += " AND (strpos(lower(username),lower(?))>0 OR strpos(lower(display_name),lower(?))>0 OR id::text=?)"
		args = append(args, q.Keyword, q.Keyword, q.Keyword)
	}
	var total int64
	if err := t.db.Raw("SELECT count(*)"+where, args...).Row().Scan(&total); err != nil {
		return nil, 0, dbError(err)
	}
	var rows []struct {
		ID, Label string
		Ready     bool
	}
	err := t.db.Raw(`SELECT id,display_name||'（'||username||'）' label,(status='USER_STATUS_ENABLED' AND password_hash IS NOT NULL) AS ready`+where+" ORDER BY created_at DESC,id DESC LIMIT ? OFFSET ?", append(args, q.Limit, q.Offset)...).Scan(&rows).Error
	var out []domain.SubjectSummary
	for _, r := range rows {
		out = append(out, domain.SubjectSummary{Subject: domain.UserSubject(r.ID), Label: r.Label, Available: options || inspect || r.Ready && r.ID != actor})
	}
	return out, total, dbError(err)
}

func (t transaction) Builtins() ([]domain.RoleRef, error) {
	var refs []domain.RoleRef
	err := t.db.Raw("SELECT id,code,name FROM roles WHERE type='BUILTIN' AND status='ENABLED' ORDER BY code").Scan(&refs).Error
	return refs, dbError(err)
}
