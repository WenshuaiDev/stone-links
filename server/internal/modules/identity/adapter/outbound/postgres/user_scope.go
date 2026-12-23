package postgres

import (
	"strings"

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
func (t transaction) userPredicate(p domain.Plan) (predicate, error) {
	if p.Subject.Kind != domain.UserKind || !strings.HasPrefix(p.PermissionCode, access.UserDomain+".") {
		return predicate{}, domain.Fail("FORBIDDEN")
	}
	return domain.Filter(p, func(c domain.Condition) (predicate, error) {
		if c.ScopeCode == access.AllAccounts {
			return predicate{expr: "TRUE"}, nil
		}
		term := "users.id<>? AND NOT " + sensitive
		args := []any{p.Subject.ID, t.asOf()}
		switch c.ScopeCode {
		case access.AllUsers:
		case access.CreatedUsers:
			term += " AND users.created_by=?"
			args = append(args, p.Subject.ID)
		case access.SelectedUsers:
			if c.Parameters.IdentifierList == nil || len(c.Parameters.IdentifierList.Values) == 0 {
				return predicate{}, domain.Fail("DEPENDENCY_UNAVAILABLE")
			}
			term += " AND users.id=ANY(?::uuid[])"
			args = append(args, "{"+strings.Join(c.Parameters.IdentifierList.Values, ",")+"}")
		default:
			return predicate{}, domain.Fail("DEPENDENCY_UNAVAILABLE")
		}
		return predicate{"(" + term + ")", args}, nil
	}, join(" AND "), join(" OR "))
}

// Compare whole plans against the same rows as the user directory. A NULL
// creator does not satisfy "created by me" and cannot hide an uncovered row.
func (t transaction) coverageDifference(c outbound.CoverageComparison) (predicate, error) {
	source, err := t.userPredicate(c.From)
	if err != nil {
		return predicate{}, err
	}
	remaining := predicate{expr: "FALSE"}
	if len(c.Other.Branches) != 0 {
		if c.From.Subject != c.Other.Subject || c.From.PermissionCode != c.Other.PermissionCode {
			return predicate{}, domain.Fail("FORBIDDEN")
		}
		remaining, err = t.userPredicate(c.Other)
		if err != nil {
			return predicate{}, err
		}
	}
	return predicate{
		expr: "EXISTS(SELECT 1 FROM users WHERE (" + source.expr + ") AND NOT COALESCE((" + remaining.expr + "),FALSE))",
		args: append(source.args, remaining.args...),
	}, nil
}

// Each result column corresponds to one comparison, in input order. Bound
// the width, parameter count and SQL size without splitting a plan's union.
func (t transaction) Uncovered(comparisons []outbound.CoverageComparison) ([]bool, error) {
	const maxColumns, maxArgs, maxSQL = 128, 32000, 1 << 20
	results := make([]bool, len(comparisons))
	var expressions []string
	var args, dest []any
	var size int
	flush := func() error {
		if len(dest) == 0 {
			return nil
		}
		err := t.db.Raw("SELECT "+strings.Join(expressions, ","), args...).Row().Scan(dest...)
		expressions, args, dest, size = nil, nil, nil, 0
		return dbError(err)
	}
	for i, comparison := range comparisons {
		diff, err := t.coverageDifference(comparison)
		if err != nil {
			return nil, err
		}
		if len(diff.args) > maxArgs || len(diff.expr) > maxSQL {
			return nil, domain.Fail("DEPENDENCY_UNAVAILABLE")
		}
		if len(dest) == maxColumns || len(args)+len(diff.args) > maxArgs || size+len(diff.expr) > maxSQL {
			if err := flush(); err != nil {
				return nil, err
			}
		}
		expressions = append(expressions, diff.expr)
		size += len(diff.expr) + 1
		args = append(args, diff.args...)
		dest = append(dest, &results[i])
	}
	if err := flush(); err != nil {
		return nil, err
	}
	return results, nil
}

func (t transaction) ReadUser(id string) (domain.User, error) {
	return one(t.db.Raw("SELECT "+columns+" FROM users WHERE id=?", t.asOf(), id))
}
func (t transaction) VisibleUsers(ids []string) (map[string]bool, error) {
	valid := map[string]bool{}
	if len(ids) == 0 {
		return valid, nil
	}
	var found []string
	err := t.db.Raw("SELECT id FROM users WHERE id=ANY(?::uuid[]) AND NOT "+sensitive, "{"+strings.Join(ids, ",")+"}", t.asOf()).Scan(&found).Error
	for _, id := range found {
		valid[id] = true
	}
	return valid, dbError(err)
}
func (t transaction) Subjects(q outbound.Page, actor string, options, inspect bool) ([]domain.SubjectSummary, int64, error) {
	where := " FROM users WHERE TRUE"
	var args []any
	if options {
		where += " AND NOT " + sensitive + " AND id::text<>?"
		args = append(args, t.asOf(), actor)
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
