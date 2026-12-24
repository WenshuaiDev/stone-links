package acquisition

import (
	"database/sql"
	"errors"
	"slices"
	"strings"
	"time"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	pb "stone-links/server/gen/device/v1"
	a "stone-links/server/internal/access"
	pg "stone-links/server/internal/modules/device/adapter/postgres"
)

// Load each family of facts once for a set of instruments. History joins are
// performed on the same read snapshot, never by looking up individual rows.
type timeline struct {
	positions []*pb.AcquisitionChannel
	outputs   []*pb.DeviceMetric
	links     []*pb.DeviceConnection
}
type facts struct {
	timeline
	owner             pg.Device
	revision, wiring  int64
	updated           *instant
	list              []*pb.AcquisitionChannel
	channels          map[string]*pb.AcquisitionChannel
	codes             map[string]*pb.AcquisitionChannel
	metrics           []*pb.DeviceMetric
	active            map[string]*pb.DeviceMetric
	connections       map[string]*pb.DeviceConnection
	used, ever        map[string]bool
	reserved          map[string]bool
	physical, logical int
}

func (r *request) versions(ids []string) (timeline, error) {
	var t timeline
	e := r.each(`SELECT v.data,v.valid_to FROM device_channels c JOIN device_channel_versions v ON v.channel_id=c.id
 WHERE c.device_id=ANY($1::uuid[]) ORDER BY c.code,c.id,v.version`, func(rows *sql.Rows) error {
		var data []byte
		var end sql.NullTime
		if e := rows.Scan(&data, &end); e != nil {
			return e
		}
		x := new(pb.AcquisitionChannel)
		if e := protojson.Unmarshal(data, x); e != nil {
			return e
		}
		if end.Valid {
			x.ValidTo = stamp(end.Time)
		}
		t.positions = append(t.positions, x)
		return nil
	}, ids)
	if e != nil {
		return t, e
	}
	e = r.each(`SELECT v.data,v.valid_to FROM device_metrics m JOIN device_metric_versions v ON v.metric_id=m.id
 WHERE m.device_id=ANY($1::uuid[]) ORDER BY m.metric_key,m.id,v.version`, func(rows *sql.Rows) error {
		var data []byte
		var end sql.NullTime
		if e := rows.Scan(&data, &end); e != nil {
			return e
		}
		x := new(pb.DeviceMetric)
		if e := protojson.Unmarshal(data, x); e != nil {
			return e
		}
		if end.Valid {
			x.ValidTo = stamp(end.Time)
		}
		t.outputs = append(t.outputs, x)
		return nil
	}, ids)
	return t, e
}
func (r *request) wiringFor(id string, reverse bool) ([]*pb.DeviceConnection, error) {
	field := "device_id"
	if reverse {
		field = "peer_id"
	}
	var links []*pb.DeviceConnection
	var ids []string
	e := r.each(`SELECT id,device_id,channel_id,peer_id,purpose,version,valid_from,valid_to,data,end_data
 FROM device_connections WHERE `+field+`=$1 ORDER BY valid_from DESC,id DESC`, func(rows *sql.Rows) error {
		var start time.Time
		var end sql.NullTime
		var raw, closeData []byte
		w := &pb.DeviceConnection{Start: new(pb.ConnectionFact)}
		if e := rows.Scan(&w.ConnectionId, &w.DeviceId, &w.ChannelId, &w.PeerId, &w.Purpose, &w.Version, &start, &end, &raw, &closeData); e != nil {
			return e
		}
		w.ValidFrom = stamp(start)
		if e := protojson.Unmarshal(raw, w.Start); e != nil {
			return e
		}
		if end.Valid {
			w.ValidTo = stamp(end.Time)
			w.End = new(pb.ConnectionFact)
			if e := protojson.Unmarshal(closeData, w.End); e != nil {
				return e
			}
		}
		links = append(links, w)
		ids = append(ids, w.PeerId, w.DeviceId)
		return nil
	}, id)
	if e != nil {
		return nil, e
	}
	return links, r.load(ids...)
}
func (r *request) facts(x pg.Device) (*facts, error) {
	t, e := r.versions([]string{x.ID})
	if e != nil {
		return nil, e
	}
	t.links, e = r.wiringFor(x.ID, false)
	if e != nil {
		return nil, e
	}
	if e = r.loadModels(modelIDs(r.devices)...); e != nil {
		return nil, e
	}
	f := &facts{timeline: t, owner: x, channels: map[string]*pb.AcquisitionChannel{}, codes: map[string]*pb.AcquisitionChannel{}, active: map[string]*pb.DeviceMetric{}, connections: map[string]*pb.DeviceConnection{}, used: map[string]bool{}, ever: map[string]bool{}, reserved: map[string]bool{}}
	var at time.Time
	e = r.row("SELECT config_revision,wiring_revision,updated_at FROM device_acquisition_state WHERE device_id=$1", x.ID).Scan(&f.revision, &f.wiring, &at)
	if e != nil && !errors.Is(e, sql.ErrNoRows) {
		return nil, e
	}
	if e == nil {
		f.updated = stamp(at)
	}
	last := func(end *instant) bool { return end == nil || x.RetiredAt != nil && x.RetiredAt.Equal(end.AsTime()) }
	for _, v := range t.positions {
		id := v.ChannelId
		b := v.Configuration
		f.reserved[b.GetCode()] = true
		if b.GetEnabled() {
			f.ever[id] = true
		}
		if !last(v.ValidTo) {
			continue
		}
		f.channels[id] = v
		f.list = append(f.list, v)
		f.codes[b.GetCode()] = v
		if b.GetKind() == "PHYSICAL" {
			f.physical++
		} else {
			f.logical++
			f.used[b.GetParentId()] = true
		}
	}
	for _, v := range t.outputs {
		id := v.GetChannelId()
		f.used[id] = true
		if !last(v.ValidTo) {
			continue
		}
		f.metrics = append(f.metrics, v)
		f.active[v.MetricId] = v
		if ch := f.channels[id]; ch != nil {
			ch.Metrics = append(ch.Metrics, v)
		}
	}
	for _, w := range t.links {
		f.used[w.ChannelId] = true
		if w.ValidTo == nil {
			f.connections[w.ChannelId] = w
		}
	}
	return f, nil
}
func (r *request) visibleTarget(f *facts) *pb.AcquisitionTarget {
	t := &pb.AcquisitionTarget{Device: target(f.owner), ConfigRevision: nonempty(f.revision)}
	if r.allows(a.ConnectionRead, f.owner) {
		t.WiringRevision = nonempty(f.wiring)
	}
	return t
}
func (c *change) start(t *pb.AcquisitionTarget, reason string, at *instant) (*facts, error) {
	if !single(reason, 256, true) {
		return nil, invalid("reason")
	}
	if at == nil && c.plan.PermissionCode != a.ConnectionManage || at != nil && at.AsTime().After(c.now) {
		return nil, invalid("validFrom")
	}
	x, e := c.device(t.GetDevice().GetDeviceId())
	if e != nil {
		return nil, e
	}
	if x.Status == "RETIRED" {
		return nil, state()
	}
	f, e := c.facts(x)
	if e != nil {
		return nil, e
	}
	if !proto.Equal(t, c.visibleTarget(f)) {
		return nil, changed()
	}
	c.kind = "device"
	c.op.Target = x.ID
	c.op.Version = f.revision + 1
	c.reason = strings.TrimSpace(reason)
	if c.plan.PermissionCode == a.ConnectionManage {
		c.op.Version = f.wiring + 1
	}
	// Bind even an undisclosed wiring revision to the server-side preview.
	c.dependencies = append(c.dependencies, c.capabilities[x.ModelID], f.wiring)
	return f, nil
}
func (f *facts) channel(t *pb.ChannelTarget) (*pb.AcquisitionChannel, error) {
	ch := f.channels[t.GetChannelId()]
	if ch == nil {
		return nil, missing()
	}
	if ch.Version != t.ExpectedVersion {
		return nil, changed()
	}
	return ch, nil
}
func (f *facts) affected(id string) []*pb.DeviceConnection {
	var out []*pb.DeviceConnection
	if id != "" {
		for _, w := range f.links {
			if w.ValidTo == nil && (id == w.ChannelId || id == f.channels[w.ChannelId].GetConfiguration().GetParentId()) {
				out = append(out, w)
			}
		}
	}
	return out
}
func (r *request) requirements(f *facts, id, code string, combined, affects bool) []requirement {
	wants := []requirement{{code, f.owner}}
	if combined {
		wants = append(wants, requirement{a.MetricManage, f.owner})
	}
	if links := f.affected(id); affects && len(links) > 0 {
		wants = append(wants, requirement{a.ConnectionManage, f.owner})
		for _, w := range links {
			wants = append(wants, requirement{a.ConnectionManage, r.devices[w.PeerId]})
		}
	}
	return wants
}
func (v timeline) position(id string, at time.Time) *pb.AcquisitionChannel {
	for _, ch := range v.positions {
		if ch.ChannelId == id && inRange(at, ch.ValidFrom, ch.ValidTo) {
			return ch
		}
	}
	return nil
}
func (v timeline) link(id string, at time.Time) (*pb.DeviceConnection, string) {
	state := "未记录"
	for _, w := range v.links {
		if w.ChannelId == id && !at.Before(w.ValidFrom.AsTime()) {
			if inRange(at, w.ValidFrom, w.ValidTo) {
				return w, "已接线"
			}
			state = "未接线"
		}
	}
	return nil, state
}
func (v timeline) selected(channel, key string, at time.Time) (*pb.DeviceMetric, error) {
	var m *pb.DeviceMetric
	for _, x := range v.outputs {
		if x.GetChannelId() == channel && x.Definition.GetMetricKey() == key && inRange(at, x.ValidFrom, x.ValidTo) {
			if m != nil {
				return nil, conflict("INTERVAL_CONFLICT", "metricKey")
			}
			m = x
		}
	}
	return m, nil
}
func (f *facts) afterPosition(id string, at time.Time) bool {
	ch := f.channels[id]
	if ch == nil || at.Before(ch.ValidFrom.AsTime()) {
		return false
	}
	parent := ch.Configuration.GetParentId()
	return parent == "" || f.channels[parent] != nil && !at.Before(f.channels[parent].ValidFrom.AsTime())
}

func (f *facts) afterWiring(channel string, at time.Time) bool {
	if !f.afterPosition(channel, at) {
		return false
	}
	for _, w := range f.links {
		if w.ChannelId == channel && (at.Before(w.ValidFrom.AsTime()) || w.ValidTo != nil && at.Before(w.ValidTo.AsTime())) {
			return false
		}
	}
	return true
}
func (f *facts) lastChange(channel string, at time.Time) bool {
	if !f.afterWiring(channel, at) {
		return false
	}
	for _, m := range f.outputs {
		if channel != "" && m.GetChannelId() == channel && (at.Before(m.ValidFrom.AsTime()) || m.ValidTo != nil && at.Before(m.ValidTo.AsTime())) {
			return false
		}
	}
	return true
}

// A shared bus change also affects every logical position on it.
func (f *facts) afterDependencies(ch *pb.AcquisitionChannel, at time.Time) bool {
	if !f.lastChange(ch.ChannelId, at) {
		return false
	}
	if ch.Configuration.GetPurpose() == "SHARED" {
		for _, child := range f.list {
			if child.Configuration.GetParentId() == ch.ChannelId && !f.lastChange(child.ChannelId, at) {
				return false
			}
		}
	}
	return true
}
func needsWire(ch *pb.AcquisitionChannel) bool {
	return has(ch.GetConfiguration().GetPurpose(), "EXTERNAL", "BUILTIN")
}
func (r *request) canSee(w *pb.DeviceConnection, historical bool) bool {
	for _, id := range []string{w.DeviceId, w.PeerId} {
		x := r.devices[id]
		if !r.allows(a.ConnectionRead, x) || historical && !r.allows(a.AcquisitionHistory, x) {
			return false
		}
	}
	return true
}
func (r *request) visibleLink(f *facts, ch *pb.AcquisitionChannel, at time.Time, historical bool) (*pb.DeviceConnection, string) {
	if !needsWire(ch) {
		return nil, "不适用"
	}
	w, state := f.link(ch.ChannelId, at)
	if !r.allows(a.ConnectionRead, f.owner) || w != nil && !r.canSee(w, historical) {
		return nil, "关联详情受限"
	}
	if w != nil {
		return r.connectionView(w, w.PeerId, historical), state
	}
	return nil, state
}
func (r *request) actions(x pg.Device, codes ...string) []string {
	return slices.DeleteFunc(codes, func(code string) bool {
		return !r.allows(code, x) || x.Status == "RETIRED" && has(code, a.ChannelManage, a.MetricManage, a.ConnectionManage)
	})
}
