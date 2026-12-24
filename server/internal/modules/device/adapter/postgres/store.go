// Package postgres borrows an already authenticated transaction. There is no
// independent connection or transaction boundary in this adapter.
package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	d "stone-links/server/internal/modules/device/domain"
	"stone-links/server/internal/modules/device/scope"
	in "stone-links/server/internal/modules/identity/port/inbound"
)

type Store struct {
	ctx context.Context
	tx  interface {
		ExecContext(context.Context, string, ...any) (sql.Result, error)
		QueryContext(context.Context, string, ...any) (*sql.Rows, error)
		QueryRowContext(context.Context, string, ...any) *sql.Row
	}
}

func From(ctx context.Context, v in.View) Store {
	return Store{ctx, v.Native().(*sql.Tx)}
}

func (s Store) exec(stmt string, args ...any) error {
	_, err := s.tx.ExecContext(s.ctx, stmt, args...)
	return err
}
func (s Store) one(stmt string, args ...any) error {
	r, err := s.tx.ExecContext(s.ctx, stmt, args...)
	if err != nil {
		return err
	}
	n, err := r.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return errors.New("unexpected row count")
	}
	return nil
}
func (s Store) row(stmt string, args ...any) *sql.Row {
	return s.tx.QueryRowContext(s.ctx, stmt, args...)
}
func (s Store) rows(stmt string, args ...any) (*sql.Rows, error) {
	return s.tx.QueryContext(s.ctx, stmt, args...)
}

// Use an advisory lock for absent keys as well as existing keys.
func (s Store) Lock(key string) error {
	return s.exec("SELECT pg_advisory_xact_lock(hashtextextended($1::text, 71204))", key)
}

type Query struct {
	clauses []string
	args    []any
	order   string
}

func (q *Query) Arg(v any) string {
	q.args = append(q.args, v)
	return fmt.Sprintf("$%d", len(q.args))
}
func (q *Query) And(sql string) { q.clauses = append(q.clauses, "("+sql+")") }
func (q *Query) predicate(predicate string, args []any, err error) error {
	if err != nil {
		return err
	}
	if predicate == "" {
		return errors.New("empty scope predicate")
	}
	q.And(predicate)
	q.args = append(q.args, args...)
	return nil
}
func (q *Query) Scope(p in.Plan, alias string) error {
	if len(p.Branches) == 0 {
		q.And("FALSE")
		return nil
	}
	return q.predicate(scope.Predicate(p, alias, len(q.args)+1))
}
func (q *Query) Transfer(p in.Plan, group string, joining bool) error {
	return q.predicate(scope.TransferPredicate(p, "d", len(q.args)+1, group, joining))
}
func (q *Query) where() string {
	if len(q.clauses) == 0 {
		return ""
	}
	return " AND " + strings.Join(q.clauses, " AND ")
}
func (q *Query) Sort(field string, descending bool) bool {
	column := map[string]string{"deviceCode": "device_code", "name": "name", "status": "status", "createdAt": "created_at", "updatedAt": "updated_at"}[field]
	if column == "" {
		return false
	}
	if descending {
		column += " DESC"
	}
	q.order = column
	return true
}
func (q *Query) page(alias string, limit, offset int) string {
	if q.order == "" {
		q.order = "created_at DESC"
	}
	return fmt.Sprintf(" ORDER BY %s.%s,%s.id LIMIT %d OFFSET %d", alias, q.order, alias, limit, offset)
}

type GroupLabel struct{ ID, Name string }
type Device struct {
	d.Profile
	ID, Status, Creator, CreatorName, Updater, UpdaterName string
	RetiredBy, RetiredByName, RetireReason                 string
	Version, MembershipVersion                             int64
	CreatedAt, UpdatedAt                                   time.Time
	FirstEnabledAt, RetiredAt                              *time.Time
	RetiredGroups                                          []GroupLabel
	Groups                                                 []GroupLabel
	Referenced, Wired                                      bool
}

func (x Device) GroupIDs() []string {
	out := make([]string, len(x.Groups))
	for i, g := range x.Groups {
		out[i] = g.ID
	}
	return out
}

const deviceSource = " FROM device_projection d WHERE d.deleted_at IS NULL"

func (s Store) DeviceCount(q Query) (int64, error) {
	var total int64
	err := s.row("SELECT count(*)"+deviceSource+q.where(), q.args...).Scan(&total)
	return total, err
}

// The page query loads facts for all related actions together. The membership
// join never contributes to either the page count or pagination.
func (s Store) Devices(q Query, limit, offset int) ([]Device, error) {
	rows, err := s.rows(`SELECT d.id,d.device_code,d.name,d.type_id,to_json(d.path_ids),to_json(d.path_names),d.manufacturer,
 coalesce(d.model_id::text,''),d.model_code,d.model_name,d.vendor_model,d.hardware_version,d.catalog_stamp,d.catalog_updated_at,
 coalesce(d.serial_number,''),coalesce(d.remark,''),d.status,d.version,d.membership_version,
 d.created_by,d.created_by_name,d.updated_by,d.updated_by_name,d.created_at,d.updated_at,
 d.first_enabled_at,d.retired_at,coalesce(d.retired_by::text,''),coalesce(d.retired_by_name,''),coalesce(d.retire_reason,''),
 CASE WHEN d.retired_groups IS NOT NULL THEN
 (SELECT jsonb_agg(r.label ORDER BY r.ord)
  FROM jsonb_array_elements(d.retired_groups) WITH ORDINALITY AS r(label,ord)
  JOIN device_groups g ON g.id=(r.label->>'ID')::uuid AND g.deleted_at IS NULL)
 END,
 (SELECT json_agg(json_build_object('ID',g.id,'Name',g.name) ORDER BY g.name,g.id)
  FROM device_group_members m JOIN device_groups g ON g.id=m.group_id
  WHERE m.device_id=d.id AND g.deleted_at IS NULL),
 (EXISTS(SELECT 1 FROM device_references r WHERE r.device_id=d.id) OR device_acquisition_used(d.id)),device_wired(d.id)`+deviceSource+q.where()+q.page("d", limit, offset), q.args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Device
	for rows.Next() {
		var x Device
		var retired, groups, pathIDs, pathNames []byte
		err = rows.Scan(&x.ID, &x.Code, &x.Name, &x.TypeID, &pathIDs, &pathNames, &x.Manufacturer, &x.ModelID, &x.ModelCode, &x.ModelName, &x.VendorModel, &x.HardwareVersion, &x.Stamp, &x.CatalogUpdated, &x.SerialNumber, &x.Remark, &x.Status,
			&x.Version, &x.MembershipVersion, &x.Creator, &x.CreatorName, &x.Updater, &x.UpdaterName, &x.CreatedAt, &x.UpdatedAt, &x.FirstEnabledAt, &x.RetiredAt,
			&x.RetiredBy, &x.RetiredByName, &x.RetireReason, &retired, &groups, &x.Referenced, &x.Wired)
		if err != nil {
			return nil, err
		}
		if json.Unmarshal(pathIDs, &x.PathIDs) != nil || json.Unmarshal(pathNames, &x.PathNames) != nil || len(x.PathIDs) == 0 || len(x.PathNames) != len(x.PathIDs) {
			return nil, errors.New("incomplete device catalog")
		}
		if len(groups) > 0 {
			if err = json.Unmarshal(groups, &x.Groups); err != nil {
				return nil, err
			}
		}
		if len(retired) > 0 {
			if err = json.Unmarshal(retired, &x.RetiredGroups); err != nil {
				return nil, err
			}
		}
		out = append(out, x)
	}
	return out, rows.Err()
}
func (s Store) LockDevice(id string) error {
	var v int
	err := s.row("SELECT 1 FROM devices WHERE id=$1 FOR UPDATE", id).Scan(&v)
	if err == sql.ErrNoRows {
		return nil
	}
	return err
}

type Group struct {
	GroupLabel
	Description             string
	Version, MemberRevision int64
	CreatedAt, UpdatedAt    time.Time
	VisibleCount            *int64
}

const groupSource = " FROM device_groups g WHERE g.deleted_at IS NULL"

func (s Store) GroupCount(q Query) (int64, error) {
	var total int64
	err := s.row("SELECT count(*)"+groupSource+q.where(), q.args...).Scan(&total)
	return total, err
}
func (s Store) Groups(q Query, read in.Plan, limit, offset int) ([]Group, error) {
	count := "NULL"
	if len(read.Branches) > 0 {
		predicate, args, err := scope.Predicate(read, "d", len(q.args)+1)
		if err != nil {
			return nil, err
		}
		count = `(SELECT count(*) FROM device_group_members m JOIN devices d ON d.id=m.device_id
    WHERE m.group_id=g.id AND d.deleted_at IS NULL AND (` + predicate + "))"
		q.args = append(q.args, args...)
	}
	rows, err := s.rows("SELECT g.id,g.name,coalesce(g.description,''),g.version,g.member_revision,g.created_at,g.updated_at,"+count+groupSource+q.where()+q.page("g", limit, offset), q.args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Group
	for rows.Next() {
		var g Group
		if err = rows.Scan(&g.ID, &g.Name, &g.Description, &g.Version, &g.MemberRevision, &g.CreatedAt, &g.UpdatedAt, &g.VisibleCount); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}
func (s Store) LockGroup(id string) error {
	var v int
	err := s.row("SELECT 1 FROM device_groups WHERE id=$1 FOR UPDATE", id).Scan(&v)
	if err == sql.ErrNoRows {
		return nil
	}
	return err
}
func (s Store) Empty(id string) (bool, error) {
	var empty bool
	err := s.row("SELECT NOT EXISTS(SELECT 1 FROM device_group_members WHERE group_id=$1)", id).Scan(&empty)
	return empty, err
}

// D25 and client-supplied group filters must use the same visibility rule.
func (q *Query) VisibleGroups(explicit []string, groups, devices in.Plan) error {
	clause := "g.id=ANY(" + q.Arg(explicit) + "::uuid[])"
	if len(groups.Branches) > 0 && len(devices.Branches) > 0 {
		gp, ga, err := scope.Predicate(groups, "g", len(q.args)+1)
		if err != nil {
			return err
		}
		q.args = append(q.args, ga...)
		dp, da, err := scope.Predicate(devices, "d", len(q.args)+1)
		if err != nil {
			return err
		}
		q.args = append(q.args, da...)
		clause += " OR ((" + gp + ") AND EXISTS(SELECT 1 FROM device_group_members m JOIN devices d ON m.device_id=d.id WHERE g.id=m.group_id AND d.deleted_at IS NULL AND (" + dp + ")))"
	}
	q.And(clause)
	return nil
}
