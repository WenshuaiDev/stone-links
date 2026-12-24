package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	pb "stone-links/server/gen/device/v1"
	a "stone-links/server/internal/access"
	d "stone-links/server/internal/modules/device/domain"
	"stone-links/server/internal/modules/device/scope"
	in "stone-links/server/internal/modules/identity/port/inbound"
)

type filter struct {
	where []string
	args  []any
}

func (q *filter) bind(v any) string {
	q.args = append(q.args, v)
	return "$" + strconv.Itoa(len(q.args))
}
func (q *filter) add(s string) { q.where = append(q.where, "("+s+")") }
func (q filter) sql() string {
	if len(q.where) == 0 {
		return ""
	}
	return " WHERE " + strings.Join(q.where, " AND ")
}
func pathQuery(path string) (string, error) {
	if path == "" {
		return "", nil
	}
	parts := strings.Split(path, "/")
	if len(parts) > 12 {
		return "", invalid("pathQuery")
	}
	for i, v := range parts {
		name, ok := d.Text(v, true, 64)
		if !ok {
			return "", invalid("pathQuery")
		}
		parts[i] = name
	}
	return strings.Join(parts, "/"), nil
}
func (q *filter) search(path, keyword, alias string, fields ...string) error {
	path, err := pathQuery(path)
	if err != nil {
		return err
	}
	if path != "" {
		q.add("strpos(upper(array_to_string(" + alias + ".path_names,'/') COLLATE \"C\"),upper(" + q.bind(path) + " COLLATE \"C\"))>0")
	}
	if keyword != "" {
		s, ok := d.Text(keyword, true, 100)
		if !ok {
			return invalid("keyword")
		}
		k := q.bind(s)
		var clauses []string
		for _, field := range fields {
			clauses = append(clauses, "strpos(upper("+alias+"."+field+" COLLATE \"C\"),upper("+k+" COLLATE \"C\"))>0")
		}
		q.add(strings.Join(clauses, " OR "))
	}
	return nil
}

const typeColumns = `t.id,t.parent_id,t.name,coalesce(t.description,''),t.sort_order,t.enabled,t.version,t.tree_stamp,t.leaf,t.available,
 t.blocked_by,to_json(t.path_ids),to_json(t.path_names),t.updated_at,
 EXISTS(SELECT FROM device_models m WHERE m.type_id=t.id AND m.deleted_at IS NULL)`

type scanner interface{ Scan(...any) error }

func (t transaction) scanType(r scanner) (*pb.DeviceType, error) {
	x := new(pb.DeviceType)
	var ids, names []byte
	var updated time.Time
	var occupied bool
	err := r.Scan(&x.TypeId, &x.ParentId, &x.Name, &x.Description, &x.SortOrder, &x.Enabled, &x.Version, &x.TreeStamp, &x.Leaf, &x.Available,
		&x.BlockedBy, &ids, &names, &updated, &occupied)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, missing()
	}
	if err != nil {
		return nil, err
	}
	if err = json.Unmarshal(ids, &x.PathIds); err != nil {
		return nil, err
	}
	if err = json.Unmarshal(names, &x.PathNames); err != nil {
		return nil, err
	}
	x.UpdatedAt = timestamppb.New(updated)
	for _, code := range []string{a.TypeCreate, a.TypeUpdate, a.TypeMove, a.TypeEnable, a.TypeDisable, a.TypeDelete, a.TypeSplit} {
		if !t.has(code) {
			continue
		}
		switch code {
		case a.TypeCreate:
			if !x.Available || occupied || len(x.PathIds) == 12 {
				continue
			}
		case a.TypeSplit:
			if !x.Available || !x.Leaf || !occupied || len(x.PathIds) == 12 {
				continue
			}
		case a.TypeEnable:
			if x.Enabled {
				continue
			}
		case a.TypeDisable:
			if !x.Enabled {
				continue
			}
		case a.TypeDelete:
			if !x.Leaf || occupied {
				continue
			}
		}
		x.AllowedActions = append(x.AllowedActions, code)
	}
	return x, nil
}
func (t transaction) readType(id string) (*pb.DeviceType, error) {
	if !valid(id) {
		return nil, invalid("typeId")
	}
	return t.scanType(t.row("SELECT "+typeColumns+" FROM device_type_view t WHERE t.id=$1", id))
}
func (t transaction) typeTarget(target *pb.TypeTarget) (*pb.DeviceType, error) {
	if target.GetExpectedVersion() < 1 || target.GetTreeStamp() == "" {
		return nil, invalid("target")
	}
	x, err := t.readType(target.TypeId)
	if err != nil {
		return nil, err
	}
	if x.Version != target.ExpectedVersion || x.TreeStamp != target.TreeStamp {
		return nil, versionConflict()
	}
	return x, nil
}
func (s *Service) ListDeviceTypes(ctx context.Context, v in.View, p in.Plan, msg proto.Message) (proto.Message, error) {
	t := borrow(ctx, v, p)
	r := msg.(*pb.ListDeviceTypesRequest)
	page, err := pagination(r)
	if err != nil {
		return nil, err
	}
	var q filter
	if err = q.search(r.GetPathQuery(), r.GetKeyword(), "t", "name"); err != nil {
		return nil, err
	}
	if r.ParentId != nil {
		if _, err = t.readType(*r.ParentId); err != nil {
			return nil, err
		}
		q.add("t.parent_id=" + q.bind(*r.ParentId))
	} else if r.GetKeyword() == "" && r.GetPathQuery() == "" && !r.GetSelectableOnly() && !r.GetLeafOnly() {
		q.add("t.parent_id IS NULL")
	}
	if r.GetSelectableOnly() {
		q.add("t.available")
	}
	if r.GetLeafOnly() {
		q.add("t.leaf")
	}
	out := new(pb.ListDeviceTypesResponse)
	from := " FROM device_type_view t" + q.sql()
	err = t.row("SELECT count(*),(SELECT revision FROM device_tree_root WHERE id=1)"+from, q.args...).Scan(&out.Total, &out.RootRevision)
	if err != nil {
		return nil, err
	}
	rows, err := t.rows("SELECT "+typeColumns+from+" ORDER BY t.sort_order,t.name,t.id"+page.suffix(), q.args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		x, err := t.scanType(rows)
		if err != nil {
			return nil, err
		}
		out.Items = append(out.Items, x)
	}
	return out, rows.Err()
}

func (t transaction) totals(typeID, modelID string, subtree, models bool, maker string) (*pb.CatalogTotals, error) {
	var q filter
	from := " FROM device_models m"
	alias, manufacturer, unlinked := "m", "m.manufacturer", "FALSE"
	if models {
		if !t.has(a.ModelRead) {
			return nil, nil
		}
		q.add("m.deleted_at IS NULL")
	} else {
		if !t.has(a.DeviceRead) {
			return nil, nil
		}
		cond, args, err := t.devices(1)
		if err != nil {
			return nil, err
		}
		q.args = args
		q.add(cond)
		from = " FROM devices d LEFT JOIN device_models m ON m.id=d.model_id"
		alias, manufacturer, unlinked = "d", "coalesce(d.retired_catalog->>'manufacturer',d.direct_manufacturer,m.manufacturer)", "d.model_id IS NULL"
		q.add("d.deleted_at IS NULL")
	}
	if typeID != "" {
		val := q.bind(typeID)
		actual := "m.type_id"
		if !models {
			actual = "coalesce(d.direct_type_id,m.type_id)"
		}
		match := actual + "=" + val + "::uuid"
		if subtree {
			match = actual + " IN(SELECT descendant_id FROM device_type_paths WHERE ancestor_id=" + val + "::uuid)"
		}
		if !models {
			retired := "d.retired_catalog->>'typeId'=(" + val + "::uuid)::text"
			if subtree {
				retired = "(d.retired_catalog->'pathIds') ? (" + val + "::uuid)::text"
			}
			match = "CASE WHEN d.status='RETIRED' THEN " + retired + " ELSE " + match + " END"
		}
		q.add(match)
	}
	if modelID != "" {
		q.add("d.model_id=" + q.bind(modelID))
	}
	if maker != "" {
		q.add(manufacturer + "=" + q.bind(maker))
	}
	out := new(pb.CatalogTotals)
	var makers []byte
	err := t.row(`SELECT count(*),count(*) FILTER(WHERE status='PENDING'),count(*) FILTER(WHERE status='ENABLED'),
 count(*) FILTER(WHERE status='DISABLED'),count(*) FILTER(WHERE status='RETIRED'),count(*) FILTER(WHERE unlinked),
 coalesce(json_agg(DISTINCT maker ORDER BY maker) FILTER(WHERE maker IS NOT NULL AND maker<>''),'[]')
 FROM (SELECT `+alias+".status,"+manufacturer+" AS maker,"+unlinked+" AS unlinked"+from+q.sql()+") visible", q.args...).
		Scan(&out.Total, &out.Pending, &out.Enabled, &out.Disabled, &out.Retired, &out.Unlinked, &makers)
	if err != nil {
		return nil, err
	}
	return out, json.Unmarshal(makers, &out.Manufacturers)
}
func (s *Service) GetDeviceType(ctx context.Context, v in.View, p in.Plan, msg proto.Message) (proto.Message, error) {
	t := borrow(ctx, v, p)
	r := msg.(*pb.GetDeviceTypeRequest)
	x, err := t.readType(r.TypeId)
	if err != nil {
		return nil, err
	}
	all := r.IncludeDescendants == nil || r.GetIncludeDescendants()
	devices, err := t.totals(r.TypeId, "", all, false, r.GetManufacturer())
	if err != nil {
		return nil, err
	}
	models, err := t.totals(r.TypeId, "", all, true, r.GetManufacturer())
	if err != nil {
		return nil, err
	}
	return &pb.GetDeviceTypeResponse{Type: x, Devices: devices, Models: models}, nil
}

const modelColumns = `m.id,m.code,m.name,coalesce(m.manufacturer,''),coalesce(m.vendor_model,''),coalesce(m.hardware_version,''),
 m.type_id,to_json(m.path_ids),to_json(m.path_names),m.status,m.available,m.blocked_by,m.version,m.catalog_stamp,
 f.first_used_at,coalesce(m.description,''),coalesce(m.specification,''),a.cover_asset_id,coalesce(a.version,1),
 coalesce(to_json(a.categories),'[]'),m.updated_at,
 EXISTS(SELECT FROM device_capabilities cap WHERE cap.model_id=m.id AND cap.is_current AND NOT cap.cleared)`
const modelSource = ` FROM device_model_view m
 LEFT JOIN device_model_first_use f ON f.model_id=m.id
 LEFT JOIN device_material_summary a ON a.model_id=m.id`

var categories = []string{"IMAGE", "MANUAL", "SPECIFICATION", "INSTALLATION", "WIRING", "PROTOCOL", "SOFTWARE", "OTHER"}

func lines(text string) []string {
	if text == "" {
		return nil
	}
	return strings.Split(text, "\n")
}
func completeness(x *pb.DeviceModel, materials []string) *pb.ModelCompleteness {
	c := &pb.ModelCompleteness{MaterialCategories: materials}
	if x.Name == "" {
		c.RequiredMissing = append(c.RequiredMissing, "name")
	}
	if x.Code == "" {
		c.RequiredMissing = append(c.RequiredMissing, "code")
	}
	if x.Manufacturer == "" {
		c.RequiredMissing = append(c.RequiredMissing, "manufacturer")
	}
	if x.VendorModel == "" {
		c.RequiredMissing = append(c.RequiredMissing, "vendorModel")
	}
	if x.BlockedBy != nil {
		c.RequiredMissing = append(c.RequiredMissing, "type")
	}
	if len(x.SpecificationLines) == 0 {
		c.OptionalMissing = append(c.OptionalMissing, "specification")
	}
	if len(x.DescriptionLines) == 0 {
		c.OptionalMissing = append(c.OptionalMissing, "description")
	}
	for _, category := range categories {
		if !slices.Contains(materials, category) {
			c.OptionalMissing = append(c.OptionalMissing, category)
		}
	}
	return c
}

func (t transaction) scanModel(r scanner) (*pb.DeviceModel, error) {
	x := new(pb.DeviceModel)
	path := new(pb.EffectiveType)
	var ids, names, cats []byte
	var updated time.Time
	var first *time.Time
	var status, description, spec string
	var hasCapability bool
	err := r.Scan(&x.ModelId, &x.Code, &x.Name, &x.Manufacturer, &x.VendorModel, &x.HardwareVersion,
		&x.TypeId, &ids, &names, &status, &x.Available, &x.BlockedBy, &x.Version, &x.CatalogStamp, &first, &description, &spec, &x.CoverAssetId, &x.MaterialVersion, &cats, &updated, &hasCapability)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, missing()
	}
	if err != nil {
		return nil, err
	}
	if err = json.Unmarshal(ids, &path.PathIds); err != nil {
		return nil, err
	}
	if err = json.Unmarshal(names, &path.PathNames); err != nil {
		return nil, err
	}
	if len(path.PathNames) == 0 {
		return nil, fail("DEPENDENCY_UNAVAILABLE")
	}
	path.TypeId = x.TypeId
	path.Name = path.PathNames[len(path.PathNames)-1]
	x.EffectiveType = path
	x.Status = pb.ModelStatus(pb.ModelStatus_value["MODEL_STATUS_"+status])
	x.UpdatedAt = timestamppb.New(updated)
	if first != nil {
		x.FirstUsedAt = timestamppb.New(*first)
		x.CodeLocked = true
	}
	x.DescriptionLines = lines(description)
	x.SpecificationLines = lines(spec)
	var material []string
	if err = json.Unmarshal(cats, &material); err != nil {
		return nil, err
	}
	x.Completeness = completeness(x, material)
	for _, code := range []string{a.ModelUpdate, a.ModelCorrect, a.ModelEnable, a.ModelDisable, a.ModelDelete, a.ModelClassify, a.ModelHistory, a.MaterialManage, a.MaterialDelete, a.CapabilityManage} {
		if !t.has(code) {
			continue
		}
		if code == a.ModelEnable && status == "ENABLED" || code == a.ModelDisable && status != "ENABLED" || code == a.ModelDelete && (x.CodeLocked || hasCapability) {
			continue
		}
		x.AllowedActions = append(x.AllowedActions, code)
	}
	if !t.has(a.MaterialManage) && !t.has(a.MaterialPreview) {
		x.CoverAssetId = nil
	}
	return x, nil
}
func (t transaction) readModel(id string) (*pb.DeviceModel, error) {
	if !valid(id) {
		return nil, invalid("modelId")
	}
	return t.scanModel(t.row("SELECT "+modelColumns+modelSource+" WHERE m.id=$1", id))
}
func (t transaction) modelTarget(target *pb.ModelTarget) (*pb.DeviceModel, error) {
	if target.GetExpectedVersion() < 1 || target.GetCatalogStamp() == "" {
		return nil, invalid("target")
	}
	x, err := t.readModel(target.ModelId)
	if err != nil {
		return nil, err
	}
	if x.Version != target.ExpectedVersion || x.CatalogStamp != target.CatalogStamp {
		return nil, versionConflict()
	}
	return x, nil
}
func (t transaction) models(q filter, postfix string) ([]*pb.DeviceModel, error) {
	rows, err := t.rows("SELECT "+modelColumns+modelSource+q.sql()+" ORDER BY m.updated_at DESC,m.id"+postfix, q.args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*pb.DeviceModel
	for rows.Next() {
		x, err := t.scanModel(rows)
		if err != nil {
			return nil, err
		}
		// Library preview permission is source-specific and checked in N21.
		// A list or duplicate warning never carries a cover reference across sources.
		if !t.has(a.MaterialManage) {
			x.CoverAssetId = nil
		}
		out = append(out, x)
	}
	return out, rows.Err()
}
func (s *Service) ListDeviceModels(ctx context.Context, v in.View, p in.Plan, msg proto.Message) (proto.Message, error) {
	t := borrow(ctx, v, p)
	r := msg.(*pb.ListDeviceModelsRequest)
	page, err := pagination(r)
	if err != nil {
		return nil, err
	}
	var q filter
	if err = q.search(r.GetPathQuery(), r.GetKeyword(), "m", "name", "code", "vendor_model", "manufacturer", "hardware_version"); err != nil {
		return nil, err
	}
	if r.TypeId != nil {
		if !valid(*r.TypeId) {
			return nil, invalid("typeId")
		}
		id := q.bind(*r.TypeId)
		if r.IncludeDescendants == nil || r.GetIncludeDescendants() {
			q.add("m.type_id IN (SELECT descendant_id FROM device_type_paths WHERE ancestor_id=" + id + ")")
		} else {
			q.add("m.type_id=" + id)
		}
	}
	if r.Status != nil {
		if r.GetStatus() < pb.ModelStatus_MODEL_STATUS_PENDING || r.GetStatus() > pb.ModelStatus_MODEL_STATUS_DISABLED {
			return nil, invalid("status")
		}
		q.add("m.status=" + q.bind(strings.TrimPrefix(r.Status.String(), "MODEL_STATUS_")))
	}
	if r.Available != nil {
		q.add("m.available=" + q.bind(*r.Available))
	}
	if r.Manufacturer != nil {
		q.add("m.manufacturer=" + q.bind(strings.TrimSpace(*r.Manufacturer)))
	}
	switch x := r.GetMissing(); x {
	case "":
	case "manufacturer", "description", "specification":
		q.add("m." + x + " IS NULL")
	case "vendorModel":
		q.add("m.vendor_model IS NULL")
	case "type":
		q.add("m.blocked_by IS NOT NULL")
	default:
		if !slices.Contains(categories, x) {
			return nil, invalid("missing")
		}
		q.add("NOT (" + q.bind(x) + "=ANY(coalesce(a.categories,'{}'::text[])))")
	}
	out := new(pb.ListDeviceModelsResponse)
	if err = t.row("SELECT count(*)"+modelSource+q.sql(), q.args...).Scan(&out.Total); err != nil {
		return nil, err
	}
	out.Items, err = t.models(q, page.suffix())
	return out, err
}
func (s *Service) GetDeviceModel(ctx context.Context, v in.View, p in.Plan, msg proto.Message) (proto.Message, error) {
	t := borrow(ctx, v, p)
	r := msg.(*pb.GetDeviceModelRequest)
	x, err := t.readModel(r.ModelId)
	if err != nil {
		return nil, err
	}
	for _, action := range []string{a.MaterialPreview, a.MaterialDownload, a.MaterialHistory} {
		permission, err := scope.MaterialAccess(ctx, v, p.Related[action], "L1", "", r.ModelId, false)
		if err != nil {
			return nil, err
		}
		if len(permission.Branches) > 0 {
			x.AllowedActions = append(x.AllowedActions, action)
		}
	}
	if !slices.Contains(x.AllowedActions, a.MaterialPreview) && !slices.Contains(x.AllowedActions, a.MaterialManage) {
		x.CoverAssetId = nil
	}
	devices, err := t.totals("", r.ModelId, true, false, "")
	return &pb.GetDeviceModelResponse{Model: x, Devices: devices}, err
}
