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

func (c *change) validatePosition(f *facts, b *pb.ChannelDraft, at *instant, existing bool) error {
	if b == nil || !validPurpose(b.GetKind(), b.GetPurpose()) {
		return invalid("kind")
	}
	if !channelCode.MatchString(b.GetCode()) {
		return invalid("code")
	}
	if !single(b.GetName(), 100, true) {
		return invalid("name")
	}
	b.Name = ptr(strings.TrimSpace(*b.Name))
	if !single(b.GetPosition(), 100, false) || !single(b.GetRemark(), 500, false) || b.ClearPosition != nil || b.ClearRemark != nil {
		return invalid("position")
	}
	if b.GetKind() == "LOGICAL" {
		parent := f.channels[b.GetParentId()]
		if parent == nil || parent.Configuration.GetPurpose() != "SHARED" || !single(b.GetDiscriminator(), 64, true) || at.AsTime().Before(parent.ValidFrom.AsTime()) {
			return invalid("parentId")
		}
		for _, x := range f.positions {
			cfg := x.Configuration
			if cfg.GetParentId() == b.GetParentId() && cfg.GetDiscriminator() == b.GetDiscriminator() && cfg.GetCode() != b.GetCode() {
				return conflict("CODE_TAKEN", "discriminator")
			}
		}
	} else if b.ParentId != nil || b.Discriminator != nil {
		return invalid("parentId")
	}
	if b.Enabled == nil {
		b.Enabled = ptr(false)
	}
	if b.GetPurpose() == "SHARED" && len(b.Modes) == 0 && b.Mode == nil && len(b.Parameters) == 0 {
		return nil
	}
	z := definitions{c.standards, map[string]int64{}, map[string]int64{}}
	if existing {
		for _, m := range b.Modes {
			for _, o := range m.Metrics {
				z.retained[o.StandardId] = o.GetStandardVersion()
			}
		}
	}
	if e := z.modes(b.Modes, b.GetMode()); e != nil {
		return e
	}
	return actual(modeOf(b.Modes, b.GetMode()), b.Parameters)
}
func channelPatch(b *pb.ChannelDraft, q *pb.PreviewChannelChangeRequest) error {
	t := q.Draft
	if t == nil || len(q.ChangedFields) == 0 || t.Code != nil || t.Kind != nil || t.Purpose != nil || t.Enabled != nil || t.ParentId != nil || t.Discriminator != nil || len(t.Modes) > 0 ||
		t.ClearPosition != nil && !*t.ClearPosition || t.ClearRemark != nil && !*t.ClearRemark ||
		!mask(q.ChangedFields, t.Name != nil, t.Position != nil || t.GetClearPosition(), t.Remark != nil || t.GetClearRemark(), len(t.Parameters) > 0 || slices.Contains(q.ChangedFields, pb.ChannelField_CHANNEL_FIELD_PARAMETERS), t.Mode != nil) ||
		t.Position != nil && t.ClearPosition != nil || t.Remark != nil && t.ClearRemark != nil || (t.Mode != nil) != (q.Action == "SWITCH") {
		return invalid("changedFields")
	}
	if t.Name != nil {
		b.Name = t.Name
	}
	if t.Position != nil || t.GetClearPosition() {
		b.Position = t.Position
	}
	if t.Remark != nil || t.GetClearRemark() {
		b.Remark = t.Remark
	}
	if t.Mode != nil {
		if b.GetMode() == *t.Mode {
			return invalid("mode")
		}
		b.Mode = t.Mode
	}
	if t.Mode != nil || slices.Contains(q.ChangedFields, pb.ChannelField_CHANNEL_FIELD_PARAMETERS) {
		b.Parameters = t.Parameters
	}
	return nil
}
func (c *change) storeChannel(x *pb.AcquisitionChannel) error {
	b := x.Configuration
	if x.ChannelId == "" {
		x.ChannelId = uuid.NewString()
		if e := c.exec(`INSERT INTO device_channels(id,device_id,code,parent_id,discriminator,kind,purpose,ever_enabled)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, x.ChannelId, x.DeviceId, b.GetCode(), b.ParentId, b.Discriminator, b.GetKind(), b.GetPurpose(), b.GetEnabled()); e != nil {
			return e
		}
	} else if b.GetEnabled() {
		if e := c.exec("UPDATE device_channels SET ever_enabled=true WHERE id=$1 AND NOT ever_enabled", x.ChannelId); e != nil {
			return e
		}
	}
	return c.exec("INSERT INTO device_channel_versions(channel_id,version,valid_from,data) VALUES($1,$2,$3,$4)", x.ChannelId, x.Version, x.ValidFrom.AsTime(), wire(x))
}
func (c *change) changeChannel(q *pb.PreviewChannelChangeRequest) error {
	if q.Action == "CREATE" {
		if q.Channel != nil || len(q.ChangedFields) > 0 || len(q.EndMetrics) > 0 || q.Draft == nil {
			return invalid("channel")
		}
		err := c.generate(&pb.PreviewChannelGenerationRequest{Target: q.Target, ValidFrom: q.ValidFrom, Reason: q.Reason, ManualDifference: q.ManualDifference, Rows: []*pb.GenerationRow{{RowNumber: 1, Channel: q.Draft, Metrics: q.AddMetrics}}})
		if err == nil && c.view.Channels == 0 {
			return conflict("CODE_TAKEN", "code")
		}
		return err
	}
	f, e := c.start(q.Target, q.Reason, q.ValidFrom)
	if e != nil {
		return e
	}
	old, e := f.channel(q.Channel)
	if e != nil {
		return e
	}
	at := q.ValidFrom
	id := old.ChannelId
	if !at.AsTime().After(old.ValidFrom.AsTime()) {
		return conflict("INTERVAL_CONFLICT", "validFrom")
	}
	next := proto.CloneOf(old)
	next.Metrics = nil
	next.ValidFrom = at
	next.Version++
	b := next.Configuration
	if q.Action != "SWITCH" && (len(q.EndMetrics)+len(q.AddMetrics) > 0) {
		return invalid("metrics")
	}
	if !has(q.Action, "UPDATE", "SWITCH") && (q.Draft != nil || len(q.ChangedFields) > 0) {
		return invalid("draft")
	}
	affects := q.Action != "UPDATE" || slices.Contains(q.ChangedFields, pb.ChannelField_CHANNEL_FIELD_PARAMETERS)
	combined := len(q.EndMetrics)+len(q.AddMetrics) > 0 || q.Action == "SWITCH" && len(old.Metrics) > 0
	if e = c.require(c.requirements(f, id, a.ChannelManage, combined, affects)...); e != nil {
		return e
	}
	if affects && !f.afterDependencies(old, at.AsTime()) {
		return conflict("INTERVAL_CONFLICT", "validFrom")
	}
	row := &pb.AcquisitionRow{Action: q.Action, ValidFrom: at, RowNumber: 1, PreviousChannel: old, Channel: next, ChannelCode: b.Code}
	switch q.Action {
	case "DELETE":
		if b.GetEnabled() || f.ever[id] || f.used[id] {
			return conflict("ACQUISITION_IN_USE", "channelId")
		}
		row.Channel = nil
	case "ENABLE", "DISABLE":
		b.Enabled = ptr(q.Action == "ENABLE")
	case "UPDATE", "SWITCH":
		if e = channelPatch(b, q); e != nil {
			return e
		}
	default:
		return invalid("action")
	}
	if _, e = c.library(); e != nil {
		return e
	}
	if e = c.validatePosition(f, b, at, true); e != nil {
		return e
	}
	if q.Action != "DELETE" && proto.Equal(b, old.Configuration) {
		c.add(row, nil)
		return nil
	}
	var added, closed []*pb.DeviceMetric
	if q.Action == "SWITCH" {
		selected := modeOf(b.Modes, b.GetMode())
		// A mode that changes the physical connection requires a separate
		// disconnect. Compatible modes can retain the real connection.
		if w := f.connections[id]; w != nil && c.matching(next, c.devices[w.PeerId]) != "" {
			return conflict("CONNECTION_OCCUPIED", "channelId")
		}
		exclude := map[string]bool{}
		for _, t := range q.EndMetrics {
			m := f.active[t.MetricId]
			if m == nil || m.GetChannelId() != id || exclude[t.MetricId] {
				return invalid("endMetrics")
			}
			if m.Version != t.ExpectedVersion {
				return changed()
			}
			if !at.AsTime().After(m.ValidFrom.AsTime()) {
				return conflict("INTERVAL_CONFLICT", "validFrom")
			}
			exclude[t.MetricId] = true
			closed = append(closed, m)
		}
		for _, m := range old.Metrics {
			if !exclude[m.MetricId] && selected.GetComplete() && !outputAllowed(selected, m.Standard.StandardId, m.Definition.GetNature()) {
				return conflict("MODE_MISMATCH", "endMetrics")
			}
		}
		added, e = c.outputs(f, next, q.AddMetrics, at, &pb.AcquisitionSource{Manual: true}, q.GetManualDifference(), exclude, row)
		if e != nil {
			return e
		}
		if len(added)+len(old.Metrics)-len(closed) > 32 {
			return invalid("metrics")
		}
		row.PreviousMetrics = closed
		c.view.ChannelMetrics = int32(len(added) + len(closed))
	}
	row.Changes = []*pb.Difference{delta("configuration", wire(old.Configuration), wire(b))}
	c.view.Channels = 1
	c.add(row, func() error {
		if e := c.exec("UPDATE device_channel_versions SET valid_to=$2 WHERE channel_id=$1 AND valid_to IS NULL", id, at.AsTime()); e != nil {
			return e
		}
		if q.Action == "DELETE" {
			return c.exec("UPDATE device_channels SET deleted_at=$2 WHERE id=$1", id, c.now)
		}
		if e := c.storeChannel(next); e != nil {
			return e
		}
		for _, m := range closed {
			if e := c.closeMetric(m, at, true); e != nil {
				return e
			}
			m.ValidTo = at
		}
		for _, m := range added {
			if e := c.storeMetric(m); e != nil {
				return e
			}
		}
		row.Metrics = added
		return nil
	})
	return nil
}
func (c *change) outputs(f *facts, ch *pb.AcquisitionChannel, items []*pb.MetricDraft, at *instant, src *pb.AcquisitionSource, manual bool, exclude map[string]bool, row *pb.AcquisitionRow) ([]*pb.DeviceMetric, error) {
	var out []*pb.DeviceMetric
	seen := map[string]bool{}
	uses := map[metricUse]bool{}
	for _, b := range items {
		x, e := c.createMetric(f, ch, b, at, src, manual, exclude, row)
		if e != nil {
			return nil, e
		}
		k := b.GetMetricKey()
		if seen[k] {
			return nil, conflict("INTERVAL_CONFLICT", "metricKey")
		}
		seen[k] = true
		if x != nil {
			use := useOf(ch.GetChannelId(), x.Standard.StandardId, b.GetPurpose())
			if uses[use] {
				return nil, invalid("purpose")
			}
			uses[use] = true
			out = append(out, x)
			row.MetricDrafts = append(row.MetricDrafts, b)
		}
	}
	return out, nil
}
func (c *change) generate(q *pb.PreviewChannelGenerationRequest) error {
	if len(q.Rows) > 100 || len(q.Rows)+len(q.LocalMetrics) == 0 || len(q.LocalMetrics) > 64 {
		return invalid("rows")
	}
	f, e := c.start(q.Target, q.Reason, q.ValidFrom)
	if e != nil {
		return e
	}
	if _, e = c.library(); e != nil {
		return e
	}
	cap := c.capabilities[f.owner.ModelID]
	if q.Model != nil {
		if cap == nil || !proto.Equal(q.Model, cap.Target) || q.GetExpectedRevision() != cap.Revision {
			return changed()
		}
		if !cap.Usable {
			return conflict("MODEL_NOT_SELECTABLE", "model")
		}
		if len(q.Rows) > 0 && q.GetSchemeKey() == "" || q.GetManualDifference() {
			return invalid("schemeKey")
		}
	} else if q.ExpectedRevision != nil || q.SchemeKey != nil {
		return invalid("model")
	}
	count := len(q.LocalMetrics)
	seen := map[int32]bool{}
	codes := map[string]bool{}
	var last int32
	for _, g := range q.Rows {
		if g.RowNumber < 1 || seen[g.RowNumber] || g.Channel == nil {
			return invalid("rowNumber")
		}
		seen[g.RowNumber] = true
		count += len(g.Metrics)
		last = max(last, g.RowNumber)
	}
	if count > 400 {
		return invalid("metrics")
	}
	if len(q.LocalMetrics) > 0 {
		q.Rows = append(q.Rows, &pb.GenerationRow{RowNumber: last + 1, Metrics: q.LocalMetrics})
	}
	for _, g := range q.Rows {
		if e = c.generationRow(f, q, g, cap, codes); e != nil {
			if e = c.block(g.RowNumber, "CREATE", e, len(q.Rows) > 1); e != nil {
				return e
			}
		}
	}
	return nil
}
func (c *change) generationRow(f *facts, q *pb.PreviewChannelGenerationRequest, g *pb.GenerationRow, cap *pb.ModelCapability, codes map[string]bool) error {
	row := &pb.AcquisitionRow{RowNumber: g.RowNumber, Action: "CREATE", ValidFrom: q.ValidFrom}
	src := &pb.AcquisitionSource{Manual: q.Model == nil}
	if q.Model != nil {
		src.ModelId = &q.Model.ModelId
		src.Revision = q.ExpectedRevision
		src.SchemeKey = q.SchemeKey
		src.GroupKey = g.GroupKey
	}
	var ch *pb.AcquisitionChannel
	var id string
	b := g.Channel
	if b != nil {
		code := strings.ToUpper(strings.TrimSpace(b.GetCode()))
		b.Code = &code
		row.ChannelCode = &code
		if codes[code] {
			return conflict("CODE_TAKEN", "code")
		}
		codes[code] = true
		if q.Model != nil {
			group := groupFor(cap, q.GetSchemeKey(), g.GetGroupKey(), code)
			if group == nil || g.GetGroupKey() == "" {
				return conflict("MODE_MISMATCH", "groupKey")
			}
			if b.Kind != nil && b.GetKind() != group.Kind || b.Purpose != nil && b.GetPurpose() != group.Purpose {
				return conflict("MODE_MISMATCH", "purpose")
			}
			b.Modes = group.Modes
			b.Kind = &group.Kind
			b.Purpose = &group.Purpose
			if b.Mode == nil {
				b.Mode = &group.DefaultMode
			}
			if b.Name == nil {
				b.Name = &code
			}
			if group.Kind == "LOGICAL" {
				parent := f.codes[group.GetParentCode()]
				if parent == nil {
					return invalid("parentCode")
				}
				b.ParentId = &parent.ChannelId
				if b.Discriminator == nil {
					b.Discriminator = ptr(group.GetDiscriminatorPrefix() + strings.TrimPrefix(code, group.Prefix))
				}
			}
		} else if g.GroupKey != nil {
			return invalid("groupKey")
		}
		ch = f.codes[code]
		id = ch.GetChannelId()
		if e := c.validatePosition(f, b, q.ValidFrom, ch != nil || q.Model != nil); e != nil {
			return e
		}
		src.ModeKey = b.Mode
		if ch != nil {
			if !proto.Equal(ch.Configuration, b) {
				return conflict("CODE_TAKEN", "code")
			}
			row.Channel = ch
		} else {
			if f.reserved[code] {
				return conflict("CODE_TAKEN", "code")
			}
			if b.GetKind() == "PHYSICAL" && f.physical >= 512 || b.GetKind() == "LOGICAL" && f.logical >= 1024 {
				return conflict("ACQUISITION_LIMIT", "code")
			}
			ch = &pb.AcquisitionChannel{DeviceId: f.owner.ID, Version: 1, ValidFrom: q.ValidFrom, Source: src, Configuration: b}
			if diff := comparison(cap, ch, nil); diff != "" {
				if !q.GetManualDifference() {
					return conflict("MODE_MISMATCH", "mode")
				}
				ch.Difference = &diff
				c.warning(row, "手工登记现场差异："+diff)
			}
			row.ChannelDraft = b
		}
	}
	if e := c.require(c.requirements(f, id, a.ChannelManage, len(g.Metrics) > 0, len(g.Metrics) > 0)...); e != nil {
		return e
	}
	added, e := c.outputs(f, ch, g.Metrics, q.ValidFrom, src, q.GetManualDifference(), nil, row)
	if e != nil {
		return e
	}
	if id != "" && len(added) != 0 && !f.afterWiring(id, q.ValidFrom.AsTime()) {
		return conflict("INTERVAL_CONFLICT", "validFrom")
	}
	if ch == nil {
		local := 0
		for _, m := range f.metrics {
			if m.ChannelId == nil {
				local++
			}
		}
		if local+len(added) > 64 {
			return invalid("localMetrics")
		}
		c.view.LocalMetrics += int32(len(added))
	} else {
		if len(ch.Metrics)+len(added) > 32 {
			return invalid("metrics")
		}
		if id == "" {
			c.view.Channels++
			if b.GetKind() == "PHYSICAL" {
				f.physical++
			} else {
				f.logical++
			}
			f.positions = append(f.positions, ch)
		}
		c.view.ChannelMetrics += int32(len(added))
	}
	if len(added) == 0 && (ch == nil || id != "") {
		c.add(row, nil)
		return nil
	}
	row.Changes = append(row.Changes, delta("metrics", "", fmt.Sprint(len(added))))
	c.add(row, func() error {
		if ch != nil && id == "" {
			if e := c.storeChannel(ch); e != nil {
				return e
			}
			row.Channel = ch
		}
		for _, m := range added {
			m.ChannelId = nonempty(ch.GetChannelId())
			if e := c.storeMetric(m); e != nil {
				return e
			}
		}
		row.Metrics = added
		return nil
	})
	return nil
}
