package acquisition

import (
	"database/sql"
	"slices"
	"strings"

	"github.com/google/uuid"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	pb "stone-links/server/gen/device/v1"
	a "stone-links/server/internal/access"
	"stone-links/server/internal/modules/device/scope"
)

func (r *request) library() ([]*pb.MetricStandard, error) {
	var items []*pb.MetricStandard
	if r.standards == nil {
		r.standards = map[string]*pb.MetricStandard{}
		e := r.each("SELECT data,first_used_at IS NOT NULL FROM device_standards WHERE deleted_at IS NULL ORDER BY code,id", func(rows *sql.Rows) error {
			var data []byte
			var locked bool
			if e := rows.Scan(&data, &locked); e != nil {
				return e
			}
			s := new(pb.MetricStandard)
			if e := protojson.Unmarshal(data, s); e != nil {
				return e
			}
			s.Locked = locked
			r.standards[s.StandardId] = s
			return nil
		})
		if e != nil {
			return nil, e
		}
	}
	for _, s := range r.standards {
		items = append(items, s)
	}
	slices.SortFunc(items, func(x, y *pb.MetricStandard) int { return strings.Compare(x.Code, y.Code) })
	return items, nil
}
func minimal(s *pb.MetricStandard) *pb.MetricStandard {
	if s == nil {
		return nil
	}
	t := proto.CloneOf(s)
	t.Description = ""
	t.Locked = false
	t.AllowedActions = nil
	return t
}
func (r *request) getMetricStandard(q *pb.GetMetricStandardRequest) (proto.Message, error) {
	if _, e := r.library(); e != nil {
		return nil, e
	}
	s := r.standards[q.StandardId]
	if s == nil {
		return nil, missing()
	}
	s.AllowedActions = r.plan.AllowedActions
	return &pb.GetMetricStandardResponse{Standard: s}, nil
}
func (r *request) listMetricStandards(q *pb.ListMetricStandardsRequest) (proto.Message, error) {
	ss, e := r.library()
	if e != nil {
		return nil, e
	}
	var items []*pb.MetricStandard
	for _, s := range ss {
		if q.Enabled != nil && s.Enabled != *q.Enabled || q.Quantity != nil && s.Quantity != *q.Quantity || q.Unit != nil && s.Unit != *q.Unit || q.ValueType != nil && s.ValueType != *q.ValueType || !includes(s.Code+" "+s.Name, q.GetKeyword()) {
			continue
		}
		s.AllowedActions = r.plan.AllowedActions
		items = append(items, s)
	}
	return &pb.ListMetricStandardsResponse{Items: page(items, q), Total: int64(len(items)), AllowedActions: r.plan.AllowedActions}, nil
}
func (r *request) choices(word string) ([]*pb.MetricStandard, error) {
	ss, e := r.library()
	if e != nil {
		return nil, e
	}
	var out []*pb.MetricStandard
	for _, s := range ss {
		if s.Enabled && includes(s.Code+" "+s.Name+" "+s.Quantity+" "+s.Unit, word) {
			out = append(out, minimal(s))
		}
	}
	return out, nil
}
func (r *request) listCapabilityStandards(q *pb.ListCapabilityStandardsRequest) (proto.Message, error) {
	if _, e := r.db.CurrentModel(q.ModelId); e != nil {
		if e == sql.ErrNoRows {
			return nil, missing()
		}
		return nil, e
	}
	items, e := r.choices(q.GetKeyword())
	return &pb.ListCapabilityStandardsResponse{Items: page(items, q), Total: int64(len(items))}, e
}
func (r *request) listMetricChoices(q *pb.ListMetricChoicesRequest) (proto.Message, error) {
	x, e := r.device(q.DeviceId)
	if e != nil {
		return nil, e
	}
	if x.Status == "RETIRED" {
		return nil, state()
	}
	out := &pb.ListMetricChoicesResponse{DeviceId: x.ID}
	if q.ChannelId != nil {
		f, e := r.facts(x)
		if e != nil {
			return nil, e
		}
		ch := f.channels[*q.ChannelId]
		if ch == nil {
			return nil, missing()
		}
		if ch.Configuration.GetPurpose() == "SHARED" {
			return nil, state()
		}
		for _, m := range ch.Configuration.Modes {
			if m.Key == ch.Configuration.GetMode() && m.GetComplete() {
				out.Warnings = append(out.Warnings, "当前模式有完整清单，额外输出需按现场差异登记")
			}
		}
	}
	items, e := r.choices(q.GetKeyword())
	out.Items = page(items, q)
	out.Total = int64(len(items))
	return out, e
}
func (r *request) references(id, dimension string, ended bool, p pager) (*pb.StandardReferences, error) {
	if !has(dimension, "", "MODEL", "METRIC") {
		return nil, invalid("dimension")
	}
	out := new(pb.StandardReferences)
	if dimension != "METRIC" && len(r.action(a.ModelRead).Branches) > 0 {
		e := r.each(`SELECT m.id,m.code,m.name,coalesce(m.manufacturer,''),coalesce(m.vendor_model,''),coalesce(m.hardware_version,''),c.revision
 FROM device_capability_refs ref JOIN device_capabilities c USING(model_id,revision) JOIN device_models m ON m.id=c.model_id
 WHERE ref.standard_id=$1 AND c.is_current AND m.deleted_at IS NULL ORDER BY m.code,m.id`, func(rows *sql.Rows) error {
			m := new(pb.ModelSummary)
			var rev int64
			if e := rows.Scan(&m.ModelId, &m.Code, &m.Name, &m.Manufacturer, &m.VendorModel, &m.HardwareVersion, &rev); e != nil {
				return e
			}
			out.Items = append(out.Items, &pb.StandardReference{Model: m, Revision: &rev})
			return nil
		}, id)
		if e != nil {
			return nil, e
		}
		out.ModelCount = ptr(int64(len(out.Items)))
	}
	if dimension != "MODEL" && len(r.action(a.AcquisitionRead).Branches) > 0 {
		pred, args, e := scope.Predicate(r.action(a.AcquisitionRead), "d", 2)
		if e != nil {
			return nil, e
		}
		hist := "FALSE"
		if ended {
			var more []any
			hist, more, e = scope.Predicate(r.action(a.AcquisitionHistory), "d", len(args)+2)
			if e != nil {
				return nil, e
			}
			args = append(args, more...)
		}
		start := len(out.Items)
		seen := map[string]bool{}
		e = r.each(`SELECT d.id,d.device_code,d.name,d.version,d.membership_version,d.catalog_stamp,v.data,m.valid_to
 FROM device_metrics m JOIN device_projection d ON d.id=m.device_id
 JOIN LATERAL (SELECT data FROM device_metric_versions WHERE metric_id=m.id ORDER BY version DESC LIMIT 1) v ON true
 WHERE m.standard_id=$1 AND d.deleted_at IS NULL AND (`+pred+`) AND (m.valid_to IS NULL OR (`+hist+`)) ORDER BY d.device_code,m.id`, func(rows *sql.Rows) error {
			l := new(pb.DeviceLabel)
			var raw []byte
			var end sql.NullTime
			if e := rows.Scan(&l.DeviceId, &l.DeviceCode, &l.Name, &l.Version, &l.MembershipVersion, &l.CatalogStamp, &raw, &end); e != nil {
				return e
			}
			m := new(pb.DeviceMetric)
			if e := protojson.Unmarshal(raw, m); e != nil {
				return e
			}
			if end.Valid {
				m.ValidTo = stamp(end.Time)
			}
			seen[l.DeviceId] = true
			out.Items = append(out.Items, &pb.StandardReference{Device: l, Metric: m})
			return nil
		}, append([]any{id}, args...)...)
		if e != nil {
			return nil, e
		}
		out.DeviceCount = ptr(int64(len(seen)))
		out.MetricCount = ptr(int64(len(out.Items) - start))
	}
	out.Items = page(out.Items, p)
	return out, nil
}
func (r *request) listStandardReferences(q *pb.ListStandardReferencesRequest) (proto.Message, error) {
	if _, e := r.library(); e != nil {
		return nil, e
	}
	if r.standards[q.StandardId] == nil {
		return nil, missing()
	}
	ref, e := r.references(q.StandardId, q.GetDimension(), q.GetIncludeEnded(), q)
	return &pb.ListStandardReferencesResponse{References: ref}, e
}
func mask[T ~int32](fields []T, present ...bool) bool {
	seen := make([]bool, len(present))
	for _, n := range fields {
		if n < 1 || int(n) > len(seen) || seen[n-1] {
			return false
		}
		seen[n-1] = true
	}
	return slices.Equal(present, seen)
}
func standardPatch(x *pb.MetricStandard, b *pb.StandardDraft, fields []pb.StandardField, create bool) error {
	if b == nil || b.ClearUnit != nil && !*b.ClearUnit || b.ClearDescription != nil && !*b.ClearDescription || create && (len(fields) > 0 || b.ClearDescription != nil || b.ClearUnit != nil) || !create && (len(fields) == 0 || !mask(fields, b.Code != nil, b.Name != nil, b.ValueType != nil, len(b.Natures) > 0, b.Quantity != nil, b.Unit != nil || b.GetClearUnit(), b.Description != nil || b.GetClearDescription())) || b.Unit != nil && b.ClearUnit != nil || b.Description != nil && b.ClearDescription != nil {
		return invalid("changedFields")
	}
	if x.Locked && (b.Code != nil || b.ValueType != nil || b.Unit != nil || b.Quantity != nil || b.ClearUnit != nil || len(b.Natures) > 0) {
		return conflict("SEMANTICS_LOCKED", "changedFields")
	}
	if b.Code != nil {
		x.Code = key(*b.Code)
		b.Code = &x.Code
	}
	if b.Name != nil {
		x.Name = strings.TrimSpace(*b.Name)
		b.Name = &x.Name
	}
	if b.ValueType != nil {
		x.ValueType = *b.ValueType
	}
	if b.Quantity != nil {
		x.Quantity = strings.TrimSpace(*b.Quantity)
	}
	if b.Unit != nil || b.GetClearUnit() {
		x.Unit = strings.TrimSpace(b.GetUnit())
	}
	if b.Description != nil || b.GetClearDescription() {
		x.Description = strings.TrimSpace(b.GetDescription())
	}
	if len(b.Natures) > 0 {
		x.Natures = b.Natures
	}
	if !metricKey.MatchString(x.Code) {
		return invalid("draft.code")
	}
	if !single(x.Name, 80, true) {
		return invalid("draft.name")
	}
	if !has(x.ValueType, "INTEGER", "DECIMAL", "BOOLEAN", "TEXT") {
		return invalid("draft.valueType")
	}
	numeric := has(x.ValueType, "INTEGER", "DECIMAL")
	if !single(x.Quantity, 64, numeric) {
		return invalid("draft.quantity")
	}
	if !single(x.Unit, 24, numeric) || !numeric && x.Unit != "" {
		return invalid("draft.unit")
	}
	if !single(x.Description, 500, false) {
		return invalid("draft.description")
	}
	if len(x.Natures) == 0 {
		return invalid("draft.natures")
	}
	for i, v := range x.Natures {
		if !has(v, "RAW", "CONVERTED", "SELF", "DIAGNOSTIC") || slices.Contains(x.Natures[:i], v) {
			return invalid("draft.natures")
		}
	}
	return nil
}
func (c *change) standard(q *pb.PreviewStandardChangeRequest) error {
	if e := c.require(requirement{code: c.plan.PermissionCode}); e != nil {
		return e
	}
	create := q.Action == "CREATE"
	del := q.Action == "DELETE"
	if del != (c.plan.PermissionCode == a.StandardDelete) {
		return denied()
	}
	if create != (q.Target == nil) || !single(q.GetReason(), 256, del || q.Action == "DISABLE") {
		return invalid("target.reason")
	}
	c.kind = "standard"
	c.reason = q.GetReason()
	ss, e := c.library()
	if e != nil {
		return e
	}
	x := new(pb.MetricStandard)
	row := &pb.AcquisitionRow{RowNumber: 1, Action: q.Action, StandardDraft: q.Draft}
	if !create {
		old := c.standards[q.Target.StandardId]
		if old == nil {
			return missing()
		}
		if old.Version != q.Target.ExpectedVersion {
			return changed()
		}
		row.PreviousStandard = old
		x = proto.CloneOf(old)
		row.Standard = x
	}
	if !has(q.Action, "CREATE", "UPDATE") && (q.Draft != nil || len(q.ChangedFields) > 0) {
		return invalid("draft")
	}
	switch q.Action {
	case "CREATE", "UPDATE":
		if e = standardPatch(x, q.Draft, q.ChangedFields, create); e != nil {
			return e
		}
		for _, other := range ss {
			if other.StandardId == x.StandardId {
				continue
			}
			if other.Code == x.Code {
				return conflict("CODE_TAKEN", "draft.code")
			}
			if create && (other.Name == x.Name || x.Quantity != "" && x.Quantity == other.Quantity && x.Unit == other.Unit) {
				c.view.Similar = append(c.view.Similar, other)
			}
		}
		if len(c.view.Similar) > 0 {
			c.warning(row, "已有同名或同量同单位标准，确认另建")
		}
	case "ENABLE", "DISABLE":
		if x.Enabled == (q.Action == "ENABLE") {
			return state()
		}
		x.Enabled = !x.Enabled
		if !x.Enabled {
			c.view.References, e = c.references(x.StandardId, "", false, nil)
			if e != nil {
				return e
			}
			c.warning(row, "停用后不能新增引用，现有配置保留")
		}
	case "DELETE":
		if x.Enabled || x.Locked {
			return conflict("ACQUISITION_IN_USE", "standardId")
		}
	default:
		return invalid("action")
	}
	if proto.Equal(x, row.PreviousStandard) && !del {
		c.add(row, nil)
		return nil
	}
	x.Version++
	c.op.Version = x.Version
	c.op.Target = x.StandardId
	c.add(row, func() error {
		if create {
			x.StandardId = uuid.NewString()
			c.op.Target = x.StandardId
		}
		row.Standard = x
		if create {
			return c.exec(`INSERT INTO device_standards(id,code,name,value_type,quantity,unit,enabled,version,data,created_by,created_at,updated_by,updated_at)
 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$10,$11)`, x.StandardId, x.Code, x.Name, x.ValueType, x.Quantity, x.Unit, x.Enabled, x.Version, wire(x), c.op.Actor, c.now)
		}
		return c.exec(`UPDATE device_standards SET code=$2,name=$3,value_type=$4,quantity=$5,unit=$6,enabled=$7,version=$8,data=$9,updated_by=$10,updated_at=$11,deleted_at=CASE WHEN $12 THEN $11::timestamptz END WHERE id=$1`, x.StandardId, x.Code, x.Name, x.ValueType, x.Quantity, x.Unit, x.Enabled, x.Version, wire(x), c.op.Actor, c.now, del)
	})
	return nil
}
