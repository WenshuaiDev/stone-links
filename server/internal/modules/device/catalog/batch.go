package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	pb "stone-links/server/gen/device/v1"
	a "stone-links/server/internal/access"
	pg "stone-links/server/internal/modules/device/adapter/postgres"
	"stone-links/server/internal/modules/device/scope"
	in "stone-links/server/internal/modules/identity/port/inbound"
)

type modelBatch struct {
	ID, Reason, Access, RestoreAccess string
	Type                              *pb.TypeTarget
	Items                             []*modelItem
}
type modelItem struct {
	Target  *pb.ModelTarget
	Preview *pb.ItemResult
}
type batchPreviewRequest interface {
	proto.Message
	GetTargets() []*pb.ModelTarget
}
type batchRequest interface {
	confirmation
	GetBatchId() string
	GetContinuation() string
}

func (t transaction) assess(x *pb.DeviceModel, dst *pb.DeviceType, r *pb.ItemResult) {
	reject := func(code, msg string) {
		r.Result = "FAILED"
		r.ReasonCode = opt(code)
		r.Message = opt(msg)
	}
	skip := func(msg string) { r.Result = "SKIPPED"; r.Message = opt(msg) }
	status := strings.TrimPrefix(x.Status.String(), "MODEL_STATUS_")
	r.Result = "READY"
	r.CatalogStamp = x.CatalogStamp
	r.Version = &x.Version
	r.Name = ptr(x.Code + " · " + x.Name)
	switch t.plan.PermissionCode {
	case a.ModelEnable:
		if status == "ENABLED" {
			skip("已启用")
			return
		}
		if len(x.Completeness.RequiredMissing) > 0 {
			fields := map[string]string{"manufacturer": "厂商", "vendorModel": "厂商型号", "type": "可用末级类型", "name": "型号名称", "code": "型号编码"}
			var missing []string
			for _, field := range x.Completeness.RequiredMissing {
				missing = append(missing, fields[field])
			}
			reject("MODEL_INCOMPLETE", "请补齐或恢复"+strings.Join(missing, "、"))
			return
		}
		r.Changes = change(nil, "status", status, "ENABLED")
	case a.ModelDisable:
		if status == "DISABLED" {
			skip("已停用")
			return
		}
		if status != "ENABLED" {
			reject("INVALID_STATE", "待启用型号不可停用")
			return
		}
		r.Changes = change(nil, "status", status, "DISABLED")
	case a.ModelClassify:
		if x.TypeId == dst.TypeId {
			skip("已在目标类型")
			return
		}
		if status == "ENABLED" && !x.Available {
			if len(scope.WithRequirement(t.plan, a.ModelEnable).Branches) == 0 {
				reject("FORBIDDEN", "当前授权不能使型号重新可用")
				return
			}
			r.DifferenceRequired = true
		}
		r.Changes = change(nil, "path", path(x.EffectiveType.PathNames), path(dst.PathNames))
	}
}

func (t transaction) modelCounts(ids []string) (map[string]int64, error) {
	out := map[string]int64{}
	if !t.has(a.DeviceRead) {
		return out, nil
	}
	pred, args, err := t.devices(2)
	if err != nil {
		return nil, err
	}
	rows, err := t.rows(`SELECT d.model_id,count(*) FROM devices d
  WHERE d.model_id=ANY($1::uuid[]) AND d.deleted_at IS NULL AND d.status<>'RETIRED' AND `+pred+" GROUP BY d.model_id", append([]any{ids}, args...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var n int64
		if err = rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		out[id] = n
	}
	return out, rows.Err()
}

func (s *Service) previewBatch(t transaction, r batchPreviewRequest) (*pb.BatchPreview, error) {
	targets := r.GetTargets()
	if len(targets) < 1 || len(targets) > 200 {
		return nil, invalid("targets")
	}
	ids := make([]string, len(targets))
	seen := map[string]bool{}
	for i, x := range targets {
		if !valid(x.GetModelId()) || x.GetExpectedVersion() < 1 || x.GetCatalogStamp() == "" || seen[x.ModelId] {
			return nil, invalid("targets")
		}
		ids[i] = x.ModelId
		seen[x.ModelId] = true
	}
	b := &modelBatch{ID: uuid.NewString(), Access: sources(t.plan)}
	if req, ok := r.(interface{ GetReason() string }); ok {
		if !required(req.GetReason(), 256) {
			return nil, invalid("reason")
		}
		b.Reason = strings.TrimSpace(req.GetReason())
	}
	var dst *pb.DeviceType
	if x, ok := r.(*pb.PreviewModelClassificationRequest); ok {
		b.Type = x.Type
		var err error
		dst, err = t.typeTarget(b.Type)
		if err != nil {
			return nil, err
		}
		if !dst.Leaf || !dst.Available {
			return nil, conflict("TYPE_UNAVAILABLE", "type")
		}
	}
	rows, err := t.models(filter{where: []string{"m.id=ANY($1::uuid[])"}, args: []any{ids}}, "")
	if err != nil {
		return nil, err
	}
	byID := map[string]*pb.DeviceModel{}
	for _, row := range rows {
		byID[row.ModelId] = row
	}
	counts, err := t.modelCounts(ids)
	if err != nil {
		return nil, err
	}
	out := &pb.BatchPreview{BatchId: b.ID, Counts: &pb.Counts{Total: int32(len(ids))}, Warnings: []string{"影响所有关联设备，数量仅显示你有权查看的部分。每个型号独立办理。请核对能力差异，现有采集配置保持不变。"}}
	for i, target := range targets {
		line := &pb.ItemResult{ItemId: uuid.NewString(), Position: int32(i + 1), ModelId: &target.ModelId}
		current := byID[target.ModelId]
		switch {
		case current == nil:
			line.Result = "FAILED"
			line.ReasonCode = opt("TARGET_NOT_FOUND")
			line.Message = opt("型号不存在或已删除")
		case current.Version != target.ExpectedVersion || current.CatalogStamp != target.CatalogStamp:
			line.Result = "FAILED"
			line.ReasonCode = opt("VERSION_CONFLICT")
			line.Message = opt("型号或分类已变化")
		default:
			t.assess(current, dst, line)
		}
		switch line.Result {
		case "FAILED":
			out.Counts.Failed++
		case "SKIPPED":
			out.Counts.Skipped++
		case "READY":
			out.Counts.Ready++
			if t.has(a.DeviceRead) {
				line.Message = opt(fmt.Sprintf("影响 %d 台可见在用设备", counts[target.ModelId]))
			}
			if line.DifferenceRequired {
				b.RestoreAccess = sources(scope.WithRequirement(t.plan, a.ModelEnable))
			}
		}
		out.Items = append(out.Items, line)
		b.Items = append(b.Items, &modelItem{target, line})
	}
	if b.RestoreAccess != "" {
		out.Warnings = append(out.Warnings, "调类后，部分已启用型号将恢复可用。")
	}
	out.Summary = fmt.Sprintf("共 %d 项，可办理 %d 项", out.Counts.Total, out.Counts.Ready)
	out.PreviewToken, out.ExpiresAt, err = s.save(t, r, "", b)
	return out, err
}

func (s *Service) freeze(t transaction, r batchRequest, restore bool) (bool, error) {
	op, replay, err := t.begin(r, r.GetPreviewToken(), r.GetBatchId())
	if err != nil || replay {
		return false, err
	}
	f, err := s.load(t, r.GetPreviewToken(), nil)
	if err != nil {
		return false, err
	}
	b := f.Batch
	if b == nil || b.ID != r.GetBatchId() {
		return false, stale()
	}
	if (b.RestoreAccess != "") != restore {
		return false, invalid("confirmRestore")
	}
	if restore && sources(scope.WithRequirement(t.plan, a.ModelEnable)) != b.RestoreAccess {
		return false, stale()
	}
	items := make([]pg.Item, len(b.Items))
	ids := make([]string, len(items))
	stamps := make([]string, len(items))
	for i, x := range b.Items {
		payload, err := json.Marshal(x)
		if err != nil {
			return false, err
		}
		items[i] = pg.Item{ID: x.Preview.ItemId, Position: x.Preview.Position, Result: "PENDING", Payload: payload}
		ids[i] = x.Target.ModelId
		stamps[i] = x.Preview.CatalogStamp
	}
	b.Items = nil
	metadata, err := json.Marshal(b)
	if err != nil {
		return false, err
	}
	if err = t.CreateBatch(pg.Batch{ID: b.ID, Actor: op.Actor, Operation: op.ID, Action: op.Action, Session: in.SessionKey(t.ctx), Metadata: metadata}, items); err != nil {
		return false, err
	}
	// Never use a client-supplied stamp to label an unverified target. Failed,
	// skipped and pending items retain only their server-side preview stamp.
	err = t.exec(`UPDATE device_batch_items i SET model_id=x.id,model_result_stamp=nullif(x.stamp,'')
 FROM unnest($1::uuid[],$2::text[]) WITH ORDINALITY x(id,stamp,pos)
 WHERE i.batch_id=$3 AND i.position=x.pos`, ids, stamps, b.ID)
	return true, err
}
func (s *Service) claim(ctx context.Context, r batchRequest, restore bool) (pg.Batch, error) {
	var claimed pg.Batch
	cursor := r.GetContinuation()
	err := in.RunModule(ctx, true, func(v in.View, p in.Plan) error {
		in.Result(ctx).SkipAudit = true
		t := borrow(ctx, v, p)
		if cursor == "" {
			started, err := s.freeze(t, r, restore)
			if err != nil || !started {
				return err
			}
		}
		b, err := t.Batch(t.actor(), r.GetBatchId(), p.PermissionCode, cursor, true)
		if err != nil {
			return err
		}
		if b.Operation != r.GetOperationId() {
			return conflict("OPERATION_MISMATCH", "operationId")
		}
		if b.Session != in.SessionKey(ctx) {
			return missing()
		}
		if b.Used {
			return nil
		}
		if b.Expired || b.Stopped != "" {
			return conflict("TASK_EXPIRED", "batchId")
		}
		if b.Busy || b.Cursor != cursor {
			return stale()
		}
		var meta modelBatch
		if err = json.Unmarshal(b.Metadata, &meta); err != nil {
			return err
		}
		if cursor != "" && restore && meta.RestoreAccess == "" {
			return invalid("confirmRestore")
		}
		claimed = b
		claimed.Cursor = uuid.NewString()
		return t.Claim(b.ID, claimed.Cursor)
	})
	return claimed, err
}

func (t transaction) apply(b pg.Batch, meta *modelBatch, item *pg.Item) error {
	var x modelItem
	if err := json.Unmarshal(item.Payload, &x); err != nil {
		return err
	}
	if x.Preview.ItemId != item.ID {
		return fail("DEPENDENCY_UNAVAILABLE")
	}
	id := x.Target.ModelId
	audit := in.AuditFrom(t.ctx)
	item.Request, item.Client = audit.RequestID, audit.ClientRequestID
	eventMeta := in.Result(t.ctx)
	*eventMeta = in.ModuleResult{OperationID: b.Operation, BatchID: b.ID, ItemID: item.ID, TargetType: a.ModelDomain, TargetID: id, Category: "SECURITY"}
	if x.Preview.Result == "FAILED" {
		switch code := x.Preview.GetReasonCode(); code {
		case "TARGET_NOT_FOUND", "FORBIDDEN", "VERSION_CONFLICT":
			return fail(code)
		default:
			return conflict(code, "target")
		}
	}
	if err := t.Lock("catalog"); err != nil {
		return err
	}
	if err := t.exec("SELECT id FROM device_models WHERE id=$1 FOR UPDATE", id); err != nil {
		return err
	}
	old, err := t.modelTarget(x.Target)
	if err != nil {
		return err
	}
	var dst *pb.DeviceType
	if meta.Type != nil {
		dst, err = t.typeTarget(meta.Type)
		if err != nil {
			return err
		}
		if !dst.Leaf || !dst.Available {
			return conflict("TYPE_UNAVAILABLE", "type")
		}
	}
	check := new(pb.ItemResult)
	t.assess(old, dst, check)
	if check.Result != x.Preview.Result || check.DifferenceRequired != x.Preview.DifferenceRequired {
		return stale()
	}
	if check.DifferenceRequired && sources(scope.WithRequirement(t.plan, a.ModelEnable)) != meta.RestoreAccess {
		return stale()
	}
	if check.Result == "SKIPPED" {
		item.Result = "SKIPPED"
		eventMeta.SkipAudit = true
		return t.Complete(b.ID, *item)
	}
	if check.Result != "READY" {
		return stale()
	}
	action := strings.ToUpper(strings.TrimPrefix(b.Action, "device.model."))
	if dst != nil {
		err = t.exec("UPDATE device_models SET type_id=$2,version=version+1,updated_by=$3,updated_at=clock_timestamp() WHERE id=$1", id, dst.TypeId, t.actor())
	} else {
		err = t.exec("UPDATE device_models SET status=$2,version=version+1,updated_by=$3,updated_at=clock_timestamp() WHERE id=$1", id, check.Changes[0].After, t.actor())
	}
	if err != nil {
		return err
	}
	item.Version = old.Version + 1
	item.Result = "SUCCESS"
	eventMeta.Summary = fields(check.Changes, action)
	eventMeta.VersionBefore = old.Version
	eventMeta.VersionAfter = item.Version
	_, err = t.record(pg.Operation{ID: b.Operation, Batch: b.ID}, event{modelID: id, itemID: item.ID, version: item.Version, action: action, reason: meta.Reason, changes: check.Changes})
	if err != nil {
		return err
	}
	// Successful writes change the model stamp. Capture its committed display
	// projection with the result, while this transaction still holds the lock.
	return t.row(`UPDATE device_batch_items i
 SET result='SUCCESS',request_id=$3,client_request_id=$4,version=m.version,
     payload=NULL,model_result_stamp=m.catalog_stamp
 FROM device_model_view m
 WHERE i.batch_id=$1 AND i.item_id=$2 AND i.result='PENDING'
   AND m.id=i.model_id AND m.id=$5 AND m.version=$6
 RETURNING i.item_id`, b.ID, item.ID, item.Request, item.Client, id, item.Version).Scan(&item.ID)
}
func recordFailure(ctx context.Context, b pg.Batch, item pg.Item, issue *in.Error) error {
	return in.RunModule(ctx, true, func(v in.View, p in.Plan) error {
		in.Result(ctx).SkipAudit = true
		t := borrow(ctx, v, p)
		live, err := t.Batch(t.actor(), b.ID, b.Action, "", true)
		if err != nil {
			return err
		}
		if b.Cursor != live.Cursor || live.Session != in.SessionKey(ctx) {
			return stale()
		}
		next, err := t.Next(b.ID)
		if err != nil || next == nil || next.ID != item.ID {
			return err
		}
		item.Result = "FAILED"
		item.Reason = issue.Reason
		if issue.DetailCode != "" {
			item.Reason = issue.DetailCode
		}
		if issue.Reason == "OUTCOME_UNKNOWN" {
			item.Result = "UNKNOWN"
		}
		item.Field = issue.Field
		item.Version = 0
		return t.Complete(b.ID, item)
	})
}

func process(ctx context.Context, b pg.Batch) error {
	var meta modelBatch
	if err := json.Unmarshal(b.Metadata, &meta); err != nil {
		return err
	}
	stop := ""
	deadline := time.Now().Add(3500 * time.Millisecond)
	if at, ok := ctx.Deadline(); ok && at.Add(-600*time.Millisecond).Before(deadline) {
		deadline = at.Add(-600 * time.Millisecond)
	}
	for i := 0; i < 20 && time.Now().Before(deadline); i++ {
		var item *pg.Item
		err := in.RunModule(ctx, true, func(v in.View, p in.Plan) error {
			in.Result(ctx).SkipAudit = true
			t := borrow(ctx, v, p)
			live, err := t.Batch(t.actor(), b.ID, b.Action, "", true)
			if err != nil {
				return err
			}
			if live.Cursor != b.Cursor || live.Session != in.SessionKey(ctx) {
				return stale()
			}
			if live.Expired {
				stop = "TASK_EXPIRED"
				return nil
			}
			if sources(p) != meta.Access {
				stop = "FORBIDDEN"
				return nil
			}
			item, err = t.Next(b.ID)
			if err != nil || item == nil {
				return err
			}
			return t.apply(b, &meta, item)
		})
		if err != nil {
			var issue *in.Error
			if item == nil || !errors.As(err, &issue) || ctx.Err() != nil {
				return err
			}
			if err = recordFailure(ctx, b, *item, issue); err != nil {
				return err
			}
			if issue.Reason == "OUTCOME_UNKNOWN" || issue.Reason == "DEPENDENCY_UNAVAILABLE" {
				stop = issue.Reason
				break
			}
		}
		if item == nil {
			break
		}
	}
	return in.RunModule(ctx, true, func(v in.View, p in.Plan) error {
		in.Result(ctx).SkipAudit = true
		return pg.From(ctx, v).Release(b, stop)
	})
}

var resultHints = map[string]string{
	"MODEL_INCOMPLETE":       "请补齐厂商、厂商型号，并检查末级类型是否可用。",
	"INVALID_STATE":          "当前状态不允许该操作。",
	"VERSION_CONFLICT":       "型号或分类已更新，请重新核对。",
	"PREVIEW_STALE":          "预览已失效，请重新核对。",
	"TYPE_UNAVAILABLE":       "目标分类当前不可用。",
	"TARGET_NOT_FOUND":       "目标不存在或已删除。",
	"FORBIDDEN":              "当前没有办理资格。",
	"DEPENDENCY_UNAVAILABLE": "服务暂时不可用，请核对进度。",
	"OUTCOME_UNKNOWN":        "结果待核对，请勿重复提交。",
}

func (t transaction) results(id, action string, page page) (*pb.BatchResult, error) {
	b, err := t.Batch(t.actor(), id, action, "", false)
	if err != nil {
		return nil, err
	}
	counts, err := t.Counts(id)
	if err != nil {
		return nil, err
	}
	c := &pb.Counts{Success: counts["SUCCESS"], Pending: counts["PENDING"], Failed: counts["FAILED"], Skipped: counts["SKIPPED"], Unknown: counts["UNKNOWN"]}
	c.Total = c.Success + c.Pending + c.Failed + c.Skipped + c.Unknown
	out := &pb.BatchResult{BatchId: id, OperationId: b.Operation, Action: action, Counts: c, Status: "COMPLETED", Page: page.number, PageSize: page.size}
	if c.Pending > 0 {
		switch {
		case b.Expired || b.Stopped != "" || in.SessionKey(t.ctx) != b.Session:
			out.Status = "STOPPED"
			out.Message = opt("办理已停止，请核对后重新选择未执行项。")
		default:
			out.Status = "PROCESSING"
			if !b.Busy {
				out.Continuation = opt(b.Cursor)
			}
		}
	}
	rows, err := t.rows(`SELECT i.item_id,i.position,i.model_id,i.result,i.reason_code,i.field,i.request_id,i.version,
    m.code||' · '||m.name
 FROM device_batch_items i LEFT JOIN device_model_view m ON m.id=i.model_id AND m.catalog_stamp=i.model_result_stamp
 WHERE i.batch_id=$1 ORDER BY i.position`+page.suffix(), id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		x := new(pb.ItemResult)
		if err = rows.Scan(&x.ItemId, &x.Position, &x.ModelId, &x.Result, &x.ReasonCode, &x.Field, &x.RequestId, &x.Version, &x.Name); err != nil {
			return nil, err
		}
		if x.Result == "SKIPPED" {
			x.Message = opt("已达到目标，无需重复办理。")
		} else {
			x.Message = opt(resultHints[x.GetReasonCode()])
		}
		out.Items = append(out.Items, x)
	}
	return out, rows.Err()
}
func (s *Service) runBatch(ctx context.Context, r batchRequest, restore bool) (*pb.BatchResult, error) {
	if !valid(r.GetOperationId()) || !valid(r.GetBatchId()) {
		return nil, invalid("batchId")
	}
	if (r.GetPreviewToken() == "") == (r.GetContinuation() == "") || r.GetContinuation() != "" && !valid(r.GetContinuation()) {
		return nil, invalid("continuation")
	}
	b, err := s.claim(ctx, r, restore)
	if err != nil {
		return nil, err
	}
	if b.ID != "" {
		if err = process(ctx, b); err != nil {
			return nil, err
		}
	}
	var out *pb.BatchResult
	err = in.RunModule(ctx, false, func(v in.View, p in.Plan) error {
		var err error
		out, err = borrow(ctx, v, p).results(r.GetBatchId(), p.PermissionCode, page{1, 20})
		return err
	})
	return out, err
}
