package acquisition

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"
	pb "stone-links/server/gen/device/v1"
	a "stone-links/server/internal/access"
	pg "stone-links/server/internal/modules/device/adapter/postgres"
	in "stone-links/server/internal/modules/identity/port/inbound"
)

func (r *request) matching(ch *pb.AcquisitionChannel, peer pg.Device) string {
	mode := modeOf(ch.Configuration.Modes, ch.Configuration.GetMode())
	measurements := r.capabilities[peer.ModelID].GetDraft().GetMeasurements()
	if len(measurements) == 0 || mode == nil || ch.Difference != nil {
		return "能力未核实"
	}
	unknown := false
	for _, m := range measurements {
		if len(m.Modes) > 0 && !slices.Contains(m.Modes, mode.Key) {
			continue
		}
		if mode.GetSignal() != "" && !has(mode.GetSignal(), m.Signal, m.GetAuxiliarySignal()) {
			continue
		}
		if len(m.Modes) > 0 || mode.GetSignal() != "" {
			return ""
		}
		unknown = true
	}
	if unknown {
		return "能力未核实"
	}
	return "模式不符"
}
func (r *request) connectionView(w *pb.DeviceConnection, peer string, history bool) *pb.DeviceConnection {
	x := proto.CloneOf(w)
	if !history {
		x.Start.Actor = nil
		x.Start.Reason = ""
		x.End = nil
		x.ValidTo = nil
		x.Version = 1
		st := status(r.devices[peer].Status)
		x.PeerStatus = &st
	}
	if w.ValidTo == nil && len(r.alternatives(requirement{a.ConnectionManage, r.devices[x.DeviceId]}, requirement{a.ConnectionManage, r.devices[x.PeerId]})) > 0 {
		x.AllowedActions = []string{a.ConnectionManage}
	}
	return x
}
func (r *request) listConnectionChoices(q *pb.ListConnectionChoicesRequest) (proto.Message, error) {
	x, e := r.device(q.DeviceId)
	if e != nil {
		return nil, e
	}
	f, e := r.facts(x)
	if e != nil {
		return nil, e
	}
	ch, e := f.channel(q.Channel)
	if e != nil {
		return nil, e
	}
	if !needsWire(ch) || x.Status == "RETIRED" {
		return nil, state()
	}
	old := f.connections[ch.ChannelId]
	needs := []requirement{{a.ConnectionManage, x}}
	if !has(q.Intent, "CONNECT", "REPLACE") || (q.Intent == "REPLACE") != (q.ConnectionId != nil) {
		return nil, invalid("intent")
	}
	if old != nil && !r.canSee(old, false) {
		return nil, missing()
	}
	if q.Intent == "REPLACE" {
		if old == nil || old.ConnectionId != q.GetConnectionId() {
			return nil, changed()
		}
		needs = append(needs, requirement{a.ConnectionManage, r.devices[old.PeerId]})
	} else if old != nil {
		return nil, conflict("CONNECTION_OCCUPIED", "channel")
	}
	var query pg.Query
	if e = query.Scope(r.plan, "d"); e != nil {
		return nil, e
	}
	query.And("d.status<>'RETIRED' AND d.id<>" + query.Arg(x.ID))
	if q.Keyword != nil {
		query.And("strpos(lower(d.device_code||' '||d.name),lower(" + query.Arg(*q.Keyword) + "))>0")
	}
	if q.TypeId != nil {
		query.Types([]string{*q.TypeId}, true)
	}
	if !query.Sort("deviceCode", false) {
		return nil, state()
	}
	candidates, e := r.db.Devices(query, 2147483647, 0)
	if e != nil {
		return nil, e
	}
	var items []*pb.ConnectionChoice
	for _, y := range candidates {
		if old.GetPeerId() == y.ID || len(r.alternatives(append(needs, requirement{a.ConnectionManage, y})...)) == 0 {
			continue
		}
		item := &pb.ConnectionChoice{Device: label(y), Status: status(y.Status)}
		if y.ModelID != "" {
			item.Model = &pb.ModelSummary{ModelId: y.ModelID, Code: y.ModelCode, Name: y.ModelName}
		}
		for _, link := range f.links {
			if link.ValidTo == nil && link.PeerId == y.ID && r.allows(a.ConnectionRead, y) {
				item.Usages = append(item.Usages, link.Start.ChannelCode+" · "+link.Purpose)
			}
		}
		items = append(items, item)
	}
	return &pb.ListConnectionChoicesResponse{DeviceId: x.ID, Items: page(items, q), Total: int64(len(items))}, nil
}
func (c *change) wireDevices(q *pb.PreviewConnectionChangeRequest) error {
	f, e := c.start(q.Target, q.Reason, nil)
	if e != nil {
		return e
	}
	if !has(q.Action, "CONNECT", "DISCONNECT", "REPLACE") || len(q.Rows) == 0 || len(q.Rows) > 100 || len(q.Rows) > 1 && q.Action != "CONNECT" {
		return invalid("rows")
	}
	var codes, ids []string
	seen := map[int32]bool{}
	for _, v := range q.Rows {
		if v.RowNumber < 1 || seen[v.RowNumber] {
			return invalid("rowNumber")
		}
		seen[v.RowNumber] = true
		if v.PeerCode != nil {
			codes = append(codes, strings.ToUpper(strings.TrimSpace(*v.PeerCode)))
		}
		if v.Peer != nil {
			ids = append(ids, v.Peer.DeviceId)
		}
	}
	var query pg.Query
	if e = query.Scope(c.plan, "d"); e != nil {
		return e
	}
	query.And("d.id=ANY(" + query.Arg(ids) + "::uuid[]) OR d.device_code=ANY(" + query.Arg(codes) + "::text[])")
	if e = c.fetch(query); e != nil {
		return e
	}
	byCode := map[string]pg.Device{}
	for _, x := range c.devices {
		if c.allows(a.ConnectionManage, x) {
			byCode[x.Code] = x
		}
	}
	if e = c.loadModels(modelIDs(c.devices)...); e != nil {
		return e
	}
	channels := map[string]bool{}
	purposes := map[string][]string{}
	c.op.Version = f.wiring + 1
	for _, v := range q.Rows {
		e = c.linkRow(q.Action, f, v, byCode, channels, purposes)
		if e != nil {
			if len(q.Rows) > 1 && has(e.Error(), "FORBIDDEN", "TARGET_NOT_FOUND") {
				e = invalid("peerCode")
			}
			if e = c.block(v.RowNumber, q.Action, e, len(q.Rows) > 1); e != nil {
				return e
			}
		}
	}
	return nil
}
func (c *change) linkRow(action string, f *facts, v *pb.ConnectionChange, byCode map[string]pg.Device, seen map[string]bool, purposes map[string][]string) error {
	at := v.ValidFrom
	if at == nil || at.AsTime().After(c.now) {
		return invalid("validFrom")
	}
	if (v.Channel == nil) == (v.ChannelCode == nil) {
		return invalid("channel")
	}
	ch := f.codes[strings.ToUpper(strings.TrimSpace(v.GetChannelCode()))]
	if v.Channel != nil {
		var e error
		ch, e = f.channel(v.Channel)
		if e != nil {
			return e
		}
	}
	if ch == nil || seen[ch.ChannelId] || !needsWire(ch) {
		return invalid("channelCode")
	}
	seen[ch.ChannelId] = true
	id := ch.ChannelId
	old := f.connections[id]
	row := &pb.AcquisitionRow{RowNumber: v.RowNumber, ValidFrom: at, Action: action, ChannelCode: ch.Configuration.Code, Purpose: v.Purpose}
	needs := []requirement{{a.ConnectionManage, f.owner}}
	if old != nil && !c.canSee(old, false) {
		return missing()
	}
	if action != "CONNECT" {
		if old == nil || old.ConnectionId != v.GetConnectionId() || old.Version != v.GetExpectedVersion() {
			return changed()
		}
		if !at.AsTime().After(old.ValidFrom.AsTime()) {
			return conflict("INTERVAL_CONFLICT", "validFrom")
		}
		needs = append(needs, requirement{a.ConnectionManage, c.devices[old.PeerId]})
		row.PreviousConnection = c.connectionView(old, old.PeerId, false)
	} else if v.ConnectionId != nil || v.ExpectedVersion != nil {
		return invalid("connectionId")
	}
	var y pg.Device
	if action != "DISCONNECT" {
		if (v.Peer == nil) == (v.PeerCode == nil) || !single(v.GetPurpose(), 64, true) {
			return invalid("peer")
		}
		v.Purpose = ptr(strings.TrimSpace(*v.Purpose))
		row.Purpose = v.Purpose
		y = byCode[strings.ToUpper(strings.TrimSpace(v.GetPeerCode()))]
		if v.Peer != nil {
			y = c.devices[v.Peer.DeviceId]
		}
		if y.ID == "" || !c.allows(a.ConnectionManage, y) {
			return missing()
		}
		if y.Status == "RETIRED" || y.ID == f.owner.ID {
			return state()
		}
		if v.Peer != nil && !proto.Equal(v.Peer, target(y)) {
			return changed()
		}
		needs = append(needs, requirement{a.ConnectionManage, y})
		row.Peer = label(y)
	} else if v.Peer != nil || v.PeerCode != nil || v.Purpose != nil {
		return invalid("peer")
	}
	if e := c.require(needs...); e != nil {
		return e
	}
	if old != nil {
		if action == "CONNECT" {
			if y.ID == old.PeerId && v.GetPurpose() == old.Purpose && proto.Equal(at, old.ValidFrom) {
				row.Connection = c.connectionView(old, old.PeerId, false)
				c.add(row, nil)
				return nil
			}
			return conflict("CONNECTION_OCCUPIED", "channel")
		}
		if old.PeerId == y.ID {
			return invalid("peer")
		}
	}
	if !f.lastChange(id, at.AsTime()) {
		return conflict("INTERVAL_CONFLICT", "validFrom")
	}
	if y.ID != "" {
		c.dependencies = append(c.dependencies, c.capabilities[y.ModelID])
		switch match := c.matching(ch, y); match {
		case "模式不符":
			return conflict("MODE_MISMATCH", "peer")
		case "能力未核实":
			c.warning(row, "对端能力未知或现场有差异，请核对接线")
		}
		for _, w := range f.links {
			if w.PeerId != y.ID || w.ValidTo != nil && !w.ValidTo.AsTime().After(at.AsTime()) {
				continue
			}
			if w.Purpose == v.GetPurpose() {
				return conflict("CONNECTION_OCCUPIED", "purpose")
			}
			c.warning(row, "同一实物接入多个位置，请确认用途")
		}
		if slices.Contains(purposes[y.ID], v.GetPurpose()) {
			return conflict("CONNECTION_OCCUPIED", "purpose")
		}
		if len(purposes[y.ID]) > 0 {
			c.warning(row, "同一实物接入多个位置，请确认用途")
		}
		purposes[y.ID] = append(purposes[y.ID], v.GetPurpose())
	}
	c.view.Channels++
	c.add(row, func() error {
		actor, _ := in.BrowserSession(c.ctx)
		fact := func(peer pg.Device) *pb.ConnectionFact {
			return &pb.ConnectionFact{Actor: &pb.Actor{Id: c.op.Actor, DisplayName: actor.User.DisplayName}, RequestId: c.op.Request, OperationId: c.op.ID, RecordedAt: stamp(c.now), Reason: c.reason, Device: label(f.owner), Peer: label(peer), ChannelCode: ch.Configuration.GetCode()}
		}
		if old != nil {
			old.End = fact(c.devices[old.PeerId])
			old.ValidTo = at
			old.Version++
			if e := c.exec("UPDATE device_connections SET valid_to=$2,version=version+1,end_data=$3 WHERE id=$1 AND valid_to IS NULL", old.ConnectionId, at.AsTime(), wire(old.End)); e != nil {
				return e
			}
			row.PreviousConnection = old
		}
		if y.ID == "" {
			return nil
		}
		w := &pb.DeviceConnection{ConnectionId: uuid.NewString(), DeviceId: f.owner.ID, ChannelId: id, PeerId: y.ID, Purpose: v.GetPurpose(), ValidFrom: at, Version: 1, Start: fact(y)}
		row.Connection = w
		return c.exec(`INSERT INTO device_connections(id,device_id,channel_id,peer_id,purpose,version,valid_from,data) VALUES ($1,$2,$3,$4,$5,1,$6,$7)`, w.ConnectionId, w.DeviceId, w.ChannelId, w.PeerId, w.Purpose, at.AsTime(), wire(w.Start))
	})
	return nil
}

// Cut an authorized connection at every intersecting configuration boundary.
// No metric can fill an unrecorded interval.
func (t timeline) segments(w *pb.DeviceConnection, from, to *instant, now time.Time, history bool) []*pb.ConnectionSegment {
	start, end := w.ValidFrom, w.ValidTo
	if from != nil && from.AsTime().After(start.AsTime()) {
		start = from
	}
	if to != nil && (end == nil || to.AsTime().Before(end.AsTime())) {
		end = to
	}
	moments := []time.Time{start.AsTime()}
	add := func(v *instant) {
		if v != nil && inRange(v.AsTime(), start, end) {
			moments = append(moments, v.AsTime())
		}
	}
	// The parent identity is immutable. A shared bus can be paused
	// independently of its logical positions while they remain connected.
	parent := ""
	for _, ch := range t.positions {
		if ch.ChannelId == w.ChannelId {
			parent = ch.Configuration.GetParentId()
			break
		}
	}
	for _, ch := range t.positions {
		if ch.ChannelId == w.ChannelId || parent != "" && ch.ChannelId == parent {
			add(ch.ValidFrom)
			add(ch.ValidTo)
		}
	}
	for _, m := range t.outputs {
		if m.GetChannelId() == w.ChannelId {
			add(m.ValidFrom)
			add(m.ValidTo)
		}
	}
	slices.SortFunc(moments, time.Time.Compare)
	moments = slices.Compact(moments)
	if !history {
		moments = []time.Time{now}
	}
	var out []*pb.ConnectionSegment
	for i, at := range moments {
		ch := t.position(w.ChannelId, at)
		if ch == nil {
			continue
		}
		seg := &pb.ConnectionSegment{ValidFrom: stamp(at), ValidTo: end, ChannelName: ch.Configuration.GetName(), Mode: ch.Configuration.GetMode(), Enabled: ch.Configuration.GetEnabled()}
		if parent != "" && !t.position(parent, at).GetConfiguration().GetEnabled() {
			seg.Enabled = false
		}
		if !history {
			seg.ValidFrom = start
		}
		if i+1 < len(moments) {
			seg.ValidTo = stamp(moments[i+1])
		}
		for _, m := range t.outputs {
			if m.GetChannelId() == w.ChannelId && inRange(at, m.ValidFrom, m.ValidTo) {
				seg.Metrics = append(seg.Metrics, m)
			}
		}
		out = append(out, seg)
	}
	return out
}
func (r *request) listDeviceConnections(q *pb.ListDeviceConnectionsRequest) (proto.Message, error) {
	x, e := r.device(q.DeviceId)
	if e != nil {
		return nil, e
	}
	history := q.GetHistory()
	reverse := q.GetDirection() == "IN"
	if !has(q.GetDirection(), "", "IN", "OUT") || badRange(q.From, q.Until) || !history && (q.From != nil || q.Until != nil) {
		return nil, invalid("direction")
	}
	if history && !r.allows(a.AcquisitionHistory, x) {
		return nil, denied()
	}
	all, e := r.wiringFor(x.ID, reverse)
	if e != nil {
		return nil, e
	}
	var items []*pb.DeviceConnection
	for _, w := range all {
		peer := w.PeerId
		if reverse {
			peer = w.DeviceId
		}
		if !history && w.ValidTo != nil || !r.canSee(w, history) || q.ChannelId != nil && w.ChannelId != *q.ChannelId || q.PeerId != nil && peer != *q.PeerId || !includes(w.Purpose, q.GetPurpose()) || !between(w.ValidFrom, w.ValidTo, q.From, q.Until) {
			continue
		}
		items = append(items, r.connectionView(w, peer, history))
	}
	out := &pb.ListDeviceConnectionsResponse{DeviceId: x.ID, Items: page(items, q), Total: int64(len(items))}
	var ids []string
	for _, w := range out.Items {
		ids = append(ids, w.DeviceId)
	}
	if history {
		if err := r.redactReasons(out.Items, nil); err != nil {
			return nil, err
		}
	}
	if len(ids) > 0 {
		t, e := r.versions(ids)
		if e != nil {
			return nil, e
		}
		for _, w := range out.Items {
			w.Segments = t.segments(w, q.From, q.Until, r.now, history)
			if len(w.Segments) == 0 {
				return nil, fmt.Errorf("missing channel interval")
			}
		}
	}
	return out, nil
}
