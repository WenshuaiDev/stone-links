package acquisition

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	pb "stone-links/server/gen/device/v1"
	a "stone-links/server/internal/access"
	pg "stone-links/server/internal/modules/device/adapter/postgres"
	"stone-links/server/internal/modules/device/scope"
	in "stone-links/server/internal/modules/identity/port/inbound"
)

type ticket struct {
	Actor, Session, Permission, Method, Instance string
	Input                                        []byte
	Expires                                      time.Time
	Proof                                        string
	Sources                                      [][]string
	Targets                                      map[string]*pb.Target
	Standards, Models                            []string
	Owner                                        string
}
type change struct {
	*request
	view           *pb.AcquisitionPreview
	sources        [][]string
	effectiveNeeds [][]savedRequirement
	targets        map[string]*pb.Target
	dependencies   []any
	apply          []func() error
	op             pg.Operation
	kind, reason   string
}

// Persist the original scope of configuration and wiring changes, never a
// grant decision. A receipt can outlive its original wiring and membership.
type savedRequirement struct {
	Code string `json:"action"`
	ID   string `json:"deviceId"`
}
type requirement struct {
	code   string
	device pg.Device
}

// Compute each alternative over a whole grant. In particular the device
// editing rights are not required on a sensor affected by the edit.
func (r *request) alternatives(needs ...requirement) []string {
	var alternatives []string
	for _, b := range r.action(needs[0].code).Branches {
		var groups [][]string
		for _, n := range needs {
			p := r.action(n.code)
			i := slices.IndexFunc(p.Branches, func(x in.Branch) bool {
				return x.GrantID != "" && x.GrantID == b.GrantID && x.GrantVersion == b.GrantVersion && x.RoleVersion == b.RoleVersion && x.Role.ID == b.Role.ID
			})
			if i < 0 {
				break
			}
			p.Branches = p.Branches[i : i+1]
			keys := scope.Sources(p, n.device.ID, n.device.Creator, n.device.GroupIDs())
			if len(keys) == 0 {
				break
			}
			groups = append(groups, keys)
		}
		if len(groups) == len(needs) {
			alternatives = append(alternatives, digest(groups))
		}
	}
	return alternatives
}
func (c *change) require(needs ...requirement) error {
	keys := c.alternatives(needs...)
	if len(keys) == 0 {
		return denied()
	}
	c.sources = append(c.sources, keys)
	if has(c.plan.PermissionCode, a.ChannelManage, a.MetricManage, a.ConnectionManage) {
		group := make([]savedRequirement, 0, len(needs))
		for _, n := range needs {
			group = append(group, savedRequirement{n.code, n.device.ID})
		}
		c.effectiveNeeds = append(c.effectiveNeeds, group)
	}
	for _, n := range needs {
		if n.device.ID != "" {
			c.targets[n.device.ID] = target(n.device)
		}
	}
	return nil
}
func digest(x any) string {
	data, _ := json.Marshal(x)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
func (c *change) proof() string {
	return digest([]any{c.view, c.dependencies, c.targets, c.op.Version})
}
func (c *change) warning(row *pb.AcquisitionRow, s string) {
	if !slices.Contains(row.Warnings, s) {
		row.Warnings = append(row.Warnings, s)
	}
	if !slices.Contains(c.view.Confirmations, s) {
		c.view.Confirmations = append(c.view.Confirmations, s)
	}
}
func (c *change) add(row *pb.AcquisitionRow, apply func() error) {
	c.view.Rows = append(c.view.Rows, row)
	if apply == nil {
		row.Result = "SKIPPED"
		c.view.Skipped++
		return
	}
	row.Result = "READY"
	c.apply = append(c.apply, apply)
}
func (c *change) block(n int32, action string, e error, multiple bool) error {
	var prob *in.Error
	if !errors.As(e, &prob) || !multiple || !has(prob.Reason, "INVALID_ARGUMENT", "STATE_CONFLICT") {
		return e
	}
	code := prob.DetailCode
	if code == "" {
		code = prob.Reason
	}
	c.view.Rows = append(c.view.Rows, &pb.AcquisitionRow{RowNumber: n, Action: action, Result: "BLOCKED", Field: nonempty(prob.Field), Message: &code})
	return nil
}
func (c *change) blocked() bool {
	return len(c.apply) == 0 || slices.ContainsFunc(c.view.Rows, func(row *pb.AcquisitionRow) bool { return row.Result == "BLOCKED" })
}
func (r *request) build(msg proto.Message, op pg.Operation) (*change, error) {
	c := &change{request: r, view: &pb.AcquisitionPreview{}, op: op, targets: map[string]*pb.Target{}}
	var e error
	switch q := msg.(type) {
	case *pb.PreviewStandardChangeRequest:
		if !has(q.Action, "CREATE", "UPDATE", "DISABLE", "ENABLE") {
			return nil, invalid("action")
		}
		e = c.standard(q)
	case *pb.PreviewStandardDeletionRequest:
		e = c.standard(&pb.PreviewStandardChangeRequest{Action: "DELETE", Target: q.Target, Reason: &q.Reason})
	case *pb.PreviewCapabilityChangeRequest:
		e = c.capability(q)
	case *pb.PreviewChannelChangeRequest:
		e = c.changeChannel(q)
	case *pb.PreviewMetricChangeRequest:
		e = c.changeMetrics(q)
	case *pb.PreviewChannelGenerationRequest:
		e = c.generate(q)
	case *pb.PreviewConnectionChangeRequest:
		e = c.wireDevices(q)
	default:
		return nil, invalid("method")
	}
	if e != nil {
		return nil, e
	}
	if len(c.sources) == 0 && !c.blocked() {
		return nil, denied()
	}
	return c, nil
}
func (r *request) preview(q proto.Message) (*pb.AcquisitionPreview, error) {
	raw, e := proto.Marshal(q)
	if e != nil {
		return nil, e
	}
	c, e := r.build(q, pg.Operation{})
	if e != nil {
		return nil, e
	}
	if c.blocked() {
		return c.view, nil
	}
	expires := r.now.Add(5 * time.Minute)
	if at := r.plan.NextChangeAt; at != nil && at.Before(expires) {
		expires = *at
	}
	if user, ok := in.BrowserSession(r.ctx); ok && !user.AbsoluteExpiresAt.IsZero() && user.AbsoluteExpiresAt.Before(expires) {
		expires = user.AbsoluteExpiresAt
	}
	ttl := time.Until(expires)
	if ttl < time.Millisecond {
		return nil, stale()
	}
	token := uuid.NewString()
	t := ticket{Actor: r.plan.Subject.ID, Session: in.SessionKey(r.ctx), Permission: r.plan.PermissionCode, Method: string(q.ProtoReflect().Descriptor().Name()), Instance: r.instance, Input: raw, Expires: expires, Proof: c.proof(), Sources: c.sources, Targets: c.targets}
	t.Standards, t.Models = c.lockSet(q)
	if c.kind == "device" {
		t.Owner = c.op.Target
	}
	data, e := json.Marshal(t)
	if e != nil {
		return nil, e
	}
	if e = r.cache.Set(r.ctx, "device:acquisition:"+token, data, ttl).Err(); e != nil {
		return nil, e
	}
	c.view.PreviewToken = &token
	c.view.ExpiresAt = stamp(expires)
	return c.view, nil
}

type confirmation interface {
	GetOperationId() string
	GetPreviewToken() string
	GetConfirmations() []string
}
type outcome struct {
	receipt *pb.Receipt
	rows    []*pb.AcquisitionRow
	total   int64
}

func receipt(op pg.Operation) *pb.Receipt {
	return &pb.Receipt{OperationId: op.ID, RequestId: op.Request, ClientRequestId: &op.Client, TargetId: nonempty(op.Target), Version: nonempty(op.Version), Outcome: op.Outcome}
}

func (r *request) commit(q confirmation, input proto.Message) (*outcome, error) {
	m := in.AuditFrom(r.ctx)
	op := pg.Operation{Actor: r.plan.Subject.ID, ID: q.GetOperationId(), Action: r.plan.PermissionCode, Request: m.RequestID, Client: m.ClientRequestID, Input: digest(q), Preview: digest(q.GetPreviewToken())}
	*in.Result(r.ctx) = in.ModuleResult{OperationID: op.ID, SkipAudit: true}
	old, e := r.db.Start(op)
	if e != nil {
		return nil, e
	}
	if old != nil {
		return r.disclose(*old, nil)
	}
	raw, e := r.cache.Get(r.ctx, "device:acquisition:"+q.GetPreviewToken()).Bytes()
	if errors.Is(e, redis.Nil) {
		return nil, stale()
	}
	if e != nil {
		return nil, e
	}
	var t ticket
	if json.Unmarshal(raw, &t) != nil || t.Instance != r.instance || t.Actor != op.Actor || t.Session != in.SessionKey(r.ctx) || t.Permission != op.Action || t.Method != string(input.ProtoReflect().Descriptor().Name()) || proto.Unmarshal(t.Input, input) != nil {
		return nil, stale()
	}
	if e = r.db.LockCatalog(); e != nil {
		return nil, e
	}
	if e = r.lockFacts(t); e != nil {
		return nil, e
	}
	if e = r.clock(); e != nil {
		return nil, e
	}
	if !r.now.Before(t.Expires) {
		return nil, stale()
	}
	c, e := r.build(input, op)
	if e != nil {
		return nil, e
	}
	if len(t.Sources) != len(c.sources) {
		return nil, stale()
	}
	for i, now := range c.sources {
		if !slices.ContainsFunc(now, func(k string) bool { return slices.Contains(t.Sources[i], k) }) {
			return nil, denied()
		}
	}
	if c.blocked() || t.Proof != c.proof() {
		return nil, stale()
	}
	if !slices.Equal(q.GetConfirmations(), c.view.Confirmations) {
		return nil, invalid("confirmations")
	}
	if e = c.persist(); e != nil {
		return nil, e
	}
	// The stored event includes the original start of a disconnected segment.
	// Apply the same disclosure rules to the first response and every replay.
	if c.op.Action == a.ConnectionManage {
		if e = r.sanitizeFacts(c.view.Rows, nil); e != nil {
			return nil, e
		}
	}
	return &outcome{receipt(c.op), c.view.Rows, int64(len(c.view.Rows))}, nil
}

func (c *change) persist() error {
	for _, apply := range c.apply {
		if e := apply(); e != nil {
			return e
		}
	}
	if c.kind == "device" {
		ids := []string{c.op.Target}
		config, wiring := 1, 0
		if c.op.Action == a.ConnectionManage {
			affected := map[string]bool{c.op.Target: true}
			for _, v := range c.view.Rows {
				if v.Result == "READY" {
					for _, w := range []*pb.DeviceConnection{v.Connection, v.PreviousConnection} {
						if w != nil {
							affected[w.PeerId] = true
						}
					}
				}
			}
			ids = slices.Sorted(maps.Keys(affected))
			config, wiring = 0, 1
		}
		if e := c.exec(`INSERT INTO device_acquisition_state(device_id,config_revision,wiring_revision,updated_at)
   SELECT id,$2,$3,$4 FROM unnest($1::uuid[]) id ON CONFLICT(device_id) DO UPDATE SET
   config_revision=device_acquisition_state.config_revision+excluded.config_revision,
   wiring_revision=device_acquisition_state.wiring_revision+excluded.wiring_revision,updated_at=excluded.updated_at`, ids, config, wiring, c.now); e != nil {
			return e
		}
	}
	op := &c.op
	op.Outcome = "SUCCESS"
	if e := c.db.Finish(*op); e != nil {
		return e
	}
	event := uuid.NewString()
	actor, _ := in.BrowserSession(c.ctx)
	name := actor.User.DisplayName
	if name == "" {
		name = "未知"
	}
	if c.effectiveNeeds == nil {
		c.effectiveNeeds = [][]savedRequirement{}
	}
	needs, err := json.Marshal(c.effectiveNeeds)
	if err != nil {
		return err
	}
	if e := c.exec(`INSERT INTO device_acquisition_events(id,actor_id,operation_id,request_id,client_request_id,target_id,action,version,recorded_at,reason,row_count,actor_name,requirements)
 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`, event, op.Actor, op.ID, op.Request, op.Client, op.Target, op.Action, op.Version, c.now, c.reason, len(c.view.Rows), name, string(needs)); e != nil {
		return e
	}
	for _, x := range c.view.Rows {
		if x.Result == "READY" {
			x.Result = "SUCCESS"
		}
		channel := x.Channel.GetChannelId()
		metric := ""
		if len(x.Metrics) > 0 {
			metric = x.Metrics[0].MetricId
			if channel == "" {
				channel = x.Metrics[0].GetChannelId()
			}
		}
		if x.Connection != nil {
			channel = x.Connection.ChannelId
		} else if x.PreviousConnection != nil {
			channel = x.PreviousConnection.ChannelId
		}
		at := c.now
		if x.ValidFrom != nil {
			at = x.ValidFrom.AsTime()
		}
		if e := c.exec(`INSERT INTO device_acquisition_rows(event_id,row_number,channel_id,metric_id,peer_id,old_peer_id,valid_from,data)
 VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`, event, x.RowNumber, nonempty(channel), nonempty(metric), nonempty(x.Connection.GetPeerId()), nonempty(x.PreviousConnection.GetPeerId()), at, wire(x)); e != nil {
			return e
		}
	}
	*in.Result(c.ctx) = in.ModuleResult{OperationID: op.ID, TargetID: op.Target, TargetType: c.kind, VersionBefore: op.Version - 1, VersionAfter: op.Version, Category: "SECURITY", Summary: "acquisition", Count: int64(len(c.view.Rows))}
	return nil
}

// Include references expanded by a model as well as explicitly selected
// standards. A channel draft can carry a mode that is not selected yet.
func (c *change) lockSet(input proto.Message) ([]string, []string) {
	standards, models := map[string]bool{}, map[string]bool{}
	var visit func(protoreflect.Message)
	visit = func(m protoreflect.Message) {
		m.Range(func(f protoreflect.FieldDescriptor, v protoreflect.Value) bool {
			switch {
			case f.Message() != nil && !f.IsMap():
				if f.IsList() {
					for i := 0; i < v.List().Len(); i++ {
						visit(v.List().Get(i).Message())
					}
				} else {
					visit(v.Message())
				}
			case f.Name() == "standard_id":
				standards[v.String()] = true
			case f.Name() == "model_id":
				models[v.String()] = true
			}
			return true
		})
	}
	visit(input.ProtoReflect())
	visit(c.view.ProtoReflect())
	for id := range c.targets {
		if mid := c.devices[id].ModelID; mid != "" {
			models[mid] = true
		}
	}
	return slices.Sorted(maps.Keys(standards)), slices.Sorted(maps.Keys(models))
}

// The public catalog lock precedes these locks. Business writes share the
// same sorted device locks with retirement, deletion and membership changes.
// A changed set of peers fails the subsequent frozen proof before persistence.
func (r *request) lockFacts(t ticket) error {
	if t.Permission == a.StandardManage || t.Permission == a.StandardDelete {
		// A new normalized code has no row to lock yet.
		if e := r.db.Lock("acquisition:definitions"); e != nil {
			return e
		}
	}
	for _, set := range []struct {
		sql string
		ids []string
	}{
		{"SELECT id FROM device_standards WHERE id=ANY($1::uuid[]) ORDER BY id FOR UPDATE", t.Standards},
		{"SELECT id FROM device_models WHERE id=ANY($1::uuid[]) ORDER BY id FOR UPDATE", t.Models},
		{"SELECT id FROM devices WHERE id=ANY($1::uuid[]) ORDER BY id FOR UPDATE", slices.Sorted(maps.Keys(t.Targets))},
	} {
		if len(set.ids) > 0 {
			if e := r.exec(set.sql, set.ids); e != nil {
				return e
			}
		}
	}
	if t.Owner == "" {
		return nil
	}
	for _, q := range []string{
		"SELECT id FROM device_channels WHERE device_id=$1 AND deleted_at IS NULL ORDER BY id FOR UPDATE",
		"SELECT id FROM device_metrics WHERE device_id=$1 AND valid_to IS NULL ORDER BY id FOR UPDATE",
		"SELECT id FROM device_connections WHERE device_id=$1 AND valid_to IS NULL ORDER BY id FOR UPDATE",
	} {
		if e := r.exec(q, t.Owner); e != nil {
			return e
		}
	}
	return nil
}
