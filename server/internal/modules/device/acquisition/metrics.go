package acquisition

import (
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"
	pb "stone-links/server/gen/device/v1"
	a "stone-links/server/internal/access"
)

func (c *change) createMetric(f *facts, ch *pb.AcquisitionChannel, b *pb.MetricDraft, at *instant, source *pb.AcquisitionSource, manual bool, exclude map[string]bool, row *pb.AcquisitionRow) (*pb.DeviceMetric, error) {
	if b == nil || b.StandardId == nil || b.ClearLower != nil || b.ClearUpper != nil || b.ClearRemark != nil {
		return nil, invalid("draft")
	}
	s := c.standards[*b.StandardId]
	if s == nil {
		return nil, invalid("standardId")
	}
	if b.MetricKey == nil {
		b.MetricKey = ptr(s.Code)
	} else {
		b.MetricKey = ptr(key(*b.MetricKey))
	}
	if b.Name == nil {
		b.Name = ptr(s.Name)
	}
	if !metricKey.MatchString(b.GetMetricKey()) {
		return nil, invalid("metricKey")
	}
	if !slices.Contains(s.Natures, b.GetNature()) {
		return nil, invalid("nature")
	}
	if !single(b.GetPurpose(), 64, false) {
		return nil, invalid("purpose")
	}
	b.Purpose = nonempty(strings.TrimSpace(b.GetPurpose()))
	if b.Enabled == nil {
		b.Enabled = ptr(false)
	}
	if e := metricValues(s, b); e != nil {
		return nil, e
	}
	if ch != nil {
		if ch.Configuration.GetPurpose() == "SHARED" {
			return nil, state()
		}
		if at.AsTime().Before(ch.ValidFrom.AsTime()) {
			return nil, conflict("INTERVAL_CONFLICT", "validFrom")
		}
		mode := modeOf(ch.Configuration.Modes, ch.Configuration.GetMode())
		if mode.GetComplete() && !outputAllowed(mode, s.StandardId, b.GetNature()) && !manual {
			return nil, conflict("MODE_MISMATCH", "standardId")
		}
	}
	x := &pb.DeviceMetric{DeviceId: f.owner.ID, ChannelId: nonempty(ch.GetChannelId()), Version: 1, ValidFrom: at, Definition: b, Standard: minimal(s), Source: source}
	use := useOf(x.GetChannelId(), s.StandardId, b.GetPurpose())
	for _, m := range f.outputs {
		if ch != nil && ch.ChannelId == "" || m.GetChannelId() != x.GetChannelId() || exclude[m.MetricId] || m.ValidTo != nil && !at.AsTime().Before(m.ValidTo.AsTime()) {
			continue
		}
		if m.Definition.GetMetricKey() != b.GetMetricKey() {
			if use == useOf(m.GetChannelId(), m.Standard.StandardId, m.Definition.GetPurpose()) {
				return nil, invalid("purpose")
			}
			continue
		}
		if m.ValidTo == nil && !at.AsTime().Before(m.ValidFrom.AsTime()) && proto.Equal(m.Definition, b) {
			return nil, nil
		}
		return nil, conflict("INTERVAL_CONFLICT", "metricKey")
	}
	if !s.Enabled {
		return nil, conflict("STANDARD_DISABLED", "standardId")
	}
	diff := comparison(c.capabilities[f.owner.ModelID], ch, x)
	if diff != "" {
		if strings.Contains(diff, "未知") {
			c.warning(row, diff)
		} else if !manual {
			return nil, conflict("MODE_MISMATCH", "standardId")
		} else {
			c.warning(row, "手工登记现场差异："+diff)
		}
		x.Difference = &diff
	}
	c.dependencies = append(c.dependencies, x.Standard)
	return x, nil
}
func metricValues(s *pb.MetricStandard, b *pb.MetricDraft) error {
	if !single(b.GetName(), 100, true) {
		return invalid("name")
	}
	b.Name = ptr(strings.TrimSpace(*b.Name))
	if !single(b.GetRemark(), 500, false) {
		return invalid("remark")
	}
	if has(s.ValueType, "BOOLEAN", "TEXT") && (b.Lower != nil || b.Upper != nil) || !bounds(b.Lower, b.Upper, nil, s.ValueType == "INTEGER") {
		return invalid("lower")
	}
	return nil
}
func metricPatch(x *pb.DeviceMetric, b *pb.MetricDraft, fields []pb.MetricField) error {
	if b == nil || len(fields) == 0 || b.StandardId != nil || b.MetricKey != nil || b.Nature != nil || b.Purpose != nil || b.Enabled != nil {
		return conflict("SEMANTICS_LOCKED", "draft")
	}
	if b.ClearLower != nil && !*b.ClearLower || b.ClearUpper != nil && !*b.ClearUpper || b.ClearRemark != nil && !*b.ClearRemark || !mask(fields, b.Name != nil, b.Lower != nil || b.GetClearLower(), b.Upper != nil || b.GetClearUpper(), b.Remark != nil || b.GetClearRemark()) || b.Lower != nil && b.ClearLower != nil || b.Upper != nil && b.ClearUpper != nil || b.Remark != nil && b.ClearRemark != nil {
		return invalid("changedFields")
	}
	t := x.Definition
	if b.Name != nil {
		t.Name = b.Name
	}
	if b.Lower != nil || b.GetClearLower() {
		t.Lower = b.Lower
	}
	if b.Upper != nil || b.GetClearUpper() {
		t.Upper = b.Upper
	}
	if b.Remark != nil || b.GetClearRemark() {
		t.Remark = b.Remark
	}
	return metricValues(x.Standard, t)
}
func (c *change) storeMetric(m *pb.DeviceMetric) error {
	if m.MetricId == "" {
		m.MetricId = uuid.NewString()
		if e := c.exec(`INSERT INTO device_metrics(id,device_id,channel_id,standard_id,standard_version,metric_key,valid_from) VALUES ($1,$2,$3,$4,$5,$6,$7)`, m.MetricId, m.DeviceId, m.ChannelId, m.Standard.StandardId, m.Standard.Version, m.Definition.GetMetricKey(), m.ValidFrom.AsTime()); e != nil {
			return e
		}
	}
	return c.exec("INSERT INTO device_metric_versions(metric_id,version,valid_from,data) VALUES ($1,$2,$3,$4)", m.MetricId, m.Version, m.ValidFrom.AsTime(), wire(m))
}
func (c *change) closeMetric(m *pb.DeviceMetric, at *instant, end bool) error {
	if e := c.exec("UPDATE device_metric_versions SET valid_to=$2 WHERE metric_id=$1 AND valid_to IS NULL", m.MetricId, at.AsTime()); e != nil {
		return e
	}
	if end {
		return c.exec("UPDATE device_metrics SET valid_to=$2 WHERE id=$1 AND valid_to IS NULL", m.MetricId, at.AsTime())
	}
	return nil
}
func (c *change) changeMetrics(q *pb.PreviewMetricChangeRequest) error {
	f, e := c.start(q.Target, q.Reason, q.ValidFrom)
	if e != nil {
		return e
	}
	if len(q.Rows) < 1 || len(q.Rows) > 400 {
		return invalid("rows")
	}
	if _, e = c.library(); e != nil {
		return e
	}
	seen := map[int32]bool{}
	keys := map[string]bool{}
	uses := map[metricUse]bool{}
	sizes := map[string]int{}
	positions := map[string]bool{}
	for _, m := range f.metrics {
		sizes[m.GetChannelId()]++
	}
	for _, item := range q.Rows {
		if item.RowNumber < 1 || seen[item.RowNumber] {
			return invalid("rowNumber")
		}
		seen[item.RowNumber] = true
		e = c.metricRow(f, item, q.ValidFrom, keys, uses, sizes, positions)
		if e != nil {
			if e = c.block(item.RowNumber, item.Action, e, len(q.Rows) > 1); e != nil {
				return e
			}
		}
	}
	if len(positions) > 100 {
		return invalid("rows")
	}
	return nil
}
func (c *change) metricRow(f *facts, q *pb.MetricChange, at *instant, keys map[string]bool, uses map[metricUse]bool, sizes map[string]int, positions map[string]bool) error {
	var ch *pb.AcquisitionChannel
	var old, next *pb.DeviceMetric
	var e error
	row := &pb.AcquisitionRow{RowNumber: q.RowNumber, Action: q.Action, ValidFrom: at}
	create, end := q.Action == "CREATE", has(q.Action, "END", "REPLACE")
	if create != (q.Metric == nil) || q.Action != "UPDATE" && len(q.ChangedFields) > 0 {
		return invalid("metric")
	}
	if q.Channel != nil {
		ch, e = f.channel(q.Channel)
		if e != nil {
			return e
		}
	}
	if !create {
		old = f.active[q.Metric.MetricId]
		if old == nil {
			return missing()
		}
		if old.Version != q.Metric.ExpectedVersion {
			return changed()
		}
		if ch != nil && ch.ChannelId != old.GetChannelId() {
			return invalid("channel")
		}
		ch = f.channels[old.GetChannelId()]
		if !at.AsTime().After(old.ValidFrom.AsTime()) {
			return conflict("INTERVAL_CONFLICT", "validFrom")
		}
		row.PreviousMetrics = []*pb.DeviceMetric{old}
	}
	id := ch.GetChannelId()
	if id != "" {
		positions[id] = true
	}
	affects := q.Action != "UPDATE" || q.Draft != nil && (q.Draft.Lower != nil || q.Draft.Upper != nil || q.Draft.GetClearLower() || q.Draft.GetClearUpper())
	if e = c.require(c.requirements(f, id, a.MetricManage, false, affects)...); e != nil {
		return e
	}
	if affects && id != "" && !f.afterWiring(id, at.AsTime()) {
		return conflict("INTERVAL_CONFLICT", "validFrom")
	}
	switch q.Action {
	case "CREATE", "REPLACE":
		exclude := map[string]bool{}
		if old != nil {
			exclude[old.MetricId] = true
		}
		next, e = c.createMetric(f, ch, q.Draft, at, &pb.AcquisitionSource{Manual: true}, q.GetManualDifference(), exclude, row)
		if e != nil {
			return e
		}
		if next == nil {
			if old != nil {
				return conflict("INTERVAL_CONFLICT", "metricKey")
			}
			c.add(row, nil)
			return nil
		}
		if old != nil {
			if old.Standard.StandardId == next.Standard.StandardId && old.Definition.GetNature() == next.Definition.GetNature() {
				return state()
			}
			c.warning(row, "替换后将产生新指标 ID")
		}
	case "END":
		if q.Draft != nil {
			return invalid("draft")
		}
	case "UPDATE", "ENABLE", "DISABLE":
		next = proto.CloneOf(old)
		if q.Action == "UPDATE" {
			if e := metricPatch(next, q.Draft, q.ChangedFields); e != nil {
				return e
			}
		} else {
			if q.Draft != nil {
				return invalid("draft")
			}
			next.Definition.Enabled = ptr(q.Action == "ENABLE")
		}
		if proto.Equal(old, next) {
			c.add(row, nil)
			return nil
		}
		next.Version++
		next.ValidFrom = at
	default:
		return invalid("action")
	}
	if old != nil {
		if keys[old.MetricId] {
			return invalid("metricId")
		}
		keys[old.MetricId] = true
	}
	if next != nil {
		k := id + "/" + next.Definition.GetMetricKey()
		if keys[k] {
			return conflict("INTERVAL_CONFLICT", "metricKey")
		}
		keys[k] = true
		if next.MetricId == "" {
			use := useOf(id, next.Standard.StandardId, next.Definition.GetPurpose())
			if uses[use] {
				return invalid("purpose")
			}
			uses[use] = true
			row.MetricDrafts = []*pb.MetricDraft{next.Definition}
		} else {
			row.Metrics = []*pb.DeviceMetric{next}
		}
		row.Changes = append(row.Changes, delta("metric", old.GetDefinition().GetName(), fmt.Sprintf("%s · %s", next.Definition.GetName(), next.Standard.Unit)))
	}
	if create {
		sizes[id]++
	} else if q.Action == "END" {
		sizes[id]--
	}
	if id == "" && sizes[id] > 64 || id != "" && sizes[id] > 32 {
		return conflict("ACQUISITION_LIMIT", "metrics")
	}
	if id == "" {
		c.view.LocalMetrics++
	} else {
		c.view.ChannelMetrics++
	}
	c.add(row, func() error {
		if old != nil {
			if e := c.closeMetric(old, at, end); e != nil {
				return e
			}
			row.PreviousMetrics[0].ValidTo = at
		}
		if next != nil {
			if e := c.storeMetric(next); e != nil {
				return e
			}
			row.Metrics = []*pb.DeviceMetric{next}
		} else {
			row.Metrics = row.PreviousMetrics
		}
		return nil
	})
	return nil
}
