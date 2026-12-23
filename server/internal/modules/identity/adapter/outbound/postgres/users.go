package postgres

import (
	"context"
	"strings"
	"time"

	"gorm.io/gorm"

	"stone-links/server/internal/access"
	"stone-links/server/internal/modules/identity/domain"
	"stone-links/server/internal/modules/identity/port/outbound"
)

// Account protection is derived only from confirmed control permissions.
// A scheduled or suspended grant and a disabled account remain protected.
const sensitiveGrants = ` FROM grants sg
 JOIN role_permissions srp ON srp.role_id=sg.role_id AND srp.retired_at IS NULL AND srp.introduced_version<=sg.accepted_role_version
 JOIN permissions sp ON sp.id=srp.permission_id AND sp.status='ACTIVE' AND sp.protect_target
 WHERE sg.user_id IS NOT NULL AND sg.status<>'REVOKED'`
const sensitive = `EXISTS(SELECT 1` + sensitiveGrants + `
 AND sg.user_id=users.id AND (sg.valid_until IS NULL OR sg.valid_until>coalesce(?::timestamptz,statement_timestamp())))`
const holdsManaged = "EXISTS(SELECT 1 FROM grants g WHERE g.system_managed AND g.user_id=users.id AND g.status='ACTIVE')"
const columns = `id, username, display_name, email, phone, ` + sensitive + ` AS sensitive, status,
    ` + holdsManaged + ` AS holds_managed_grant,
    coalesce(created_by::text,'') AS created_by,
    COALESCE(password_hash, '') AS password_hash, version, auth_version,
    created_at, updated_at, last_login_at`

func (s *Store) ByID(ctx context.Context, id string) (domain.User, error) {
	return one(s.db.WithContext(ctx).Raw("SELECT "+columns+" FROM users WHERE id=?", nil, id))
}
func (s *Store) ByName(ctx context.Context, name string) (domain.User, error) {
	return one(s.db.WithContext(ctx).Raw("SELECT "+columns+" FROM users WHERE username=?", nil, name))
}
func one(row *gorm.DB) (domain.User, error) {
	var user domain.User
	result := row.Scan(&user)
	if result.Error != nil {
		return user, dbError(result.Error)
	}
	if result.RowsAffected == 0 {
		return user, domain.Fail("USER_NOT_FOUND")
	}
	return user, nil
}

// Two reads share one MVCC snapshot even during concurrent changes. strpos
// treats every character literally, including %, _, + and backslash.
func (t transaction) List(f outbound.Filter) ([]domain.User, int64, error) {
	out := []domain.User{}
	var total int64
	conditions := []string{"TRUE"}
	args := []any{}
	if f.Keyword != "" {
		conditions = append(conditions, `(strpos(lower(username COLLATE "C"),lower(? COLLATE "C"))>0
            OR strpos(lower(display_name COLLATE "C"),lower(? COLLATE "C"))>0)`)
		args = append(args, f.Keyword, f.Keyword)
	}
	if f.ID != "" {
		conditions = append(conditions, "id=?")
		args = append(args, f.ID)
	}
	if f.ReadPlan.PermissionCode != access.UserRead || f.ReadPlan.Subject != domain.UserSubject(f.Principal) {
		return nil, 0, domain.Fail("FORBIDDEN")
	}
	pred, err := t.userPredicate(f.ReadPlan)
	if err != nil {
		return nil, 0, err
	}
	conditions = append(conditions, pred.expr)
	args = append(args, pred.args...)
	if f.RoleSubjects != nil {
		conditions = append(conditions, "users.id=ANY(?::uuid[])")
		args = append(args, "{"+strings.Join(f.RoleSubjects, ",")+"}")
	} else if f.RoleID != "" {
		return nil, 0, domain.Fail("FORBIDDEN")
	}
	if f.Status != "" {
		conditions = append(conditions, "status=?")
		args = append(args, f.Status)
	}
	where := " FROM users WHERE " + strings.Join(conditions, " AND ")
	if err := t.db.Raw("SELECT count(*)"+where, args...).Scan(&total).Error; err != nil {
		return nil, 0, dbError(err)
	}
	args = append([]any{t.asOf()}, args...)
	err = t.db.Raw("SELECT "+columns+where+" ORDER BY created_at DESC,id DESC LIMIT ? OFFSET ?", append(args, f.Limit, f.Offset)...).Scan(&out).Error
	return out, total, dbError(err)
}

func (t transaction) LockUsers(ids ...string) (map[string]domain.User, error) {
	return t.users(ids, true)
}

func (t transaction) ReadUsers(ids ...string) (map[string]domain.User, error) {
	return t.users(ids, false)
}

func (t transaction) users(ids []string, lock bool) (map[string]domain.User, error) {
	if len(ids) == 0 {
		return map[string]domain.User{}, nil
	}
	query := "SELECT " + columns + " FROM users WHERE id IN ? ORDER BY id"
	if lock {
		query += " FOR UPDATE"
	}
	users := []domain.User{}
	result := t.db.Raw(query, t.asOf(), ids).Scan(&users)
	if result.Error != nil {
		return nil, dbError(result.Error)
	}
	m := make(map[string]domain.User, len(users))
	for _, u := range users {
		m[u.ID] = u
		if lock && t.changes != nil && !u.Ready() {
			if t.changes.lockedUnavailable == nil {
				t.changes.lockedUnavailable = map[string]bool{}
			}
			t.changes.lockedUnavailable[u.ID] = true
		}
	}
	return m, nil
}

// Guarded already owns the authorization state. Resolve the full set before
// taking any row lock, so even a mixed batch locks users, roles and grants in
// that order. A role edit can affect every holder, including suspended grants.
func (t transaction) LockAuthorization(actor string, userIDs, roleIDs, grantIDs []string, roleChange bool) (domain.User, error) {
	if t.changes == nil {
		return domain.User{}, domain.Fail("DEPENDENCY_UNAVAILABLE")
	}
	users := append([]string{actor}, userIDs...)
	for _, ids := range [][]string{users, roleIDs, grantIDs} {
		for _, id := range ids {
			if !domain.ValidID(id) {
				return domain.User{}, domain.Invalid("id")
			}
		}
	}
	userKeys := "{" + strings.Join(users, ",") + "}"
	roleKeys := "{" + strings.Join(roleIDs, ",") + "}"
	grantKeys := "{" + strings.Join(grantIDs, ",") + "}"
	const affected = " FROM grants WHERE id=ANY(?::uuid[]) OR (? AND role_id=ANY(?::uuid[]))"
	if err := t.db.Exec(`SELECT id FROM users WHERE id=ANY(?::uuid[]) OR id IN (
 SELECT user_id`+affected+`) ORDER BY id FOR UPDATE`, userKeys, grantKeys, roleChange, roleKeys).Error; err != nil {
		return domain.User{}, dbError(err)
	}
	if len(roleIDs)+len(grantIDs) > 0 {
		if err := t.db.Exec(`SELECT id FROM roles WHERE id=ANY(?::uuid[]) OR id IN (
 SELECT role_id FROM grants WHERE id=ANY(?::uuid[])) ORDER BY id FOR UPDATE`, roleKeys, grantKeys).Error; err != nil {
			return domain.User{}, dbError(err)
		}
	}
	if len(grantIDs) > 1 && !roleChange {
		// A batch may include application grants or several grants to one
		// person. Lock every grant, then load both session horizons once.
		var holders []string
		if err := t.db.Raw(`WITH locked AS MATERIALIZED (
 SELECT user_id FROM grants WHERE id=ANY(?::uuid[]) ORDER BY id FOR UPDATE)
 SELECT DISTINCT user_id FROM locked WHERE user_id IS NOT NULL`, grantKeys).Scan(&holders).Error; err != nil {
			return domain.User{}, dbError(err)
		}
		if len(holders) != 0 {
			if err := t.beforeChange(holders...); err != nil {
				return domain.User{}, err
			}
		}
	} else if len(grantIDs) > 0 || roleChange && len(roleIDs) > 0 {
		if err := t.db.Exec("SELECT id"+affected+" ORDER BY id FOR UPDATE", grantKeys, roleChange, roleKeys).Error; err != nil {
			return domain.User{}, dbError(err)
		}
	}
	return t.ReadUser(actor)
}

func (t transaction) Empty() (bool, error) {
	var empty bool
	err := t.db.Raw("SELECT NOT EXISTS(SELECT 1 FROM users)").Scan(&empty).Error
	return empty, dbError(err)
}

func (t transaction) Insert(u domain.User, creator string) error {
	if err := t.db.Exec(`INSERT INTO users
        (id, username, display_name, email, phone, status, password_hash, version, auth_version, created_at, updated_at, created_by)
        VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`, u.ID, u.Username, u.DisplayName, u.Email, u.Phone, u.Status, nullable(u.PasswordHash),
		u.Version, u.AuthVersion, u.CreatedAt, u.UpdatedAt, nullable(creator)).Error; err != nil {
		return dbError(err)
	}
	if creator == "" {
		return t.beforeChange()
	}
	return nil
}
func (t transaction) Update(u domain.User) error {
	return t.update(u, predicate{expr: "TRUE"})
}
func (t transaction) UpdateTarget(u domain.User, p domain.Plan) error {
	pred, err := t.userPredicate(p)
	if err != nil {
		return err
	}
	if p.PermissionCode == access.UserDisable || p.PermissionCode == access.UserResetPassword {
		pred.expr += " AND NOT " + holdsManaged
	}
	if p.NextChangeAt != nil {
		pred.expr += " AND clock_timestamp()<?"
		pred.args = append(pred.args, *p.NextChangeAt)
	}
	return t.update(u, pred)
}
func (t transaction) update(u domain.User, pred predicate) error {
	// A pending or disabled account could not contribute to maintenance
	// before this edit. Only skip the check when that fact was read under lock.
	if !u.Ready() && (t.changes == nil || !t.changes.lockedUnavailable[u.ID]) {
		if err := t.beforeChange(); err != nil {
			return err
		}
	}
	where := "id=? AND version=? AND " + pred.expr
	args := []any{u.DisplayName, u.Email, u.Phone, u.Status, nullable(u.PasswordHash), u.Version, u.AuthVersion, u.UpdatedAt, u.ID, u.Version - 1}
	args = append(args, pred.args...)
	result := t.db.Exec(`UPDATE users SET display_name=?,email=?,phone=?,status=?,password_hash=?,version=?,auth_version=?,updated_at=? WHERE `+where, args...)
	if result.Error == nil && result.RowsAffected == 0 {
		return domain.Fail("TARGET_NOT_FOUND")
	}
	if result.Error != nil || result.RowsAffected != 1 {
		return domain.Fail("DEPENDENCY_UNAVAILABLE")
	}
	return nil
}
func (t transaction) Login(id string) (time.Time, error) {
	var at time.Time
	err := t.db.Raw("UPDATE users SET last_login_at=clock_timestamp() WHERE id=? RETURNING last_login_at", id).Row().Scan(&at)
	return at, dbError(err)
}
