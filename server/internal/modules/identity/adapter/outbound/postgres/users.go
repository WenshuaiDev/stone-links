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

const adminExists = "EXISTS(SELECT 1 FROM grants adm WHERE adm.user_id=users.id AND adm.kind='ADMIN' AND adm.status='ACTIVE')"
const columns = `id, username, display_name, email, phone, CASE WHEN ` + adminExists + ` THEN 'USER_ROLE_ADMIN' ELSE 'USER_ROLE_MEMBER' END AS role, status,
    coalesce(created_by::text,'') AS created_by,
    COALESCE(password_hash, '') AS password_hash, version, auth_version,
    created_at, updated_at, last_login_at`

func (s *Store) ByID(ctx context.Context, id string) (domain.User, error) {
	return one(s.db.WithContext(ctx).Raw("SELECT "+columns+" FROM users WHERE id=?", id))
}
func (s *Store) ByName(ctx context.Context, name string) (domain.User, error) {
	return one(s.db.WithContext(ctx).Raw("SELECT "+columns+" FROM users WHERE username=?", name))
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
	if !f.Admin {
		if f.ReadPlan.PermissionCode != access.UserRead || f.ReadPlan.Subject != domain.UserSubject(f.Principal) {
			return nil, 0, domain.Fail("FORBIDDEN")
		}
		pred, err := userPredicate(f.ReadPlan)
		if err != nil {
			return nil, 0, err
		}
		conditions = append(conditions, pred.expr)
		args = append(args, pred.args...)
	}
	if f.PlatformAdmin != nil {
		conditions = append(conditions, adminExists+"=?")
		args = append(args, *f.PlatformAdmin)
	}
	if f.RoleSubjects != nil {
		conditions = append(conditions, "users.id=ANY(?::uuid[])")
		args = append(args, "{"+strings.Join(f.RoleSubjects, ",")+"}")
	} else if f.RoleID != "" {
		conditions = append(conditions, hasRole)
		args = append(args, f.RoleID)
	}
	if f.Status != "" {
		conditions = append(conditions, "status=?")
		args = append(args, f.Status)
	}
	where := " FROM users WHERE " + strings.Join(conditions, " AND ")
	if err := t.db.Raw("SELECT count(*)"+where, args...).Scan(&total).Error; err != nil {
		return nil, 0, dbError(err)
	}
	err := t.db.Raw("SELECT "+columns+where+" ORDER BY created_at DESC,id DESC LIMIT ? OFFSET ?", append(args, f.Limit, f.Offset)...).Scan(&out).Error
	return out, total, dbError(err)
}

func (t transaction) LockUsers(ids ...string) (map[string]domain.User, error) {
	users := []domain.User{}
	result := t.db.Raw("SELECT "+columns+" FROM users WHERE id IN ? ORDER BY id ASC FOR UPDATE", ids).Scan(&users)
	if result.Error != nil {
		return nil, dbError(result.Error)
	}
	m := make(map[string]domain.User, len(users))
	for _, u := range users {
		m[u.ID] = u
	}
	return m, nil
}
func (t transaction) Empty() (bool, error) {
	var empty bool
	err := t.db.Raw("SELECT NOT EXISTS(SELECT 1 FROM users)").Scan(&empty).Error
	return empty, dbError(err)
}

// Only validated PHC values may be non-null (see users_password_hash_check).
// Both deployment checks and mutation guards use this same predicate.
const eligibleAdmin = adminExists + " AND status=? AND password_hash IS NOT NULL"

func (s *Store) Status(ctx context.Context) (users int64, admins int64, err error) {
	err = s.db.WithContext(ctx).Raw("SELECT count(*), count(*) FILTER (WHERE "+eligibleAdmin+") FROM users",
		domain.Enabled).Row().Scan(&users, &admins)
	return users, admins, dbError(err)
}

func (t transaction) AdminCount() (int64, error) {
	var n int64
	err := t.db.Raw("SELECT count(*) FROM users WHERE "+eligibleAdmin, domain.Enabled).Scan(&n).Error
	return n, dbError(err)
}

func (t transaction) Insert(u domain.User, creator string) error {
	if err := t.db.Exec(`INSERT INTO users
        (id, username, display_name, email, phone, status, password_hash, version, auth_version, created_at, updated_at, created_by)
        VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`, u.ID, u.Username, u.DisplayName, u.Email, u.Phone, u.Status, nullable(u.PasswordHash),
		u.Version, u.AuthVersion, u.CreatedAt, u.UpdatedAt, nullable(creator)).Error; err != nil {
		return dbError(err)
	}
	if u.Role == domain.Admin {
		return t.SetAdmin(u.ID, creator, true, "")
	}
	return nil
}
func (t transaction) Update(u domain.User) error {
	return t.UpdateTarget(u, domain.Plan{}, true)
}
func (t transaction) UpdateTarget(u domain.User, p domain.Plan, admin bool) error {
	where := "id=? AND version=?"
	args := []any{u.DisplayName, u.Email, u.Phone, u.Status, nullable(u.PasswordHash), u.Version, u.AuthVersion, u.UpdatedAt, u.ID, u.Version - 1}
	if !admin {
		pred, err := userPredicate(p)
		if err != nil {
			return err
		}
		where += " AND " + pred.expr
		args = append(args, pred.args...)
		if p.NextChangeAt != nil {
			where += " AND clock_timestamp()<?"
			args = append(args, *p.NextChangeAt)
		}
	}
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
