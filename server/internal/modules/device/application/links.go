package application

import (
	"context"
	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"
	"slices"

	pb "stone-links/server/gen/device/v1"
	a "stone-links/server/internal/access"
	pg "stone-links/server/internal/modules/device/adapter/postgres"
	d "stone-links/server/internal/modules/device/domain"
	in "stone-links/server/internal/modules/identity/port/inbound"
)

const batchLink = "BATCH_BIND_MODEL"
const acquisitionNotice = "请核对型号能力与已有采集配置的差异。现有通道、指标和接线保持不变。"

func selectedModel(db pg.Store, t *pb.ModelTarget) (pg.Option, error) {
	if t == nil || !valid(t.ModelId) || t.ExpectedVersion < 1 || t.CatalogStamp == "" {
		return pg.Option{}, invalid("model")
	}
	o, err := db.Resolve("", t.ModelId)
	if err != nil {
		return o, err
	}
	if o.Version != t.ExpectedVersion || o.Stamp != t.CatalogStamp {
		return o, stale()
	}
	return o, nil
}

func linkProfile(x pg.Device, o pg.Option) (d.Profile, bool) {
	next := x.Profile
	mergeCatalog(&next, o)
	return next, next.TypeID != x.TypeID || next.Manufacturer != x.Manufacturer
}
func linkEvent(action string) string {
	switch action {
	case a.BindModel:
		return "BIND_MODEL"
	case a.ReplaceModel:
		return "REPLACE_MODEL"
	case a.UnbindModel:
		return "UNBIND_MODEL"
	case a.BatchBindModel:
		return batchLink
	}
	return ""
}

func checkLink(p in.Plan, x pg.Device, t *pb.Target, modelID string) error {
	if !allowed(p, x) {
		return fail("FORBIDDEN")
	}
	if !matchesTarget(x, t) {
		return fail("VERSION_CONFLICT")
	}
	if x.Status == d.Retired {
		return conflict("INVALID_STATE", "deviceId")
	}
	if (p.PermissionCode == a.BindModel || p.PermissionCode == a.BatchBindModel) != (x.ModelID == "") || x.ModelID == modelID {
		return conflict("LINK_CHANGED", "modelId")
	}
	return nil
}

func (s *Service) previewLink(ctx context.Context, v in.View, p in.Plan, t *pb.Target, model *pb.ModelTarget, prior, reason string) (*pb.Preview, error) {
	if err := targetOK(t); err != nil {
		return nil, err
	}
	db := pg.From(ctx, v)
	x, err := readOne(db, p, t.DeviceId, false)
	if err != nil {
		return nil, err
	}
	if err := checkLink(p, x, t, model.GetModelId()); err != nil {
		return nil, err
	}
	if prior != x.ModelID {
		return nil, conflict("LINK_CHANGED", "oldModelId")
	}
	reason, ok := d.Text(reason, p.PermissionCode != a.BindModel, 256)
	if !ok {
		return nil, invalid("reason")
	}
	next := x.Profile
	difference := false
	var matches []pg.Match
	if p.PermissionCode == a.UnbindModel {
		next.ModelID, next.ModelName, next.ModelCode, next.VendorModel, next.HardwareVersion = "", "", "", "", ""
	} else {
		o, err := selectedModel(db, model)
		if err != nil {
			return nil, err
		}
		next, difference = linkProfile(x, o)
		matches, err = duplicateFacts(db, next, x, "")
		if err != nil {
			return nil, err
		}
	}
	change := &preview{Target: t, Profile: next, Reason: reason, Matches: fingerprint(matches), OldKey: x.DuplicateKey(), Difference: difference}
	out := &pb.Preview{Changes: changes(x.Diff(next)), EffectiveType: effective(next), ModelSummary: summary(next), Manufacturer: nonempty(next.Manufacturer),
		Summary: "请核对关联前后的类型和型号，设备编码、状态和分组保持不变。", DifferenceRequired: difference, Duplicate: len(matches) > 0}
	if p.PermissionCode == a.UnbindModel {
		out.Summary = "解除后保留当前类型和厂商，不再跟随型号。"
	}
	out.Warnings = append(out.Warnings, acquisitionNotice)
	if len(matches) > 0 {
		visible, err := visibleMatches(db, p, matches)
		if err != nil {
			return nil, err
		}
		out.Matches = visible[next.DuplicateKey()]
		out.Warnings = append(out.Warnings, advice["DUPLICATE_CONFIRM_REQUIRED"])
	}
	out.PreviewToken, out.ExpiresAt, err = s.save(ctx, p, change)
	return out, err
}
func (s *Service) PreviewModelBinding(ctx context.Context, v in.View, p in.Plan, m proto.Message) (proto.Message, error) {
	r := m.(*pb.PreviewModelBindingRequest)
	out, err := s.previewLink(ctx, v, p, r.Target, r.Model, "", "")
	return &pb.PreviewModelBindingResponse{Preview: out}, err
}
func (s *Service) PreviewModelReplacement(ctx context.Context, v in.View, p in.Plan, m proto.Message) (proto.Message, error) {
	r := m.(*pb.PreviewModelReplacementRequest)
	out, err := s.previewLink(ctx, v, p, r.Target, r.Model, r.OldModelId, r.Reason)
	return &pb.PreviewModelReplacementResponse{Preview: out}, err
}
func (s *Service) PreviewModelDetachment(ctx context.Context, v in.View, p in.Plan, m proto.Message) (proto.Message, error) {
	r := m.(*pb.PreviewModelDetachmentRequest)
	out, err := s.previewLink(ctx, v, p, r.Target, nil, r.OldModelId, r.Reason)
	return &pb.PreviewModelDetachmentResponse{Preview: out}, err
}

func saveLink(db pg.Store, p in.Plan, x item, e pg.Event) (int64, error) {
	if err := db.LockCatalog(); err != nil {
		return 0, err
	}
	if x.Profile.ModelID != "" {
		o, err := db.Resolve("", x.Profile.ModelID)
		if err != nil {
			return 0, err
		}
		if o.Stamp != x.Profile.Stamp {
			return 0, stale()
		}
	}
	if err := db.LockDuplicates(x.OldKey, x.Profile.DuplicateKey()); err != nil {
		return 0, err
	}
	old, err := readOne(db, p, x.Target.DeviceId, true)
	if err != nil {
		return 0, err
	}
	if err = checkLink(p, old, x.Target, x.Profile.ModelID); err != nil {
		return 0, err
	}
	if x.Profile.ModelID != "" {
		matches, err := duplicateFacts(db, x.Profile, old, e.BatchID)
		if err != nil {
			return 0, err
		}
		if x.Matches != fingerprint(matches) {
			return 0, stale()
		}
		if len(matches) > 0 && !x.Confirmed {
			return 0, conflict("DUPLICATE_CONFIRM_REQUIRED", "confirmDuplicate")
		}
	}
	e.Type = linkEvent(p.PermissionCode)
	e.DeviceID, e.Version, e.MembershipVersion = old.ID, old.Version+1, old.MembershipVersion
	e.Changes = old.Diff(x.Profile)
	if err = db.Edit(old, x.Profile, p.Subject.ID, e.ActorName); err != nil {
		return 0, err
	}
	return e.Version, db.Append(e)
}

func (s *Service) confirmLink(ctx context.Context, v in.View, p in.Plan, id, token string, diff, dup bool) (*pb.Receipt, *pb.DeviceRow, error) {
	db := pg.From(ctx, v)
	op, replay, err := begin(ctx, db, p, id, token, "", []bool{diff, dup})
	if err != nil {
		return nil, nil, err
	}
	if replay {
		rec, err := operationReceipt(db, p, op)
		return rec, nil, err
	}
	change, err := s.load(ctx, p, token)
	if err != nil {
		return nil, nil, err
	}
	if change.Target == nil {
		return nil, nil, stale()
	}
	if change.Difference && !diff {
		return nil, nil, conflict("DIFFERENCE_CONFIRM_REQUIRED", "confirmDifference")
	}
	fixed := sourceBound(p, change.Access)
	if len(fixed.Branches) == 0 {
		return nil, nil, stale()
	}
	e := event(ctx, op, "")
	e.Reason = change.Reason
	ver, err := saveLink(db, fixed, item{Profile: change.Profile, Matches: change.Matches, OldKey: change.OldKey, Confirmed: dup, Target: change.Target}, e)
	if err != nil {
		return nil, nil, err
	}
	rec, err := conclude(ctx, db, op, change.Target.DeviceId, ver, a.DeviceDomain, linkEvent(p.PermissionCode))
	if err != nil {
		return nil, nil, err
	}
	x, err := readOne(db, p, change.Target.DeviceId, false)
	if err != nil {
		return nil, nil, err
	}
	return rec, row(p, x), nil
}
func (s *Service) BindDeviceModel(ctx context.Context, v in.View, p in.Plan, m proto.Message) (proto.Message, error) {
	r := m.(*pb.BindDeviceModelRequest)
	rec, x, err := s.confirmLink(ctx, v, p, r.OperationId, r.PreviewToken, r.GetConfirmDifference(), r.GetConfirmDuplicate())
	return &pb.BindDeviceModelResponse{Receipt: rec, Device: x}, err
}
func (s *Service) ReplaceDeviceModel(ctx context.Context, v in.View, p in.Plan, m proto.Message) (proto.Message, error) {
	r := m.(*pb.ReplaceDeviceModelRequest)
	rec, x, err := s.confirmLink(ctx, v, p, r.OperationId, r.PreviewToken, r.GetConfirmDifference(), r.GetConfirmDuplicate())
	return &pb.ReplaceDeviceModelResponse{Receipt: rec, Device: x}, err
}
func (s *Service) UnbindDeviceModel(ctx context.Context, v in.View, p in.Plan, m proto.Message) (proto.Message, error) {
	r := m.(*pb.UnbindDeviceModelRequest)
	rec, x, err := s.confirmLink(ctx, v, p, r.OperationId, r.PreviewToken, false, false)
	return &pb.UnbindDeviceModelResponse{Receipt: rec, Device: x}, err
}

func (s *Service) PreviewBatchModelBinding(ctx context.Context, v in.View, p in.Plan, m proto.Message) (proto.Message, error) {
	req := m.(*pb.PreviewBatchModelBindingRequest)
	if len(req.Items) == 0 || len(req.Items) > 200 {
		return nil, invalid("items")
	}
	ids := make([]string, 0, len(req.Items))
	for _, t := range req.Items {
		if targetOK(t) != nil || slices.Contains(ids, t.DeviceId) {
			return nil, invalid("items")
		}
		ids = append(ids, t.DeviceId)
	}
	db := pg.From(ctx, v)
	devices, err := deviceMap(db, p, ids)
	if err != nil {
		return nil, err
	}
	o, err := selectedModel(db, req.Model)
	if err != nil {
		return nil, err
	}
	b := &batch{ID: uuid.NewString(), Kind: batchLink}
	out := &pb.BatchPreview{BatchId: b.ID, Summary: "仅补关联无型号设备。请逐项核对分类、厂商差异和疑似重复。", Warnings: []string{acquisitionNotice}, Counts: &pb.Counts{}}
	var profiles []d.Profile
	keys := map[string]int{}
	for i, t := range req.Items {
		x := devices[t.DeviceId]
		it := item{ID: uuid.NewString(), Position: int32(i + 1), Target: t, Result: ready}
		switch {
		case x.ID == "":
			it.Result, it.Reason = failed, "TARGET_NOT_FOUND"
		case !allowed(p, x):
			it.Result, it.Reason = failed, "FORBIDDEN"
		case !matchesTarget(x, t):
			it.Result, it.Reason = failed, "VERSION_CONFLICT"
		case x.Status == d.Retired:
			it.Result, it.Reason = failed, "INVALID_STATE"
		case x.ModelID == o.ModelID:
			it.Result, it.Reason = skipped, "LINK_UNCHANGED"
		case x.ModelID != "":
			it.Result, it.Reason = failed, "LINK_CHANGED"
		default:
			it.Profile, it.Difference = linkProfile(x, o)
			it.OldKey = x.DuplicateKey()
			profiles = append(profiles, it.Profile)
			if key := it.Profile.DuplicateKey(); key != "" {
				keys[key]++
			}
		}
		b.Items = append(b.Items, it)
	}
	grouped, err := db.Duplicates(profiles, "", "")
	if err != nil {
		return nil, err
	}
	for i := range b.Items {
		it := &b.Items[i]
		x := devices[it.Target.DeviceId]
		r := present(*it)
		if x.ID != "" {
			summarize(r, x)
		}
		if it.Result == ready {
			key := it.Profile.DuplicateKey()
			matches := slices.DeleteFunc(slices.Clone(grouped[key]), func(match pg.Match) bool { return match.ID == x.ID })
			if len(matches) == 0 {
				matches = nil
			}
			it.Matches = fingerprint(matches)
			it.Duplicate = len(matches) > 0 || keys[key] > 1
			r.Duplicate, r.DifferenceRequired = it.Duplicate, it.Difference
			r.Changes = changes(x.Diff(it.Profile))
			r.ModelSummary = summary(it.Profile)
			r.EffectiveType = effective(it.Profile)
			if it.Difference || it.Duplicate {
				it.Result = duplicate
				r.Result = duplicate
			}
		}
		out.Items = append(out.Items, r)
		sum(out.Counts, it.Result)
	}
	out.PreviewToken, out.ExpiresAt, err = s.save(ctx, p, &preview{Batch: b})
	return &pb.PreviewBatchModelBindingResponse{Preview: out}, err
}

func (s *Service) BatchBindDeviceModel(ctx context.Context, _ in.View, _ in.Plan, m proto.Message) (proto.Message, error) {
	r := m.(*pb.BatchBindDeviceModelRequest)
	if r.Continuation != nil && len(r.Confirmations) > 0 {
		return nil, invalid("confirmations")
	}
	out, err := s.run(ctx, r, nil)
	return &pb.BatchBindDeviceModelResponse{Batch: out}, err
}
func (s *Service) GetBindingResult(ctx context.Context, v in.View, p in.Plan, m proto.Message) (proto.Message, error) {
	req := m.(*pb.GetBindingResultRequest)
	pgno, err := pagination(req)
	if err != nil {
		return nil, err
	}
	out, err := results(ctx, pg.From(ctx, v), p, req.BatchId, a.BatchBindModel, pgno, req.GetResult())
	if err == nil && req.OperationId != out.OperationId {
		return nil, missing()
	}
	return &pb.GetBindingResultResponse{Batch: out}, err
}
