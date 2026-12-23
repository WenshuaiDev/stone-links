package catalog

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	pb "stone-links/server/gen/device/v1"
	a "stone-links/server/internal/access"
	pg "stone-links/server/internal/modules/device/adapter/postgres"
	in "stone-links/server/internal/modules/identity/port/inbound"
)

var childKey = regexp.MustCompile("^[a-zA-Z0-9_-]{1,64}$")

func validateChildren(items []*pb.SplitChild) (map[string]*pb.TypeInput, error) {
	if len(items) < 1 || len(items) > 100 {
		return nil, invalid("children")
	}
	children := map[string]*pb.TypeInput{}
	names := map[string]bool{}
	for _, c := range items {
		if !childKey.MatchString(c.GetChildKey()) || children[c.ChildKey] != nil {
			return nil, invalid("childKey")
		}
		input, err := validateType(c.Input)
		if err != nil {
			return nil, err
		}
		key := strings.Map(func(r rune) rune {
			if r >= 'a' && r <= 'z' {
				return r - 32
			}
			return r
		}, input.Name)
		if names[key] {
			return nil, conflict("TYPE_NAME_TAKEN", "children")
		}
		names[key] = true
		children[c.ChildKey] = input
	}
	return children, nil
}

type draft struct {
	input    *pb.BeginTypeSplitRequest
	children map[string]*pb.TypeInput
	stamp    string
	count    int64
}

func (t transaction) draft(id string, lock, allowClosed bool) (*draft, error) {
	q := `SELECT tree_input,collection_stamp,model_count,source_digest,consumed,expires_at<=clock_timestamp()
 FROM device_split_drafts WHERE id=$1 AND actor_id=$2 AND session_digest=$3`
	if lock {
		q += " FOR UPDATE"
	}
	x := &draft{input: new(pb.BeginTypeSplitRequest)}
	var data []byte
	var access string
	var closed, expired bool
	err := t.row(q, id, t.actor(), in.SessionKey(t.ctx)).Scan(&data, &x.stamp, &x.count, &access, &closed, &expired)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, missing()
	}
	if err != nil {
		return nil, err
	}
	if access != sources(t.plan) {
		return nil, stale()
	}
	if !allowClosed && (closed || expired) {
		return nil, conflict("TASK_EXPIRED", "draftId")
	}
	if err = proto.Unmarshal(data, x.input); err != nil {
		return nil, err
	}
	x.children, err = validateChildren(x.input.Children)
	return x, err
}

func (t transaction) collection(id string) (int64, string, error) {
	var count int64
	var stamp string
	err := t.row(`SELECT count(*),coalesce(string_agg(id::text||':'||version::text,',' ORDER BY id),'')
 FROM device_models WHERE type_id=$1 AND deleted_at IS NULL`, id).Scan(&count, &stamp)
	return count, digest(stamp), err
}

func (s *Service) BeginTypeSplit(ctx context.Context, v in.View, p in.Plan, msg proto.Message) (proto.Message, error) {
	t := borrow(ctx, v, p)
	r := msg.(*pb.BeginTypeSplitRequest)
	op, replay, err := t.begin(r, "", "")
	if err != nil {
		return nil, err
	}
	if replay {
		x, err := t.draft(op.Target, false, true)
		if err != nil {
			return nil, err
		}
		return &pb.BeginTypeSplitResponse{Receipt: receipt(op), DraftId: op.Target, CollectionStamp: x.stamp, ModelCount: x.count}, nil
	}
	if !required(r.Reason, 256) {
		return nil, invalid("reason")
	}
	if _, err = validateChildren(r.Children); err != nil {
		return nil, err
	}
	parent, err := t.typeTarget(r.Target)
	if err != nil {
		return nil, err
	}
	if !parent.Leaf || !parent.Available || len(parent.PathIds) >= 12 {
		return nil, conflict("TYPE_UNAVAILABLE", "target")
	}
	count, stamp, err := t.collection(parent.TypeId)
	if err != nil {
		return nil, err
	}
	if count == 0 {
		return nil, conflict("INVALID_STATE", "target")
	}
	id := uuid.NewString()
	data, err := proto.Marshal(r)
	if err != nil {
		return nil, err
	}
	err = t.exec(`INSERT INTO device_split_drafts(id,actor_id,session_digest,tree_input,collection_stamp,model_count,source_digest,expires_at)
 VALUES($1,$2,$3,$4,$5,$6,$7,clock_timestamp()+interval '30 minutes')`, id, t.actor(), in.SessionKey(ctx), data, stamp, count, sources(t.plan))
	if err != nil {
		return nil, err
	}
	rec, err := t.finish(op, id, "device.split", "DRAFT", 1)
	return &pb.BeginTypeSplitResponse{Receipt: rec, DraftId: id, CollectionStamp: stamp, ModelCount: count}, err
}

func (s *Service) PutTypeSplitPart(ctx context.Context, v in.View, p in.Plan, msg proto.Message) (proto.Message, error) {
	t := borrow(ctx, v, p)
	r := msg.(*pb.PutTypeSplitPartRequest)
	op, replay, err := t.begin(r, "", "")
	if err != nil {
		return nil, err
	}
	x, err := t.draft(r.DraftId, true, replay)
	if err != nil {
		return nil, err
	}
	if r.Part < 1 || int64(r.Part) > x.count || len(r.Assignments) == 0 || len(r.Assignments) > 200 {
		return nil, invalid("part")
	}
	seen := map[string]bool{}
	for _, row := range r.Assignments {
		m := row.GetModel()
		if x.children[row.GetChildKey()] == nil || !valid(m.GetModelId()) || seen[m.GetModelId()] || m.ExpectedVersion < 1 || m.CatalogStamp == "" {
			return nil, invalid("assignments")
		}
		seen[m.ModelId] = true
	}
	if !replay {
		// Compare the segment itself, not the operation ID used for its transmission.
		content, err := proto.Marshal(&pb.PutTypeSplitPartRequest{Part: r.Part, Assignments: r.Assignments})
		if err != nil {
			return nil, err
		}
		err = t.exec("INSERT INTO device_split_parts(draft_id,part,content) VALUES($1,$2,$3) ON CONFLICT DO NOTHING", r.DraftId, r.Part, content)
		if err != nil {
			return nil, err
		}
		var saved []byte
		if err = t.row("SELECT content FROM device_split_parts WHERE draft_id=$1 AND part=$2", r.DraftId, r.Part).Scan(&saved); err != nil {
			return nil, err
		}
		if !bytes.Equal(saved, content) {
			return nil, conflict("OPERATION_MISMATCH", "part")
		}
		if err = t.exec("UPDATE device_split_drafts SET expires_at=clock_timestamp()+interval '30 minutes' WHERE id=$1", r.DraftId); err != nil {
			return nil, err
		}
	}
	var parts []byte
	if err = t.row("SELECT json_agg(part ORDER BY part) FROM device_split_parts WHERE draft_id=$1", r.DraftId).Scan(&parts); err != nil {
		return nil, err
	}
	out := &pb.PutTypeSplitPartResponse{Part: r.Part}
	if err = json.Unmarshal(parts, &out.ReceivedParts); err != nil {
		return nil, err
	}
	if replay {
		out.Receipt = receipt(op)
	} else {
		out.Receipt, err = t.finish(op, r.DraftId, "device.split", "PART", int64(len(out.ReceivedParts))+1)
	}
	return out, err
}

func (t transaction) assignments(x *draft, r *pb.PreviewTypeSplitRequest) (map[string]*pb.SplitAssignment, error) {
	if r.TotalParts <= 0 || int64(r.TotalParts) > x.count {
		return nil, invalid("totalParts")
	}
	rows, err := t.rows("SELECT part,content FROM device_split_parts WHERE draft_id=$1 ORDER BY part", r.DraftId)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	assignments := map[string]*pb.SplitAssignment{}
	var received int32
	for rows.Next() {
		var part int32
		var data []byte
		if err = rows.Scan(&part, &data); err != nil {
			return nil, err
		}
		received++
		if part != received {
			return nil, invalid("totalParts")
		}
		batch := new(pb.PutTypeSplitPartRequest)
		if err = proto.Unmarshal(data, batch); err != nil {
			return nil, err
		}
		for _, row := range batch.Assignments {
			if assignments[row.Model.ModelId] != nil || x.children[row.ChildKey] == nil {
				return nil, invalid("assignments")
			}
			assignments[row.Model.ModelId] = row
		}
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if r.TotalParts != received || int64(len(assignments)) != x.count {
		return nil, invalid("assignments")
	}
	return assignments, nil
}

type splitChange struct {
	*draft
	parent  *pb.DeviceType
	preview *pb.CatalogPreview
	proof   string
}

func (t transaction) prepareSplit(r *pb.PreviewTypeSplitRequest, lock bool) (*splitChange, error) {
	x, err := t.draft(r.DraftId, lock, false)
	if err != nil {
		return nil, err
	}
	parent, err := t.typeTarget(x.input.Target)
	if err != nil {
		return nil, err
	}
	if !parent.Leaf || !parent.Available || len(parent.PathIds) >= 12 {
		return nil, conflict("TYPE_UNAVAILABLE", "target")
	}
	count, stamp, err := t.collection(parent.TypeId)
	if err != nil {
		return nil, err
	}
	if count != x.count || stamp != x.stamp {
		return nil, stale()
	}
	assignments, err := t.assignments(x, r)
	if err != nil {
		return nil, err
	}
	preview := &pb.CatalogPreview{Summary: "细分类型并一次性归入全部型号", AffectedModels: &count, Unassigned: ptr(int64(0)),
		Warnings: []string{"影响所有关联设备，数量仅显示你有权查看的部分。直接分类和退役档案留在原路径。"}}
	for _, c := range x.input.Children {
		preview.Changes = append(preview.Changes, &pb.Difference{Field: "child", Before: path(parent.PathNames), After: path(append(slices.Clone(parent.PathNames), x.children[c.ChildKey].Name))})
	}
	visible := map[string]int64{}
	if t.has(a.DeviceRead) {
		filter, args, err := t.devices(2)
		if err != nil {
			return nil, err
		}
		rows, err := t.rows(`SELECT CASE WHEN d.status='RETIRED' THEN NULL ELSE d.model_id END,count(*)
  FROM devices d LEFT JOIN device_models m ON d.model_id=m.id
  WHERE d.deleted_at IS NULL AND coalesce((d.retired_catalog->>'typeId')::uuid,d.direct_type_id,m.type_id)=$1
   AND `+filter+" GROUP BY 1", append([]any{parent.TypeId}, args...)...)
		if err != nil {
			return nil, err
		}
		var retained, affected int64
		for rows.Next() {
			var id *string
			var n int64
			if err = rows.Scan(&id, &n); err != nil {
				rows.Close()
				return nil, err
			}
			if id == nil {
				retained = n
			} else {
				visible[*id] = n
				affected += n
			}
		}
		rows.Close()
		if err = rows.Err(); err != nil {
			return nil, err
		}
		preview.RetainedDevices = &retained
		preview.AffectedDevices = &affected
	}
	rows, err := t.rows("SELECT id,version,catalog_stamp,code,name,status FROM device_model_view WHERE type_id=$1 ORDER BY id", parent.TypeId)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		line := new(pb.SplitPreviewRow)
		var status, stamp string
		var version int64
		if err = rows.Scan(&line.ModelId, &version, &stamp, &line.Code, &line.Name, &status); err != nil {
			return nil, err
		}
		row := assignments[line.ModelId]
		if row == nil || row.Model.ExpectedVersion != version || row.Model.CatalogStamp != stamp {
			return nil, stale()
		}
		line.ChildKey = row.ChildKey
		line.Status = pb.ModelStatus(pb.ModelStatus_value["MODEL_STATUS_"+status])
		line.Before = path(parent.PathNames)
		line.After = line.Before + " / " + x.children[row.ChildKey].Name
		if preview.AffectedDevices != nil {
			line.AffectedDevices = ptr(visible[line.ModelId])
		}
		preview.Assignments = append(preview.Assignments, line)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if int64(len(preview.Assignments)) != x.count {
		return nil, stale()
	}
	return &splitChange{x, parent, preview, digest(preview, x.stamp)}, nil
}

func (s *Service) PreviewTypeSplit(ctx context.Context, v in.View, p in.Plan, msg proto.Message) (proto.Message, error) {
	t := borrow(ctx, v, p)
	r := msg.(*pb.PreviewTypeSplitRequest)
	c, err := t.prepareSplit(r, false)
	if err != nil {
		return nil, err
	}
	c.preview.PreviewToken, c.preview.ExpiresAt, err = s.save(t, r, c.proof, nil)
	return &pb.PreviewTypeSplitResponse{Preview: c.preview}, err
}

// Move all models and append the individual immutable child events in one
// statement. Exactly one authorization transaction owns the whole split.
func (t transaction) classifyAll(c *splitChange, op pg.Operation, parentEvent string, ids map[string]string) error {
	type assignment struct {
		Model, Child string
		Changes      json.RawMessage
	}
	rows := make([]assignment, len(c.preview.Assignments))
	for i, x := range c.preview.Assignments {
		rows[i] = assignment{x.ModelId, ids[x.ChildKey], eventChanges(change(nil, "path", x.Before, x.After))}
	}
	data, err := json.Marshal(rows)
	if err != nil {
		return err
	}
	var n int64
	err = t.row(`WITH source AS (
   SELECT * FROM jsonb_to_recordset($1::jsonb) AS s("Model" uuid,"Child" uuid,"Changes" jsonb)
 ), moved AS (
   UPDATE device_models m SET type_id=s."Child",updated_by=$2,updated_at=clock_timestamp(),version=m.version+1 FROM source s
    WHERE m.id=s."Model" AND m.type_id=$3 AND m.deleted_at IS NULL RETURNING m.id,m.version,s."Changes"
 ), recorded AS (
   INSERT INTO device_catalog_events(model_id,event_type,changes,actor_id,actor_name,reason,request_id,operation_id,client_request_id,version,parent_id)
   SELECT id,'CLASSIFY',"Changes",$2,$4,$5,$6,$7,$8,version,$9 FROM moved RETURNING id,model_id
 ), impacted AS (
   INSERT INTO device_catalog_impacts(event_id,model_id) SELECT id,model_id FROM recorded RETURNING model_id
 ) SELECT count(*) FROM impacted`, data, t.actor(), c.parent.TypeId, t.actorName(), strings.TrimSpace(c.input.Reason),
		op.Request, op.ID, op.Client, parentEvent).Scan(&n)
	if err != nil {
		return err
	}
	if n != c.count {
		return stale()
	}
	return nil
}
func (s *Service) SplitDeviceType(ctx context.Context, v in.View, p in.Plan, msg proto.Message) (proto.Message, error) {
	t := borrow(ctx, v, p)
	r := msg.(*pb.SplitDeviceTypeRequest)
	op, replay, err := t.begin(r, r.PreviewToken, "")
	if err != nil {
		return nil, err
	}
	if replay {
		children, err := t.splitResults(op.ID)
		return &pb.SplitDeviceTypeResponse{Receipt: receipt(op), Children: children}, err
	}
	input := new(pb.PreviewTypeSplitRequest)
	f, err := s.load(t, r.PreviewToken, input)
	if err != nil {
		return nil, err
	}
	if err = t.Lock("catalog"); err != nil {
		return nil, err
	}
	c, err := t.prepareSplit(input, true)
	if err != nil {
		return nil, err
	}
	if c.proof != f.Proof {
		return nil, stale()
	}
	if err = t.exec("SELECT id FROM device_models WHERE type_id=$1 AND deleted_at IS NULL ORDER BY id FOR UPDATE", c.parent.TypeId); err != nil {
		return nil, err
	}
	if err = t.exec("UPDATE device_types SET version=version+1,updated_by=$2,updated_at=clock_timestamp() WHERE id=$1", c.parent.TypeId, t.actor()); err != nil {
		return nil, err
	}
	reason := strings.TrimSpace(c.input.Reason)
	parentEvent, err := t.record(op, event{typeID: c.parent.TypeId, action: "SPLIT", reason: reason, changes: c.preview.Changes, version: c.parent.Version + 1})
	if err != nil {
		return nil, err
	}
	out := new(pb.SplitDeviceTypeResponse)
	ids := map[string]string{}
	for _, child := range c.input.Children {
		id, err := t.insertType(c.parent, c.children[child.ChildKey], op, parentEvent, child.ChildKey, reason)
		if err != nil {
			return nil, err
		}
		ids[child.ChildKey] = id
		out.Children = append(out.Children, &pb.SplitChildResult{ChildKey: child.ChildKey, TypeId: id})
	}
	if err = t.classifyAll(c, op, parentEvent, ids); err != nil {
		return nil, err
	}
	if err = t.exec("UPDATE device_split_drafts SET consumed=true WHERE id=$1", input.DraftId); err != nil {
		return nil, err
	}
	if out.Type, err = t.readType(c.parent.TypeId); err != nil {
		return nil, err
	}
	out.Receipt, err = t.finish(op, c.parent.TypeId, a.TypeDomain, "children,typeId", c.parent.Version+1)
	return out, err
}
