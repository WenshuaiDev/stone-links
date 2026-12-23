package scope

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"

	a "stone-links/server/internal/access"
	d "stone-links/server/internal/modules/device/domain"
	in "stone-links/server/internal/modules/identity/port/inbound"
)

func field(values []in.ContextValue, name string) in.Parameters {
	for _, v := range values {
		if v.Name == name {
			return v.Value
		}
	}
	return in.Parameters{}
}
func (provider) ValidateTarget(action string, t in.TargetRef, fields []in.ContextValue) error {
	switch action {
	case a.DeviceCreate, a.DeviceImport:
		if value := field(fields, "ungrouped").Boolean; value == nil || !*value {
			return invalid("context.ungrouped")
		}
		return nil
	case a.GroupCreate:
		return nil
	case a.MembershipManage:
		if value := field(fields, "target_group").Identifier; value == nil || !uuidOK(*value) {
			return invalid("context.target_group")
		}
		if field(fields, "joining").Boolean == nil {
			return invalid("context.joining")
		}
	}
	if !uuidOK(t.ID) {
		return invalid("targetRef.id")
	}
	return nil
}

func inspectDevice(ctx context.Context, db reader, id string) (target, string, bool, error) {
	item := target{id: id}
	var status, groups string
	var referenced bool
	err := db.QueryRowContext(ctx, `SELECT status,created_by,
 coalesce((SELECT string_agg(group_id::text,',') FROM device_group_members WHERE device_id=d.id),''),
 EXISTS(SELECT 1 FROM device_references WHERE device_id=d.id)
 FROM devices d WHERE id=$1 AND deleted_at IS NULL`, id).Scan(&status, &item.creator, &groups, &referenced)
	if groups != "" {
		item.members = strings.Split(groups, ",")
	}
	return item, status, referenced, err
}
func inspectGroup(ctx context.Context, db reader, id string) (exists, used bool, err error) {
	err = db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM device_groups WHERE id=$1 AND deleted_at IS NULL),
 EXISTS(SELECT 1 FROM device_group_members WHERE group_id=$1)`, id).Scan(&exists, &used)
	return
}

// Match supports single-condition callers. Transfers and state constraints
// are evaluated by InspectBranch with the complete authorization branch.
func (provider) Match(ctx context.Context, v in.View, sub in.Subject, c in.Condition, t in.TargetRef, fields []in.ContextValue) (bool, error) {
	if t.ID == "" {
		return (target{subject: sub.ID, creator: sub.ID}).matches(c), nil
	}
	db, ok := v.Native().(reader)
	if !ok {
		return false, unavailable()
	}
	if t.Domain == a.GroupDomain {
		exists, _, err := inspectGroup(ctx, db, t.ID)
		return exists && (target{id: t.ID}).matches(c), err
	}
	item, _, _, err := inspectDevice(ctx, db, t.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, unavailable()
	}
	item.subject = sub.ID
	if group := field(fields, "target_group").Identifier; group != nil {
		item.group = *group
	}
	return item.matches(c), nil
}

func (provider) InspectBranch(ctx context.Context, v in.View, p in.Plan, t in.TargetRef, fields []in.ContextValue) (bool, error) {
	switch p.PermissionCode {
	case a.DeviceCreate, a.DeviceImport:
		return Matches(p, "", p.Subject.ID, nil), nil
	}
	db, ok := v.Native().(reader)
	if !ok {
		return false, unavailable()
	}
	if t.Domain == a.GroupDomain {
		exists, used, err := inspectGroup(ctx, db, t.ID)
		if err != nil {
			return false, unavailable()
		}
		return exists && Matches(p, t.ID, "", nil) && (p.PermissionCode != a.GroupDelete || !used), nil
	}
	item, status, referenced, err := inspectDevice(ctx, db, t.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, unavailable()
	}
	if p.PermissionCode == a.MembershipManage {
		group := *field(fields, "target_group").Identifier
		joining := *field(fields, "joining").Boolean
		exists, _, err := inspectGroup(ctx, db, group)
		if err != nil || p.Reference == nil {
			return false, unavailable()
		}
		if !exists || !Transfer(p, item.id, item.creator, item.members, group, joining) {
			return false, nil
		}
		blocked, _, _, err := p.Reference(a.DevicesByGroup, group)
		if err != nil {
			return false, unavailable()
		}
		if blocked {
			return false, nil
		}
		operation := d.Leave
		if joining {
			operation = d.Join
		}
		_, _, reason := d.Transition(status, operation, false, slices.Contains(item.members, group))
		return reason == "", nil
	}
	if !Matches(p, item.id, item.creator, item.members) {
		return false, nil
	}
	switch p.PermissionCode {
	case a.DeviceRead, a.DeviceExport, a.DeviceHistory:
		return true, nil
	case a.DeviceUpdate:
		return status != d.Retired, nil
	}
	operation := map[string]string{a.DeviceEnable: d.Enable, a.DeviceDisable: d.Disable, a.DeviceRetire: d.Retire, a.DeviceDelete: d.Delete}[p.PermissionCode]
	_, _, reason := d.Transition(status, operation, referenced || len(item.members) > 0, false)
	return reason == "", nil
}
