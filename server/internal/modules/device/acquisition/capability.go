package acquisition

import (
	"database/sql"
	"fmt"
	"maps"
	"slices"
	"strings"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	pb "stone-links/server/gen/device/v1"
	a "stone-links/server/internal/access"
	pg "stone-links/server/internal/modules/device/adapter/postgres"
	"stone-links/server/internal/modules/device/scope"
)

func (r *request) loadModels(ids ...string) error {
	if r.capabilities == nil {
		r.capabilities = map[string]*pb.ModelCapability{}
	}
	var missingIDs []string
	for _, id := range ids {
		if id != "" && r.capabilities[id] == nil {
			missingIDs = append(missingIDs, id)
			r.capabilities[id] = &pb.ModelCapability{ModelId: id, Draft: &pb.CapabilityDraft{}}
		}
	}
	if len(missingIDs) == 0 {
		return nil
	}
	return r.each(`SELECT m.id,m.version,m.catalog_stamp,m.available,c.revision,c.cleared,c.data
 FROM device_model_view m LEFT JOIN device_capabilities c ON c.model_id=m.id AND c.is_current WHERE m.id=ANY($1::uuid[])`, func(rows *sql.Rows) error {
		t := new(pb.ModelTarget)
		var data []byte
		var usable bool
		var rev sql.NullInt64
		var clear sql.NullBool
		if e := rows.Scan(&t.ModelId, &t.ExpectedVersion, &t.CatalogStamp, &usable, &rev, &clear, &data); e != nil {
			return e
		}
		x := r.capabilities[t.ModelId]
		x.Target = t
		x.Revision = rev.Int64
		x.Cleared = clear.Bool
		x.Usable = usable && !clear.Bool && rev.Valid
		if len(data) > 0 {
			return protojson.Unmarshal(data, x.Draft)
		}
		return nil
	}, missingIDs)
}
func (r *request) model(id string) (*pb.ModelCapability, error) {
	if e := r.loadModels(id); e != nil {
		return nil, e
	}
	x := r.capabilities[id]
	if x == nil || x.Target == nil {
		return nil, missing()
	}
	out := proto.CloneOf(x)
	if _, e := r.library(); e != nil {
		return nil, e
	}
	if e := r.each("SELECT standard_id FROM device_capability_refs WHERE model_id=$1 AND revision=$2 ORDER BY standard_id", func(rows *sql.Rows) error {
		var sid string
		if e := rows.Scan(&sid); e != nil {
			return e
		}
		if s := minimal(r.standards[sid]); s != nil {
			out.Standards = append(out.Standards, s)
		}
		return nil
	}, id, x.Revision); e != nil {
		return nil, e
	}
	return out, nil
}
func (r *request) getModelCapability(q *pb.GetModelCapabilityRequest) (proto.Message, error) {
	x, e := r.model(q.ModelId)
	if e != nil {
		return nil, e
	}
	x.AllowedActions = r.plan.AllowedActions
	if err := r.impact(x); err != nil {
		return nil, err
	}
	return &pb.GetModelCapabilityResponse{Capability: x}, nil
}
func delta(field, before, after string) *pb.Difference {
	return &pb.Difference{Field: field, Before: before, After: after}
}
func capabilityChanges(before, after *pb.CapabilityDraft) []*pb.Difference {
	describe := func(x *pb.CapabilityDraft) map[string]string {
		v := map[string]string{}
		for _, s := range x.Schemes {
			v[s.Key] = s.Name
			for _, g := range s.Groups {
				v[s.Key+"/"+g.Key] = fmt.Sprintf("%s ~ %s · %s", groupCode(g, g.Start), groupCode(g, g.Start+g.Count-1), wire(g))
			}
		}
		for _, m := range x.LocalMetrics {
			v["本机/"+m.GetMetricKey()] = wire(m)
		}
		for i, m := range x.Measurements {
			v[fmt.Sprintf("测量能力/%d", i+1)] = wire(m)
		}
		return v
	}
	old, newValues := describe(before), describe(after)
	all := maps.Clone(old)
	maps.Copy(all, newValues)
	var changes []*pb.Difference
	for _, k := range slices.Sorted(maps.Keys(all)) {
		if old[k] != newValues[k] {
			changes = append(changes, delta(k, old[k], newValues[k]))
		}
	}
	return changes
}
func (c *change) capability(q *pb.PreviewCapabilityChangeRequest) error {
	if e := c.require(requirement{code: a.CapabilityManage}); e != nil {
		return e
	}
	if !single(q.Reason, 256, true) || q.GetClear() == (q.Draft != nil) {
		return invalid("draft")
	}
	old, e := c.model(q.Target.ModelId)
	if e != nil {
		return e
	}
	if !proto.Equal(q.Target, old.Target) || q.GetExpectedRevision() != old.Revision {
		return changed()
	}
	x := &pb.ModelCapability{ModelId: old.ModelId, Revision: old.Revision + 1, Target: old.Target, Draft: q.Draft, Cleared: q.GetClear()}
	z := definitions{c.standards, map[string]int64{}, map[string]int64{}}
	if e = c.each("SELECT standard_id,standard_version FROM device_capability_refs WHERE model_id=$1 AND revision=$2", func(rows *sql.Rows) error {
		var id string
		var v int64
		if e := rows.Scan(&id, &v); e != nil {
			return e
		}
		z.retained[id] = v
		return nil
	}, x.ModelId, old.Revision); e != nil {
		return e
	}
	if x.Cleared {
		if old.Revision == 0 || old.Cleared {
			return state()
		}
		x.Draft = &pb.CapabilityDraft{}
	} else if e = z.validate(x.Draft); e != nil {
		return e
	}
	if e = retainedReferences(old.Draft, x.Draft, c.standards); e != nil {
		return e
	}
	ids := slices.Sorted(maps.Keys(z.refs))
	for _, id := range ids {
		x.Standards = append(x.Standards, minimal(c.standards[id]))
	}
	x.Differences = capabilityChanges(old.Draft, x.Draft)
	if e = c.impact(x); e != nil {
		return e
	}
	c.kind = "model"
	c.reason = q.Reason
	c.op.Target = x.ModelId
	c.op.Version = x.Revision
	row := &pb.AcquisitionRow{RowNumber: 1, Action: "CAPABILITY", Capability: x, PreviousCapability: old, Changes: x.Differences}
	if proto.Equal(x.Draft, old.Draft) && x.Cleared == old.Cleared {
		c.add(row, nil)
		return nil
	}
	c.add(row, func() error {
		if e := c.exec(`INSERT INTO device_capabilities(model_id,revision,data,cleared,created_by,created_at) VALUES ($1,$2,$3,$4,$5,$6)`, x.ModelId, x.Revision, wire(x.Draft), x.Cleared, c.op.Actor, c.now); e != nil {
			return e
		}
		for _, id := range ids {
			if e := c.exec("INSERT INTO device_capability_refs(model_id,revision,standard_id,standard_version) VALUES ($1,$2,$3,$4)", x.ModelId, x.Revision, id, z.refs[id]); e != nil {
				return e
			}
		}
		return nil
	})
	return nil
}
func groupFor(x *pb.ModelCapability, scheme, group, code string) *pb.ChannelGroup {
	for _, s := range x.GetDraft().GetSchemes() {
		if scheme != "" && s.Key != scheme {
			continue
		}
		for _, g := range s.Groups {
			if group != "" && group != g.Key {
				continue
			}
			if !strings.HasPrefix(code, g.Prefix) {
				continue
			}
			for i := g.Start; i < g.Start+g.Count; i++ {
				if code == groupCode(g, i) {
					return g
				}
			}
		}
	}
	return nil
}
func comparison(x *pb.ModelCapability, ch *pb.AcquisitionChannel, metric *pb.DeviceMetric) string {
	if x.GetRevision() == 0 || x.Cleared {
		return ""
	}
	if ch == nil {
		if metric == nil || len(x.Draft.LocalMetrics) == 0 {
			return ""
		}
		for _, m := range x.Draft.LocalMetrics {
			if m.StandardId == metric.Standard.StandardId && m.Nature == metric.Definition.GetNature() {
				return ""
			}
		}
		return "本机输出未列入能力"
	}
	cfg := ch.Configuration
	scheme := ""
	if ch.Source.GetModelId() == x.ModelId {
		scheme = ch.Source.GetSchemeKey()
	}
	g := groupFor(x, scheme, "", cfg.GetCode())
	if g == nil {
		return "超出当前接法容量"
	}
	if g.Purpose != cfg.GetPurpose() || g.Kind != cfg.GetKind() {
		return "位置用途不符"
	}
	m := modeOf(g.Modes, cfg.GetMode())
	if m == nil {
		return "模式不符"
	}
	if metric != nil && !outputAllowed(m, metric.Standard.StandardId, metric.Definition.GetNature()) {
		if m.GetComplete() {
			return "该模式不支持此输出"
		}
		return "未登记该输出，支持情况未知"
	}
	if actual(m, cfg.Parameters) != nil {
		return "参数与当前能力不符"
	}
	return ""
}
func (r *request) getAcquisitionCapability(q *pb.GetAcquisitionCapabilityRequest) (proto.Message, error) {
	x, e := r.device(q.DeviceId)
	if e != nil {
		return nil, e
	}
	out := &pb.GetAcquisitionCapabilityResponse{DeviceId: x.ID}
	f, e := r.facts(x)
	if e != nil {
		return nil, e
	}
	if x.ModelID != "" && x.Status != "RETIRED" {
		cap, e := r.model(x.ModelID)
		if e != nil {
			return nil, e
		}
		cap.Draft.Measurements = nil
		used := map[string]bool{}
		for k := range referencePaths(cap.Draft) {
			used[k.standard] = true
		}
		cap.Standards = slices.DeleteFunc(cap.Standards, func(s *pb.MetricStandard) bool { return !used[s.StandardId] })
		out.Capability = cap
	}
	seen := map[string]bool{}
	add := func(source *pb.AcquisitionSource, path, diff string) {
		if source != nil && !seen[digest(source)] {
			seen[digest(source)] = true
			out.Applied = append(out.Applied, source)
		}
		if diff != "" {
			out.Differences = append(out.Differences, delta(path, "现场记录", diff))
		}
	}
	for _, ch := range f.list {
		add(ch.Source, ch.Configuration.GetCode(), comparison(out.Capability, ch, nil))
	}
	for _, m := range f.metrics {
		ch := f.channels[m.GetChannelId()]
		add(m.Source, ch.GetConfiguration().GetCode()+"/"+m.Definition.GetMetricKey(), comparison(out.Capability, ch, m))
	}
	return out, nil
}
func modelIDs(devices map[string]pg.Device) []string {
	var ids []string
	for _, x := range devices {
		ids = append(ids, x.ModelID)
	}
	return ids
}

func (r *request) impact(x *pb.ModelCapability) error {
	plan := r.action(a.AcquisitionRead)
	if len(plan.Branches) == 0 {
		return nil
	}
	p, args, err := scope.Predicate(plan, "d", 2)
	if err != nil {
		return err
	}
	var count int64
	if err = r.row("SELECT count(*) FROM devices d WHERE model_id=$1 AND deleted_at IS NULL AND ("+p+")", append([]any{x.ModelId}, args...)...).Scan(&count); err != nil {
		return err
	}
	x.AffectedDevices = &count
	return nil
}

// A disabled reference may survive an unrelated change. It does not
// authorize reusing that standard in a new scheme, group or mode.
type referencePath struct{ kind, scheme, group, mode, metric, standard, nature string }

func referencePaths(d *pb.CapabilityDraft) map[referencePath]int {
	uses := map[referencePath]int{}
	for _, m := range d.GetLocalMetrics() {
		uses[referencePath{kind: "local", metric: m.GetMetricKey(), standard: m.StandardId, nature: m.Nature}]++
	}
	for _, m := range d.GetMeasurements() {
		if m.StandardId != nil {
			uses[referencePath{kind: "measurement", metric: m.Object, mode: m.Signal, standard: *m.StandardId}]++
		}
	}
	for _, s := range d.GetSchemes() {
		for _, g := range s.Groups {
			for _, mode := range g.Modes {
				for _, m := range mode.Metrics {
					uses[referencePath{"channel", s.Key, g.Key, mode.Key, m.GetMetricKey(), m.StandardId, m.Nature}]++
				}
			}
		}
	}
	return uses
}
func retainedReferences(before, after *pb.CapabilityDraft, standards map[string]*pb.MetricStandard) error {
	old := referencePaths(before)
	for path, n := range referencePaths(after) {
		if !standards[path.standard].GetEnabled() && old[path] < n {
			return conflict("STANDARD_DISABLED", "standardId")
		}
	}
	return nil
}
