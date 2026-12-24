package acquisition

import (
	"slices"
	"time"

	"google.golang.org/protobuf/proto"
	pb "stone-links/server/gen/device/v1"
	a "stone-links/server/internal/access"
	pg "stone-links/server/internal/modules/device/adapter/postgres"
)

func (r *request) current(id string) (*facts, error) {
	x, e := r.device(id)
	if e != nil {
		return nil, e
	}
	return r.facts(x)
}
func (r *request) assessment(f *facts, selected string) (*pb.AcquisitionSummary, []*pb.AcquisitionIssue) {
	x := f.owner
	cap := r.capabilities[x.ModelID]
	if x.RetiredAt != nil {
		cap = nil
	}
	s := &pb.AcquisitionSummary{Target: r.visibleTarget(f), PhysicalCount: int32(f.physical), LogicalCount: int32(f.logical), UpdatedAt: f.updated, AllowedActions: r.actions(x, a.AcquisitionRead, a.ChannelManage, a.MetricManage, a.ConnectionRead, a.ConnectionManage, a.AcquisitionHistory)}
	if r.allows(a.ConnectionRead, x) {
		s.VisibleConnections = ptr(int32(0))
	} else {
		// The aggregate timestamp changes on wiring-only operations as well.
		s.UpdatedAt = nil
	}
	var problems []*pb.AcquisitionIssue
	partial, review, anyOn := false, false, false
	for _, ch := range f.list {
		if selected != "" && ch.ChannelId != selected {
			continue
		}
		cfg := ch.Configuration
		ch.AllowedActions = r.actions(x, a.ChannelManage, a.MetricManage, a.AcquisitionHistory)
		ch.AllowedActions = r.stateActions(f, ch.ChannelId, ch.AllowedActions)
		if cfg.GetPurpose() == "SHARED" {
			ch.AllowedActions = slices.DeleteFunc(ch.AllowedActions, func(v string) bool { return v == a.MetricManage })
		}
		ch.Connection, ch.ConnectionState = r.visibleLink(f, ch, r.now, false)
		if ch.Connection != nil {
			*s.VisibleConnections++
			if len(ch.Connection.AllowedActions) > 0 {
				ch.AllowedActions = append(ch.AllowedActions, a.ConnectionManage)
			}
		} else if ch.ConnectionState != "关联详情受限" && needsWire(ch) && r.allows(a.ConnectionManage, x) {
			ch.AllowedActions = append(ch.AllowedActions, a.ConnectionManage)
		}
		if ch.ConnectionState == "关联详情受限" {
			s.Restricted = true
		}
		report := func(code, msg, severity, action string) {
			issue := &pb.AcquisitionIssue{ChannelId: &ch.ChannelId, Code: code, Message: msg, Severity: severity}
			if slices.Contains(ch.AllowedActions, action) && x.RetiredAt == nil {
				issue.Action = &action
			}
			ch.Issues = append(ch.Issues, msg)
			problems = append(problems, issue)
			review = review || severity == "REVIEW"
			partial = partial || severity == "MISSING"
		}
		ch.Difference = nonempty(comparison(cap, ch, nil))
		if !cfg.GetEnabled() {
			continue
		}
		s.EnabledCount++
		if cfg.GetPurpose() == "SHARED" {
			continue
		}
		anyOn = true
		if cfg.ParentId != nil && !f.channels[*cfg.ParentId].GetConfiguration().GetEnabled() {
			report("PARENT_DISABLED", "共享接口已停用", "INFO", a.ChannelManage)
		}
		if ch.Difference != nil {
			report("CAPABILITY", *ch.Difference, "REVIEW", a.ChannelManage)
		}
		if !slices.ContainsFunc(ch.Metrics, func(m *pb.DeviceMetric) bool { return m.Definition.GetEnabled() }) {
			report("NO_METRIC", "缺少启用指标", "MISSING", a.MetricManage)
		}
		if ch.ConnectionState == "关联详情受限" {
			report("RESTRICTED", "接线未核验", "INFO", "")
		} else if needsWire(ch) {
			if ch.Connection == nil {
				report("NO_CONNECTION", "缺少接线", "MISSING", a.ConnectionManage)
			} else {
				y := r.devices[ch.Connection.PeerId]
				if match := r.matching(ch, y); match != "" {
					report("MATCH", match, "REVIEW", a.ConnectionManage)
				}
				if y.Status != "ENABLED" {
					report("PEER_DISABLED", "对端未启用", "INFO", "")
				}
			}
		}
	}
	for _, m := range f.metrics {
		if selected != "" && m.GetChannelId() != selected {
			continue
		}
		if m.ChannelId == nil {
			s.LocalMetrics++
			anyOn = anyOn || m.Definition.GetEnabled()
		} else {
			s.ChannelMetrics++
		}
		m.AllowedActions = r.stateActions(f, m.GetChannelId(), r.actions(x, a.MetricManage, a.AcquisitionHistory))
		ch := f.channels[m.GetChannelId()]
		m.Difference = nonempty(comparison(cap, ch, m))
		if m.Difference != nil && m.Definition.GetEnabled() && (ch == nil || ch.Configuration.GetEnabled()) {
			review = true
			item := &pb.AcquisitionIssue{ChannelId: m.ChannelId, MetricId: &m.MetricId, Code: "OUTPUT", Severity: "REVIEW", Message: *m.Difference}
			if slices.Contains(m.AllowedActions, a.MetricManage) {
				item.Action = ptr(a.MetricManage)
			}
			problems = append(problems, item)
			if ch != nil {
				ch.Issues = append(ch.Issues, *m.Difference)
			}
		}
	}
	s.TotalMetrics = s.LocalMetrics + s.ChannelMetrics
	if x.Status != "ENABLED" && anyOn {
		problems = append(problems, &pb.AcquisitionIssue{Code: "DEVICE_DISABLED", Severity: "INFO", Message: "采集设备未启用"})
	}
	switch {
	case review:
		s.State = "需要核对"
	case partial:
		s.State = "部分配置"
	case !anyOn && len(f.list)+len(f.metrics) == 0:
		s.State = "未配置"
	case !anyOn:
		s.State = "暂无启用项"
	case s.Restricted:
		s.State = "接线未核验"
	default:
		s.State = "配置完整"
	}
	return s, problems
}
func (r *request) getAcquisitionSummary(q *pb.GetAcquisitionSummaryRequest) (proto.Message, error) {
	f, e := r.current(q.DeviceId)
	if e != nil {
		return nil, e
	}
	s, _ := r.assessment(f, "")
	return &pb.GetAcquisitionSummaryResponse{Summary: s}, nil
}
func (r *request) checkAcquisition(q *pb.CheckAcquisitionRequest) (proto.Message, error) {
	f, e := r.current(q.DeviceId)
	if e != nil {
		return nil, e
	}
	if q.ChannelId != nil && f.channels[*q.ChannelId] == nil {
		return nil, missing()
	}
	s, items := r.assessment(f, q.GetChannelId())
	items = slices.DeleteFunc(items, func(i *pb.AcquisitionIssue) bool { return q.Severity != nil && i.Severity != *q.Severity })
	return &pb.CheckAcquisitionResponse{DeviceId: q.DeviceId, Items: page(items, q), State: s.State, Restricted: s.Restricted, Total: int64(len(items))}, nil
}
func (r *request) listAcquisitionChannels(q *pb.ListAcquisitionChannelsRequest) (proto.Message, error) {
	f, e := r.current(q.DeviceId)
	if e != nil {
		return nil, e
	}
	r.assessment(f, "")
	if q.ChannelId != nil && f.channels[*q.ChannelId] == nil {
		return nil, missing()
	}
	var items []*pb.AcquisitionChannel
	for _, ch := range f.list {
		b := ch.Configuration
		if q.ChannelId != nil && ch.ChannelId != *q.ChannelId || !includes(b.GetCode()+" "+b.GetName(), q.GetKeyword()) || q.Mode != nil && b.GetMode() != *q.Mode || q.Enabled != nil && b.GetEnabled() != *q.Enabled || q.PeerId != nil && ch.Connection.GetPeerId() != *q.PeerId {
			continue
		}
		if q.MetricKey != nil && !slices.ContainsFunc(ch.Metrics, func(m *pb.DeviceMetric) bool { return m.Definition.GetMetricKey() == *q.MetricKey }) {
			continue
		}
		if q.State != nil {
			s, _ := r.assessmentForChannel(f, ch)
			if *q.State != s && *q.State != ch.ConnectionState {
				continue
			}
		}
		items = append(items, ch)
	}
	return &pb.ListAcquisitionChannelsResponse{DeviceId: q.DeviceId, Items: page(items, q), Total: int64(len(items))}, nil
}
func (r *request) assessmentForChannel(f *facts, ch *pb.AcquisitionChannel) (string, bool) {
	if !ch.Configuration.GetEnabled() {
		return "暂无启用项", false
	}
	if ch.Difference != nil || slices.ContainsFunc(ch.Metrics, func(m *pb.DeviceMetric) bool { return m.Definition.GetEnabled() && m.Difference != nil }) || ch.Connection != nil && r.matching(ch, r.devices[ch.Connection.PeerId]) != "" {
		return "需要核对", false
	}
	if ch.ConnectionState == "关联详情受限" {
		return "接线未核验", false
	}
	if ch.Configuration.GetPurpose() != "SHARED" && (!slices.ContainsFunc(ch.Metrics, func(m *pb.DeviceMetric) bool { return m.Definition.GetEnabled() }) || needsWire(ch) && ch.Connection == nil) {
		return "部分配置", false
	}
	return "配置完整", true
}
func (r *request) listDeviceMetrics(q *pb.ListDeviceMetricsRequest) (proto.Message, error) {
	f, e := r.current(q.DeviceId)
	if e != nil {
		return nil, e
	}
	if q.GetLocal() && q.ChannelId != nil || q.At != nil && q.At.AsTime().After(r.now) {
		return nil, invalid("channelId")
	}
	if (q.GetIncludeEnded() || q.At != nil) && !r.allows(a.AcquisitionHistory, f.owner) {
		if q.MetricId != nil {
			return nil, missing()
		}
		return nil, denied()
	}
	var items []*pb.DeviceMetric
	last := map[string]*pb.DeviceMetric{}
	for _, m := range f.outputs {
		last[m.MetricId] = m
	}
	for _, m := range f.outputs {
		if q.At != nil {
			if !inRange(q.At.AsTime(), m.ValidFrom, m.ValidTo) {
				continue
			}
		} else if last[m.MetricId] != m || !q.GetIncludeEnded() && f.active[m.MetricId] == nil {
			continue
		}
		if q.GetLocal() && m.ChannelId != nil || q.ChannelId != nil && m.GetChannelId() != *q.ChannelId || q.MetricId != nil && m.MetricId != *q.MetricId || q.StandardId != nil && m.Standard.StandardId != *q.StandardId || q.Enabled != nil && m.Definition.GetEnabled() != *q.Enabled || !includes(m.Definition.GetName()+" "+m.Definition.GetMetricKey(), q.GetKeyword()) {
			continue
		}
		if q.At == nil && m.ValidTo == nil {
			m.AllowedActions = r.stateActions(f, m.GetChannelId(), r.actions(f.owner, a.MetricManage, a.AcquisitionHistory))
			m.Difference = nonempty(comparison(r.capabilities[f.owner.ModelID], f.channels[m.GetChannelId()], m))
		}
		items = append(items, m)
	}
	if q.MetricId != nil && len(items) == 0 {
		return nil, missing()
	}
	return &pb.ListDeviceMetricsResponse{DeviceId: q.DeviceId, Items: page(items, q), Total: int64(len(items))}, nil
}
func (r *request) stateAt(x pg.Device, t time.Time, history bool) (string, error) {
	if !history {
		return x.Status, nil
	}
	if t.Before(x.CreatedAt) {
		return "管理状态未知", nil
	}
	var s string
	e := r.row(`SELECT coalesce((SELECT CASE event_type WHEN 'DISABLE' THEN 'DISABLED' WHEN 'RETIRE' THEN 'RETIRED' ELSE 'ENABLED' END
 FROM device_events WHERE device_id=$1 AND occurred_at<=$2 AND event_type IN ('FIRST_ENABLE','RE_ENABLE','DISABLE','RETIRE') ORDER BY occurred_at DESC,seq DESC LIMIT 1),'PENDING')`, x.ID, t).Scan(&s)
	return s, e
}
func (r *request) resolve(id, channel, k string, local bool, at *instant) (*pb.MetricResolution, error) {
	if (channel != "") == local || !metricKey.MatchString(key(k)) {
		return nil, invalid("metricKey")
	}
	history := at != nil
	if !history {
		at = stamp(r.now)
	} else if at.AsTime().After(r.now) {
		return nil, invalid("at")
	}
	f, e := r.current(id)
	if e != nil {
		return nil, e
	}
	t := at.AsTime()
	ch := f.position(channel, t)
	x := &pb.MetricResolution{At: at, DeviceId: id, MetricState: "无匹配指标", ConnectionState: "不适用"}
	x.DeviceState, e = r.stateAt(f.owner, t, history)
	if e != nil {
		return nil, e
	}
	if ch != nil {
		x.Channel = proto.CloneOf(ch)
		x.Channel.Metrics = nil
	}
	x.Metric, e = f.selected(channel, key(k), t)
	if e != nil {
		return nil, e
	}
	if x.Metric == nil {
		x.Connection, x.ConnectionState = r.visibleLink(f, ch, t, history)
		return x, nil
	}
	if channel != "" && ch == nil {
		return nil, conflict("INTERVAL_CONFLICT", "channelId")
	}
	x.MetricState = "已匹配"
	if !x.Metric.Definition.GetEnabled() {
		x.MetricState = "已停用"
		x.Reasons = append(x.Reasons, "指标停用")
	}
	if x.DeviceState != "ENABLED" {
		x.Reasons = append(x.Reasons, "采集设备 "+x.DeviceState)
	}
	if ch != nil {
		if !ch.Configuration.GetEnabled() {
			x.Reasons = append(x.Reasons, "位置停用")
		}
		if ch.Configuration.ParentId != nil && !f.position(*ch.Configuration.ParentId, t).GetConfiguration().GetEnabled() {
			x.Reasons = append(x.Reasons, "父位置停用")
		}
	}
	if !history {
		if diff := comparison(r.capabilities[f.owner.ModelID], ch, x.Metric); diff != "" {
			x.Reasons = append(x.Reasons, diff)
		}
	}
	x.Connection, x.ConnectionState = r.visibleLink(f, ch, t, history)
	if x.ConnectionState == "关联详情受限" {
		x.Reasons = append(x.Reasons, "接线未核验")
		return x, nil
	}
	if needsWire(ch) {
		if x.Connection == nil {
			x.Reasons = append(x.Reasons, x.ConnectionState)
		} else {
			peer := r.devices[x.Connection.PeerId]
			x.PeerState, e = r.stateAt(peer, t, history)
			if e != nil {
				return nil, e
			}
			if x.PeerState != "ENABLED" {
				x.Reasons = append(x.Reasons, "对端 "+x.PeerState)
			}
			if !history {
				if match := r.matching(ch, peer); match != "" {
					x.Reasons = append(x.Reasons, match)
				}
			}
		}
	}
	x.Ready = ptr(len(x.Reasons) == 0)
	return x, nil
}
func (r *request) resolveCurrentMetric(q *pb.ResolveCurrentMetricRequest) (proto.Message, error) {
	z, e := r.resolve(q.DeviceId, q.GetChannelId(), q.MetricKey, q.GetLocal(), nil)
	return &pb.ResolveCurrentMetricResponse{Resolution: z}, e
}
func (r *request) resolveHistoricalMetric(q *pb.ResolveHistoricalMetricRequest) (proto.Message, error) {
	if q.At == nil {
		return nil, invalid("at")
	}
	z, e := r.resolve(q.DeviceId, q.GetChannelId(), q.MetricKey, q.GetLocal(), q.At)
	if e == nil && z.Connection != nil {
		e = r.redactReasons([]*pb.DeviceConnection{z.Connection}, nil)
	}
	return &pb.ResolveHistoricalMetricResponse{Resolution: z}, e
}

func (r *request) stateActions(f *facts, id string, codes []string) []string {
	// An opaque connection must not cause the row to disclose occupancy.
	opaque := id != "" && !r.allows(a.ConnectionRead, f.owner)
	for _, link := range f.affected(id) {
		if !r.canSee(link, false) {
			opaque = true
		}
	}
	for _, action := range []struct{ code, token string }{{a.ChannelManage, "CHANNEL_STATE"}, {a.MetricManage, "METRIC_STATE"}} {
		if slices.Contains(codes, action.code) && (opaque || len(r.alternatives(r.requirements(f, id, action.code, false, true)...)) > 0) {
			codes = append(codes, action.token)
		}
	}
	return codes
}
