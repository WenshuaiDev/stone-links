//go:build integration

package integration

import (
	"database/sql"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	pb "stone-links/server/gen/device/v1"
	a "stone-links/server/internal/access"
	d "stone-links/server/internal/modules/identity/domain"
	in "stone-links/server/internal/modules/identity/port/inbound"
)

func catalogSetup(t *testing.T) *coreDevice {
	c := coreSetup(t)
	c.allow(c.u, "目录维护", a.TypeRead, a.TypeCreate, a.TypeMove, a.TypeUpdate, a.TypeDelete, a.TypeEnable, a.TypeDisable, a.TypeSplit,
		a.ModelRead, a.ModelCreate, a.ModelUpdate, a.ModelCorrect, a.ModelDelete, a.ModelEnable, a.ModelDisable, a.ModelClassify, a.ModelHistory,
		a.DeviceRead, a.DeviceHistory, a.DeviceCreate)
	return c
}
func typeRef(x *pb.DeviceType) *pb.TypeTarget {
	return &pb.TypeTarget{TypeId: x.TypeId, ExpectedVersion: x.Version, TreeStamp: x.TreeStamp}
}
func modelRef(x *pb.DeviceModel) *pb.ModelTarget {
	return &pb.ModelTarget{ModelId: x.ModelId, ExpectedVersion: x.Version, CatalogStamp: x.CatalogStamp}
}
func (c *coreDevice) catalogType(id string) *pb.DeviceType {
	c.t.Helper()
	return c.call(c.member, &pb.GetDeviceTypeRequest{TypeId: id}, "").(*pb.GetDeviceTypeResponse).Type
}
func (c *coreDevice) catalogModel(id string) *pb.DeviceModel {
	c.t.Helper()
	return c.call(c.member, &pb.GetDeviceModelRequest{ModelId: id}, "").(*pb.GetDeviceModelResponse).Model
}
func (c *coreDevice) newType(parent *pb.DeviceType, name string) *pb.DeviceType {
	c.t.Helper()
	req := &pb.CreateDeviceTypeRequest{OperationId: uuid.NewString(), Input: &pb.TypeInput{Name: name}}
	if parent == nil {
		root := c.call(c.member, &pb.ListDeviceTypesRequest{}, "").(*pb.ListDeviceTypesResponse)
		req.Location = &pb.CreateDeviceTypeRequest_RootRevision{RootRevision: root.RootRevision}
	} else {
		req.Location = &pb.CreateDeviceTypeRequest_Parent{Parent: typeRef(parent)}
	}
	return c.call(c.member, req, "").(*pb.CreateDeviceTypeResponse).Type
}
func (c *coreDevice) newModel(leaf *pb.DeviceType, code string) *pb.DeviceModel {
	c.t.Helper()
	request := &pb.PreviewModelCreationRequest{Input: &pb.ModelInput{Type: typeRef(leaf), Name: "目录测试", Code: &code, Manufacturer: ptr("甲厂"), VendorModel: &code}}
	pre := c.call(c.member, request, "").(*pb.PreviewModelCreationResponse).Preview
	return c.call(c.member, &pb.CreateDeviceModelRequest{OperationId: uuid.NewString(), PreviewToken: pre.PreviewToken}, "").(*pb.CreateDeviceModelResponse).Model
}

func TestDeviceCatalogTypesAndIdentity(t *testing.T) {
	c := catalogSetup(t)
	first := c.newType(nil, "第一类")
	other := c.newType(nil, "第二类")
	leaf := c.newType(first, "温度")
	c.newType(other, "温度")
	rows := c.call(c.member, &pb.ListDeviceTypesRequest{Keyword: ptr("温度")}, "").(*pb.ListDeviceTypesResponse)
	if rows.Total != 2 || rows.Items[0].PathIds[0] == rows.Items[1].PathIds[0] {
		t.Fatal("同名路径定位错误")
	}
	model := c.newModel(leaf, "temp-01")
	if model.Code != "TEMP-01" || model.Status != pb.ModelStatus_MODEL_STATUS_PENDING || model.CodeLocked {
		t.Fatal("型号初始化错误")
	}
	edit := &pb.PreviewModelUpdateRequest{Target: modelRef(model), ChangedFields: []pb.ModelField{pb.ModelField_MODEL_FIELD_SPECIFICATION}, SpecificationLines: []string{"一", "", "二"}}
	pre := c.call(c.member, edit, "").(*pb.PreviewModelUpdateResponse)
	model = c.call(c.member, &pb.UpdateDeviceModelRequest{OperationId: uuid.NewString(), PreviewToken: pre.Preview.PreviewToken}, "").(*pb.UpdateDeviceModelResponse).Model
	if len(model.SpecificationLines) != 3 || model.SpecificationLines[1] != "" {
		t.Fatal("多行规格丢失")
	}
	c.call(c.member, edit, "VERSION_CONFLICT")
	enable := c.call(c.member, &pb.PreviewModelEnableRequest{Targets: []*pb.ModelTarget{modelRef(model)}}, "").(*pb.PreviewModelEnableResponse)
	result := c.call(c.member, &pb.EnableDeviceModelsRequest{OperationId: uuid.NewString(), BatchId: enable.Preview.BatchId, PreviewToken: &enable.Preview.PreviewToken}, "").(*pb.EnableDeviceModelsResponse).Batch
	if result.Counts.Success != 1 || result.Items[0].GetModelId() != model.ModelId {
		t.Fatal(result)
	}
	c.call(c.member, &pb.CreateDeviceTypeRequest{OperationId: uuid.NewString(), Location: &pb.CreateDeviceTypeRequest_Parent{Parent: typeRef(leaf)}, Input: &pb.TypeInput{Name: "异常"}}, "STATE_CONFLICT")
	model = c.catalogModel(model.ModelId)
	c.call(c.member, &pb.PreviewTypeDeletionRequest{Target: typeRef(leaf), Reason: "删除"}, "STATE_CONFLICT")
	reg := c.call(c.member, &pb.PreviewRegistrationRequest{Input: &pb.DeviceInput{Name: "温度探头", Profile: &pb.DeviceInput_ModelId{ModelId: model.ModelId}, SerialNumber: ptr("001")}}, "").(*pb.PreviewRegistrationResponse)
	dev := c.call(c.member, &pb.RegisterDeviceRequest{OperationId: uuid.NewString(), PreviewToken: reg.Preview.PreviewToken}, "").(*pb.RegisterDeviceResponse).Device
	model = c.catalogModel(model.ModelId)
	if !model.CodeLocked || model.FirstUsedAt == nil {
		t.Fatal("首用事实缺失")
	}
	c.call(c.member, &pb.PreviewModelUpdateRequest{Target: modelRef(model), ChangedFields: []pb.ModelField{pb.ModelField_MODEL_FIELD_CODE}, Code: ptr("TEMP-02")}, "STATE_CONFLICT")
	correction := c.call(c.member, &pb.PreviewModelCorrectionRequest{Target: modelRef(model), ChangedFields: []pb.IdentityField{pb.IdentityField_IDENTITY_FIELD_MANUFACTURER}, Manufacturer: ptr("乙厂"), Reason: "纠正厂商"}, "").(*pb.PreviewModelCorrectionResponse)
	c.call(c.member, &pb.CorrectModelIdentityRequest{OperationId: uuid.NewString(), PreviewToken: correction.Preview.PreviewToken}, "")
	current := c.call(c.member, &pb.GetDeviceRequest{DeviceId: dev.DeviceId}, "").(*pb.GetDeviceResponse).Detail.Device
	if current.Version != dev.Version || current.Manufacturer != "乙厂" {
		t.Fatal("型号纠错未正确传播")
	}
	history := c.call(c.member, &pb.ListModelEventsRequest{ModelId: model.ModelId}, "").(*pb.ListModelEventsResponse)
	if history.Total != 5 {
		t.Fatalf("历史事件不全 %v", history.Items)
	}
	for _, e := range history.Items {
		if e.EventType == "FIRST_USE" && e.Actor != nil {
			t.Fatal("首用透露人员")
		}
	}
	c.allow(c.b, "独立型号查看", a.ModelRead)
	independent := c.call(c.second, &pb.GetDeviceModelRequest{ModelId: model.ModelId}, "").(*pb.GetDeviceModelResponse)
	if independent.Devices != nil {
		t.Fatal("无 P01 泄露了实物统计")
	}
	c.call(c.second, &pb.ListModelEventsRequest{ModelId: model.ModelId}, "FORBIDDEN")
}

func TestDeviceCatalogSplitRaceAndRollback(t *testing.T) {
	c := catalogSetup(t)
	leaf := c.newType(nil, "分支")
	first := c.newModel(leaf, "SPL-1")
	preview := func(items ...*pb.DeviceModel) *pb.SplitDeviceTypeRequest {
		t.Helper()
		begin := c.call(c.member, &pb.BeginTypeSplitRequest{Target: typeRef(leaf), OperationId: uuid.NewString(), Children: []*pb.SplitChild{
			{ChildKey: "a", Input: &pb.TypeInput{Name: "振弦式"}}, {ChildKey: "b", Input: &pb.TypeInput{Name: "电阻式"}},
		}, Reason: "归类"}, "").(*pb.BeginTypeSplitResponse)
		req := &pb.PutTypeSplitPartRequest{DraftId: begin.DraftId, OperationId: uuid.NewString(), Part: 1}
		for i, x := range items {
			req.Assignments = append(req.Assignments, &pb.SplitAssignment{ChildKey: []string{"a", "b"}[i], Model: modelRef(x)})
		}
		c.call(c.member, req, "")
		req.OperationId = uuid.NewString()
		c.call(c.member, req, "")
		req.Assignments[0].ChildKey = "b"
		req.OperationId = uuid.NewString()
		c.call(c.member, req, "STATE_CONFLICT")
		pre := c.call(c.member, &pb.PreviewTypeSplitRequest{DraftId: begin.DraftId, TotalParts: 1}, "").(*pb.PreviewTypeSplitResponse)
		return &pb.SplitDeviceTypeRequest{OperationId: uuid.NewString(), PreviewToken: pre.Preview.PreviewToken}
	}
	stale := preview(first)
	second := c.newModel(leaf, "SPL-2")
	c.call(c.member, stale, "PREVIEW_STALE")
	req := preview(first, second)
	_, err := c.invoke(c.member, req, func(v in.View, _ *in.ModuleResult) {
		if _, e := v.Native().(*sql.Tx).ExecContext(ctx, "SELECT 1/0"); e == nil {
			t.Fatal("fault not injected")
		}
	})
	if err == nil {
		t.Fatal("expected rollback")
	}
	c.expectCount(0, "SELECT count(*) FROM device_types WHERE parent_id=?", leaf.TypeId)
	c.expectCount(2, "SELECT count(*) FROM device_models WHERE type_id=?", leaf.TypeId)
	c.expectCount(0, "SELECT count(*) FROM device_catalog_events WHERE operation_id=?", req.OperationId)
	c.expectCount(0, "SELECT count(*) FROM audit_logs WHERE operation_id=? AND result='SUCCESS'", req.OperationId)
	result := c.call(c.member, req, "").(*pb.SplitDeviceTypeResponse)
	if len(result.Children) != 2 || result.Type.Leaf || result.Type.Version != leaf.Version+1 {
		t.Fatal("细分结果错误")
	}
	c.call(c.member, req, "")
	c.expectCount(1, "SELECT count(*) FROM audit_logs WHERE operation_id=? AND result='SUCCESS'", req.OperationId)
	c.expectCount(5, "SELECT count(*) FROM device_catalog_events WHERE operation_id=?", req.OperationId)
	c.expectCount(0, "SELECT count(*) FROM device_models WHERE type_id=?", leaf.TypeId)
}

func TestDeviceCatalogScale(t *testing.T) {
	c := catalogSetup(t)
	leaf := c.newType(nil, "规模")
	c.exec(`INSERT INTO device_models(name,code,type_id,manufacturer,vendor_model,created_by,updated_by)
 SELECT '型号'||i,'TEST-'||i,?,'甲厂','型号'||i,?,? FROM generate_series(1,500) AS i`, leaf.TypeId, c.a.ID, c.a.ID)
	var targets []*pb.ModelTarget
	for page := int32(1); page <= 5; page++ {
		data := c.call(c.member, &pb.ListDeviceModelsRequest{TypeId: &leaf.TypeId, Page: &page, PageSize: proto.Int32(100)}, "").(*pb.ListDeviceModelsResponse)
		if data.Total != 500 || len(data.Items) != 100 {
			t.Fatal(data.Total)
		}
		for _, x := range data.Items {
			targets = append(targets, modelRef(x))
		}
	}
	begin := c.call(c.member, &pb.BeginTypeSplitRequest{Target: typeRef(leaf), OperationId: uuid.NewString(), Children: []*pb.SplitChild{
		{ChildKey: "pending", Input: &pb.TypeInput{Name: "待细分"}},
	}, Reason: "统一分类"}, "").(*pb.BeginTypeSplitResponse)
	for part := 0; part < 3; part++ {
		req := &pb.PutTypeSplitPartRequest{OperationId: uuid.NewString(), DraftId: begin.DraftId, Part: int32(part + 1)}
		for _, x := range targets[part*200 : min(len(targets), (part+1)*200)] {
			req.Assignments = append(req.Assignments, &pb.SplitAssignment{ChildKey: "pending", Model: x})
		}
		c.call(c.member, req, "")
		req.OperationId = uuid.NewString()
		c.call(c.member, req, "")
	}
	pre := c.call(c.member, &pb.PreviewTypeSplitRequest{DraftId: begin.DraftId, TotalParts: 3}, "").(*pb.PreviewTypeSplitResponse)
	start := time.Now()
	result := c.call(c.member, &pb.SplitDeviceTypeRequest{OperationId: uuid.NewString(), PreviewToken: pre.Preview.PreviewToken}, "").(*pb.SplitDeviceTypeResponse)
	elapsed := time.Since(start)
	t.Logf("V09 split 500 models in %s", elapsed)
	if elapsed > 5*time.Second {
		t.Fatal("split exceeded budget")
	}
	c.expectCount(500, "SELECT count(*) FROM device_models WHERE type_id=?", result.Children[0].TypeId)
	var refreshed []*pb.ModelTarget
	for page := int32(1); page <= 2; page++ {
		data := c.call(c.member, &pb.ListDeviceModelsRequest{TypeId: &leaf.TypeId, Page: &page, PageSize: proto.Int32(100)}, "").(*pb.ListDeviceModelsResponse)
		for _, x := range data.Items {
			refreshed = append(refreshed, modelRef(x))
		}
	}
	request := &pb.PreviewModelEnableRequest{Targets: refreshed}
	enabled := c.call(c.member, request, "").(*pb.PreviewModelEnableResponse)
	input := &pb.EnableDeviceModelsRequest{OperationId: uuid.NewString(), PreviewToken: &enabled.Preview.PreviewToken, BatchId: enabled.Preview.BatchId}
	start = time.Now()
	batch := c.call(c.member, input, "").(*pb.EnableDeviceModelsResponse).Batch
	for step := 0; batch.Continuation != nil && step < 20; step++ {
		input.Continuation = batch.Continuation
		input.PreviewToken = nil
		batch = c.call(c.member, input, "").(*pb.EnableDeviceModelsResponse).Batch
		if step == 0 {
			repeat := c.call(c.member, input, "").(*pb.EnableDeviceModelsResponse).Batch
			if !proto.Equal(batch, repeat) {
				t.Fatal("replayed continuation advanced the batch")
			}
		}
	}
	elapsed = time.Since(start)
	t.Logf("V09 enable 200 models in %s", elapsed)
	if batch.Counts.Success != 200 || elapsed > 30*time.Second {
		t.Fatal("batch incomplete", batch.Counts)
	}
	c.expectCount(200, "SELECT count(*) FROM device_catalog_events WHERE batch_id=?", batch.BatchId)
	c.expectCount(200, "SELECT count(*) FROM audit_logs WHERE batch_id=? AND result='SUCCESS'", batch.BatchId)
}

func TestDeviceCatalogSubtree(t *testing.T) {
	c := catalogSetup(t)
	root := c.newType(nil, "第一类")
	node := c.newType(root, "第一组")
	leaf := c.newType(node, "末级")
	model := c.newModel(leaf, "TEMP")
	root = c.catalogType(root.TypeId)
	old := modelRef(model)
	edit := c.call(c.member, &pb.PreviewTypeUpdateRequest{Target: typeRef(root), ChangedFields: []pb.TypeField{pb.TypeField_TYPE_FIELD_NAME}, Name: ptr("改名")}, "").(*pb.PreviewTypeUpdateResponse)
	root = c.call(c.member, &pb.UpdateDeviceTypeRequest{OperationId: uuid.NewString(), PreviewToken: edit.Preview.PreviewToken}, "").(*pb.UpdateDeviceTypeResponse).Type
	if c.catalogModel(model.ModelId).CatalogStamp == old.CatalogStamp || c.catalogType(leaf.TypeId).PathNames[0] != "改名" {
		t.Fatal("父类型改名未传播")
	}
	c.expectCount(1, "SELECT count(*) FROM device_catalog_impacts WHERE model_id=? AND suffix=ARRAY['第一组','末级']", model.ModelId)
	c.expectCount(1, "SELECT count(*) FROM device_catalog_impacts WHERE type_id=? AND suffix=ARRAY['第一组','末级']", leaf.TypeId)
	c.expectCount(1, "SELECT count(*) FROM device_catalog_impacts WHERE type_id=? AND suffix='{}'", root.TypeId)
	pre := c.call(c.member, &pb.PreviewTypeDisableRequest{Target: typeRef(root), Reason: "停用整类"}, "").(*pb.PreviewTypeDisableResponse)
	c.call(c.member, &pb.DisableDeviceTypeRequest{OperationId: uuid.NewString(), PreviewToken: pre.Preview.PreviewToken}, "")
	if c.catalogType(leaf.TypeId).Available {
		t.Fatal("停用未传播")
	}
	dst := c.newType(nil, "第二类")
	node = c.catalogType(node.TypeId)
	move := c.call(c.member, &pb.PreviewTypeMoveRequest{Target: typeRef(node), Location: &pb.PreviewTypeMoveRequest_Parent{Parent: typeRef(dst)}}, "").(*pb.PreviewTypeMoveResponse)
	if !move.Preview.ConfirmRestore {
		t.Fatal("恢复未要求确认")
	}
	c.call(c.member, &pb.MoveDeviceTypeRequest{OperationId: uuid.NewString(), PreviewToken: move.Preview.PreviewToken, ConfirmRestore: true}, "")
	leaf = c.catalogType(leaf.TypeId)
	if !leaf.Available || leaf.PathIds[0] != dst.TypeId {
		t.Fatal("移动子树未恢复可用")
	}
	c.expectCount(1, "SELECT count(*) FROM device_catalog_impacts WHERE model_id=? AND suffix=ARRAY['末级']", model.ModelId)
	c.expectCount(0, "SELECT count(*) FROM device_type_paths WHERE ancestor_id=? AND descendant_id=?", root.TypeId, leaf.TypeId)
}

func TestDeviceCatalogTypeInvariants(t *testing.T) {
	c := catalogSetup(t)
	c.allow(c.b, "类型管理员", a.TypeRead, a.TypeCreate, a.TypeDelete)
	revision := c.call(c.member, &pb.ListDeviceTypesRequest{}, "").(*pb.ListDeviceTypesResponse).RootRevision
	newRoot := func(name string) *pb.CreateDeviceTypeRequest {
		return &pb.CreateDeviceTypeRequest{OperationId: uuid.NewString(), Location: &pb.CreateDeviceTypeRequest_RootRevision{RootRevision: revision}, Input: &pb.TypeInput{Name: name}}
	}
	c.orderedWrites(c.member, newRoot("ROOT"), c.second, newRoot(" root "), "STATE_CONFLICT")
	root := c.newType(nil, "同级")
	child := func(name string) *pb.CreateDeviceTypeRequest {
		return &pb.CreateDeviceTypeRequest{OperationId: uuid.NewString(), Location: &pb.CreateDeviceTypeRequest_Parent{Parent: typeRef(root)}, Input: &pb.TypeInput{Name: name}}
	}
	c.orderedWrites(c.member, child("TEMP"), c.second, child("temp"), "STATE_CONFLICT")
	c.expectCount(1, "SELECT count(*) FROM device_types WHERE name_key='TEMP' AND parent_id=?", root.TypeId)
	node := c.newType(nil, "深度")
	for i := 2; i <= 12; i++ {
		node = c.newType(node, fmt.Sprintf("层级%d", i))
	}
	if len(node.PathIds) != 12 {
		t.Fatal("missing path segment")
	}
	c.call(c.member, &pb.CreateDeviceTypeRequest{OperationId: uuid.NewString(), Location: &pb.CreateDeviceTypeRequest_Parent{Parent: typeRef(node)}, Input: &pb.TypeInput{Name: "层级13"}}, "STATE_CONFLICT")
	invalidMove := func(dst *pb.DeviceType, want string) {
		t.Helper()
		c.call(c.member, &pb.PreviewTypeMoveRequest{Target: typeRef(root), Location: &pb.PreviewTypeMoveRequest_Parent{Parent: typeRef(dst)}}, want)
	}
	invalidMove(c.catalogType(node.PathIds[10]), "INVALID_ARGUMENT")
	invalidMove(root, "INVALID_ARGUMENT")
	leaf := c.newType(root, "占用")
	model := c.liveModel(leaf, "TREE")
	independent := c.newType(nil, "独立")
	c.newModel(independent, "OCCUPIED")
	invalidMove(independent, "STATE_CONFLICT")
	c.call(c.member, &pb.PreviewTypeMoveRequest{Target: typeRef(root), Location: &pb.PreviewTypeMoveRequest_Parent{Parent: typeRef(leaf)}}, "STATE_CONFLICT")
	off := func(x *pb.DeviceType) *pb.DeviceType {
		t.Helper()
		p := c.call(c.member, &pb.PreviewTypeDisableRequest{Target: typeRef(x), Reason: "状态测试"}, "").(*pb.PreviewTypeDisableResponse).Preview
		return c.call(c.member, &pb.DisableDeviceTypeRequest{OperationId: uuid.NewString(), PreviewToken: p.PreviewToken}, "").(*pb.DisableDeviceTypeResponse).Type
	}
	on := func(x *pb.DeviceType) *pb.DeviceType {
		t.Helper()
		p := c.call(c.member, &pb.PreviewTypeEnableRequest{Target: typeRef(x)}, "").(*pb.PreviewTypeEnableResponse).Preview
		return c.call(c.member, &pb.EnableDeviceTypeRequest{OperationId: uuid.NewString(), PreviewToken: p.PreviewToken}, "").(*pb.EnableDeviceTypeResponse).Type
	}
	invalidMove(off(c.newType(nil, "禁用目标")), "STATE_CONFLICT")
	off(leaf)
	root = off(root)
	root = on(root)
	leaf = c.catalogType(leaf.TypeId)
	if leaf.Enabled || leaf.Available || c.catalogModel(model.ModelId).Available {
		t.Fatal("disabled child revived")
	}
	root = off(root)
	leaf = on(c.catalogType(leaf.TypeId))
	if !leaf.Enabled || leaf.Available || leaf.GetBlockedBy() != root.TypeId {
		t.Fatal("blocked child became selectable")
	}
	on(root)
	if !c.catalogModel(model.ModelId).Available {
		t.Fatal("eligible model was not restored")
	}
	direct := c.newType(nil, "隐藏占用")
	reg := c.call(c.member, &pb.PreviewRegistrationRequest{Input: &pb.DeviceInput{Name: "隐藏档案", Profile: &pb.DeviceInput_Direct{Direct: &pb.DirectProfile{TypeId: direct.TypeId}}}}, "").(*pb.PreviewRegistrationResponse).Preview
	c.call(c.member, &pb.RegisterDeviceRequest{OperationId: uuid.NewString(), PreviewToken: reg.PreviewToken}, "")
	detail := c.call(c.second, &pb.GetDeviceTypeRequest{TypeId: direct.TypeId}, "").(*pb.GetDeviceTypeResponse)
	if detail.Devices != nil || detail.Models != nil {
		t.Fatal("type viewer saw unauthorized metrics")
	}
	c.call(c.second, &pb.PreviewTypeDeletionRequest{Target: typeRef(direct), Reason: "隐藏占用测试"}, "STATE_CONFLICT")
	empty := c.newType(nil, "重建")
	deletePreview := c.call(c.second, &pb.PreviewTypeDeletionRequest{Target: typeRef(empty), Reason: "删除旧对象"}, "").(*pb.PreviewTypeDeletionResponse).Preview
	c.call(c.second, &pb.DeleteDeviceTypeRequest{OperationId: uuid.NewString(), PreviewToken: deletePreview.PreviewToken}, "")
	replacement := c.newType(nil, empty.Name)
	if replacement.TypeId == empty.TypeId {
		t.Fatal("type ID reused")
	}
	c.expectCount(0, "SELECT count(*) FROM device_type_paths WHERE descendant_id=?", empty.TypeId)
}

func TestDeviceCatalogCodeAndDuplicateConfirmation(t *testing.T) {
	c := catalogSetup(t)
	leaf := c.newType(nil, "重复确认")
	var next int64
	check(t, c.maintenance.Raw("SELECT CASE WHEN is_called THEN last_value+1 ELSE last_value END FROM device_model_code_seq").Row().Scan(&next))
	c.newModel(leaf, fmt.Sprintf("MDL-%08d", next))
	auto := c.call(c.member, &pb.PreviewModelCreationRequest{Input: &pb.ModelInput{Type: typeRef(leaf), Name: "自动编号"}}, "").(*pb.PreviewModelCreationResponse).Preview
	created := c.call(c.member, &pb.CreateDeviceModelRequest{OperationId: uuid.NewString(), PreviewToken: auto.PreviewToken}, "").(*pb.CreateDeviceModelResponse).Model
	if created.Code != fmt.Sprintf("MDL-%08d", next+1) {
		t.Fatal("auto code did not skip collision")
	}
	original := c.liveModel(leaf, "SAME")
	match := func(maker, vendor, version string) *pb.CatalogPreview {
		t.Helper()
		input := &pb.ModelInput{Type: typeRef(leaf), Name: "同款", Manufacturer: &maker, VendorModel: &vendor, HardwareVersion: &version}
		return c.call(c.member, &pb.PreviewModelCreationRequest{Input: input}, "").(*pb.PreviewModelCreationResponse).Preview
	}
	for _, maker := range []string{"", "乙厂", "甲 厂"} {
		if match(maker, "SAME", "1").DuplicateModel {
			t.Fatal("unexpected identity collision")
		}
	}
	other := c.call(c.member, &pb.CreateDeviceModelRequest{OperationId: uuid.NewString(), PreviewToken: match("乙厂", "same", "二代").PreviewToken}, "").(*pb.CreateDeviceModelResponse).Model
	disable := c.call(c.member, &pb.PreviewModelDisableRequest{Targets: []*pb.ModelTarget{modelRef(original)}, Reason: "核对停用同款"}, "").(*pb.PreviewModelDisableResponse).Preview
	c.call(c.member, &pb.DisableDeviceModelsRequest{OperationId: uuid.NewString(), PreviewToken: &disable.PreviewToken, BatchId: disable.BatchId}, "")
	original = c.catalogModel(original.ModelId)
	held := match(" 甲厂 ", "same", "三代")
	if len(held.MatchingModels) != 1 || held.MatchingModels[0].Status != pb.ModelStatus_MODEL_STATUS_DISABLED {
		t.Fatal("inactive duplicate not included")
	}
	extra := match("甲厂", "SAME", "四代")
	c.call(c.member, &pb.CreateDeviceModelRequest{OperationId: uuid.NewString(), PreviewToken: extra.PreviewToken, ConfirmModelDuplicate: true}, "")
	c.call(c.member, &pb.CreateDeviceModelRequest{OperationId: uuid.NewString(), PreviewToken: held.PreviewToken, ConfirmModelDuplicate: true}, "PREVIEW_STALE")
	restore := c.call(c.member, &pb.PreviewModelEnableRequest{Targets: []*pb.ModelTarget{modelRef(original)}}, "").(*pb.PreviewModelEnableResponse).Preview
	c.call(c.member, &pb.EnableDeviceModelsRequest{OperationId: uuid.NewString(), PreviewToken: &restore.PreviewToken, BatchId: restore.BatchId}, "")
	original = c.catalogModel(original.ModelId)
	c.call(c.member, c.association(c.member, original, "DUPLICATE", "0042"), "")
	reg := c.call(c.member, &pb.PreviewRegistrationRequest{Input: &pb.DeviceInput{Name: "隐藏重复", Profile: c.direct("传感器", "乙厂"), SerialNumber: ptr("0042")}}, "").(*pb.PreviewRegistrationResponse).Preview
	c.call(c.member, &pb.RegisterDeviceRequest{OperationId: uuid.NewString(), PreviewToken: reg.PreviewToken}, "")
	c.allow(c.b, "独立纠错", a.ModelRead, a.ModelCorrect)
	change := &pb.PreviewModelCorrectionRequest{Target: modelRef(original), ChangedFields: []pb.IdentityField{pb.IdentityField_IDENTITY_FIELD_MANUFACTURER}, Manufacturer: ptr("乙厂"), Reason: "核对铭牌"}
	hidden := c.call(c.second, change, "").(*pb.PreviewModelCorrectionResponse).Preview
	if !hidden.DuplicateDevice || !hidden.DuplicateModel || hidden.AffectedDevices != nil || len(hidden.MatchingDevices) != 0 || len(hidden.MatchingModels) != 1 || hidden.MatchingModels[0].ModelId != other.ModelId {
		t.Fatal("independent duplicate flags or visibility failed")
	}
	full := c.call(c.member, change, "").(*pb.PreviewModelCorrectionResponse).Preview
	if len(full.MatchingDevices) != 1 || full.GetAffectedDevices() != 1 {
		t.Fatal("wrong visible collision preview")
	}
	for _, model := range []bool{false, true} {
		c.call(c.second, &pb.CorrectModelIdentityRequest{OperationId: uuid.NewString(), PreviewToken: hidden.PreviewToken, ConfirmModelDuplicate: model, ConfirmDeviceDuplicate: !model}, "STATE_CONFLICT")
	}
	c.call(c.second, &pb.CorrectModelIdentityRequest{OperationId: uuid.NewString(), PreviewToken: hidden.PreviewToken, ConfirmModelDuplicate: true, ConfirmDeviceDuplicate: true}, "")
	if c.catalogModel(original.ModelId).Manufacturer != "乙厂" {
		t.Fatal("identity was not corrected")
	}
	change = &pb.PreviewModelCorrectionRequest{Target: modelRef(c.catalogModel(original.ModelId)), ChangedFields: []pb.IdentityField{pb.IdentityField_IDENTITY_FIELD_HARDWARE_VERSION}, HardwareVersion: ptr("V1.1"), Reason: "硬件标签校对"}
	version := c.call(c.second, change, "").(*pb.PreviewModelCorrectionResponse).Preview
	if !version.DuplicateModel || version.DuplicateDevice {
		t.Fatal("hardware-only correction changed the wrong match set")
	}
}

func TestDeviceCatalogMixedBatches(t *testing.T) {
	c := catalogSetup(t)
	leaf := c.newType(nil, "批量办理")
	dst := c.newType(nil, "新分类")
	active := c.liveModel(dst, "READY")
	pending := c.newModel(leaf, "PENDING")
	input := &pb.ModelInput{Type: typeRef(leaf), Name: "缺少身份"}
	newPreview := c.call(c.member, &pb.PreviewModelCreationRequest{Input: input}, "").(*pb.PreviewModelCreationResponse).Preview
	missing := c.call(c.member, &pb.CreateDeviceModelRequest{OperationId: uuid.NewString(), PreviewToken: newPreview.PreviewToken}, "").(*pb.CreateDeviceModelResponse).Model
	if len(missing.Completeness.RequiredMissing) != 2 || !slices.Contains(missing.Completeness.OptionalMissing, "MANUAL") {
		t.Fatal("missing completeness fields")
	}
	for _, code := range []string{"manufacturer", "MANUAL"} {
		r := c.call(c.member, &pb.ListDeviceModelsRequest{TypeId: &leaf.TypeId, Missing: &code}, "").(*pb.ListDeviceModelsResponse)
		if code == "manufacturer" && r.Total != 1 || code == "MANUAL" && r.Total != 2 {
			t.Fatal("missing-field filter")
		}
	}
	enable := func(models ...*pb.DeviceModel) *pb.BatchResult {
		t.Helper()
		var targets []*pb.ModelTarget
		for _, m := range models {
			targets = append(targets, modelRef(m))
		}
		pre := c.call(c.member, &pb.PreviewModelEnableRequest{Targets: targets}, "").(*pb.PreviewModelEnableResponse).Preview
		return c.call(c.member, &pb.EnableDeviceModelsRequest{OperationId: uuid.NewString(), BatchId: pre.BatchId, PreviewToken: &pre.PreviewToken}, "").(*pb.EnableDeviceModelsResponse).Batch
	}
	result := enable(pending, missing, active)
	if result.Counts.Success != 1 || result.Counts.Failed != 1 || result.Counts.Skipped != 1 || result.Items[1].GetReasonCode() != "MODEL_INCOMPLETE" || result.Items[1].GetMessage() == "" || result.Items[1].GetName() == "" {
		t.Fatal("unexpected mixed enable result", result.Counts)
	}
	correct := &pb.PreviewModelCorrectionRequest{Target: modelRef(missing), Reason: "补录", ChangedFields: []pb.IdentityField{pb.IdentityField_IDENTITY_FIELD_MANUFACTURER, pb.IdentityField_IDENTITY_FIELD_VENDOR_MODEL}, Manufacturer: ptr("厂商"), VendorModel: ptr("型号")}
	pre := c.call(c.member, correct, "").(*pb.PreviewModelCorrectionResponse).Preview
	missing = c.call(c.member, &pb.CorrectModelIdentityRequest{OperationId: uuid.NewString(), PreviewToken: pre.PreviewToken}, "").(*pb.CorrectModelIdentityResponse).Model
	if len(missing.Completeness.RequiredMissing) != 0 || enable(missing).Counts.Success != 1 {
		t.Fatal("optional documents blocked enablement")
	}
	pending = c.catalogModel(pending.ModelId)
	missing = c.catalogModel(missing.ModelId)
	classification := &pb.PreviewModelClassificationRequest{Targets: []*pb.ModelTarget{modelRef(pending), modelRef(active), modelRef(missing)}, Type: typeRef(dst), Reason: "按原理分型"}
	preview := c.call(c.member, classification, "").(*pb.PreviewModelClassificationResponse).Preview
	c.call(c.member, c.recode(missing, "LATEST"), "")
	batch := c.call(c.member, &pb.ClassifyDeviceModelsRequest{OperationId: uuid.NewString(), BatchId: preview.BatchId, PreviewToken: &preview.PreviewToken}, "").(*pb.ClassifyDeviceModelsResponse).Batch
	if batch.Counts.Success != 1 || batch.Counts.Skipped != 1 || batch.Counts.Failed != 1 || batch.Items[2].GetReasonCode() != "VERSION_CONFLICT" {
		t.Fatal("stale item contaminated other classifications", batch.Counts)
	}
	if c.catalogModel(pending.ModelId).TypeId != dst.TypeId || c.catalogModel(missing.ModelId).TypeId != leaf.TypeId {
		t.Fatal("classification moved wrong targets")
	}
}

func TestDeviceCatalogSplitInvalidPlan(t *testing.T) {
	c := catalogSetup(t)
	leaf := c.newType(nil, "细分边界")
	first := c.newModel(leaf, "AVAILABLE")
	second := c.liveModel(leaf, "DISABLED")
	disable := c.call(c.member, &pb.PreviewModelDisableRequest{Targets: []*pb.ModelTarget{modelRef(second)}, Reason: "测试关闭"}, "").(*pb.PreviewModelDisableResponse).Preview
	c.call(c.member, &pb.DisableDeviceModelsRequest{OperationId: uuid.NewString(), BatchId: disable.BatchId, PreviewToken: &disable.PreviewToken}, "")
	second = c.catalogModel(second.ModelId)
	draft := c.call(c.member, &pb.BeginTypeSplitRequest{OperationId: uuid.NewString(), Target: typeRef(leaf), Reason: "分配所有状态", Children: []*pb.SplitChild{
		{ChildKey: "next", Input: &pb.TypeInput{Name: "新子类"}},
	}}, "").(*pb.BeginTypeSplitResponse)
	put := func(part int32, key string, m *pb.DeviceModel, want string) {
		t.Helper()
		c.call(c.member, &pb.PutTypeSplitPartRequest{OperationId: uuid.NewString(), DraftId: draft.DraftId, Part: part, Assignments: []*pb.SplitAssignment{{ChildKey: key, Model: modelRef(m)}}}, want)
	}
	put(1, "omitted", first, "INVALID_ARGUMENT")
	put(1, "next", first, "")
	c.call(c.member, &pb.PreviewTypeSplitRequest{DraftId: draft.DraftId, TotalParts: 1}, "INVALID_ARGUMENT")
	put(2, "next", first, "")
	c.call(c.member, &pb.PreviewTypeSplitRequest{DraftId: draft.DraftId, TotalParts: 2}, "INVALID_ARGUMENT")
	c.expectCount(0, "SELECT count(*) FROM device_types WHERE parent_id=?", leaf.TypeId)
	c.expectCount(2, "SELECT count(*) FROM device_models WHERE type_id=?", leaf.TypeId)
	c.expectCount(0, "SELECT count(*) FROM device_catalog_events WHERE type_id=? AND event_type='SPLIT'", leaf.TypeId)
	if c.catalogModel(second.ModelId).Status != pb.ModelStatus_MODEL_STATUS_DISABLED {
		t.Fatal("invalid plan mutated model")
	}
}

func TestDeviceCatalogCasesSnapshots(t *testing.T) {
	c := catalogSetup(t)
	c.allow(c.u, "保留首用记录", a.DeviceRead, a.DeviceRetire, a.DeviceDelete)
	root := c.newType(nil, "退役原路径")
	leaf := c.newType(root, "退役末级")
	c.call(c.member, &pb.PreviewTypeDeletionRequest{Target: typeRef(c.catalogType(root.TypeId)), Reason: "仍有子类型"}, "STATE_CONFLICT")
	archived := c.liveModel(leaf, "ARCHIVED")
	removed := c.liveModel(leaf, "REMOVED")
	historic := c.call(c.member, c.association(c.member, archived, "HISTORIC", "001"), "").(*pb.RegisterDeviceResponse).Device
	deleted := c.call(c.member, c.association(c.member, removed, "DELETED", "002"), "").(*pb.RegisterDeviceResponse).Device
	retire := c.call(c.member, &pb.PreviewRetireRequest{Items: c.coreList(historic.DeviceId), Reason: "退役并保留路径"}, "").(*pb.PreviewRetireResponse).Preview
	c.checkBatch(c.member, &pb.RetireDevicesRequest{OperationId: uuid.NewString(), BatchId: retire.BatchId, PreviewToken: &retire.PreviewToken}, 1, 0, 0)
	c.checkBatch(c.member, c.remove(c.member, c.coreList(deleted.DeviceId)...), 1, 0, 0)
	for id, count := range map[string]int64{archived.ModelId: 1, removed.ModelId: 0} {
		detail := c.call(c.member, &pb.GetDeviceModelRequest{ModelId: id}, "").(*pb.GetDeviceModelResponse)
		if !detail.Model.CodeLocked || detail.Model.FirstUsedAt == nil || detail.Devices.Total != count || detail.Devices.Retired != count {
			t.Fatal("retirement or deletion changed first-use semantics", detail)
		}
		c.expectCount(1, "SELECT count(*) FROM device_model_first_use WHERE model_id=?", id)
		c.call(c.member, &pb.PreviewModelDeletionRequest{Target: modelRef(detail.Model), Reason: "尝试删除已使用型号"}, "STATE_CONFLICT")
		c.call(c.member, &pb.PreviewModelUpdateRequest{Target: modelRef(detail.Model), ChangedFields: []pb.ModelField{pb.ModelField_MODEL_FIELD_CODE}, Code: ptr("UNLOCKED")}, "STATE_CONFLICT")
	}
	live := c.call(c.member, c.association(c.member, archived, "CURRENT", "003"), "").(*pb.RegisterDeviceResponse).Device
	correction := c.call(c.member, &pb.PreviewModelCorrectionRequest{Target: modelRef(c.catalogModel(archived.ModelId)), ChangedFields: []pb.IdentityField{pb.IdentityField_IDENTITY_FIELD_MANUFACTURER}, Manufacturer: ptr("乙厂"), Reason: "纠正铭牌"}, "").(*pb.PreviewModelCorrectionResponse).Preview
	c.call(c.member, &pb.CorrectModelIdentityRequest{OperationId: uuid.NewString(), PreviewToken: correction.PreviewToken}, "")
	dst := c.newType(nil, "实际分类")
	pre := c.call(c.member, &pb.PreviewModelClassificationRequest{Targets: []*pb.ModelTarget{modelRef(c.catalogModel(archived.ModelId))}, Type: typeRef(dst), Reason: "更正类型"}, "").(*pb.PreviewModelClassificationResponse).Preview
	batch := c.call(c.member, &pb.ClassifyDeviceModelsRequest{OperationId: uuid.NewString(), BatchId: pre.BatchId, PreviewToken: &pre.PreviewToken}, "").(*pb.ClassifyDeviceModelsResponse).Batch
	if batch.Counts.Success != 1 {
		t.Fatal("classification failed", batch)
	}
	revision := c.call(c.member, &pb.ListDeviceTypesRequest{}, "").(*pb.ListDeviceTypesResponse).RootRevision
	move := c.call(c.member, &pb.PreviewTypeMoveRequest{Target: typeRef(c.catalogType(leaf.TypeId)), Location: &pb.PreviewTypeMoveRequest_RootRevision{RootRevision: revision}}, "").(*pb.PreviewTypeMoveResponse).Preview
	c.call(c.member, &pb.MoveDeviceTypeRequest{OperationId: uuid.NewString(), PreviewToken: move.PreviewToken}, "")
	current := c.call(c.member, &pb.GetDeviceRequest{DeviceId: live.DeviceId}, "").(*pb.GetDeviceResponse).Detail.Device
	snapshot := c.call(c.member, &pb.GetDeviceRequest{DeviceId: historic.DeviceId}, "").(*pb.GetDeviceResponse).Detail.Device
	if current.Manufacturer != "乙厂" || current.EffectiveType.TypeId != dst.TypeId || current.Version != live.Version ||
		snapshot.Manufacturer != "甲厂" || !slices.Equal(snapshot.EffectiveType.PathIds, leaf.PathIds) || snapshot.Version != historic.Version+1 {
		t.Fatal("current device or frozen snapshot incorrect", current, snapshot)
	}
	c.expectCount(1, "SELECT count(*) FROM device_events WHERE device_id=?", live.DeviceId)
	c.expectCount(2, "SELECT count(*) FROM device_events WHERE device_id=?", historic.DeviceId)
	for _, tc := range []struct {
		maker, serial string
		match         bool
	}{
		{"甲厂", "001", true}, {"乙厂", "001", false},
		{"甲厂", "003", false}, {"乙厂", "003", true},
		{"甲厂", "002", false},
	} {
		input := &pb.DeviceInput{Name: "纠错后复查", Profile: c.direct("传感器", tc.maker), SerialNumber: &tc.serial}
		pre := c.call(c.member, &pb.PreviewRegistrationRequest{Input: input}, "").(*pb.PreviewRegistrationResponse).Preview
		if pre.Duplicate != tc.match {
			t.Fatalf("duplicate mismatch for %s %s", tc.maker, tc.serial)
		}
	}
	empty := c.call(c.member, &pb.GetDeviceTypeRequest{TypeId: root.TypeId}, "").(*pb.GetDeviceTypeResponse)
	if !empty.Type.Leaf || empty.Models.Total != 0 || empty.Devices.Total != 1 || empty.Devices.Retired != 1 {
		t.Fatal("expected only a retired path to use the old root", empty)
	}
	c.call(c.member, &pb.PreviewTypeDeletionRequest{Target: typeRef(empty.Type), Reason: "仅退役快照引用"}, "STATE_CONFLICT")
	stop := c.call(c.member, &pb.PreviewModelDisableRequest{Targets: []*pb.ModelTarget{modelRef(c.catalogModel(archived.ModelId))}, Reason: "已使用型号停止新增"}, "").(*pb.PreviewModelDisableResponse).Preview
	result := c.call(c.member, &pb.DisableDeviceModelsRequest{OperationId: uuid.NewString(), BatchId: stop.BatchId, PreviewToken: &stop.PreviewToken}, "").(*pb.DisableDeviceModelsResponse).Batch
	if m := c.catalogModel(archived.ModelId); result.Counts.Success != 1 || !m.CodeLocked || m.Status != pb.ModelStatus_MODEL_STATUS_DISABLED {
		t.Fatal("used model could not be disabled without unlocking its code")
	}
}

func TestDeviceCatalogCasesVisibility(t *testing.T) {
	c := catalogSetup(t)
	c.allow(c.u, "解除关联员", a.DeviceRead, a.UnbindModel)
	root := c.newType(nil, "可见汇总")
	leaf := c.newType(root, "可见末级")
	model := c.liveModel(leaf, "METRICS")
	first := c.call(c.member, c.association(c.member, model, "VISIBLE", "001"), "").(*pb.RegisterDeviceResponse).Device
	second := c.call(c.member, c.association(c.member, model, "HIDDEN", "002"), "").(*pb.RegisterDeviceResponse).Device
	reg := c.call(c.member, &pb.PreviewRegistrationRequest{Input: &pb.DeviceInput{Name: "直属档案", Profile: &pb.DeviceInput_Direct{Direct: &pb.DirectProfile{TypeId: root.TypeId, Manufacturer: ptr("乙厂")}}}}, "").(*pb.PreviewRegistrationResponse).Preview
	direct := c.call(c.member, &pb.RegisterDeviceRequest{OperationId: uuid.NewString(), PreviewToken: reg.PreviewToken}, "").(*pb.RegisterDeviceResponse).Device
	c.commit(grantTo(c.role("限定两台", a.TypeRead, a.ModelRead, a.DeviceRead), c.b.ID, deviceBinding(a.DeviceRead, a.SelectedDevices, first.DeviceId, direct.DeviceId)))
	only := c.seed("type-only", false, d.Enabled, true)
	c.allow(only, "仅查类型", a.TypeRead)
	viewer := c.device(only)
	limited := c.call(viewer, &pb.GetDeviceTypeRequest{TypeId: root.TypeId}, "").(*pb.GetDeviceTypeResponse)
	if limited.Models != nil || limited.Devices != nil {
		t.Fatal("type-only viewer received protected aggregates")
	}
	c.call(viewer, &pb.ListDevicesRequest{Filter: &pb.DeviceFilter{TypeIds: []string{root.TypeId}}}, "FORBIDDEN")
	checkIDs := func(actor in.Meta, subtree bool, maker string, want ...string) {
		t.Helper()
		query := &pb.GetDeviceTypeRequest{TypeId: root.TypeId, IncludeDescendants: &subtree}
		filter := &pb.DeviceFilter{TypeIds: []string{root.TypeId}, IncludeDescendants: &subtree}
		if maker != "" {
			query.Manufacturer = &maker
			filter.Manufacturers = []string{maker}
		}
		summary := c.call(actor, query, "").(*pb.GetDeviceTypeResponse)
		page := c.call(actor, &pb.ListDevicesRequest{Filter: filter}, "").(*pb.ListDevicesResponse)
		var actual []string
		var unlinked int64
		for _, item := range page.Items {
			actual = append(actual, item.DeviceId)
			if item.ModelSummary == nil {
				unlinked++
			}
		}
		slices.Sort(actual)
		slices.Sort(want)
		if !slices.Equal(actual, want) || page.Total != int64(len(want)) || summary.Devices.Total != page.Total ||
			summary.Devices.Unlinked != unlinked || summary.Devices.Pending != page.Total {
			t.Fatal("metrics and visible IDs disagree", summary, actual, want)
		}
		models := c.call(actor, &pb.ListDeviceModelsRequest{TypeId: &root.TypeId, IncludeDescendants: &subtree, Manufacturer: query.Manufacturer}, "").(*pb.ListDeviceModelsResponse)
		if summary.Models.Total != models.Total || (subtree && maker != "乙厂" && (models.Total != 1 || models.Items[0].ModelId != model.ModelId)) {
			t.Fatal("model and device scopes were mixed", summary.Models, models)
		}
	}
	checkIDs(c.member, true, "", first.DeviceId, second.DeviceId, direct.DeviceId)
	checkIDs(c.second, true, "", first.DeviceId, direct.DeviceId)
	for _, actor := range []in.Meta{c.member, c.second} {
		checkIDs(actor, false, "", direct.DeviceId)
		checkIDs(actor, true, "乙厂", direct.DeviceId)
	}
	checkIDs(c.member, true, "甲厂", first.DeviceId, second.DeviceId)
	checkIDs(c.second, true, "甲厂", first.DeviceId)
	unbind := c.call(c.member, &pb.PreviewModelDetachmentRequest{Target: c.coreTarget(first.DeviceId, first.Version, first.MembershipVersion), OldModelId: model.ModelId, Reason: "解除误关联"}, "").(*pb.PreviewModelDetachmentResponse).Preview
	c.call(c.member, &pb.UnbindDeviceModelRequest{OperationId: uuid.NewString(), PreviewToken: unbind.PreviewToken}, "")
	for i, actor := range []in.Meta{c.member, c.second} {
		detail := c.call(actor, &pb.GetDeviceModelRequest{ModelId: model.ModelId}, "").(*pb.GetDeviceModelResponse)
		page := c.call(actor, &pb.ListDevicesRequest{Filter: &pb.DeviceFilter{ModelIds: []string{model.ModelId}}}, "").(*pb.ListDevicesResponse)
		if detail.Devices.Total != int64(1-i) || detail.Devices.Total != page.Total || (page.Total == 1 && page.Items[0].DeviceId != second.DeviceId) {
			t.Fatal("detached device included in model metrics", detail, page)
		}
	}
	checkIDs(c.second, true, "", first.DeviceId, direct.DeviceId)
}

func TestDeviceCatalogCasesManualCompleteness(t *testing.T) {
	c := catalogSetup(t)
	c.allow(c.u, "手册维护", a.ModelRead, a.MaterialManage, a.MaterialDelete, a.MaterialHistory)
	c.allow(c.b, "仅查型号历史", a.ModelRead, a.ModelHistory)
	model := c.liveModel(c.newType(nil, "手册核对"), "SINGLE-MANUAL")
	assertManual := func(present bool) *pb.DeviceModel {
		t.Helper()
		m := c.catalogModel(model.ModelId)
		if m.Status != model.Status || m.Version != model.Version || m.CodeLocked ||
			slices.Contains(m.Completeness.OptionalMissing, "MANUAL") == present ||
			slices.Contains(m.Completeness.MaterialCategories, "MANUAL") != present {
			t.Fatal("manual completeness or independent model status mismatch", m)
		}
		return m
	}
	assertManual(false)
	change := &pb.PreviewMaterialChangeRequest{Model: modelRef(model),
		Metadata: &pb.MaterialMetadata{Category: pb.MaterialCategory_MATERIAL_CATEGORY_MANUAL, Title: "唯一使用手册"},
		Content:  &pb.PreviewMaterialChangeRequest_ExternalUrl{ExternalUrl: "https://manuals.example.org/read"}}
	pre := c.call(c.member, change, "").(*pb.PreviewMaterialChangeResponse).Preview
	first := c.call(c.member, &pb.SaveModelMaterialRequest{OperationId: uuid.NewString(), PreviewToken: pre.PreviewToken, Summary: pre.Summary}, "").(*pb.SaveModelMaterialResponse)
	current := assertManual(true)
	c.expectCount(0, "SELECT count(*) FROM device_model_first_use WHERE model_id=?", model.ModelId)
	c.call(c.member, &pb.PreviewModelDeletionRequest{Target: modelRef(current), Reason: "唯一手册仍有效"}, "STATE_CONFLICT")
	versions := &pb.ListMaterialVersionsRequest{Source: &pb.MaterialSource{Source: "L1", ModelId: model.ModelId}, AssetId: first.Receipt.GetTargetId()}
	c.call(c.second, &pb.ListModelEventsRequest{ModelId: model.ModelId}, "")
	c.call(c.second, versions, "FORBIDDEN")
	target := &pb.MaterialTarget{AssetId: versions.AssetId, RevisionId: first.RevisionId, ExpectedVersion: 1}
	del := c.call(c.member, &pb.PreviewMaterialDeletionRequest{ModelId: model.ModelId, Target: target, Reason: "撤下唯一手册"}, "").(*pb.PreviewMaterialDeletionResponse).Preview
	c.call(c.member, &pb.DeleteModelMaterialRequest{OperationId: uuid.NewString(), PreviewToken: del.PreviewToken, Summary: del.Summary}, "")
	assertManual(false)
	c.call(c.second, versions, "FORBIDDEN")
	c.expectCount(1, "SELECT count(*) FROM device_material_versions WHERE asset_id=?", target.AssetId)
}

func TestDeviceCatalogCasesState(t *testing.T) {
	c := catalogSetup(t)
	root := c.newType(nil, "状态核对")
	leaf := c.newType(root, "混合分支")
	pending := c.newModel(leaf, "PENDING")
	c.call(c.member, &pb.PreviewTypeDeletionRequest{Target: typeRef(leaf), Reason: "仅待启用型号占用"}, "STATE_CONFLICT")
	sibling := c.newType(root, "停用子类型")
	ready := c.liveModel(leaf, "READY")
	disabled := c.liveModel(leaf, "DISABLED")
	stale := c.liveModel(leaf, "RECODE")
	disable := func(models ...*pb.DeviceModel) *pb.DisableDeviceModelsRequest {
		t.Helper()
		req := &pb.PreviewModelDisableRequest{Reason: "测试部分停用"}
		for _, m := range models {
			req.Targets = append(req.Targets, modelRef(m))
		}
		pre := c.call(c.member, req, "").(*pb.PreviewModelDisableResponse).Preview
		return &pb.DisableDeviceModelsRequest{OperationId: uuid.NewString(), BatchId: pre.BatchId, PreviewToken: &pre.PreviewToken}
	}
	c.call(c.member, disable(disabled), "")
	disabled = c.catalogModel(disabled.ModelId)
	batch := disable(ready, pending, disabled, stale)
	c.call(c.member, c.recode(stale, "RENAMED"), "")
	result := c.call(c.member, batch, "").(*pb.DisableDeviceModelsResponse).Batch
	if result.Counts.Success != 1 || result.Counts.Skipped != 1 || result.Counts.Failed != 2 ||
		result.Items[1].GetReasonCode() != "INVALID_STATE" || result.Items[3].GetReasonCode() != "VERSION_CONFLICT" {
		t.Fatal("pending model or mid-batch conflict was mishandled", result)
	}
	// Reuse the released code with a different vendor model to isolate code uniqueness.
	reuse := &pb.ModelInput{Code: ptr("RECODE"), Type: typeRef(leaf), Name: "新占用者", VendorModel: ptr("另一款"), Manufacturer: ptr("甲厂")}
	input := &pb.PreviewModelCreationRequest{Input: reuse}
	c.call(c.member, input, "")
	c.expectCount(0, "SELECT count(*) FROM device_models WHERE code='RECODE'")
	pre := c.call(c.member, input, "").(*pb.PreviewModelCreationResponse).Preview
	replacement := c.call(c.member, &pb.CreateDeviceModelRequest{OperationId: uuid.NewString(), PreviewToken: pre.PreviewToken}, "").(*pb.CreateDeviceModelResponse).Model
	if replacement.ModelId == stale.ModelId || replacement.Status != pb.ModelStatus_MODEL_STATUS_PENDING {
		t.Fatal("reused code inherited another model's identity")
	}
	off := func(node *pb.DeviceType) {
		t.Helper()
		pre := c.call(c.member, &pb.PreviewTypeDisableRequest{Target: typeRef(c.catalogType(node.TypeId)), Reason: "停用测试"}, "").(*pb.PreviewTypeDisableResponse).Preview
		c.call(c.member, &pb.DisableDeviceTypeRequest{OperationId: uuid.NewString(), PreviewToken: pre.PreviewToken}, "")
	}
	off(sibling)
	off(root)
	if c.catalogModel(stale.ModelId).Available {
		t.Fatal("active model remained selectable under disabled root")
	}
	enable := c.call(c.member, &pb.PreviewTypeEnableRequest{Target: typeRef(c.catalogType(root.TypeId))}, "").(*pb.PreviewTypeEnableResponse).Preview
	c.call(c.member, &pb.EnableDeviceTypeRequest{OperationId: uuid.NewString(), PreviewToken: enable.PreviewToken}, "")
	if c.catalogType(sibling.TypeId).Enabled || c.catalogModel(ready.ModelId).Available ||
		c.catalogModel(disabled.ModelId).Status != pb.ModelStatus_MODEL_STATUS_DISABLED ||
		c.catalogModel(pending.ModelId).Status != pb.ModelStatus_MODEL_STATUS_PENDING || !c.catalogModel(stale.ModelId).Available {
		t.Fatal("root restore changed descendant statuses")
	}
	page := c.call(c.member, &pb.ListDeviceModelsRequest{TypeId: &root.TypeId, PathQuery: ptr("状态核对/混合分支"), Manufacturer: ptr("甲厂"),
		Keyword: ptr("目录测试"), Status: pb.ModelStatus_MODEL_STATUS_ENABLED.Enum(), Available: proto.Bool(true)}, "").(*pb.ListDeviceModelsResponse)
	if page.Total != 1 || page.Items[0].ModelId != stale.ModelId || page.Items[0].Code != "RENAMED" {
		t.Fatal("compound filters did not return the only eligible model", page)
	}
	patch := &pb.PreviewModelUpdateRequest{Target: modelRef(page.Items[0]), Name: ptr("改名后"), DescriptionLines: []string{"说明一", "说明二"},
		SpecificationLines: []string{"规格一", "", "规格二"}, ChangedFields: []pb.ModelField{pb.ModelField_MODEL_FIELD_NAME, pb.ModelField_MODEL_FIELD_DESCRIPTION, pb.ModelField_MODEL_FIELD_SPECIFICATION}}
	edit := c.call(c.member, patch, "").(*pb.PreviewModelUpdateResponse).Preview
	saved := c.call(c.member, &pb.UpdateDeviceModelRequest{OperationId: uuid.NewString(), PreviewToken: edit.PreviewToken}, "").(*pb.UpdateDeviceModelResponse).Model
	if saved.Name != patch.GetName() || !slices.Equal(saved.DescriptionLines, patch.DescriptionLines) ||
		!slices.Equal(saved.SpecificationLines, patch.SpecificationLines) || saved.Manufacturer != stale.Manufacturer {
		t.Fatal("ordinary model edit did not preserve the requested text and identity")
	}
}

func TestDeviceCatalogCasesPaths(t *testing.T) {
	c := catalogSetup(t)
	root := c.newType(nil, "原根类型")
	middle := c.newType(root, "中间级")
	leaf := c.newType(middle, "最后一级")
	asset := c.liveModel(leaf, "FOLLOW")
	registered := c.call(c.member, c.association(c.member, asset, "FOLLOW-1", "101"), "").(*pb.RegisterDeviceResponse).Device
	c.exec("INSERT INTO device_group_members(group_id,device_id,joined_by) VALUES(?,?,?)", c.A, registered.DeviceId, c.a.ID)
	c.commit(grantTo(c.role("单组只读", a.DeviceRead), c.b.ID, deviceRead(c.A)))
	membership := func() string {
		t.Helper()
		var snapshot string
		check(t, c.maintenance.Raw(`SELECT jsonb_build_array(
 (SELECT jsonb_agg(m ORDER BY m.group_id,m.device_id) FROM device_group_members m),
 (SELECT jsonb_agg(g ORDER BY g.id) FROM grants g),
 (SELECT jsonb_agg(b ORDER BY b.id) FROM grant_scope_groups b),
 (SELECT jsonb_agg(s ORDER BY s.id) FROM grant_scope_conditions s))::text`).Row().Scan(&snapshot))
		return snapshot
	}
	before := membership()
	edit := &pb.PreviewTypeUpdateRequest{Target: typeRef(root), ChangedFields: []pb.TypeField{
		pb.TypeField_TYPE_FIELD_NAME, pb.TypeField_TYPE_FIELD_DESCRIPTION, pb.TypeField_TYPE_FIELD_SORT_ORDER,
	}, Name: ptr("更正根类型"), Description: ptr("检查根目录说明"), SortOrder: proto.Int32(18)}
	p := c.call(c.member, edit, "").(*pb.PreviewTypeUpdateResponse).Preview
	renamed := c.call(c.member, &pb.UpdateDeviceTypeRequest{OperationId: uuid.NewString(), PreviewToken: p.PreviewToken}, "").(*pb.UpdateDeviceTypeResponse).Type
	c.call(c.member, edit, "VERSION_CONFLICT")
	history := c.call(c.member, &pb.ListTypeEventsRequest{TypeId: root.TypeId, Action: ptr("UPDATE")}, "").(*pb.ListTypeEventsResponse)
	if renamed.TypeId != root.TypeId || renamed.Description != edit.GetDescription() || renamed.SortOrder != 18 ||
		history.Total != 1 || len(history.Items[0].Changes) != 3 || !slices.ContainsFunc(history.Items[0].Changes, func(d *pb.Difference) bool {
		return d.Field == "path" && d.Before == root.Name && d.After == renamed.Name
	}) {
		t.Fatal("name, description, ordering or path history was lost", renamed, history)
	}
	assertPaths := func(ids ...string) {
		t.Helper()
		row := c.call(c.second, &pb.GetDeviceRequest{DeviceId: registered.DeviceId}, "").(*pb.GetDeviceResponse).Detail.Device
		if row.ModelSummary.ModelId != asset.ModelId || !slices.Equal(row.EffectiveType.PathIds, ids) || row.Version != registered.Version ||
			!slices.Contains(row.EffectiveType.PathNames, renamed.Name) || membership() != before {
			t.Fatal("movement affected grants, group membership or device identity", row)
		}
		for end, id := range ids {
			c.expectCount(int64(end+1), "SELECT count(*) FROM device_type_paths WHERE descendant_id=?", id)
			for start, ancestor := range ids[:end+1] {
				c.expectCount(1, "SELECT count(*) FROM device_type_paths WHERE descendant_id=? AND ancestor_id=? AND depth=?", id, ancestor, end-start)
			}
		}
	}
	assertPaths(root.TypeId, middle.TypeId, leaf.TypeId)
	occupied := c.newType(nil, "名称冲突")
	c.newType(occupied, renamed.Name)
	c.call(c.member, &pb.PreviewTypeMoveRequest{Target: typeRef(renamed), Location: &pb.PreviewTypeMoveRequest_Parent{Parent: typeRef(occupied)}}, "STATE_CONFLICT")
	assertPaths(root.TypeId, middle.TypeId, leaf.TypeId)
	dst := c.newType(nil, "移动目标")
	move := c.call(c.member, &pb.PreviewTypeMoveRequest{Target: typeRef(renamed), Location: &pb.PreviewTypeMoveRequest_Parent{Parent: typeRef(dst)}}, "").(*pb.PreviewTypeMoveResponse).Preview
	moved := c.call(c.member, &pb.MoveDeviceTypeRequest{OperationId: uuid.NewString(), PreviewToken: move.PreviewToken}, "").(*pb.MoveDeviceTypeResponse).Type
	assertPaths(dst.TypeId, root.TypeId, middle.TypeId, leaf.TypeId)
	revision := c.call(c.member, &pb.ListDeviceTypesRequest{}, "").(*pb.ListDeviceTypesResponse).RootRevision
	back := c.call(c.member, &pb.PreviewTypeMoveRequest{Target: typeRef(moved), Location: &pb.PreviewTypeMoveRequest_RootRevision{RootRevision: revision}}, "").(*pb.PreviewTypeMoveResponse).Preview
	c.call(c.member, &pb.MoveDeviceTypeRequest{OperationId: uuid.NewString(), PreviewToken: back.PreviewToken}, "")
	assertPaths(root.TypeId, middle.TypeId, leaf.TypeId)
}

func TestDeviceCatalogCasesSplit201(t *testing.T) {
	c := catalogSetup(t)
	c.allow(c.u, "细分前退役", a.DeviceRead, a.DeviceRetire)
	leaf := c.newType(nil, "分段校验")
	history := c.liveModel(leaf, "RETIRED-ONLY")
	row := c.call(c.member, c.association(c.member, history, "ONLY", "008"), "").(*pb.RegisterDeviceResponse).Device
	retire := c.call(c.member, &pb.PreviewRetireRequest{Items: c.coreList(row.DeviceId), Reason: "仅有退役实物"}, "").(*pb.PreviewRetireResponse).Preview
	c.checkBatch(c.member, &pb.RetireDevicesRequest{OperationId: uuid.NewString(), PreviewToken: &retire.PreviewToken, BatchId: retire.BatchId}, 1, 0, 0)
	disabled := c.liveModel(leaf, "DISABLED")
	off := c.call(c.member, &pb.PreviewModelDisableRequest{Targets: []*pb.ModelTarget{modelRef(disabled)}, Reason: "细分前停用"}, "").(*pb.PreviewModelDisableResponse).Preview
	c.call(c.member, &pb.DisableDeviceModelsRequest{OperationId: uuid.NewString(), BatchId: off.BatchId, PreviewToken: &off.PreviewToken}, "")
	c.exec(`INSERT INTO device_models(name,code,type_id,manufacturer,vendor_model,created_by,updated_by)
 SELECT '待分配'||i,'ASSIGN-'||i,?,'甲厂','型号'||i,?,? FROM generate_series(1,199) AS i`, leaf.TypeId, c.a.ID, c.a.ID)
	var first []*pb.SplitAssignment
	for page := int32(1); page <= 3; page++ {
		items := c.call(c.member, &pb.ListDeviceModelsRequest{TypeId: &leaf.TypeId, Page: &page, PageSize: proto.Int32(100)}, "").(*pb.ListDeviceModelsResponse)
		for _, item := range items.Items {
			if item.ModelId != history.ModelId {
				first = append(first, &pb.SplitAssignment{ChildKey: "later", Model: modelRef(item)})
			}
		}
	}
	if len(first) != 200 {
		t.Fatal("did not collect all models across pages")
	}
	last := []*pb.SplitAssignment{{ChildKey: "known", Model: modelRef(c.catalogModel(history.ModelId))}}
	draft := func() string {
		t.Helper()
		req := &pb.BeginTypeSplitRequest{OperationId: uuid.NewString(), Target: typeRef(leaf), Reason: "跨段分配",
			Children: []*pb.SplitChild{{ChildKey: "later", Input: &pb.TypeInput{Name: "待细分"}}, {ChildKey: "known", Input: &pb.TypeInput{Name: "已确认"}}}}
		return c.call(c.member, req, "").(*pb.BeginTypeSplitResponse).DraftId
	}
	put := func(id string, part int32, lines []*pb.SplitAssignment, want string) {
		t.Helper()
		c.call(c.member, &pb.PutTypeSplitPartRequest{OperationId: uuid.NewString(), DraftId: id, Part: part, Assignments: lines}, want)
	}
	assertUnchanged := func() {
		t.Helper()
		c.expectCount(0, "SELECT count(*) FROM device_types WHERE parent_id=?", leaf.TypeId)
		c.expectCount(201, "SELECT count(*) FROM device_models WHERE type_id=?", leaf.TypeId)
		c.expectCount(0, "SELECT count(*) FROM device_catalog_events WHERE type_id=? AND event_type='SPLIT'", leaf.TypeId)
		c.expectCount(0, "SELECT count(*) FROM audit_logs WHERE target_id=? AND action=? AND result='SUCCESS'", leaf.TypeId, a.TypeSplit)
		c.expectCount(199, "SELECT count(*) FROM device_models WHERE type_id=? AND version=1", leaf.TypeId)
		if c.catalogType(leaf.TypeId).Version != leaf.Version || c.catalogModel(disabled.ModelId).Version != disabled.Version+1 ||
			c.catalogModel(history.ModelId).Version != history.Version {
			t.Fatal("invalid or abandoned plan changed a version")
		}
	}
	invalid := draft()
	put(invalid, 1, first, "")
	c.call(c.member, &pb.PreviewTypeSplitRequest{DraftId: invalid, TotalParts: 1}, "INVALID_ARGUMENT")
	put(invalid, 2, []*pb.SplitAssignment{{ChildKey: "forged", Model: last[0].Model}}, "INVALID_ARGUMENT")
	put(invalid, 2, first[:1], "")
	c.call(c.member, &pb.PreviewTypeSplitRequest{DraftId: invalid, TotalParts: 2}, "INVALID_ARGUMENT")
	assertUnchanged()
	preview := func() *pb.CatalogPreview {
		t.Helper()
		id := draft()
		put(id, 1, first, "")
		put(id, 1, first, "")
		put(id, 1, first[:199], "STATE_CONFLICT")
		put(id, 2, last, "")
		put(id, 2, last, "")
		return c.call(c.member, &pb.PreviewTypeSplitRequest{DraftId: id, TotalParts: 2}, "").(*pb.PreviewTypeSplitResponse).Preview
	}
	preview()
	assertUnchanged()
	confirmed := &pb.SplitDeviceTypeRequest{OperationId: uuid.NewString(), PreviewToken: preview().PreviewToken}
	result := c.call(c.member, confirmed, "").(*pb.SplitDeviceTypeResponse)
	c.call(c.member, confirmed, "")
	if len(result.Children) != 2 || result.Type.Version != leaf.Version+1 {
		t.Fatal("wrong split result", result)
	}
	c.expectCount(200, "SELECT count(*) FROM device_models m JOIN device_types t ON t.id=m.type_id WHERE t.parent_id=? AND t.name='待细分'", leaf.TypeId)
	c.expectCount(1, "SELECT count(*) FROM device_models m JOIN device_types t ON t.id=m.type_id WHERE t.parent_id=? AND t.name='已确认' AND m.id=?", leaf.TypeId, history.ModelId)
	c.expectCount(1, "SELECT count(*) FROM audit_logs WHERE operation_id=? AND result='SUCCESS'", confirmed.OperationId)
	c.expectCount(1, "SELECT count(*) FROM device_catalog_events WHERE operation_id=? AND event_type='SPLIT'", confirmed.OperationId)
}

func TestDeviceCatalogCasesIdentityRecheck(t *testing.T) {
	c := catalogSetup(t)
	c.allow(c.b, "另一名资料员", a.TypeRead, a.ModelRead, a.ModelCreate)
	oldLeaf := c.newType(nil, "原硬件")
	newLeaf := c.newType(nil, "新硬件")
	preview := func(actor in.Meta, leaf *pb.DeviceType, code *string, revision string) *pb.CatalogPreview {
		t.Helper()
		input := &pb.ModelInput{Type: typeRef(leaf), Name: "应变计硬件", Code: code, Manufacturer: ptr("厂甲"), VendorModel: ptr("MC-3200"), HardwareVersion: &revision}
		return c.call(actor, &pb.PreviewModelCreationRequest{Input: input}, "").(*pb.PreviewModelCreationResponse).Preview
	}
	create := func(actor in.Meta, p *pb.CatalogPreview) *pb.DeviceModel {
		t.Helper()
		return c.call(actor, &pb.CreateDeviceModelRequest{OperationId: uuid.NewString(), PreviewToken: p.PreviewToken, ConfirmModelDuplicate: p.DuplicateModel}, "").(*pb.CreateDeviceModelResponse).Model
	}
	first := create(c.member, preview(c.member, oldLeaf, ptr("abc-01"), "V1"))
	held := preview(c.member, newLeaf, nil, "V3")
	if len(held.MatchingModels) != 1 || held.MatchingModels[0].ModelId != first.ModelId {
		t.Fatal("missing original model")
	}
	second := create(c.second, preview(c.second, newLeaf, nil, "V2"))
	c.call(c.member, &pb.CreateDeviceModelRequest{OperationId: uuid.NewString(), PreviewToken: held.PreviewToken, ConfirmModelDuplicate: true}, "PREVIEW_STALE")
	refresh := preview(c.member, newLeaf, nil, "V3")
	if len(refresh.MatchingModels) != 2 {
		t.Fatal("new duplicate missing on retry")
	}
	third := create(c.member, refresh)
	if first.Code != "ABC-01" || first.Code == second.Code || second.Code == third.Code ||
		first.TypeId != oldLeaf.TypeId || second.TypeId != newLeaf.TypeId || third.TypeId != newLeaf.TypeId {
		t.Fatal("hardware revision reused the original code or type")
	}
	list := c.call(c.member, &pb.ListDeviceModelsRequest{Keyword: ptr("应变计硬件"), Manufacturer: ptr("厂甲"),
		Available: proto.Bool(false), Status: pb.ModelStatus_MODEL_STATUS_PENDING.Enum()}, "").(*pb.ListDeviceModelsResponse)
	revisions := map[string]string{first.ModelId: "V1", second.ModelId: "V2", third.ModelId: "V3"}
	if list.Total != 3 || len(revisions) != 3 {
		t.Fatal("hardware revision overwrote the previous identity")
	}
	for _, m := range list.Items {
		if revisions[m.ModelId] != m.HardwareVersion || m.Version != 1 {
			t.Fatal("list did not distinguish original and new hardware", m)
		}
	}
}

func TestDeviceCatalogBatchReplayProjection(t *testing.T) {
	c := catalogSetup(t)
	c.allow(c.b, "保留型号只读", a.ModelRead)
	grant := c.allow(c.b, "批量停用", a.ModelRead, a.ModelDisable)
	leaf := c.newType(nil, "原型号分类")
	first := c.liveModel(leaf, "M1")
	pending := c.newModel(leaf, "PENDING")
	stopped := c.liveModel(leaf, "STOPPED")
	off := c.call(c.member, &pb.PreviewModelDisableRequest{Targets: []*pb.ModelTarget{modelRef(stopped)}, Reason: "预先停用"}, "").(*pb.PreviewModelDisableResponse).Preview
	c.call(c.member, &pb.DisableDeviceModelsRequest{OperationId: uuid.NewString(), BatchId: off.BatchId, PreviewToken: &off.PreviewToken}, "")
	stopped = c.catalogModel(stopped.ModelId)
	ancestor := c.newType(nil, "原路径")
	pathModel := c.liveModel(c.newType(ancestor, "末级"), "PATH")
	stable := c.liveModel(c.newType(nil, "无关目录"), "STABLE")
	stale := c.newModel(leaf, "STALE")
	targets := []*pb.ModelTarget{modelRef(first), modelRef(pending), modelRef(stopped), modelRef(pathModel), modelRef(stable), modelRef(stale)}
	targets[5].ExpectedVersion++
	pre := c.call(c.second, &pb.PreviewModelDisableRequest{Targets: targets, Reason: "核对批次回执"}, "").(*pb.PreviewModelDisableResponse).Preview
	req := &pb.DisableDeviceModelsRequest{OperationId: uuid.NewString(), BatchId: pre.BatchId, PreviewToken: &pre.PreviewToken}
	query := &pb.GetModelOperationRequest{OperationId: req.OperationId, BatchId: &req.BatchId}
	original := c.call(c.second, req, "").(*pb.DisableDeviceModelsResponse).Batch
	if original.Counts.Success != 3 || original.Counts.Failed != 2 || original.Counts.Skipped != 1 ||
		len(original.Items) != 6 || original.Items[5].Name != nil {
		t.Fatal("incorrect initial projection", original)
	}
	for i, m := range []*pb.DeviceModel{first, pending, stopped, pathModel, stable} {
		if original.Items[i].GetName() != m.Code+" · "+m.Name {
			t.Fatal("unchanged label missing", original.Items[i])
		}
	}
	checkReceipt := func(want *pb.BatchResult) {
		t.Helper()
		replayed := c.call(c.second, req, "").(*pb.DisableDeviceModelsResponse).Batch
		queried := c.call(c.second, query, "").(*pb.GetModelOperationResponse).Batch
		if !proto.Equal(want, replayed) || !proto.Equal(want, queried) {
			t.Fatal("replay or N37 changed the original result or leaked today's label", replayed, queried)
		}
	}
	checkReceipt(original)
	for _, m := range []*pb.DeviceModel{first, pending, stopped} {
		edit := &pb.PreviewModelUpdateRequest{Target: modelRef(c.catalogModel(m.ModelId)),
			ChangedFields: []pb.ModelField{pb.ModelField_MODEL_FIELD_NAME}, Name: ptr("今日名称" + m.Code)}
		preview := c.call(c.member, edit, "").(*pb.PreviewModelUpdateResponse).Preview
		c.call(c.member, &pb.UpdateDeviceModelRequest{OperationId: uuid.NewString(), PreviewToken: preview.PreviewToken}, "")
	}
	after := proto.Clone(original).(*pb.BatchResult)
	for _, item := range after.Items[:3] {
		item.Name = nil
	}
	checkReceipt(after)
	update := &pb.PreviewTypeUpdateRequest{Target: typeRef(c.catalogType(ancestor.TypeId)), ChangedFields: []pb.TypeField{pb.TypeField_TYPE_FIELD_NAME}, Name: ptr("新路径")}
	preview := c.call(c.member, update, "").(*pb.PreviewTypeUpdateResponse).Preview
	c.call(c.member, &pb.UpdateDeviceTypeRequest{OperationId: uuid.NewString(), PreviewToken: preview.PreviewToken}, "")
	after.Items[3].Name = nil
	checkReceipt(after)
	c.expectCount(3, "SELECT count(*) FROM device_catalog_events WHERE operation_id=?", req.OperationId)
	c.expectCount(3, "SELECT count(*) FROM audit_logs WHERE operation_id=? AND result='SUCCESS'", req.OperationId)
	c.call(c.member, query, "TARGET_NOT_FOUND")
	c.commit(in.Request{Operation: "RevokeGrant", ID: grant.ID, ExpectedVersion: grant.Version, Reason: "收回停用权"})
	c.call(c.second, query, "TARGET_NOT_FOUND")
	c.call(c.second, req, "FORBIDDEN")
}
