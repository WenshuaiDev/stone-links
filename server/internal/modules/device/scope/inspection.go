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
	case a.TypeMove:
		root, parent := field(fields, "to_root").Boolean, field(fields, "parent_id").Identifier
		if root == nil || *root == (parent != nil) || parent != nil && !uuidOK(*parent) {
			return invalid("context.parent_id")
		}
	case a.ModelClassify:
		if id := field(fields, "type_id").Identifier; id == nil || !uuidOK(*id) {
			return invalid("context.type_id")
		}
	case a.BindModel, a.ReplaceModel, a.BatchBindModel:
		if id := field(fields, "model_id").Identifier; id == nil || !uuidOK(*id) {
			return invalid("context.model_id")
		}
	case a.MaterialPreview, a.MaterialDownload, a.MaterialHistory:
		source, device := field(fields, "source").StringValue, field(fields, "source_device_id").Identifier
		if source == nil || *source != "L1" && *source != "L2" {
			return invalid("context.source")
		}
		if (*source == "L1") != (device == nil) || device != nil && !uuidOK(*device) {
			return invalid("context.source_device_id")
		}
		if field(fields, "history").Boolean == nil {
			return invalid("context.history")
		}
		for _, key := range []string{"asset_id", "revision_id"} {
			if id := field(fields, key).Identifier; id == nil || !uuidOK(*id) {
				return invalid("context." + key)
			}
		}
	case a.ChannelManage, a.MetricManage, a.ConnectionRead, a.ConnectionManage, a.AcquisitionHistory:
		if err := validateAcquisition(action, t.ID, fields); err != nil {
			return err
		}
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

func groupIDs(groups string) []string {
	if groups == "" {
		return nil
	}
	return strings.Split(groups, ",")
}
func inspectDevice(ctx context.Context, db reader, id string) (target, string, bool, error) {
	item := target{id: id}
	var status, groups string
	var referenced bool
	err := db.QueryRowContext(ctx, `SELECT status,created_by,
 coalesce((SELECT string_agg(group_id::text,',') FROM device_group_members WHERE device_id=d.id),''),
 EXISTS(SELECT 1 FROM device_references WHERE device_id=d.id) OR device_acquisition_used(d.id)
 FROM devices d WHERE id=$1 AND deleted_at IS NULL`, id).Scan(&status, &item.creator, &groups, &referenced)
	item.members = groupIDs(groups)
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
	switch p.PermissionCode {
	case a.MaterialPreview, a.MaterialDownload, a.MaterialHistory:
		return inspectMaterial(ctx, v, db, p, t, fields)
	case a.TypeMove, a.ModelClassify:
		return inspectClassification(ctx, db, p, t, fields)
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
	case a.ChannelManage, a.MetricManage, a.ConnectionRead, a.ConnectionManage, a.AcquisitionHistory:
		return inspectAcquisition(ctx, db, p, item, status, fields)
	case a.DeviceRetire:
		var wired bool
		if err := db.QueryRowContext(ctx, "SELECT device_wired($1)", item.id).Scan(&wired); err != nil {
			return false, unavailable()
		}
		if wired {
			return false, nil
		}
	case a.DeviceRead, a.DeviceExport, a.DeviceHistory, a.AcquisitionRead:
		return true, nil
	case a.DeviceUpdate:
		return status != d.Retired, nil
	case a.BindModel, a.BatchBindModel, a.ReplaceModel, a.UnbindModel:
		if status == d.Retired {
			return false, nil
		}
		var allowed bool
		model := field(fields, "model_id").Identifier
		unbind := p.PermissionCode == a.UnbindModel
		needsLinked := p.PermissionCode == a.ReplaceModel || unbind
		err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM devices d
            WHERE d.id=$1 AND d.deleted_at IS NULL AND (d.model_id IS NOT NULL)=$2
              AND ($3 OR (d.model_id IS DISTINCT FROM $4::uuid AND
                   EXISTS(SELECT FROM device_model_view m WHERE m.id=$4 AND m.available))))`,
			t.ID, needsLinked, unbind, model).Scan(&allowed)
		return allowed, err
	}
	operation := map[string]string{a.DeviceEnable: d.Enable, a.DeviceDisable: d.Disable, a.DeviceRetire: d.Retire, a.DeviceDelete: d.Delete}[p.PermissionCode]
	_, _, reason := d.Transition(status, operation, referenced || len(item.members) > 0, false)
	return reason == "", nil
}

func inspectClassification(ctx context.Context, db reader, p in.Plan, t in.TargetRef, fields []in.ContextValue) (bool, error) {
	var eligible, restored bool
	var err error
	prerequisite := a.ModelEnable
	if p.PermissionCode == a.TypeMove {
		prerequisite = a.TypeEnable
		err = db.QueryRowContext(ctx, `SELECT
          src.parent_id IS DISTINCT FROM $2::uuid AND ($2::uuid IS NULL OR (dest.available AND NOT src.id=ANY(dest.path_ids)
              AND NOT EXISTS(SELECT FROM device_models WHERE type_id=dest.id AND deleted_at IS NULL)))
          AND NOT EXISTS(SELECT FROM device_types other WHERE other.parent_id IS NOT DISTINCT FROM $2::uuid
                        AND other.name_key=src.name_key AND other.id<>src.id AND other.deleted_at IS NULL)
          AND coalesce(cardinality(dest.path_ids),0)+(SELECT max(depth) FROM device_type_paths WHERE ancestor_id=src.id)<12,
          src.enabled AND NOT src.available
         FROM device_type_view src LEFT JOIN device_type_view dest ON dest.id=$2
         WHERE src.id=$1 AND ($2 IS NULL OR dest.id IS NOT NULL)`, t.ID, field(fields, "parent_id").Identifier).Scan(&eligible, &restored)
	} else {
		err = db.QueryRowContext(ctx, `SELECT dest.leaf AND dest.available AND src.type_id<>dest.id,
            src.status='ENABLED' AND NOT src.type_available
            FROM device_model_view src CROSS JOIN device_type_view dest WHERE src.id=$1 AND dest.id=$2`,
			t.ID, field(fields, "type_id").Identifier).Scan(&eligible, &restored)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, unavailable()
	}
	return eligible && (!restored || len(WithRequirement(p, prerequisite).Branches) > 0), nil
}

func inspectMaterial(ctx context.Context, v in.View, db reader, p in.Plan, t in.TargetRef, fields []in.ContextValue) (bool, error) {
	source := *field(fields, "source").StringValue
	history := *field(fields, "history").Boolean
	device := ""
	if d := field(fields, "source_device_id").Identifier; d != nil {
		device = *d
	}
	resolved, err := MaterialAccess(ctx, v, p, source, device, t.ID, history)
	if err != nil || len(resolved.Branches) == 0 {
		return false, err
	}
	var allowed bool
	err = db.QueryRowContext(ctx, `SELECT EXISTS(
        SELECT FROM device_materials m JOIN device_material_versions r ON r.asset_id=m.id
        WHERE m.model_id=$1 AND m.id=$2 AND m.deleted_at IS NULL AND r.id=$3
          AND (r.id<>m.current_revision_id)=$4
          AND ($5 OR ($6 AND r.external_url IS NOT NULL)
                OR EXISTS(SELECT FROM device_material_objects o WHERE o.upload_id=r.object_id
                       AND o.kind=CASE WHEN $6 THEN 'ORIGINAL' ELSE 'PREVIEW' END)))`,
		t.ID, field(fields, "asset_id").Identifier, field(fields, "revision_id").Identifier,
		history, p.PermissionCode == a.MaterialHistory, p.PermissionCode == a.MaterialDownload).Scan(&allowed)
	return allowed, err
}
