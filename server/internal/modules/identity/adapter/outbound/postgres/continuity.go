package postgres

import (
	"context"
	"maps"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"

	"stone-links/server/internal/access"
	"stone-links/server/internal/modules/identity/domain"
)

// Neither the catalog account nor this policy needs credentials or grant
// details. Start from the same permanent, eligible associations for status,
// recovery, guarded writes and synchronization. The dependency check is local
// to one grant, then coverage is unioned per person. The read prerequisite for
// creation can be narrower than the directory read needed for handover.
const qualifiedPeople = `
WITH RECURSIVE required AS (
 SELECT unnest(?::text[]) AS code
), dependencies(id, prerequisite) AS (
 SELECT permission_id,requires_permission_id FROM permission_dependencies
 UNION
 SELECT d.id,p.requires_permission_id FROM dependencies d
 JOIN permission_dependencies p ON d.prerequisite=p.permission_id
), facts AS (
 SELECT f.subject_key,f.binding_key,f.permission_id,p.code,p.scope_required,f.scope_code
 FROM maintenance_facts f JOIN permissions p ON p.id=f.permission_id
 WHERE f.usable AND (NOT p.scope_required OR
   (f.scope_code IN ? AND f.scope_version=(SELECT max(definition_version) FROM scope_versions WHERE code=f.scope_code)))
), complete AS (
 SELECT f.subject_key,f.code FROM facts f JOIN required r ON r.code=f.code
 WHERE (NOT f.scope_required OR f.scope_code=?)
  AND NOT EXISTS (SELECT 1 FROM dependencies d WHERE d.id=f.permission_id AND NOT EXISTS(
    SELECT 1 FROM facts s WHERE s.binding_key=f.binding_key AND s.permission_id=d.prerequisite))
)
SELECT subject_key FROM complete GROUP BY subject_key
HAVING count(DISTINCT code)=(SELECT count(*) FROM required)`

func maintenanceArgs() []any {
	return []any{"{" + strings.Join(access.MaintenancePermissions(), ",") + "}", []string{access.AllAccounts, access.AllUsers, access.CreatedUsers}, access.AllAccounts}
}

func (s *Store) Status(ctx context.Context) (users, maintainers int64, err error) {
	err = s.db.WithContext(ctx).Raw("SELECT (SELECT count(*) FROM users),count(*) FROM ("+qualifiedPeople+") AS qualified", maintenanceArgs()...).Row().Scan(&users, &maintainers)
	return users, maintainers, dbError(err)
}

func (t transaction) Maintainer(id string) (bool, error) {
	args := maintenanceArgs()
	stmt := "SELECT 1 FROM (" + qualifiedPeople + ") AS qualified"
	if id != "" {
		stmt += " WHERE subject_key=?"
		args = append(args, id)
	}
	var eligible bool
	err := t.db.Raw("SELECT EXISTS("+stmt+")", args...).Row().Scan(&eligible)
	return eligible, dbError(err)
}

func ensureContinuity(db *gorm.DB) error {
	var ok bool
	if err := db.Raw("SELECT NOT populated OR EXISTS("+qualifiedPeople+") FROM maintenance_required", maintenanceArgs()...).Row().Scan(&ok); err != nil {
		return dbError(err)
	}
	if !ok {
		return domain.Fail("LAST_MAINTAINER")
	}
	return nil
}

// A transaction can affect several grants for a user. Compare the two maximal
// coverage horizons once before the first change and once after the last. A
// scheduled grant must never extend a session issued before its start.
type horizon struct{ Read, Logout int64 }
type guardChanges struct {
	check             bool
	at                time.Time
	coverage          map[string]horizon
	lockedUnavailable map[string]bool
}

func (t transaction) sessionLimits(ids []string) (map[string]horizon, error) {
	var rows []struct {
		UserID       string
		Read, Logout int64
	}
	at := t.changes.at
	err := t.db.Raw(`SELECT g.user_id,
  coalesce(max(coalesce((extract(epoch FROM g.valid_until)*1000000)::bigint,9223372036854775807)) FILTER (WHERE p.code=?),0) AS read,
  coalesce(max(coalesce((extract(epoch FROM g.valid_until)*1000000)::bigint,9223372036854775807)) FILTER (WHERE p.code=?),0) AS logout
 FROM grants g JOIN users u ON u.id=g.user_id AND u.status=? AND u.password_hash IS NOT NULL
 JOIN roles r ON r.id=g.role_id AND r.status='ENABLED'
 JOIN role_permissions rp ON rp.role_id=g.role_id AND rp.retired_at IS NULL AND rp.introduced_version<=g.accepted_role_version
 JOIN permissions p ON p.id=rp.permission_id AND p.status='ACTIVE' AND p.code IN ?
 WHERE g.user_id=ANY(?::uuid[]) AND g.status='ACTIVE' AND g.valid_from<=? AND (g.valid_until IS NULL OR g.valid_until>?)
 GROUP BY g.user_id`, access.SelfRead, access.SelfLogout, domain.Enabled, []string{access.SelfRead, access.SelfLogout}, "{"+strings.Join(ids, ",")+"}", at, at).Scan(&rows).Error
	if err != nil {
		return nil, dbError(err)
	}
	result := map[string]horizon{}
	for _, r := range rows {
		result[r.UserID] = horizon{r.Read, r.Logout}
	}
	return result, nil
}

func (t transaction) beforeChange(ids ...string) error {
	if t.changes == nil {
		return domain.Fail("DEPENDENCY_UNAVAILABLE")
	}
	t.changes.check = true
	if len(ids) == 0 {
		return nil
	}
	if t.changes.coverage == nil {
		at, err := t.Clock()
		if err != nil {
			return err
		}
		t.changes.at = at
		t.changes.coverage = map[string]horizon{}
	}
	ids = slices.DeleteFunc(ids, func(id string) bool { _, ok := t.changes.coverage[id]; return ok })
	if len(ids) == 0 {
		return nil
	}
	before, err := t.sessionLimits(ids)
	if err != nil {
		return err
	}
	for _, id := range ids {
		t.changes.coverage[id] = before[id]
	}
	return nil
}

func (t transaction) finishChanges() error {
	if t.changes == nil || !t.changes.check {
		return nil
	}
	if err := ensureContinuity(t.db); err != nil {
		return err
	}
	ids := slices.Sorted(maps.Keys(t.changes.coverage))
	if len(ids) == 0 {
		return nil
	}
	after, err := t.sessionLimits(ids)
	if err != nil {
		return err
	}
	var invalid []string
	for _, id := range ids {
		was, now := t.changes.coverage[id], after[id]
		if now.Read < was.Read || now.Logout < was.Logout {
			invalid = append(invalid, id)
		}
	}
	if len(invalid) == 0 {
		return nil
	}
	result := t.db.Exec(`UPDATE users SET auth_version=auth_version+1
 WHERE id=ANY(?::uuid[]) AND auth_version<9223372036854775807`, "{"+strings.Join(invalid, ",")+"}")
	if result.Error != nil {
		return dbError(result.Error)
	}
	if int(result.RowsAffected) != len(invalid) {
		return domain.Fail("VERSION_EXHAUSTED")
	}
	return nil
}
