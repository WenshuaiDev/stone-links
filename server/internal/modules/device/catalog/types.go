package catalog

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	pb "stone-links/server/gen/device/v1"
	a "stone-links/server/internal/access"
	pg "stone-links/server/internal/modules/device/adapter/postgres"
	d "stone-links/server/internal/modules/device/domain"
	"stone-links/server/internal/modules/device/scope"
	in "stone-links/server/internal/modules/identity/port/inbound"
)

func path(names []string) string { return strings.Join(names, " / ") }
func validateType(r *pb.TypeInput) (*pb.TypeInput, error) {
	name, ok := d.Text(r.GetName(), true, 64)
	if !ok || strings.ContainsRune(name, '/') {
		return nil, invalid("name")
	}
	desc, ok := d.Text(r.GetDescription(), false, 500)
	if !ok {
		return nil, invalid("description")
	}
	order := int32(1000)
	if r.SortOrder != nil {
		order = *r.SortOrder
	}
	if order < 1 || order > 999999 {
		return nil, invalid("sortOrder")
	}
	return &pb.TypeInput{Name: name, Description: opt(desc), SortOrder: &order}, nil
}
func (t transaction) parent(target *pb.TypeTarget, root int64) (*pb.DeviceType, error) {
	if target == nil {
		if root < 1 {
			return nil, invalid("rootRevision")
		}
		var actual int64
		if err := t.row("SELECT revision FROM device_tree_root WHERE id=1").Scan(&actual); err != nil {
			return nil, err
		}
		if root != actual {
			return nil, versionConflict()
		}
		return nil, nil
	}
	x, err := t.typeTarget(target)
	if err != nil {
		return nil, err
	}
	if !x.Available || len(x.PathIds) >= 12 {
		return nil, conflict("TYPE_UNAVAILABLE", "parent")
	}
	var occupied bool
	if err = t.row("SELECT EXISTS(SELECT FROM device_models WHERE type_id=$1 AND deleted_at IS NULL)", x.TypeId).Scan(&occupied); err != nil {
		return nil, err
	}
	if occupied {
		return nil, conflict("SPLIT_REQUIRED", "parent")
	}
	return x, nil
}
func (t transaction) checkName(parent *string, name, id string) error {
	var duplicate bool
	err := t.row(`SELECT EXISTS(SELECT FROM device_types WHERE parent_id IS NOT DISTINCT FROM $1::uuid AND name_key=upper($2 COLLATE "C")
   AND id IS DISTINCT FROM $3::uuid AND deleted_at IS NULL)`, parent, name, opt(id)).Scan(&duplicate)
	if err != nil {
		return err
	}
	if duplicate {
		return conflict("TYPE_NAME_TAKEN", "name")
	}
	return nil
}
func (t transaction) insertType(parent *pb.DeviceType, input *pb.TypeInput, op pg.Operation, parentEvent, childKey, reason string) (string, error) {
	id := uuid.NewString()
	err := t.exec(`INSERT INTO device_types(id,parent_id,name,description,sort_order,created_by,updated_by)
 VALUES($1,$2,$3,$4,$5,$6,$6)`, id, opt(parent.GetTypeId()), input.Name, input.Description, input.GetSortOrder(), t.actor())
	if err != nil {
		return "", err
	}
	changes := change(nil, "path", "", path(append(slices.Clone(parent.GetPathNames()), input.Name)))
	changes = change(changes, "description", "", input.GetDescription())
	changes = change(changes, "sortOrder", "", strconv.Itoa(int(input.GetSortOrder())))
	_, err = t.record(op, event{typeID: id, action: "CREATE", version: 1, parentID: parentEvent, childKey: childKey, reason: reason, changes: changes})
	return id, err
}
func (s *Service) CreateDeviceType(ctx context.Context, v in.View, p in.Plan, msg proto.Message) (proto.Message, error) {
	t := borrow(ctx, v, p)
	r := msg.(*pb.CreateDeviceTypeRequest)
	op, replay, err := t.begin(r, "", "")
	if err != nil {
		return nil, err
	}
	if replay {
		return &pb.CreateDeviceTypeResponse{Receipt: receipt(op)}, nil
	}
	input, err := validateType(r.Input)
	if err != nil {
		return nil, err
	}
	if err = t.Lock("catalog"); err != nil {
		return nil, err
	}
	if err = t.checkName(opt(r.GetParent().GetTypeId()), input.Name, ""); err != nil {
		return nil, err
	}
	parent, err := t.parent(r.GetParent(), r.GetRootRevision())
	if err != nil {
		return nil, err
	}
	id, err := t.insertType(parent, input, op, "", "", "")
	if err != nil {
		return nil, err
	}
	x, err := t.readType(id)
	if err != nil {
		return nil, err
	}
	rec, err := t.finish(op, id, a.TypeDomain, "name,description,sortOrder", 1)
	return &pb.CreateDeviceTypeResponse{Receipt: rec, Type: x}, err
}

type typeRequest interface {
	proto.Message
	GetTarget() *pb.TypeTarget
}
type typeChange struct {
	old, next             *pb.DeviceType
	preview               *pb.CatalogPreview
	action, reason, proof string
}

func (t transaction) typeImpact(c *typeChange) error {
	id := c.old.TypeId
	var height int32
	var nodes, models int64
	var affected string
	err := t.row(`WITH subtree AS (SELECT p.descendant_id AS id,p.depth,t.version FROM device_type_paths p
    JOIN device_types t ON t.id=p.descendant_id WHERE p.ancestor_id=$1),
  linked AS (SELECT m.id,m.version FROM device_models m JOIN subtree h ON h.id=m.type_id WHERE m.deleted_at IS NULL)
 SELECT count(*),max(depth),(SELECT count(*) FROM linked),
   string_agg(id::text||':'||version::text,',' ORDER BY id)||'/'||coalesce((SELECT string_agg(id::text||':'||version::text,',' ORDER BY id) FROM linked),'')
 FROM subtree`, id).Scan(&nodes, &height, &models, &affected)
	if err != nil {
		return err
	}
	height += int32(len(c.next.PathNames))
	if height > 12 {
		return invalid("parent")
	}
	c.preview.MaxDepth = &height
	c.preview.AffectedTypes = &nodes
	if t.has(a.ModelRead) {
		c.preview.AffectedModels = &models
	}
	if t.has(a.DeviceRead) {
		pred, args, err := t.devices(2)
		if err != nil {
			return err
		}
		var n int64
		err = t.row(`SELECT count(*) FROM devices d LEFT JOIN device_models m ON m.id=d.model_id
   WHERE d.deleted_at IS NULL AND d.status<>'RETIRED'
   AND coalesce(d.direct_type_id,m.type_id) IN(SELECT descendant_id FROM device_type_paths WHERE ancestor_id=$1)
   AND `+pred, append([]any{id}, args...)...).Scan(&n)
		if err != nil {
			return err
		}
		c.preview.AffectedDevices = &n
	}
	var restore string
	if c.preview.ConfirmRestore {
		restore = sources(scope.WithRequirement(t.plan, a.TypeEnable))
	}
	c.proof = digest(c.preview, affected, restore)
	return nil
}
func (t transaction) prepareType(r typeRequest) (*typeChange, error) {
	old, err := t.typeTarget(r.GetTarget())
	if err != nil {
		return nil, err
	}
	next := proto.Clone(old).(*pb.DeviceType)
	preview := &pb.CatalogPreview{Warnings: []string{"影响所有关联设备，数量仅显示你有权查看的部分。退役档案保持原分类。"}}
	c := &typeChange{old: old, next: next, preview: preview}
	switch v := r.(type) {
	case *pb.PreviewTypeUpdateRequest:
		c.action = "UPDATE"
		if err = checkMask(v.ChangedFields, []bool{v.Name != nil, v.Description != nil, v.SortOrder != nil}); err != nil {
			return nil, err
		}
		if v.Name != nil {
			next.Name = *v.Name
		}
		if v.Description != nil {
			next.Description = *v.Description
		}
		if v.SortOrder != nil {
			next.SortOrder = *v.SortOrder
		}
		fields, err := validateType(&pb.TypeInput{Name: next.Name, Description: &next.Description, SortOrder: &next.SortOrder})
		if err != nil {
			return nil, err
		}
		next.Name, next.Description = fields.Name, fields.GetDescription()
		next.PathNames[len(next.PathNames)-1] = next.Name
		preview.Summary = "编辑类型"
	case *pb.PreviewTypeMoveRequest:
		c.action = "MOVE"
		parent, err := t.parent(v.GetParent(), v.GetRootRevision())
		if err != nil {
			return nil, err
		}
		if slices.Contains(parent.GetPathIds(), old.TypeId) || parent.GetTypeId() == old.GetParentId() {
			return nil, invalid("parent")
		}
		next.ParentId = opt(parent.GetTypeId())
		next.PathNames = append(slices.Clone(parent.GetPathNames()), next.Name)
		if v.SortOrder != nil {
			if *v.SortOrder < 1 || *v.SortOrder > 999999 {
				return nil, invalid("sortOrder")
			}
			next.SortOrder = *v.SortOrder
		}
		next.Available = next.Enabled
		if !old.Available && next.Available {
			if len(scope.WithRequirement(t.plan, a.TypeEnable).Branches) == 0 {
				return nil, fail("FORBIDDEN")
			}
			preview.ConfirmRestore = true
			preview.Warnings = append(preview.Warnings, "移出停用分支后，原本启用的类型与型号将恢复可用。")
		}
		preview.Summary = "移动整个子树"
	case *pb.PreviewTypeEnableRequest:
		if old.Enabled {
			return nil, conflict("INVALID_STATE", "enabled")
		}
		c.action = "ENABLE"
		next.Enabled = true
		next.Available = true
		if old.ParentId != nil {
			parent, err := t.readType(*old.ParentId)
			if err != nil {
				return nil, err
			}
			next.Available = parent.Available
		}
		preview.Summary = "启用类型"
		if !next.Available {
			preview.Warnings = append(preview.Warnings, "受上级停用影响，启用自身后仍不可新选。")
		}
	case *pb.PreviewTypeDisableRequest:
		if !old.Enabled {
			return nil, conflict("INVALID_STATE", "enabled")
		}
		if !required(v.Reason, 256) {
			return nil, invalid("reason")
		}
		c.action = "DISABLE"
		next.Enabled = false
		next.Available = false
		c.reason = strings.TrimSpace(v.Reason)
		preview.Summary = "停用类型，禁止该分支新增使用"
	case *pb.PreviewTypeDeletionRequest:
		if !required(v.Reason, 256) {
			return nil, invalid("reason")
		}
		var used bool
		err = t.row(`SELECT EXISTS(SELECT FROM device_models WHERE type_id=$1 AND deleted_at IS NULL) OR
   EXISTS(SELECT FROM devices WHERE deleted_at IS NULL AND (direct_type_id=$1 OR (status='RETIRED' AND (retired_catalog->'pathIds') ? ($1::uuid)::text)))`, old.TypeId).Scan(&used)
		if err != nil {
			return nil, err
		}
		if used || !old.Leaf {
			return nil, conflict("TYPE_IN_USE", "target")
		}
		c.action = "DELETE"
		c.reason = strings.TrimSpace(v.Reason)
		next.PathNames = nil
		preview.Summary = "删除类型"
	default:
		return nil, invalid("target")
	}
	if c.action == "MOVE" || c.action == "UPDATE" {
		if err = t.checkName(next.ParentId, next.Name, next.TypeId); err != nil {
			return nil, err
		}
	}
	preview.Changes = change(preview.Changes, "path", path(old.PathNames), path(next.PathNames))
	preview.Changes = change(preview.Changes, "description", old.Description, next.Description)
	preview.Changes = change(preview.Changes, "sortOrder", fmt.Sprint(old.SortOrder), fmt.Sprint(next.SortOrder))
	preview.Changes = change(preview.Changes, "enabled", fmt.Sprint(old.Enabled), fmt.Sprint(next.Enabled))
	preview.Changes = change(preview.Changes, "available", fmt.Sprint(old.Available), fmt.Sprint(next.Available))
	if len(preview.Changes) == 0 {
		return nil, invalid("changedFields")
	}
	if err = t.typeImpact(c); err != nil {
		return nil, err
	}
	return c, nil
}

func (s *Service) previewType(t transaction, r typeRequest) (*pb.CatalogPreview, error) {
	c, err := t.prepareType(r)
	if err != nil {
		return nil, err
	}
	c.preview.PreviewToken, c.preview.ExpiresAt, err = s.save(t, r, c.proof, nil)
	return c.preview, err
}
func (s *Service) commitType(t transaction, r confirmation, input typeRequest, confirmRestore bool) (*pb.Receipt, *pb.DeviceType, error) {
	op, replay, err := t.begin(r, r.GetPreviewToken(), "")
	if err != nil {
		return nil, nil, err
	}
	if replay {
		return receipt(op), nil, nil
	}
	f, err := s.load(t, r.GetPreviewToken(), input)
	if err != nil {
		return nil, nil, err
	}
	if err = t.Lock("catalog"); err != nil {
		return nil, nil, err
	}
	c, err := t.prepareType(input)
	if err != nil {
		return nil, nil, err
	}
	if f.Proof != c.proof {
		return nil, nil, stale()
	}
	if c.preview.ConfirmRestore != confirmRestore {
		return nil, nil, invalid("confirmRestore")
	}
	next := c.next
	err = t.exec(`UPDATE device_types SET parent_id=$2,name=$3,description=$4,sort_order=$5,enabled=$6,
    deleted_at=CASE WHEN $7 THEN clock_timestamp() END,deleted_by=CASE WHEN $7 THEN $8::uuid END,
    updated_by=$8,updated_at=clock_timestamp(),version=version+1 WHERE id=$1`,
		next.TypeId, next.ParentId, next.Name, opt(next.Description), next.SortOrder, next.Enabled, c.action == "DELETE", t.actor())
	if err != nil {
		return nil, nil, err
	}
	_, err = t.record(op, event{typeID: next.TypeId, action: c.action, reason: c.reason, version: next.Version + 1, changes: c.preview.Changes})
	if err != nil {
		return nil, nil, err
	}
	rec, err := t.finish(op, next.TypeId, a.TypeDomain, fields(c.preview.Changes, c.action), next.Version+1)
	if err != nil || c.action == "DELETE" {
		return rec, nil, err
	}
	current, err := t.readType(next.TypeId)
	return rec, current, err
}
