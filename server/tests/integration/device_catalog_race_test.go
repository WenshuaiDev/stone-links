//go:build integration

package integration

import (
	"database/sql"
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	pb "stone-links/server/gen/device/v1"
	a "stone-links/server/internal/access"
	in "stone-links/server/internal/modules/identity/port/inbound"
)

func (c *coreDevice) liveModel(leaf *pb.DeviceType, code string) *pb.DeviceModel {
	c.t.Helper()
	model := c.newModel(leaf, code)
	pre := c.call(c.member, &pb.PreviewModelEnableRequest{Targets: []*pb.ModelTarget{modelRef(model)}}, "").(*pb.PreviewModelEnableResponse).Preview
	req := &pb.EnableDeviceModelsRequest{OperationId: uuid.NewString(), BatchId: pre.BatchId, PreviewToken: &pre.PreviewToken}
	result := c.call(c.member, req, "").(*pb.EnableDeviceModelsResponse).Batch
	if result.Counts.Success != 1 {
		c.t.Fatal("unable to enable model", result)
	}
	return c.catalogModel(model.ModelId)
}

func (c *coreDevice) association(actor in.Meta, model *pb.DeviceModel, code, serial string) *pb.RegisterDeviceRequest {
	c.t.Helper()
	input := &pb.DeviceInput{DeviceCode: &code, Name: "被关联设备", Profile: &pb.DeviceInput_ModelId{ModelId: model.ModelId}, SerialNumber: &serial}
	pre := c.call(actor, &pb.PreviewRegistrationRequest{Input: input}, "").(*pb.PreviewRegistrationResponse).Preview
	if pre.Duplicate {
		c.t.Fatal("unexpected duplicate")
	}
	return &pb.RegisterDeviceRequest{OperationId: uuid.NewString(), PreviewToken: pre.PreviewToken}
}

func (c *coreDevice) recode(model *pb.DeviceModel, code string) *pb.UpdateDeviceModelRequest {
	c.t.Helper()
	req := &pb.PreviewModelUpdateRequest{Target: modelRef(model), ChangedFields: []pb.ModelField{pb.ModelField_MODEL_FIELD_CODE}, Code: &code}
	pre := c.call(c.member, req, "").(*pb.PreviewModelUpdateResponse).Preview
	return &pb.UpdateDeviceModelRequest{OperationId: uuid.NewString(), PreviewToken: pre.PreviewToken}
}

func (c *coreDevice) removeModel(model *pb.DeviceModel) *pb.DeleteDeviceModelRequest {
	c.t.Helper()
	pre := c.call(c.member, &pb.PreviewModelDeletionRequest{Target: modelRef(model), Reason: "清除未使用型号"}, "").(*pb.PreviewModelDeletionResponse).Preview
	return &pb.DeleteDeviceModelRequest{OperationId: uuid.NewString(), PreviewToken: pre.PreviewToken}
}

func TestDeviceCatalogC01C02FirstUse(t *testing.T) {
	c := catalogSetup(t)
	c.allow(c.b, "登记员乙", a.DeviceRead, a.DeviceCreate)
	leaf := c.newType(nil, "首次使用")
	first := c.liveModel(leaf, "CODE-1")
	reg := c.association(c.second, first, "RR-01", "0001")
	rec := c.recode(first, "CODE-2")
	c.expectCount(0, "SELECT count(*) FROM device_model_first_use WHERE model_id=?", first.ModelId)
	if _, err := c.invoke(c.second, reg, func(v in.View, _ *in.ModuleResult) {
		_, _ = v.Native().(*sql.Tx).ExecContext(ctx, "SELECT 1/0")
	}); err == nil {
		t.Fatal("failed registration committed")
	}
	c.expectCount(0, "SELECT count(*) FROM device_model_first_use WHERE model_id=?", first.ModelId)
	c.expectCount(0, "SELECT count(*) FROM device_events WHERE operation_id=?", reg.OperationId)
	c.expectCount(0, "SELECT count(*) FROM audit_logs WHERE operation_id=? AND result='SUCCESS'", reg.OperationId)
	c.orderedWrites(c.second, reg, c.member, rec, "STATE_CONFLICT")
	c.expectCount(1, "SELECT count(*) FROM device_model_first_use WHERE model_id=? AND operation_id=?", first.ModelId, reg.OperationId)
	locked := c.catalogModel(first.ModelId)
	if !locked.CodeLocked || locked.Code != "CODE-1" || locked.Status != pb.ModelStatus_MODEL_STATUS_ENABLED {
		t.Fatal("registration did not win")
	}

	second := c.liveModel(leaf, "CODE-2")
	c.orderedWrites(c.member, c.recode(second, "CODE-3"), c.second, c.association(c.second, second, "RR-02", "0002"), "PREVIEW_STALE")
	second = c.catalogModel(second.ModelId)
	if second.Code != "CODE-3" || second.CodeLocked {
		t.Fatal("code update did not win")
	}
	c.expectCount(0, "SELECT count(*) FROM devices WHERE device_code='RR-02'")
	cancelled := c.association(c.second, second, "RR-03", "0003")
	c.orderedWrites(c.member, c.removeModel(second), c.second, cancelled, "STATE_CONFLICT")
	c.expectCount(0, "SELECT count(*) FROM device_model_first_use WHERE model_id=?", second.ModelId)
	replacement := c.liveModel(leaf, "CODE-3")
	if replacement.ModelId == second.ModelId {
		t.Fatal("reused model ID")
	}
	c.call(c.second, cancelled, "STATE_CONFLICT")
	c.expectCount(0, "SELECT count(*) FROM device_model_first_use WHERE model_id=?", replacement.ModelId)
	c.orderedWrites(c.second, c.association(c.second, replacement, "RR-04", "0004"), c.member, c.removeModel(replacement), "STATE_CONFLICT")
	if !c.catalogModel(replacement.ModelId).CodeLocked {
		t.Fatal("missing first-use fact")
	}
	deleted := c.call(c.member, &pb.ListModelEventsRequest{ModelId: second.ModelId}, "").(*pb.ListModelEventsResponse)
	if deleted.Total != 4 || deleted.Items[0].EventType != "DELETE" || deleted.Items[1].EventType != "UPDATE" {
		t.Fatal("reused code mixed old history")
	}
}

func TestDeviceCatalogC02TwoRegistrars(t *testing.T) {
	c := catalogSetup(t)
	c.allow(c.b, "并发登记员", a.DeviceRead, a.DeviceCreate)
	model := c.liveModel(c.newType(nil, "并发首用"), "SHARED")
	one := c.association(c.member, model, "REG-1", "01")
	two := c.association(c.second, model, "REG-2", "02")
	// Both inserts acquire a shared catalog lock. The second insert must wait
	// for the exact transaction establishing the single first-use fact.
	entered := make(chan int, 1)
	release := make(chan struct{})
	first := async(func() error {
		_, err := c.invoke(c.member, one, func(v in.View, _ *in.ModuleResult) {
			var pid int
			if v.Native().(*sql.Tx).QueryRowContext(ctx, "SELECT pg_backend_pid()").Scan(&pid) != nil {
				pid = -1
			}
			entered <- pid
			<-release
		})
		return err
	})
	var second <-chan error
	func() {
		defer close(release)
		select {
		case err := <-first:
			t.Fatalf("first registration ended before barrier: %s", reasonOf(err))
		case <-time.After(5 * time.Second):
			t.Fatal("no first-use commit barrier")
		case pid := <-entered:
			second = async(func() error { _, err := c.invoke(c.second, two, nil); return err })
			var blocked int
			waitUntil(t, func() bool {
				return c.maintenance.Raw("SELECT pid FROM pg_stat_activity WHERE ?=ANY(pg_blocking_pids(pid)) LIMIT 1", pid).Row().Scan(&blocked) == nil
			})
			t.Logf("first use conflict: PostgreSQL connections %d and %d", pid, blocked)
		}
	}()
	check(t, <-first)
	check(t, <-second)
	c.expectCount(2, "SELECT count(*) FROM devices WHERE model_id=?", model.ModelId)
	c.expectCount(1, "SELECT count(*) FROM device_model_first_use WHERE model_id=?", model.ModelId)
	c.expectCount(2, "SELECT count(*) FROM device_link_intervals WHERE model_id=? AND ended_seq IS NULL", model.ModelId)
	events := c.call(c.member, &pb.ListModelEventsRequest{ModelId: model.ModelId, Action: ptr("FIRST_USE")}, "").(*pb.ListModelEventsResponse)
	if events.Total != 1 || events.Items[0].OperationId != one.OperationId || events.Items[0].Actor != nil {
		t.Fatal("incorrect first-use history")
	}
}

func (c *coreDevice) readySplit(leaf *pb.DeviceType, model *pb.DeviceModel) *pb.SplitDeviceTypeRequest {
	c.t.Helper()
	draft := c.call(c.member, &pb.BeginTypeSplitRequest{OperationId: uuid.NewString(), Target: typeRef(leaf), Reason: "细分计划", Children: []*pb.SplitChild{
		{ChildKey: "next", Input: &pb.TypeInput{Name: "新子类"}},
	}}, "").(*pb.BeginTypeSplitResponse)
	c.call(c.member, &pb.PutTypeSplitPartRequest{OperationId: uuid.NewString(), DraftId: draft.DraftId, Part: 1, Assignments: []*pb.SplitAssignment{
		{ChildKey: "next", Model: modelRef(model)},
	}}, "")
	pre := c.call(c.member, &pb.PreviewTypeSplitRequest{DraftId: draft.DraftId, TotalParts: 1}, "").(*pb.PreviewTypeSplitResponse).Preview
	return &pb.SplitDeviceTypeRequest{OperationId: uuid.NewString(), PreviewToken: pre.PreviewToken}
}

func TestDeviceCatalogC03SplitCompetesWithWrites(t *testing.T) {
	c := catalogSetup(t)
	c.allow(c.b, "并发分类员", a.TypeRead, a.TypeMove, a.TypeCreate, a.ModelRead, a.ModelCreate, a.ModelClassify)
	dst := c.newType(nil, "移动目标")
	for _, mode := range []string{"create", "move", "classify"} {
		leaf := c.newType(nil, mode)
		model := c.newModel(leaf, "SPLIT-"+mode)
		split := c.readySplit(leaf, model)
		var req proto.Message
		want := "PREVIEW_STALE"
		switch mode {
		case "create":
			p := c.call(c.second, &pb.PreviewModelCreationRequest{Input: &pb.ModelInput{Type: typeRef(leaf), Name: "在细分前插入"}}, "").(*pb.PreviewModelCreationResponse).Preview
			req = &pb.CreateDeviceModelRequest{OperationId: uuid.NewString(), PreviewToken: p.PreviewToken}
		case "move":
			p := c.call(c.second, &pb.PreviewTypeMoveRequest{Target: typeRef(leaf), Location: &pb.PreviewTypeMoveRequest_Parent{Parent: typeRef(dst)}}, "").(*pb.PreviewTypeMoveResponse).Preview
			req = &pb.MoveDeviceTypeRequest{OperationId: uuid.NewString(), PreviewToken: p.PreviewToken}
			want = "VERSION_CONFLICT"
		case "classify":
			dst = c.newType(nil, "调类目标")
			p := c.call(c.second, &pb.PreviewModelClassificationRequest{Targets: []*pb.ModelTarget{modelRef(model)}, Type: typeRef(dst), Reason: "更正分类"}, "").(*pb.PreviewModelClassificationResponse).Preview
			req = &pb.ClassifyDeviceModelsRequest{OperationId: uuid.NewString(), BatchId: p.BatchId, PreviewToken: &p.PreviewToken}
		}
		c.orderedWrites(c.second, req, c.member, split, want)
		c.expectCount(0, "SELECT count(*) FROM device_types WHERE parent_id=?", leaf.TypeId)
		c.expectCount(0, "SELECT count(*) FROM device_catalog_events WHERE operation_id=?", split.OperationId)
		c.expectCount(0, "SELECT count(*) FROM audit_logs WHERE operation_id=? AND result='SUCCESS'", split.OperationId)
	}
}

func TestDeviceCatalogC04IdentityAndLinks(t *testing.T) {
	c := catalogSetup(t)
	c.allow(c.u, "设备更正员", a.DeviceRead, a.UnbindModel, a.ReplaceModel)
	c.allow(c.b, "身份纠错员", a.ModelRead, a.ModelCorrect)
	leaf := c.newType(nil, "公共身份")
	model := c.liveModel(leaf, "ORIGINAL")
	newModel := c.liveModel(leaf, "OTHER")
	nextCorrection := func(model *pb.DeviceModel, maker string) *pb.CorrectModelIdentityRequest {
		t.Helper()
		v := c.call(c.second, &pb.PreviewModelCorrectionRequest{Target: modelRef(model), ChangedFields: []pb.IdentityField{pb.IdentityField_IDENTITY_FIELD_MANUFACTURER}, Manufacturer: &maker, Reason: "核对厂家"}, "").(*pb.PreviewModelCorrectionResponse).Preview
		if v.AffectedDevices != nil || len(v.MatchingDevices) != 0 {
			t.Fatal("P27 leaked device details")
		}
		return &pb.CorrectModelIdentityRequest{OperationId: uuid.NewString(), PreviewToken: v.PreviewToken, ConfirmDeviceDuplicate: v.DuplicateDevice, ConfirmModelDuplicate: v.DuplicateModel}
	}
	direct := func(serial, maker string) *pb.RegisterDeviceRequest {
		t.Helper()
		p := c.call(c.member, &pb.PreviewRegistrationRequest{Input: &pb.DeviceInput{Name: "未关联实物", Profile: c.direct("传感器", maker), SerialNumber: &serial}}, "").(*pb.PreviewRegistrationResponse).Preview
		if p.Duplicate {
			t.Fatal("unexpected duplicate before correction")
		}
		return &pb.RegisterDeviceRequest{OperationId: uuid.NewString(), PreviewToken: p.PreviewToken}
	}
	first := c.call(c.member, c.association(c.member, model, "ID-01", "001"), "").(*pb.RegisterDeviceResponse).Device
	c.orderedWrites(c.member, direct("001", "乙厂"), c.second, nextCorrection(model, "乙厂"), "PREVIEW_STALE")
	duplicate := nextCorrection(model, "乙厂")
	if !duplicate.ConfirmDeviceDuplicate {
		t.Fatal("no warning for hidden collision")
	}
	duplicate.ConfirmDeviceDuplicate = false
	c.call(c.second, duplicate, "STATE_CONFLICT")
	duplicate.ConfirmDeviceDuplicate = true
	c.call(c.second, duplicate, "")
	model = c.catalogModel(model.ModelId)
	c.orderedWrites(c.second, nextCorrection(model, "丙厂"), c.member, direct("001", "丙厂"), "PREVIEW_STALE")
	model = c.catalogModel(model.ModelId)
	detach := c.call(c.member, &pb.PreviewModelDetachmentRequest{Target: c.coreTarget(first.DeviceId, first.Version, first.MembershipVersion), OldModelId: model.ModelId, Reason: "解除错误关联"}, "").(*pb.PreviewModelDetachmentResponse).Preview
	c.orderedWrites(c.member, &pb.UnbindDeviceModelRequest{OperationId: uuid.NewString(), PreviewToken: detach.PreviewToken}, c.second, nextCorrection(model, "丁厂"), "PREVIEW_STALE")
	c.expectCount(1, "SELECT count(*) FROM devices WHERE id=? AND model_id IS NULL AND direct_manufacturer='丙厂'", first.DeviceId)
	second := c.call(c.member, c.association(c.member, model, "ID-02", "002"), "").(*pb.RegisterDeviceResponse).Device
	replace := c.call(c.member, &pb.PreviewModelReplacementRequest{Target: c.coreTarget(second.DeviceId, second.Version, second.MembershipVersion), OldModelId: model.ModelId, Model: modelRef(newModel), Reason: "更正关联"}, "").(*pb.PreviewModelReplacementResponse).Preview
	c.orderedWrites(c.member, &pb.ReplaceDeviceModelRequest{OperationId: uuid.NewString(), PreviewToken: replace.PreviewToken, ConfirmDifference: &replace.DifferenceRequired}, c.second, nextCorrection(model, "丁厂"), "PREVIEW_STALE")
	c.expectCount(0, "SELECT count(*) FROM devices WHERE model_id=?", model.ModelId)
	c.expectCount(1, "SELECT count(*) FROM devices WHERE model_id=?", newModel.ModelId)
	c.expectCount(2, "SELECT count(*) FROM device_catalog_events WHERE model_id=? AND event_type='CORRECT'", model.ModelId)
	c.call(c.member, &pb.PreviewModelDeletionRequest{Target: modelRef(model), Reason: "已无实物"}, "STATE_CONFLICT")
	c.call(c.member, &pb.PreviewModelUpdateRequest{Target: modelRef(model), ChangedFields: []pb.ModelField{pb.ModelField_MODEL_FIELD_CODE}, Code: ptr("UNKNOWN")}, "STATE_CONFLICT")
}
