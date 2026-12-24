package acquisition

import (
	"database/sql"
	"encoding/json"
	"slices"
	"time"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	pb "stone-links/server/gen/device/v1"
	a "stone-links/server/internal/access"
	pg "stone-links/server/internal/modules/device/adapter/postgres"
)

func (r *request) lookup(id string, p pager) (*outcome, error) {
	op, e := r.db.Find(r.plan.Subject.ID, id)
	if e != nil {
		return nil, e
	}
	if op == nil {
		return nil, missing()
	}
	switch r.plan.PermissionCode {
	case a.StandardRead:
		if !has(op.Action, a.StandardManage, a.StandardDelete) {
			return nil, missing()
		}
	case a.ModelRead:
		if op.Action != a.CapabilityManage {
			return nil, missing()
		}
	case a.AcquisitionRead:
		if !has(op.Action, a.ChannelManage, a.MetricManage, a.ConnectionManage) {
			return nil, missing()
		}
	default:
		return nil, denied()
	}
	return r.disclose(*op, p)
}
func (r *request) permitsOriginalScope(op pg.Operation) (bool, error) {
	var raw []byte
	if e := r.row(`SELECT requirements FROM device_acquisition_events WHERE actor_id=$1 AND operation_id=$2`, op.Actor, op.ID).Scan(&raw); e != nil {
		return false, e
	}
	var groups [][]savedRequirement
	if e := json.Unmarshal(raw, &groups); e != nil {
		return false, e
	}
	var ids []string
	for _, g := range groups {
		for _, need := range g {
			ids = append(ids, need.ID)
		}
	}
	if e := r.load(ids...); e != nil {
		return false, e
	}
	for _, g := range groups {
		var needs []requirement
		for _, need := range g {
			if r.devices[need.ID].ID == "" {
				return false, nil
			}
			needs = append(needs, requirement{need.Code, r.devices[need.ID]})
		}
		if len(needs) == 0 || len(r.alternatives(needs...)) == 0 {
			return false, nil
		}
	}
	return len(groups) > 0, nil
}
func (r *request) disclose(op pg.Operation, p pager) (*outcome, error) {
	o := &outcome{receipt: receipt(op)}
	if has(op.Action, a.ChannelManage, a.MetricManage, a.ConnectionManage) {
		if e := r.load(op.Target); e != nil {
			return nil, e
		}
		x := r.devices[op.Target]
		if !r.allows(a.AcquisitionRead, x) {
			o.receipt.TargetId = nil
			o.receipt.Version = nil
			return o, nil
		}
		if !r.allows(op.Action, x) {
			return o, nil
		}
		if op.Action != a.ConnectionManage {
			ok, err := r.permitsOriginalScope(op)
			if err != nil {
				return nil, err
			}
			if !ok {
				return o, nil
			}
		}
	} else if r.plan.PermissionCode != op.Action && !slices.Contains(r.plan.AllowedActions, op.Action) {
		return o, nil
	}
	events, e := r.events(op.Target, op.Actor, op.ID)
	if e != nil {
		return nil, e
	}
	for _, ev := range events {
		for _, row := range ev.Rows {
			if op.Action == a.ConnectionManage {
				needs := []requirement{{a.ConnectionManage, r.devices[op.Target]}}
				for _, w := range []*pb.DeviceConnection{row.Connection, row.PreviousConnection} {
					if w != nil {
						needs = append(needs, requirement{a.ConnectionManage, r.devices[w.PeerId]})
					}
				}
				if len(r.alternatives(needs...)) == 0 {
					continue
				}
			}
			if row.Capability != nil {
				row.Capability.AffectedDevices = nil
			}
			o.rows = append(o.rows, row)
		}
	}
	if err := r.sanitizeFacts(o.rows, nil); err != nil {
		return nil, err
	}
	o.total = int64(len(o.rows))
	if p != nil {
		o.rows = page(o.rows, p)
	}
	return o, nil
}
func (r *request) events(id, actor, operation string) ([]*pb.AcquisitionEvent, error) {
	var all []*pb.AcquisitionEvent
	var ids []string
	e := r.each(`SELECT e.id,e.operation_id,e.request_id,e.actor_id,e.actor_name,e.recorded_at,e.action,e.version,e.reason,e.target_id,x.data
 FROM device_acquisition_events e JOIN device_acquisition_rows x ON x.event_id=e.id
 WHERE (e.target_id=$1 OR x.peer_id=$1 OR x.old_peer_id=$1)
 AND ($2::uuid IS NULL OR e.actor_id=$2) AND ($3::uuid IS NULL OR e.operation_id=$3)
 ORDER BY e.recorded_at DESC,e.id DESC,x.row_number`, func(rows *sql.Rows) error {
		ev := &pb.AcquisitionEvent{Actor: new(pb.Actor)}
		var raw []byte
		var recorded time.Time
		if e := rows.Scan(&ev.EventId, &ev.OperationId, &ev.RequestId, &ev.Actor.Id, &ev.Actor.DisplayName, &recorded, &ev.Action, &ev.Version, &ev.Reason, &ev.TargetId, &raw); e != nil {
			return e
		}
		x := new(pb.AcquisitionRow)
		if e := protojson.Unmarshal(raw, x); e != nil {
			return e
		}
		ev.RecordedAt = stamp(recorded)
		if ev.Action == a.ConnectionManage {
			ids = append(ids, ev.TargetId, x.Connection.GetPeerId(), x.PreviousConnection.GetPeerId())
		}
		if len(all) == 0 || all[len(all)-1].EventId != ev.EventId {
			all = append(all, ev)
		}
		last := all[len(all)-1]
		last.Rows = append(last.Rows, x)
		return nil
	}, id, nonempty(actor), nonempty(operation))
	if e != nil {
		return nil, e
	}
	return all, r.load(ids...)
}
func (r *request) listStandardEvents(q *pb.ListStandardEventsRequest) (proto.Message, error) {
	if badRange(q.From, q.Until) {
		return nil, invalid("until")
	}
	events, e := r.events(q.StandardId, "", "")
	if e != nil {
		return nil, e
	}
	var items []*pb.AcquisitionEvent
	for _, v := range events {
		if !has(v.Action, a.StandardManage, a.StandardDelete) || !inRange(v.RecordedAt.AsTime(), q.From, q.Until) {
			continue
		}
		v.Action = v.Rows[0].Action
		if q.Action != nil && v.Action != *q.Action {
			continue
		}
		v.Actor = nil
		items = append(items, v)
	}
	return &pb.ListStandardEventsResponse{Items: page(items, q), Total: int64(len(items))}, nil
}
func matchesMetric(row *pb.AcquisitionRow, id string) bool {
	if id == "" {
		return true
	}
	for _, list := range [][]*pb.DeviceMetric{row.Metrics, row.PreviousMetrics, row.Channel.GetMetrics(), row.PreviousChannel.GetMetrics()} {
		for _, m := range list {
			if m.MetricId == id {
				return true
			}
		}
	}
	return false
}

// A later disconnection can carry an earlier replacement as its starting
// snapshot. Recheck both boundaries even if this event itself has two ends.
func (r *request) sanitizeFacts(rows []*pb.AcquisitionRow, events []*pb.AcquisitionEvent) error {
	var links []*pb.DeviceConnection
	for _, row := range rows {
		for _, link := range []*pb.DeviceConnection{row.PreviousConnection, row.Connection} {
			if link == nil {
				continue
			}
			if r.canSee(link, true) {
				links = append(links, link)
				continue
			}
			for _, f := range []*pb.ConnectionFact{link.Start, link.End} {
				if f != nil {
					f.Actor = nil
					f.Reason = ""
				}
			}
		}
	}
	return r.redactReasons(links, events)
}
func (r *request) historyLink(row *pb.AcquisitionRow, ev *pb.AcquisitionEvent, id string) bool {
	old, next := row.PreviousConnection, row.Connection
	showOld := old != nil && r.canSee(old, true)
	showNew := next != nil && r.canSee(next, true)
	if !showOld && !showNew {
		return false
	}
	if !showNew || !showOld {
		if next != nil && old != nil {
			ev.Reason = nil
			row.Peer = nil
			row.Purpose = nil
			row.Changes = nil
			row.Warnings = nil
			if showOld {
				row.Connection = nil
				row.Action = "DISCONNECT"
				if old.End != nil {
					old.End.Reason = ""
				}
			} else {
				row.PreviousConnection = nil
				row.Action = "CONNECT"
				next.Start.Reason = ""
			}
		}
	}
	return id == ev.TargetId || id == row.PreviousConnection.GetPeerId() || id == row.Connection.GetPeerId()
}
func (r *request) listAcquisitionHistory(q *pb.ListAcquisitionHistoryRequest) (proto.Message, error) {
	x, e := r.device(q.DeviceId)
	if e != nil {
		return nil, e
	}
	if badRange(q.ValidFrom, q.ValidUntil) || badRange(q.RecordedFrom, q.RecordedUntil) {
		return nil, invalid("until")
	}
	events, e := r.events(x.ID, "", q.GetOperationId())
	if e != nil {
		return nil, e
	}
	var items []*pb.AcquisitionEvent
	for _, ev := range events {
		if !has(ev.Action, a.ChannelManage, a.MetricManage, a.ConnectionManage) || !inRange(ev.RecordedAt.AsTime(), q.RecordedFrom, q.RecordedUntil) {
			continue
		}
		var visible []*pb.AcquisitionRow
		for _, row := range ev.Rows {
			if ev.Action == a.ConnectionManage && !r.historyLink(row, ev, x.ID) {
				ev.Reason = nil
				continue
			}
			if q.Action != nil && !has(*q.Action, ev.Action, row.Action) || !inRange(row.ValidFrom.AsTime(), q.ValidFrom, q.ValidUntil) || !matchesMetric(row, q.GetMetricId()) {
				continue
			}
			if q.ChannelId != nil {
				id := *q.ChannelId
				if id != row.Channel.GetChannelId() && id != row.PreviousChannel.GetChannelId() && id != row.Connection.GetChannelId() && id != row.PreviousConnection.GetChannelId() && !slices.ContainsFunc(row.Metrics, func(m *pb.DeviceMetric) bool { return m.GetChannelId() == id }) {
					continue
				}
			}
			visible = append(visible, row)
		}
		if len(visible) > 0 {
			ev.Rows = visible
			items = append(items, ev)
		}
	}
	visible := page(items, q)
	var observable []*pb.AcquisitionRow
	for _, ev := range visible {
		observable = append(observable, ev.Rows...)
	}
	if err := r.sanitizeFacts(observable, visible); err != nil {
		return nil, err
	}
	return &pb.ListAcquisitionHistoryResponse{DeviceId: x.ID, Items: visible, Total: int64(len(items))}, nil
}

// A reason belongs to the entire operation. A visible row may have been
// submitted together with hidden peers, even if a reverse lookup, a page
// boundary or a later event only contains one side. Recheck the recorded
// targets in one batch using the caller's current history permissions.
func (r *request) redactReasons(links []*pb.DeviceConnection, events []*pb.AcquisitionEvent) error {
	type key struct{ actor, operation string }
	facts := map[key][]*pb.ConnectionFact{}
	var ops []string
	for _, link := range links {
		for _, f := range []*pb.ConnectionFact{link.Start, link.End} {
			if f.GetReason() == "" {
				continue
			}
			k := key{f.Actor.GetId(), f.OperationId}
			facts[k] = append(facts[k], f)
			ops = append(ops, k.operation)
		}
	}
	for _, ev := range events {
		if ev.Reason != nil {
			ops = append(ops, ev.OperationId)
		}
	}
	if len(ops) == 0 {
		return nil
	}
	targets := map[key][]string{}
	var ids []string
	err := r.each(`SELECT actor_id,operation_id,requirements FROM device_acquisition_events
 WHERE operation_id=ANY($1::uuid[])`, func(row *sql.Rows) error {
		var k key
		var raw []byte
		if err := row.Scan(&k.actor, &k.operation, &raw); err != nil {
			return err
		}
		var groups [][]savedRequirement
		if err := json.Unmarshal(raw, &groups); err != nil {
			return err
		}
		if len(groups) == 0 {
			return nil
		}
		var endpoints []string
		for _, group := range groups {
			for _, need := range group {
				if need.Code == a.ConnectionManage {
					endpoints = append(endpoints, need.ID)
				}
			}
		}
		targets[k] = endpoints
		ids = append(ids, endpoints...)
		return nil
	}, ops)
	if err != nil {
		return err
	}
	if err := r.load(ids...); err != nil {
		return err
	}
	allowed := map[key]bool{}
	for k, endpoints := range targets {
		allowed[k] = !slices.ContainsFunc(endpoints, func(id string) bool {
			x := r.devices[id]
			return !r.allows(a.ConnectionRead, x) || !r.allows(a.AcquisitionHistory, x)
		})
	}
	for k, group := range facts {
		if !allowed[k] {
			for _, f := range group {
				f.Reason = ""
			}
		}
	}
	for _, ev := range events {
		if !allowed[key{ev.Actor.GetId(), ev.OperationId}] {
			ev.Reason = nil
		}
	}
	return nil
}
