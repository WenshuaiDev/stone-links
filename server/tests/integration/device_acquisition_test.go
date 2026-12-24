//go:build integration

package integration

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	pb "stone-links/server/gen/device/v1"
	a "stone-links/server/internal/access"
	"stone-links/server/internal/modules/device"
	"stone-links/server/internal/modules/device/migrations"
	"stone-links/server/internal/modules/device/scope"
	"stone-links/server/internal/modules/identity"
	d "stone-links/server/internal/modules/identity/domain"
	in "stone-links/server/internal/modules/identity/port/inbound"
)

// New users, grants, devices and business facts are created through the real
// services. Only storage invariants, fault injection and the commit barrier
// use the maintenance connection in an isolated schema.
type acqRig struct {
	*coreDevice
	standards map[string]*pb.MetricStandard
	models    map[string]*pb.DeviceModel
	ids       map[string]string
	begin     time.Time
}

func (r *acqRig) at(hours int) *timestamppb.Timestamp {
	return timestamppb.New(r.begin.Add(time.Duration(hours) * time.Hour))
}
func (r *acqRig) reason() string { return "验收样本补登 " + r.t.Name() }
func (r *acqRig) targetOf(code string) *pb.AcquisitionTarget {
	r.t.Helper()
	return r.call(r.admin, &pb.GetAcquisitionSummaryRequest{DeviceId: r.ids[code]}, "").(*pb.GetAcquisitionSummaryResponse).Summary.Target
}
func (r *acqRig) pending(actor in.Meta, q proto.Message) proto.Message {
	r.t.Helper()
	p := r.call(actor, q, "").(interface{ GetPreview() *pb.AcquisitionPreview }).GetPreview()
	if p.GetPreviewToken() == "" {
		r.t.Fatalf("%T missing preview ticket for %d rows", q, len(p.Rows))
	}
	op := uuid.NewString()
	switch q.(type) {
	case *pb.PreviewStandardChangeRequest:
		return &pb.SaveMetricStandardRequest{OperationId: op, PreviewToken: p.GetPreviewToken(), Confirmations: p.Confirmations}
	case *pb.PreviewCapabilityChangeRequest:
		return &pb.SaveModelCapabilityRequest{OperationId: op, PreviewToken: p.GetPreviewToken(), Confirmations: p.Confirmations}
	case *pb.PreviewChannelChangeRequest:
		return &pb.SaveChannelChangeRequest{OperationId: op, PreviewToken: p.GetPreviewToken(), Confirmations: p.Confirmations}
	case *pb.PreviewMetricChangeRequest:
		return &pb.SaveMetricChangeRequest{OperationId: op, PreviewToken: p.GetPreviewToken(), Confirmations: p.Confirmations}
	case *pb.PreviewChannelGenerationRequest:
		return &pb.GenerateChannelsRequest{OperationId: op, PreviewToken: p.GetPreviewToken(), Confirmations: p.Confirmations}
	case *pb.PreviewConnectionChangeRequest:
		return &pb.SaveConnectionChangeRequest{OperationId: op, PreviewToken: p.GetPreviewToken(), Confirmations: p.Confirmations}
	}
	panic("unsupported acquisition preview")
}

type acqResult interface {
	GetReceipt() *pb.Receipt
	GetRows() []*pb.AcquisitionRow
}

func (r *acqRig) accepted(actor in.Meta, q proto.Message) []*pb.AcquisitionRow {
	r.t.Helper()
	res := r.call(actor, q, "").(acqResult)
	return r.verifyReceipt(actor, q, res)
}
func (r *acqRig) verifyReceipt(actor in.Meta, q proto.Message, res acqResult) []*pb.AcquisitionRow {
	r.t.Helper()
	receipt := res.GetReceipt()
	if receipt == nil || receipt.Outcome != "SUCCESS" || len(res.GetRows()) == 0 {
		r.t.Fatalf("incomplete %T receipt", q)
	}
	var lookup proto.Message
	switch q.(type) {
	case *pb.SaveMetricStandardRequest:
		lookup = &pb.GetStandardOperationRequest{OperationId: receipt.OperationId}
	case *pb.SaveModelCapabilityRequest:
		lookup = &pb.GetCapabilityOperationRequest{OperationId: receipt.OperationId}
	default:
		lookup = &pb.GetAcquisitionOperationRequest{OperationId: receipt.OperationId, PageSize: proto.Int32(100)}
	}
	found := r.call(actor, lookup, "").(acqResult)
	if !proto.Equal(receipt, found.GetReceipt()) || len(found.GetRows()) != len(res.GetRows()) {
		r.t.Fatalf("receipt mismatch for %T", q)
	}
	r.audit(receipt.OperationId, len(res.GetRows()))
	return res.GetRows()
}
func (r *acqRig) audit(op string, count int) {
	r.t.Helper()
	var record string
	check(r.t, r.maintenance.Raw(`SELECT json_build_object('event',e.id,'audit',a.id,'action',a.action,'request',a.request_id,
		'client',a.client_request_id,'actor',e.actor_id,'target',e.target_id,'version',e.version,
		'rows',(SELECT json_agg(row_number ORDER BY row_number) FROM device_acquisition_rows r WHERE r.event_id=e.id))
		FROM device_acquisition_events e JOIN audit_logs a
		ON a.operation_id=e.operation_id AND a.target_id=e.target_id AND a.actor_id=e.actor_id
		AND e.request_id::text=a.request_id AND e.client_request_id=a.client_request_id AND e.action=a.action
		AND e.version=a.version_after AND e.version-1=coalesce(a.version_before,0)
		WHERE a.result='SUCCESS' AND a.category='SECURITY' AND a.source='MODULE' AND e.operation_id=?
		AND e.actor_name=(SELECT display_name FROM users u WHERE u.id=e.actor_id)
		AND e.row_count=? AND e.row_count=(SELECT count(*) FROM device_acquisition_rows r WHERE r.event_id=e.id)`, op, count).Row().Scan(&record))
	r.expectCount(1, "SELECT count(*) FROM audit_logs WHERE operation_id=? AND result='SUCCESS'", op)
	r.t.Logf("acquisition operation=%s %s", op, record)
}

// Keep only stable IDs, effective ranges and versions. These independent
// reads deliberately exclude preview tokens, customer text and login data.
func (r *acqRig) evidence() {
	r.t.Helper()
	snapshot := func(stage string) {
		var schema string
		check(r.t, r.maintenance.Raw("SELECT current_schema()").Row().Scan(&schema))
		r.t.Logf("%s project=%s schema=%s", stage, os.Getenv("INTEGRATION_INSTANCE"), schema)
		for _, statement := range []struct{ name, columns string }{
			{"grants", `g.id,g.user_id,g.status,g.version,g.valid_from,g.valid_until,g.role_id,g.accepted_role_version,
				array_agg(p.code ORDER BY p.code) AS permissions FROM grants g JOIN role_permissions rp
				ON rp.role_id=g.role_id AND rp.retired_at IS NULL JOIN permissions p ON p.id=rp.permission_id
				WHERE p.module='device' GROUP BY g.id ORDER BY g.id`},
			{"standards", "id,code,version,enabled,unit,first_used_at FROM device_standards ORDER BY code"},
			{"models", `m.id,m.code,m.version,max(c.revision) AS revision FROM device_models m
				LEFT JOIN device_capabilities c ON c.model_id=m.id GROUP BY m.id ORDER BY m.code`},
			{"devices", `d.id,d.device_code,d.model_id,d.status,d.version,d.membership_version,d.deleted_at,
				s.config_revision,s.wiring_revision FROM devices d LEFT JOIN device_acquisition_state s ON s.device_id=d.id ORDER BY d.device_code`},
			{"channels", `c.id,c.device_id,c.code,v.version,v.valid_from,v.valid_to FROM device_channels c
				JOIN device_channel_versions v ON v.channel_id=c.id ORDER BY c.id,v.version`},
			{"metrics", `m.id,m.device_id,m.channel_id,m.metric_key,m.standard_id,m.standard_version,
				v.version,v.valid_from,v.valid_to FROM device_metrics m JOIN device_metric_versions v ON v.metric_id=m.id ORDER BY m.id,v.version`},
			{"wiring", "id,device_id,channel_id,peer_id,version,valid_from,valid_to FROM device_connections ORDER BY id"},
			{"denials", `id,actor_id,operation_id,request_id,reason,action,result FROM audit_logs
				WHERE source='MODULE' AND category='SECURITY' AND result<>'SUCCESS' ORDER BY occurred_at`},
		} {
			var facts string
			check(r.t, r.maintenance.Raw("SELECT coalesce(json_agg(x),'[]') FROM (SELECT "+statement.columns+") x").Row().Scan(&facts))
			r.t.Logf("%s %s=%s", stage, statement.name, facts)
		}
	}
	snapshot("before")
	r.t.Cleanup(func() { snapshot("after") })
}
func (r *acqRig) apply(q proto.Message) []*pb.AcquisitionRow {
	return r.accepted(r.admin, r.pending(r.admin, q))
}
func (r *acqRig) createAccount(name string) (in.User, in.Meta) {
	u, secret := r.create(name)
	check(r.t, r.service.SetPassword(ctx, meta(), secret, initialPassword))
	return u, r.login(name, initialPassword)
}
func (r *acqRig) createStandard(code, name, typ, quantity, unit string, natures ...string) {
	r.t.Helper()
	draft := &pb.StandardDraft{Code: &code, Name: &name, ValueType: &typ, Natures: natures}
	if quantity != "" {
		draft.Quantity = &quantity
		draft.Unit = &unit
	}
	x := r.apply(&pb.PreviewStandardChangeRequest{Action: "CREATE", Draft: draft})[0].Standard
	r.standards[code] = r.apply(&pb.PreviewStandardChangeRequest{Action: "ENABLE", Target: &pb.StandardTarget{StandardId: x.StandardId, ExpectedVersion: x.Version}})[0].Standard
}
func (r *acqRig) library() {
	r.createStandard("frequency", "振弦频率", "DECIMAL", "频率", "Hz", "RAW")
	r.createStandard("temperature", "温度", "DECIMAL", "温度", "℃", "CONVERTED", "SELF")
	r.createStandard("resistance", "热敏电阻阻值", "DECIMAL", "电阻", "Ω", "RAW")
	r.createStandard("voltage", "电压", "DECIMAL", "电压", "V", "RAW", "SELF")
	r.createStandard("current", "电流", "DECIMAL", "电流", "mA", "RAW")
	r.createStandard("humidity", "相对湿度", "DECIMAL", "相对湿度", "%RH", "SELF")
	r.createStandard("strain", "应变", "DECIMAL", "应变", "με", "CONVERTED")
	r.createStandard("switch_state", "开关状态", "BOOLEAN", "", "", "RAW")
	r.createStandard("count", "计数", "INTEGER", "无量纲", "1", "DIAGNOSTIC")
	r.createStandard("status_text", "状态说明", "TEXT", "", "", "DIAGNOSTIC")
}
func (r *acqRig) registerDevice(code, model, kind string) {
	r.t.Helper()
	input := &pb.DeviceInput{Name: code, DeviceCode: &code, SerialNumber: ptr("SN" + code)}
	if model != "" {
		input.Profile = &pb.DeviceInput_ModelId{ModelId: r.models[model].ModelId}
	} else {
		input.Profile = r.direct(kind, "")
	}
	p := r.call(r.admin, &pb.PreviewRegistrationRequest{Input: input}, "").(*pb.PreviewRegistrationResponse).Preview
	x := r.call(r.admin, &pb.RegisterDeviceRequest{OperationId: uuid.NewString(), PreviewToken: p.PreviewToken}, "").(*pb.RegisterDeviceResponse).Device
	r.ids[code] = x.DeviceId
}
func freshAcquisition(t *testing.T) *acqRig {
	t.Helper()
	db, runtime, catalog := newEmptySchema(t)
	pool, err := db.DB()
	check(t, err)
	ext := []in.Extension{scope.Extension()}
	check(t, migrations.Migrate(ctx, pool))
	check(t, identity.SyncCatalog(ctx, catalog, ext, nil, nil))
	f := newFixtureIn(t, db, runtime)
	f.config.Extensions = ext
	f.service = f.makeService(runtime, redisClient)
	f.bootstrap()
	c := &coreDevice{deviceFixture: &deviceFixture{fixture: f, runtime: runtime, catalog: catalog}, module: device.Module(), types: map[string]string{}}
	pool, err = runtime.DB()
	check(t, err)
	check(t, c.module.Start(ctx, pool, redisClient))
	t.Cleanup(c.module.Close)
	now := time.Now().In(time.FixedZone("CST", 8*3600)).AddDate(0, 0, -7)
	r := &acqRig{coreDevice: c, standards: map[string]*pb.MetricStandard{}, models: map[string]*pb.DeviceModel{}, ids: map[string]string{},
		begin: time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)}
	r.u, r.member = r.createAccount("site-alpha")
	r.b, r.second = r.createAccount("site-beta")
	t.Logf("D=%s actor=%s alpha=%s beta=%s", r.begin.Format("2006-01-02"), r.a.ID, r.u.ID, r.b.ID)
	return r
}

func libraryRig(t *testing.T) *acqRig {
	t.Helper()
	r := freshAcquisition(t)
	r.library()
	// Use the owner for catalog preparation, restoring the ordinary
	// operator's independent session before executing the acceptance case.
	user := r.member
	r.member = r.admin
	r.types["数据采集仪"] = r.newType(r.newType(nil, "采集设备"), "数据采集仪").TypeId
	root := r.newType(nil, "传感器")
	for _, name := range []string{"振弦应变计", "温湿度", "模拟量传感器"} {
		r.types[name] = r.newType(r.catalogType(root.TypeId), name).TypeId
	}
	r.member = user
	group := func(name string) string {
		return r.call(r.admin, &pb.CreateDeviceGroupRequest{OperationId: uuid.NewString(), Name: name}, "").(*pb.CreateDeviceGroupResponse).Receipt.GetTargetId()
	}
	r.A, r.B, r.C = group("野外观测站"), group("实验室"), group("空组")
	return r
}

func (r *acqRig) addModel(code, kind string, draft *pb.CapabilityDraft) {
	r.t.Helper()
	leaf := r.call(r.admin, &pb.GetDeviceTypeRequest{TypeId: r.types[kind]}, "").(*pb.GetDeviceTypeResponse).Type
	p := r.call(r.admin, &pb.PreviewModelCreationRequest{Input: &pb.ModelInput{Type: typeRef(leaf), Code: &code, Name: code, Manufacturer: ptr("验收厂"), VendorModel: &code, HardwareVersion: ptr("H1")}}, "").(*pb.PreviewModelCreationResponse).Preview
	model := r.call(r.admin, &pb.CreateDeviceModelRequest{OperationId: uuid.NewString(), PreviewToken: p.PreviewToken}, "").(*pb.CreateDeviceModelResponse).Model
	r.apply(&pb.PreviewCapabilityChangeRequest{Target: modelRef(model), Draft: draft, Reason: r.reason()})
	enable := r.call(r.admin, &pb.PreviewModelEnableRequest{Targets: []*pb.ModelTarget{modelRef(model)}}, "").(*pb.PreviewModelEnableResponse).Preview
	if r.call(r.admin, &pb.EnableDeviceModelsRequest{OperationId: uuid.NewString(), BatchId: enable.BatchId, PreviewToken: &enable.PreviewToken}, "").(*pb.EnableDeviceModelsResponse).Batch.Counts.Success != 1 {
		r.t.Fatal("model not enabled")
	}
	r.models[code] = r.call(r.admin, &pb.GetDeviceModelRequest{ModelId: model.ModelId}, "").(*pb.GetDeviceModelResponse).Model
}
func (r *acqRig) capabilities(short bool) *pb.CapabilityDraft {
	draft := new(pb.CapabilityDraft)
	out := func(key, nature string, selected bool) *pb.CapabilityMetric {
		return &pb.CapabilityMetric{StandardId: r.standards[key].StandardId, Nature: nature, Selected: &selected}
	}
	for _, size := range []int{32, 16} {
		if short && size == 32 {
			continue
		}
		scheme := &pb.WiringScheme{Key: fmt.Sprintf("VW%d", size), Name: fmt.Sprintf("振弦%d路", size)}
		for i := 0; i < size/16; i++ {
			m := &pb.AcquisitionMode{Key: "VW", Name: "振弦", Complete: proto.Bool(true), Signal: ptr("振弦"),
				Parameters: []*pb.ParameterDefinition{{Key: "band", Name: "频段", Kind: "ENUM", Options: []string{"low", "high"}, Required: proto.Bool(true), DefaultValue: ptr("low")}},
				Metrics:    []*pb.CapabilityMetric{out("frequency", "RAW", true), out("resistance", "RAW", false)}}
			if !short {
				m.Metrics = append(m.Metrics, out("temperature", "CONVERTED", true))
			}
			scheme.Groups = append(scheme.Groups, &pb.ChannelGroup{Key: fmt.Sprintf("G%d", i+1), Name: fmt.Sprintf("组%d", i+1), Start: int32(16*i + 1), Count: 16, Width: 2, Prefix: "CH", Kind: "PHYSICAL", Purpose: "EXTERNAL", DefaultMode: "VW", Modes: []*pb.AcquisitionMode{m}})
		}
		draft.Schemes = append(draft.Schemes, scheme)
	}
	if !short {
		supply, cabinet := out("voltage", "SELF", false), out("temperature", "SELF", false)
		supply.MetricKey = ptr("supply_voltage")
		cabinet.MetricKey = ptr("cabinet_temperature")
		draft.LocalMetrics = []*pb.CapabilityMetric{supply, cabinet}
	}
	return draft
}
func machineRig(t *testing.T) *acqRig {
	t.Helper()
	r := libraryRig(t)
	r.addModel("MC-3200", "数据采集仪", r.capabilities(false))
	r.addModel("MC-16", "数据采集仪", r.capabilities(true))
	r.addModel("VW-800", "振弦应变计", &pb.CapabilityDraft{Measurements: []*pb.SensorMeasurement{{Object: "应变", Signal: "振弦", AuxiliarySignal: ptr("热敏电阻"), Modes: []string{"VW"}}}})
	r.addModel("AI-1", "模拟量传感器", &pb.CapabilityDraft{Measurements: []*pb.SensorMeasurement{{Object: "电流", Signal: "电流", Modes: []string{"CUR"}}}})
	r.addModel("TH-1", "温湿度", &pb.CapabilityDraft{LocalMetrics: []*pb.CapabilityMetric{{StandardId: r.standards["temperature"].StandardId, Nature: "SELF"}, {StandardId: r.standards["humidity"].StandardId, Nature: "SELF"}}})
	r.registerDevice("CJ-001", "MC-3200", "")
	r.registerDevice("CJ-002", "MC-3200", "")
	r.registerDevice("CJ-003", "", "数据采集仪")
	r.registerDevice("CJ-004", "", "数据采集仪")
	r.registerDevice("WS-001", "TH-1", "")
	r.registerDevice("AI-S01", "AI-1", "")
	groupA, groupB := []string{"CJ-001", "CJ-003", "WS-001", "AI-S01"}, []string{"CJ-002"}
	for i := 1; i <= 34; i++ {
		name := fmt.Sprintf("YB-%03d", i)
		if i == 34 {
			r.registerDevice(name, "", "振弦应变计")
			continue
		}
		r.registerDevice(name, "VW-800", "")
		if i <= 16 {
			groupA = append(groupA, name)
		}
		if i >= 16 {
			groupB = append(groupB, name)
		}
	}
	ids := []string{}
	for code, id := range r.ids {
		if code != "CJ-004" {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	for chunk := range slices.Chunk(ids, 20) {
		r.checkBatch(r.admin, r.enable(r.admin, r.coreList(chunk...)...), int32(len(chunk)), 0, 0)
	}
	for group, names := range map[string][]string{r.A: groupA, r.B: groupB} {
		targets := []*pb.Target{}
		for _, name := range names {
			targets = append(targets, r.targetOf(name).Device)
		}
		r.checkBatch(r.admin, r.members(r.admin, true, group, targets...), int32(len(targets)), 0, 0)
	}
	t.Logf("instruments and peers=%v A=%s B=%s Z=%s", r.ids, r.A, r.B, r.C)
	return r
}
func (r *acqRig) draft(key string) *pb.MetricDraft {
	nature := map[string]string{"temperature": "CONVERTED", "frequency": "RAW", "count": "DIAGNOSTIC", "voltage": "RAW", "current": "RAW"}
	return &pb.MetricDraft{StandardId: &r.standards[key].StandardId, Nature: ptr(nature[key]), Enabled: proto.Bool(true)}
}
func (r *acqRig) local(owner, key string) *pb.PreviewMetricChangeRequest {
	b := r.draft(key)
	if key == "temperature" {
		b.Nature = ptr("SELF")
	}
	return &pb.PreviewMetricChangeRequest{Target: r.targetOf(owner), ValidFrom: r.at(0), Reason: r.reason(), Rows: []*pb.MetricChange{{RowNumber: 1, Action: "CREATE", Draft: b}}}
}
func (r *acqRig) physical(code string) *pb.ChannelDraft {
	return &pb.ChannelDraft{Code: &code, Name: &code, Kind: ptr("PHYSICAL"), Purpose: ptr("EXTERNAL"), Mode: ptr("VW"),
		Modes: []*pb.AcquisitionMode{{Key: "VW", Name: "振弦", Signal: ptr("振弦")}}, Enabled: proto.Bool(true)}
}
func (r *acqRig) generate(owner string, manual bool) *pb.PreviewChannelGenerationRequest {
	q := &pb.PreviewChannelGenerationRequest{Target: r.targetOf(owner), ValidFrom: r.at(0), Reason: r.reason()}
	if !manual {
		q.Model = modelRef(r.models["MC-3200"])
		q.ExpectedRevision = proto.Int64(1)
		q.SchemeKey = ptr("VW32")
	}
	for i := 1; i <= 32; i++ {
		g := &pb.GenerationRow{RowNumber: int32(i), Channel: r.physical(fmt.Sprintf("CH%02d", i))}
		if manual {
			g.Metrics = []*pb.MetricDraft{r.draft("count")}
		} else {
			g.GroupKey = ptr(fmt.Sprintf("G%d", 1+(i-1)/16))
			g.Channel.Modes = nil
			g.Channel.Parameters = []*pb.ParameterSetting{{Key: "band", Value: "low"}}
			g.Metrics = []*pb.MetricDraft{r.draft("frequency"), r.draft("temperature")}
		}
		q.Rows = append(q.Rows, g)
	}
	return q
}
func channelTarget(ch *pb.AcquisitionChannel) *pb.ChannelTarget {
	return &pb.ChannelTarget{ChannelId: ch.ChannelId, ExpectedVersion: ch.Version}
}
func singleRig(t *testing.T) (*acqRig, *pb.AcquisitionChannel, *pb.DeviceMetric) {
	t.Helper()
	r := machineRig(t)
	ch := r.apply(&pb.PreviewChannelChangeRequest{Target: r.targetOf("CJ-003"), Action: "CREATE", Draft: r.physical("CH01"), ValidFrom: r.at(0), Reason: r.reason()})[0].Channel
	q := &pb.PreviewMetricChangeRequest{Target: r.targetOf("CJ-003"), ValidFrom: r.at(0), Reason: r.reason()}
	for i, key := range []string{"frequency", "temperature"} {
		q.Rows = append(q.Rows, &pb.MetricChange{RowNumber: int32(i + 1), Action: "CREATE", Channel: channelTarget(ch), Draft: r.draft(key)})
	}
	temp := r.apply(q)[1].Metrics[0]
	return r, ch, temp
}
func (r *acqRig) changeTemperature(m *pb.DeviceMetric, action string) *pb.PreviewMetricChangeRequest {
	return &pb.PreviewMetricChangeRequest{Target: r.targetOf("CJ-003"), ValidFrom: r.at(2), Reason: r.reason(),
		Rows: []*pb.MetricChange{{RowNumber: 1, Action: action, Channel: &pb.ChannelTarget{ChannelId: m.GetChannelId(), ExpectedVersion: 1},
			Metric: &pb.MetricTarget{MetricId: m.MetricId, ExpectedVersion: m.Version}}}}
}
func (r *acqRig) wire(owner string, ch *pb.AcquisitionChannel, old *pb.DeviceConnection, peer string) *pb.PreviewConnectionChangeRequest {
	row := &pb.ConnectionChange{RowNumber: 1, Channel: channelTarget(ch), ValidFrom: r.at(0)}
	q := &pb.PreviewConnectionChangeRequest{Target: r.targetOf(owner), Action: "CONNECT", Reason: r.reason(), Rows: []*pb.ConnectionChange{row}}
	if old != nil {
		q.Action = "REPLACE"
		row.ConnectionId = &old.ConnectionId
		row.ExpectedVersion = &old.Version
		row.ValidFrom = r.at(2)
	}
	if peer != "" {
		row.PeerCode = &peer
		row.Purpose = ptr("振弦测温")
	} else {
		q.Action = "DISCONNECT"
	}
	return q
}
func (r *acqRig) wireAll() *pb.PreviewConnectionChangeRequest {
	q := &pb.PreviewConnectionChangeRequest{Target: r.targetOf("CJ-001"), Reason: r.reason(), Action: "CONNECT"}
	for i := 1; i <= 32; i++ {
		q.Rows = append(q.Rows, &pb.ConnectionChange{RowNumber: int32(i), ChannelCode: ptr(fmt.Sprintf("CH%02d", i)), PeerCode: ptr(fmt.Sprintf("YB-%03d", i)), Purpose: ptr("振弦测温"), ValidFrom: r.at(0)})
	}
	return q
}
func stationRig(t *testing.T) (*acqRig, *pb.AcquisitionChannel, *pb.DeviceConnection) {
	t.Helper()
	r := machineRig(t)
	g := r.apply(r.generate("CJ-001", false))
	w := r.apply(r.wireAll())
	for i, row := range g {
		t.Logf("position=%d channel=%s frequency=%s temperature=%s connection=%s", i+1, row.Channel.ChannelId, row.Metrics[0].MetricId, row.Metrics[1].MetricId, w[i].Connection.ConnectionId)
	}
	return r, g[6].Channel, w[6].Connection
}

func (r *acqRig) requireNoSuccess(q proto.Message) {
	r.t.Helper()
	op := q.(interface{ GetOperationId() string }).GetOperationId()
	r.expectCount(0, "SELECT count(*) FROM device_acquisition_events WHERE operation_id=?", op)
	r.expectCount(0, "SELECT count(*) FROM audit_logs WHERE operation_id=? AND result='SUCCESS'", op)
	r.t.Logf("operation=%s rolled back, no acquisition event or success audit", op)
}
func (r *acqRig) negative(q proto.Message, actor in.Meta, wants ...string) {
	r.t.Helper()
	_, err := r.invoke(actor, q, nil)
	if err == nil || !slices.Contains(wants, reasonOf(err)) {
		r.t.Fatalf("expected %T rejection %s, got %s", q, wants, reasonOf(err))
	}
	r.t.Logf("%T denied=%s", q, reasonOf(err))
	r.requireNoSuccess(q)
}
func (r *acqRig) waitBlocked(pid int) {
	r.t.Helper()
	var waiting int
	waitUntil(r.t, func() bool {
		return r.maintenance.Raw("SELECT pid FROM pg_stat_activity WHERE ?=ANY(pg_blocking_pids(pid)) LIMIT 1", pid).Row().Scan(&waiting) == nil
	})
	r.t.Logf("confirmed lock holder=%d waiting=%d", pid, waiting)
}

// Both callers have already previewed. Hold the first successful write at
// the in-transaction barrier, then prove the other backend actually waited.
func (r *acqRig) race(actor in.Meta, first proto.Message, other in.Meta, second proto.Message, wants ...string) {
	r.t.Helper()
	entered := make(chan int, 1)
	done := make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(done) }) }
	defer release()
	var winning, losing proto.Message
	left := async(func() error {
		var err error
		winning, err = r.invoke(actor, first, func(v in.View, result *in.ModuleResult) {
			switch first.(type) {
			case *pb.RetireDevicesRequest, *pb.DeleteDevicesRequest:
				if result.ItemID == "" {
					return
				}
			}
			var pid int
			if v.Native().(*sql.Tx).QueryRowContext(ctx, "SELECT pg_backend_pid()").Scan(&pid) != nil {
				pid = -1
			}
			entered <- pid
			<-done
		})
		return err
	})
	var pid int
	select {
	case pid = <-entered:
	case err := <-left:
		r.t.Fatalf("%T ended before barrier %s", first, reasonOf(err))
	case <-time.After(6 * time.Second):
		r.t.Fatal("missing commit barrier")
	}
	right := async(func() error {
		var err error
		losing, err = r.invoke(other, second, nil)
		return err
	})
	r.waitBlocked(pid)
	release()
	check(r.t, <-left)
	err := <-right
	if ok, yes := winning.(acqResult); yes {
		r.verifyReceipt(actor, first, ok)
	} else if winning.(coreBatch).GetBatch().Counts.Success != 1 {
		r.t.Fatal("winner was not committed")
	}
	reason := reasonOf(err)
	if err == nil {
		batch, ok := losing.(coreBatch)
		if !ok || batch.GetBatch().Counts.Failed != 1 {
			r.t.Fatalf("%T loser unexpectedly succeeded", second)
		}
		reason = batch.GetBatch().Items[0].GetReasonCode()
	}
	if !slices.Contains(wants, reason) {
		r.t.Fatalf("expected %T to fail %v got %s", second, wants, reason)
	}
	if _, ok := second.(*pb.DeleteDevicesRequest); !ok {
		if _, ok := second.(*pb.RetireDevicesRequest); !ok {
			r.requireNoSuccess(second)
		}
	}
	r.t.Logf("commit=%T actor=%s rejected=%T actor=%s reason=%s", first, actor.Principal.User.ID, second, other.Principal.User.ID, reason)
}
func (r *acqRig) storageDenied(state []string, statements ...string) {
	r.t.Helper()
	pool, err := r.maintenance.DB()
	check(r.t, err)
	tx, err := pool.BeginTx(ctx, nil)
	check(r.t, err)
	defer tx.Rollback()
	for _, q := range statements[:len(statements)-1] {
		_, err = tx.ExecContext(ctx, q)
		check(r.t, err)
	}
	_, err = tx.ExecContext(ctx, statements[len(statements)-1])
	var pg *pgconn.PgError
	if !errors.As(err, &pg) || !slices.Contains(state, pg.Code) {
		r.t.Fatalf("expected storage error %s, got %v", state, err)
	}
	r.t.Logf("storage guard=%s code=%s %s", pg.ConstraintName, pg.Code, pg.Message)
}
func (r *acqRig) metricUsers() {
	for _, u := range []in.User{r.u, r.b} {
		r.allow(u, "指标"+u.Username, a.DeviceRead, a.AcquisitionRead, a.MetricManage)
	}
}
func (r *acqRig) wiringUsers() {
	for _, u := range []in.User{r.u, r.b} {
		r.allow(u, "接线"+u.Username, a.DeviceRead, a.AcquisitionRead, a.ConnectionRead, a.ConnectionManage)
	}
}
func TestDeviceAcquisitionK01(t *testing.T) {
	for _, first := range []string{"first-use", "edit"} {
		t.Run(first, func(t *testing.T) {
			r := libraryRig(t)
			r.registerDevice("CJ-003", "", "数据采集仪")
			r.allow(r.u, "指标维护", a.DeviceRead, a.AcquisitionRead, a.MetricManage)
			r.allow(r.b, "标准维护", a.StandardRead, a.StandardManage)
			r.evidence()
			s := r.standards["count"]
			update := "UPDATE device_standards SET version=version+1,unit='次',data=jsonb_set(data,'{unit}',to_jsonb('次'::text)) WHERE code='count'"
			ref := "INSERT INTO device_metrics(device_id,standard_id,standard_version,metric_key,valid_from) SELECT d.id,s.id,s.version,'count',now() FROM devices d,device_standards s WHERE d.device_code='CJ-003' AND s.code='count'"
			r.storageDenied([]string{"23514"}, update, ref)
			r.storageDenied([]string{"23514"}, ref, update)
			r.expectCount(1, "SELECT count(*) FROM device_standards WHERE id=? AND first_used_at IS NULL AND unit='1' AND version=2", s.StandardId)
			edit := r.pending(r.second, &pb.PreviewStandardChangeRequest{Action: "UPDATE", Target: &pb.StandardTarget{StandardId: s.StandardId, ExpectedVersion: s.Version}, Draft: &pb.StandardDraft{Unit: ptr("次")}, ChangedFields: []pb.StandardField{pb.StandardField_STANDARD_FIELD_UNIT}})
			use := r.pending(r.member, r.local("CJ-003", "count"))
			unit := "1"
			if first == "first-use" {
				r.race(r.member, use, r.second, edit, "STATE_CONFLICT")
			} else {
				r.race(r.second, edit, r.member, use, "PREVIEW_STALE")
				r.accepted(r.member, r.pending(r.member, r.local("CJ-003", "count")))
				unit = "次"
			}
			r.expectCount(1, `SELECT count(*) FROM device_standards s JOIN device_metrics m ON s.id=m.standard_id JOIN device_metric_versions v ON v.metric_id=m.id
				WHERE s.code='count' AND s.unit=? AND s.first_used_at IS NOT NULL AND m.standard_version=s.version AND v.data#>>'{standard,unit}'=s.unit`, unit)
		})
	}
}
func TestDeviceAcquisitionK02(t *testing.T) {
	for _, first := range []string{"alpha", "beta"} {
		t.Run(first, func(t *testing.T) {
			r, ch, temp := singleRig(t)
			r.metricUsers()
			r.evidence()
			one, two := r.member, r.second
			if first == "beta" {
				one, two = two, one
			}
			r.race(one, r.pending(one, r.local("WS-001", "temperature")), two, r.pending(two, r.local("WS-001", "temperature")), "VERSION_CONFLICT")
			r.expectCount(1, "SELECT count(*) FROM device_metrics WHERE device_id=? AND channel_id IS NULL AND metric_key='temperature'", r.ids["WS-001"])
			duplicate := "INSERT INTO device_metrics(device_id,channel_id,standard_id,standard_version,metric_key,valid_from,valid_to) SELECT device_id,%s,standard_id,standard_version,metric_key,valid_from,%s FROM device_metrics WHERE id='%s'"
			var localID string
			check(t, r.maintenance.Raw("SELECT id FROM device_metrics WHERE device_id=?", r.ids["WS-001"]).Row().Scan(&localID))
			r.storageDenied([]string{"23514", "23503"}, fmt.Sprintf(duplicate, "'"+ch.ChannelId+"'", "NULL", localID))
			r.storageDenied([]string{"23P01"}, fmt.Sprintf(duplicate, "NULL", "NULL", localID))
			r.apply(r.changeTemperature(temp, "END"))
			r.storageDenied([]string{"23P01", "23514"}, fmt.Sprintf(duplicate, "channel_id", "valid_from+interval '3 hours'", temp.MetricId))
			r.storageDenied([]string{"23P01"}, fmt.Sprintf(duplicate, "channel_id", "NULL", temp.MetricId))
			r.expectCount(1, "SELECT count(*) FROM device_metrics WHERE id=? AND valid_to=?", temp.MetricId, r.at(2).AsTime())
			r.expectCount(3, "SELECT count(*) FROM device_metrics")
		})
	}
}
func TestDeviceAcquisitionK03(t *testing.T) {
	r, _, temp := singleRig(t)
	r.metricUsers()
	r.evidence()
	role := r.role("短时授权", a.StandardRead)
	grant := grantTo(role, r.u.ID)
	end := time.Now().Add(4 * time.Second).UTC().Truncate(time.Microsecond)
	grant.Draft.ValidUntil = &end
	r.commit(grant)
	old := r.pending(r.member, r.changeTemperature(temp, "DISABLE")).(*pb.SaveMetricChangeRequest)
	key := "device:acquisition:" + old.PreviewToken
	ttl, err := redisClient.PTTL(ctx, key).Result()
	check(t, err)
	if ttl <= 0 || ttl > 4*time.Second {
		t.Fatalf("expected a preview capped at the next grant boundary, ttl=%v", ttl)
	}
	q := r.pending(r.member, r.changeTemperature(temp, "DISABLE")).(*pb.SaveMetricChangeRequest)
	before := r.accepted(r.member, q)
	after := r.accepted(r.member, q)
	if !proto.Equal(before[0], after[0]) {
		t.Fatal("replay did not return the original result")
	}
	mismatch := proto.CloneOf(q)
	mismatch.Confirmations = append(mismatch.Confirmations, "异输入")
	r.call(r.member, mismatch, "STATE_CONFLICT")
	mismatch = proto.CloneOf(q)
	mismatch.OperationId = uuid.NewString()
	r.negative(mismatch, r.member, "STATE_CONFLICT", "PREVIEW_STALE")
	time.Sleep(time.Until(end) + 100*time.Millisecond)
	count, err := redisClient.Exists(ctx, key).Result()
	check(t, err)
	if count != 0 {
		t.Fatal("expired acquisition preview retained by Redis")
	}
	t.Logf("preview Redis TTL=%v before replay, key absent at deadline %s", ttl, end)
	r.negative(old, r.member, "PREVIEW_STALE")
	r.expectCount(1, "SELECT count(*) FROM device_metric_versions WHERE metric_id=? AND version=2 AND valid_from=? AND valid_to IS NULL", temp.MetricId, r.at(2).AsTime())
	r.audit(q.OperationId, 1)
}
func TestDeviceAcquisitionK04(t *testing.T) {
	for _, op := range []string{"connect", "replace"} {
		for _, first := range []string{"alpha", "beta"} {
			t.Run(op+"/"+first, func(t *testing.T) {
				r, ch, _ := singleRig(t)
				r.wiringUsers()
				var old *pb.DeviceConnection
				if op == "replace" {
					old = r.apply(r.wire("CJ-003", ch, nil, "YB-007"))[0].Connection
				}
				r.evidence()
				left := r.pending(r.member, r.wire("CJ-003", ch, old, "YB-001"))
				right := r.pending(r.second, r.wire("CJ-003", ch, old, "YB-002"))
				winner := "YB-001"
				if first == "alpha" {
					r.race(r.member, left, r.second, right, "VERSION_CONFLICT")
				} else {
					r.race(r.second, right, r.member, left, "VERSION_CONFLICT")
					winner = "YB-002"
				}
				if old != nil {
					r.expectCount(1, "SELECT count(*) FROM device_connections WHERE id=? AND valid_to=?", old.ConnectionId, r.at(2).AsTime())
				}
				r.expectCount(1, "SELECT count(*) FROM device_connections WHERE valid_to IS NULL")
				r.expectCount(1, "SELECT count(*) FROM device_connections WHERE channel_id=? AND peer_id=? AND valid_to IS NULL", ch.ChannelId, r.ids[winner])
			})
		}
	}
}
func TestDeviceAcquisitionK05(t *testing.T) {
	for _, field := range []string{"revision", "standard", "model", "version"} {
		t.Run(field, func(t *testing.T) {
			r := machineRig(t)
			r.evidence()
			ticket := r.pending(r.admin, r.generate("CJ-001", false))
			model := r.models["MC-3200"]
			device := r.targetOf("CJ-001").Device
			switch field {
			case "revision":
				b := r.capabilities(false)
				b.Schemes[0].Name = "修订后振弦32路"
				r.apply(&pb.PreviewCapabilityChangeRequest{Target: modelRef(model), ExpectedRevision: proto.Int64(1), Draft: b, Reason: r.reason()})
			case "standard":
				s := r.standards["temperature"]
				r.apply(&pb.PreviewStandardChangeRequest{Action: "DISABLE", Target: &pb.StandardTarget{StandardId: s.StandardId, ExpectedVersion: s.Version}, Reason: ptr(r.reason())})
			case "model":
				p := r.call(r.admin, &pb.PreviewModelReplacementRequest{Target: device, Model: modelRef(r.models["MC-16"]), OldModelId: model.ModelId, Reason: r.reason()}, "").(*pb.PreviewModelReplacementResponse).Preview
				r.call(r.admin, &pb.ReplaceDeviceModelRequest{OperationId: uuid.NewString(), PreviewToken: p.PreviewToken, ConfirmDifference: &p.DifferenceRequired}, "")
			case "version":
				p := r.call(r.admin, &pb.PreviewDisableRequest{Items: []*pb.Target{device}, Reason: ptr(r.reason())}, "").(*pb.PreviewDisableResponse).Preview
				r.checkBatch(r.admin, &pb.DisableDevicesRequest{OperationId: uuid.NewString(), BatchId: p.BatchId, PreviewToken: &p.PreviewToken}, 1, 0, 0)
			}
			r.negative(ticket, r.admin, "PREVIEW_STALE", "VERSION_CONFLICT")
			r.expectCount(0, "SELECT count(*) FROM device_channels")
			r.expectCount(0, "SELECT count(*) FROM device_metrics")
			fresh := r.generate("CJ-001", false)
			r.call(r.member, proto.CloneOf(fresh), "FORBIDDEN")
			switch field {
			case "model":
				r.call(r.admin, fresh, "VERSION_CONFLICT")
				fresh.Model = modelRef(r.models["MC-16"])
				fresh.SchemeKey = ptr("VW16")
				fresh.Rows = fresh.Rows[:16]
				for _, row := range fresh.Rows {
					row.Metrics = row.Metrics[:1]
				}
				p := r.call(r.admin, fresh, "").(*pb.PreviewChannelGenerationResponse).Preview
				if p.GetPreviewToken() == "" || len(p.Rows) != 16 {
					t.Fatal("new preview did not reflect the 16-channel model")
				}
			case "standard":
				view := r.call(r.admin, fresh, "").(*pb.PreviewChannelGenerationResponse).Preview
				if view.GetPreviewToken() != "" || len(view.Rows) != 32 || view.Rows[0].Result != "BLOCKED" {
					t.Fatal("disabled standard still generates metrics")
				}
			default:
				if field == "revision" {
					fresh.ExpectedRevision = proto.Int64(2)
				}
				r.pending(r.admin, fresh)
			}
		})
	}
}
func (r *acqRig) rollbackFault(preview proto.Message, table, clause string) {
	r.t.Helper()
	ticket := r.pending(r.admin, preview)
	restore := r.reject(table, clause)
	defer restore()
	r.negative(ticket, r.admin, "DEPENDENCY_UNAVAILABLE")
	r.t.Logf("rollback verified table=%s at %s", table, clause)
}
func TestDeviceAcquisitionK06(t *testing.T) {
	for _, at := range []string{"device_channels", "device_acquisition_events", "audit_logs", "device_connections"} {
		t.Run(at, func(t *testing.T) {
			r := machineRig(t)
			if at == "device_connections" {
				r.apply(r.generate("CJ-001", false))
				r.evidence()
				r.rollbackFault(r.wireAll(), at, "WHEN (NEW.data->>'channelCode'='CH32')")
				r.expectCount(0, "SELECT count(*) FROM device_connections")
				r.expectCount(0, "SELECT count(*) FROM device_acquisition_state WHERE wiring_revision<>0")
				r.apply(r.wireAll())
				r.expectCount(32, "SELECT count(*) FROM device_connections WHERE valid_to IS NULL")
				r.expectCount(33, "SELECT count(*) FROM device_acquisition_state WHERE wiring_revision=1")
				return
			}
			clause := map[string]string{"device_channels": "WHEN (NEW.code='CH32')", "audit_logs": "WHEN (NEW.result='SUCCESS')"}[at]
			r.evidence()
			r.rollbackFault(r.generate("CJ-003", true), at, clause)
			for _, table := range []string{"device_acquisition_state", "device_channels", "device_channel_versions", "device_metrics", "device_metric_versions"} {
				r.expectCount(0, "SELECT count(*) FROM "+table)
			}
			r.expectCount(1, "SELECT count(*) FROM device_standards WHERE code='count' AND first_used_at IS NULL")
			r.apply(r.generate("CJ-003", true))
			r.expectCount(1, "SELECT count(*) FROM device_acquisition_state WHERE config_revision=1")
			r.expectCount(1, "SELECT count(*) FROM device_standards WHERE code='count' AND first_used_at IS NOT NULL")
			for _, table := range []string{"device_channels", "device_channel_versions", "device_metrics", "device_metric_versions"} {
				r.expectCount(32, "SELECT count(*) FROM "+table)
			}
		})
	}
}
func TestDeviceAcquisitionK07(t *testing.T) {
	t.Run("rollback", func(t *testing.T) {
		r, ch, w := stationRig(t)
		r.evidence()
		r.rollbackFault(r.wire("CJ-001", ch, w, "YB-033"), "device_connections", "WHEN (NEW.peer_id='"+r.ids["YB-033"]+"')")
		r.expectCount(1, "SELECT count(*) FROM device_connections WHERE id=? AND valid_to IS NULL AND version=1 AND end_data IS NULL", w.ConnectionId)
		r.expectCount(32, "SELECT count(*) FROM device_connections")
		r.expectCount(33, "SELECT count(*) FROM device_acquisition_state WHERE wiring_revision=1")
	})
	for _, op := range []string{"delete", "retire"} {
		for _, first := range []string{"wire", "transition"} {
			t.Run(op+"/"+first, func(t *testing.T) {
				r, ch, _ := singleRig(t)
				r.wiringUsers()
				r.evidence()
				peer := r.targetOf("CJ-004").Device
				wire := r.pending(r.member, r.wire("CJ-003", ch, nil, "CJ-004")).(*pb.SaveConnectionChangeRequest)
				if len(wire.Confirmations) == 0 {
					t.Fatal("unknown ability was not acknowledged")
				}
				var change proto.Message
				if op == "delete" {
					change = r.remove(r.admin, peer)
				} else {
					p := r.call(r.admin, &pb.PreviewRetireRequest{Items: []*pb.Target{peer}, Reason: r.reason()}, "").(*pb.PreviewRetireResponse).Preview
					change = &pb.RetireDevicesRequest{OperationId: uuid.NewString(), BatchId: p.BatchId, PreviewToken: &p.PreviewToken}
				}
				if first == "wire" {
					r.race(r.member, wire, r.admin, change, "DEVICE_IN_USE", "PREVIEW_STALE")
					r.expectCount(1, "SELECT count(*) FROM device_connections WHERE valid_to IS NULL AND peer_id=?", peer.DeviceId)
				} else {
					r.race(r.admin, change, r.member, wire, "TARGET_NOT_FOUND", "STATE_CONFLICT", "VERSION_CONFLICT", "PREVIEW_STALE")
					r.expectCount(0, "SELECT count(*) FROM device_connections")
				}
				r.expectCount(0, `SELECT count(*) FROM device_connections w JOIN devices d ON d.id IN (w.device_id,w.peer_id) WHERE w.valid_to IS NULL AND (d.status='RETIRED' OR d.deleted_at IS NOT NULL)`)
			})
		}
	}
}
func (r *acqRig) wireGrant(name, condition string, until *time.Time, ids ...string) *d.GrantRecord {
	r.t.Helper()
	codes := []string{a.DeviceRead, a.AcquisitionRead, a.ConnectionRead, a.ConnectionManage}
	if condition == a.DevicesByGroup {
		codes = append(codes, a.ChannelManage, a.MetricManage, a.DeviceHistory, a.AcquisitionHistory)
	}
	role := r.role(name, codes...)
	var bindings []d.Binding
	for _, code := range codes {
		bindings = append(bindings, deviceBinding(code, condition, ids...))
	}
	q := grantTo(role, r.u.ID, bindings...)
	q.Draft.ValidUntil = until
	return r.commit(q).Grant
}
func revokeGrant(g *d.GrantRecord) in.Request {
	return in.Request{Operation: "RevokeGrant", ID: g.ID, ExpectedVersion: g.Version, Reason: "独立撤销该来源"}
}
func (r *acqRig) serverTime() time.Time {
	r.t.Helper()
	var now time.Time
	check(r.t, r.maintenance.Raw("SELECT clock_timestamp()").Row().Scan(&now))
	return now
}
func (r *acqRig) expireWhileBlocked(q proto.Message, end time.Time) {
	r.t.Helper()
	time.Sleep(end.Sub(r.serverTime()) - 1100*time.Millisecond)
	tx := r.maintenance.Begin()
	defer tx.Rollback()
	var pid int
	check(r.t, tx.Raw("SELECT pg_backend_pid() FROM devices WHERE id=? FOR UPDATE", r.ids["CJ-001"]).Row().Scan(&pid))
	result := async(func() error { _, err := r.invoke(r.member, q, nil); return err })
	r.waitBlocked(pid)
	before := r.serverTime()
	if !before.Before(end) {
		r.t.Fatal("lock wait must begin before grant expiration")
	}
	time.Sleep(end.Sub(before) + 50*time.Millisecond)
	after := r.serverTime()
	if !after.After(end) {
		r.t.Fatal("grant must expire before releasing lock")
	}
	check(r.t, tx.Commit().Error)
	err := <-result
	if !slices.Contains([]string{"PREVIEW_STALE", "FORBIDDEN", "ACCESS_CHANGED"}, reasonOf(err)) {
		r.t.Fatalf("expired authority: %s", reasonOf(err))
	}
	r.t.Logf("blocked at %v deadline %v released at %v result=%s", before, end, after, reasonOf(err))
	r.requireNoSuccess(q)
}
func TestDeviceAcquisitionK08(t *testing.T) {
	for _, scenario := range []string{"revoke-A", "expiry", "remove-peer", "logout", "revoke-B", "dependency"} {
		t.Run(scenario, func(t *testing.T) {
			r, ch, w := stationRig(t)
			end := r.serverTime().Add(2 * time.Minute)
			grantA := r.wireGrant("维甲", a.DevicesByGroup, &end, r.A)
			grantB := r.wireGrant("维乙", a.DevicesByGroup, nil, r.B)
			r.evidence()
			t.Logf("actor=%s grantA=%s deadline=%s grantB=%s", r.u.ID, grantA.ID, end, grantB.ID)
			q := r.pending(r.member, r.wire("CJ-001", ch, w, ""))
			switch scenario {
			case "revoke-A":
				r.commit(revokeGrant(grantA))
				r.negative(q, r.member, "TARGET_NOT_FOUND", "FORBIDDEN")
			case "expiry":
				r.expireWhileBlocked(q, end)
			case "remove-peer":
				r.checkBatch(r.admin, r.members(r.admin, false, r.A, r.targetOf("YB-007").Device), 1, 0, 0)
				r.negative(q, r.member, "TARGET_NOT_FOUND", "FORBIDDEN")
			case "logout":
				check(t, r.service.Logout(ctx, r.auth(r.member, in.Logout, "")))
				r.negative(q, r.member, "SESSION_INVALID")
			case "revoke-B":
				r.commit(revokeGrant(grantB))
				r.accepted(r.member, q)
			case "dependency":
				r.exec("REVOKE SELECT ON device_connections FROM stone_app")
				defer r.exec("GRANT SELECT ON device_connections TO stone_app")
				r.negative(q, r.member, "DEPENDENCY_UNAVAILABLE")
			}
			if scenario != "expiry" && !r.serverTime().Before(end) {
				t.Fatal("unexpected A expiry")
			}
			if scenario == "revoke-B" {
				r.expectCount(1, "SELECT count(*) FROM device_connections WHERE id=? AND valid_to=?", w.ConnectionId, r.at(2).AsTime())
			} else {
				r.expectCount(1, "SELECT count(*) FROM device_connections WHERE id=? AND valid_to IS NULL", w.ConnectionId)
			}
			r.expectCount(32, "SELECT count(*) FROM device_connections")
		})
	}
}
func TestDeviceAcquisitionA07A13(t *testing.T) {
	r, ch, w := stationRig(t)
	r.grant(r.b, "模拟员", a.GrantSimulate)
	owner, old, next := r.ids["CJ-001"], r.ids["YB-007"], r.ids["YB-033"]
	r.wireGrant("甲与原件", a.SelectedDevices, nil, owner, old)
	r.wireGrant("甲与新件", a.SelectedDevices, nil, owner, next)
	q := r.target(a.ConnectionManage, owner)
	q.Context = []d.ContextValue{
		{Name: "intent", Value: d.Parameters{StringValue: ptr("REPLACE")}},
		{Name: "channel_id", Value: d.Parameters{Identifier: &ch.ChannelId}},
		{Name: "connection_id", Value: d.Parameters{Identifier: &w.ConnectionId}},
		{Name: "old_peer_id", Value: d.Parameters{Identifier: &old}},
		{Name: "new_peer_id", Value: d.Parameters{Identifier: &next}},
	}
	r.inspect(r.second, q, false)
	r.call(r.member, r.wire("CJ-001", ch, w, "YB-033"), "FORBIDDEN")
	full := r.wireGrant("甲与两端", a.SelectedDevices, nil, owner, old, next)
	r.inspect(r.second, q, true)
	ticket := r.pending(r.member, r.wire("CJ-001", ch, w, "YB-033"))
	revoke := revokeGrant(full)
	impact := r.impact(revoke)
	if !strings.Contains(strings.Join(impact.Warnings, " "), "失去部分更换组合") || !slices.Contains(impact.EffectiveRemoved, a.ConnectionManage) {
		t.Fatalf("missing combined impact %v %v", impact.EffectiveRemoved, impact.Warnings)
	}
	revoke.PreviewToken = impact.PreviewToken
	r.manage(r.admin, "RevokeGrant", revoke, "")
	r.manage(r.admin, "GetEffectivePermissions", in.Request{Kind: d.UserKind, Issuer: "identity", SubjectID: r.u.ID}, "")
	r.inspect(r.second, q, false)
	bad := q
	bad.Context = append(slices.Clone(q.Context[:3]), q.Context[4])
	r.manage(r.second, "InspectAccess", bad, "INVALID_ARGUMENT")
	bad.Context = slices.Clone(q.Context)
	bad.Context[1].Value.Identifier = ptr(uuid.NewString())
	r.manage(r.second, "InspectAccess", bad, "INVALID_ARGUMENT")
	r.negative(ticket, r.member, "FORBIDDEN")
	r.call(r.member, r.wire("CJ-001", ch, w, "YB-033"), "FORBIDDEN")
	r.wireGrant("恢复三台", a.SelectedDevices, nil, owner, old, next)
	r.inspect(r.second, q, true)
	r.accepted(r.member, r.pending(r.member, r.wire("CJ-001", ch, w, "YB-033")))
	r.expectCount(33, "SELECT count(*) FROM device_connections")
	r.expectCount(1, "SELECT count(*) FROM device_connections WHERE id=? AND valid_to=?", w.ConnectionId, r.at(2).AsTime())
	r.expectCount(1, "SELECT count(*) FROM device_connections WHERE channel_id=? AND peer_id=? AND valid_to IS NULL", ch.ChannelId, next)
}

func TestDeviceAcquisitionF47(t *testing.T) {
	r, ch, w := stationRig(t)
	r.grant(r.b, "模拟员", a.GrantSimulate)
	host, peer := r.ids["CJ-001"], r.ids["YB-007"]
	read := r.target(a.ConnectionRead, host)
	read.Context = []d.ContextValue{{Name: "peer_id", Value: d.Parameters{Identifier: &peer}}}
	history := r.target(a.AcquisitionHistory, host)
	history.Context = []d.ContextValue{
		{Name: "intent", Value: d.Parameters{StringValue: ptr("HISTORY")}},
		{Name: "connection_id", Value: d.Parameters{Identifier: &w.ConnectionId}},
	}
	modify := r.target(a.ConnectionManage, host)
	modify.Context = []d.ContextValue{
		{Name: "intent", Value: d.Parameters{StringValue: ptr("DISCONNECT")}},
		{Name: "channel_id", Value: d.Parameters{Identifier: &ch.ChannelId}},
		{Name: "connection_id", Value: d.Parameters{Identifier: &w.ConnectionId}},
		{Name: "old_peer_id", Value: d.Parameters{Identifier: &peer}},
	}
	r.wireGrant("只覆盖仪器", a.SelectedDevices, nil, host)
	r.inspect(r.second, read, false)
	r.wireGrant("只覆盖对端", a.SelectedDevices, nil, peer)
	r.inspect(r.second, read, true)
	r.inspect(r.second, history, false)
	for _, id := range []string{host, peer} {
		codes := []string{a.DeviceRead, a.DeviceHistory, a.AcquisitionRead, a.AcquisitionHistory}
		var bindings []d.Binding
		for _, code := range codes {
			bindings = append(bindings, deviceBinding(code, a.SelectedDevices, id))
		}
		role := r.role("历史"+id[:8], codes...)
		r.commit(grantTo(role, r.u.ID, bindings...))
		r.inspect(r.second, history, id == peer)
	}
	r.inspect(r.second, modify, false)
	r.call(r.member, r.wire("CJ-001", ch, w, ""), "FORBIDDEN")
	both := r.wireGrant("原双端来源", a.SelectedDevices, nil, host, peer)
	r.inspect(r.second, modify, true)
	q := r.pending(r.member, r.wire("CJ-001", ch, w, ""))
	r.commit(revokeGrant(both))
	r.wireGrant("补发双端来源", a.SelectedDevices, nil, host, peer)
	r.inspect(r.second, modify, true)
	r.negative(q, r.member, "FORBIDDEN")
	r.exec("REVOKE SELECT ON device_connections FROM stone_app")
	defer r.exec("GRANT SELECT ON device_connections TO stone_app")
	r.manage(r.second, "InspectAccess", modify, "DEPENDENCY_UNAVAILABLE")
	r.expectCount(1, "SELECT count(*) FROM device_connections WHERE id=? AND valid_to IS NULL", w.ConnectionId)
}

func TestDeviceAcquisitionV01K10(t *testing.T) {
	db, runtime, installer := newEmptySchema(t)
	f := &fixture{maintenance: db, t: t}
	owner, err := db.DB()
	check(t, err)
	app, err := runtime.DB()
	check(t, err)
	ext := scope.Extension()
	if len(ext.Definition.RPCs) != 148 || len(ext.Definition.Permissions) != 51 {
		t.Fatal("device directory has an unexpected size")
	}
	t.Logf("project=%s device RPCs=%d permissions=%d", os.Getenv("INTEGRATION_INSTANCE"), len(ext.Definition.RPCs), len(ext.Definition.Permissions))
	syncCatalog := func() error { return identity.SyncCatalog(ctx, installer, []in.Extension{ext}, nil, nil) }
	f.exec("CREATE TABLE device_metrics(id int)")
	if migrations.Migrate(ctx, owner) == nil || migrations.Ready(ctx, app) {
		t.Fatal("partial acquisition schema accepted")
	}
	f.expectCount(3, "SELECT count(*) FROM device_db_version WHERE is_applied AND version_id>0")
	f.expectCount(1, "SELECT (to_regclass('device_standards') IS NULL AND to_regclass('device_channels') IS NULL)::int")
	t.Log("version 4 failed, versions 1-3 retained, no standards or channels")
	f.exec("DROP TABLE device_metrics")
	check(t, migrations.Migrate(ctx, owner))
	restore := f.reject("permissions", "WHEN (NEW.code='"+a.ConnectionManage+"')")
	err = syncCatalog()
	restore()
	if err == nil {
		t.Fatal("expected partial installation to roll back")
	}
	for _, table := range []string{"permissions", "permission_dependencies", "scope_versions", "roles", "role_permissions", "audit_logs"} {
		f.expectCount(0, "SELECT count(*) FROM "+table)
	}
	f.expectCount(1, "SELECT count(*) FROM authorization_state WHERE revision=1 AND catalog_digest=''")
	t.Log("failed catalog sync left initial revision, no catalog, no roles and no audit")
	check(t, syncCatalog())
	for attempt := range 2 {
		check(t, migrations.Migrate(ctx, owner))
		check(t, syncCatalog())
		f.expectCount(4, "SELECT count(*) FROM device_db_version WHERE version_id>0 AND is_applied")
		f.expectCount(51, "SELECT count(*) FROM permissions WHERE module='device' AND status='ACTIVE'")
		f.expectCount(51, "SELECT count(*) FROM role_permissions rp JOIN permissions p ON p.id=rp.permission_id WHERE p.module='device'")
		f.expectCount(1, "SELECT revision FROM authorization_state")
		f.expectCount(0, "SELECT count(*) FROM audit_logs")
		if !migrations.Ready(ctx, app) {
			t.Fatal("repeated migration not ready")
		}
		t.Logf("repeat=%d versions=[1,2,3,4] permissions=51 managed=51 revision=1 audit=0 ready=true", attempt+1)
	}
	var timeline string
	check(t, db.Raw("SELECT pg_get_constraintdef(oid) FROM pg_constraint WHERE conrelid='device_metrics'::regclass AND conname='device_local_metric_timeline'").Row().Scan(&timeline))
	for _, pair := range [][2]string{
		{"ALTER TABLE device_metrics DROP CONSTRAINT device_local_metric_timeline", "ALTER TABLE device_metrics ADD CONSTRAINT device_local_metric_timeline " + timeline},
		{"ALTER TABLE device_connections DISABLE TRIGGER device_connection_guard", "ALTER TABLE device_connections ENABLE TRIGGER device_connection_guard"},
		{"GRANT UPDATE(metric_key) ON device_metrics TO stone_app", "REVOKE UPDATE(metric_key) ON device_metrics FROM stone_app"},
		{"GRANT DELETE ON device_acquisition_events TO stone_app", "REVOKE DELETE ON device_acquisition_events FROM stone_app"},
		{"GRANT UPDATE(valid_to) ON device_connections TO stone_catalog", "REVOKE UPDATE(valid_to) ON device_connections FROM stone_catalog"},
		{"REVOKE SELECT ON device_channel_versions FROM stone_app", "GRANT SELECT ON device_channel_versions TO stone_app"},
	} {
		f.exec(pair[0])
		if migrations.Ready(ctx, app) {
			t.Fatalf("ready despite %s", pair[0])
		}
		f.exec(pair[1])
		if !migrations.Ready(ctx, app) {
			t.Fatalf("not ready after reversing %s", pair[0])
		}
		t.Logf("not ready during %s, ready after repair", pair[0])
	}
}
func TestDeviceAcquisitionT11(t *testing.T) {
	r, ch, temp := singleRig(t)
	scopeVersion := func() int64 {
		var version int64
		check(t, r.maintenance.Raw("SELECT revision FROM device_scope_state").Row().Scan(&version))
		return version
	}
	base := scopeVersion()
	r.apply(&pb.PreviewChannelChangeRequest{Target: r.targetOf("CJ-003"), Channel: channelTarget(ch), Action: "UPDATE", ValidFrom: r.at(2), Reason: r.reason(),
		Draft: &pb.ChannelDraft{Name: ptr("温度通道")}, ChangedFields: []pb.ChannelField{pb.ChannelField_CHANNEL_FIELD_NAME}})
	change := r.changeTemperature(temp, "UPDATE")
	change.Rows[0].Channel.ExpectedVersion = 2
	change.ValidFrom = r.at(3)
	change.Rows[0].Draft = &pb.MetricDraft{Name: ptr("现场温度")}
	change.Rows[0].ChangedFields = []pb.MetricField{pb.MetricField_METRIC_FIELD_NAME}
	r.apply(change)
	if scopeVersion() != base {
		t.Fatal("label change advanced device authorization revision")
	}
	owner := func() *pb.Target { return r.targetOf("CJ-003").Device }
	draft := r.call(r.admin, &pb.PreviewDisableRequest{Items: []*pb.Target{owner()}, Reason: ptr(r.reason())}, "").(*pb.PreviewDisableResponse).Preview
	r.checkBatch(r.admin, &pb.DisableDevicesRequest{OperationId: uuid.NewString(), BatchId: draft.BatchId, PreviewToken: &draft.PreviewToken}, 1, 0, 0)
	r.expectCount(2, "SELECT count(*) FROM device_metrics WHERE valid_to IS NULL")
	p := r.call(r.admin, &pb.PreviewRetireRequest{Items: []*pb.Target{owner()}, Reason: r.reason()}, "").(*pb.PreviewRetireResponse).Preview
	r.checkBatch(r.admin, &pb.RetireDevicesRequest{OperationId: uuid.NewString(), BatchId: p.BatchId, PreviewToken: &p.PreviewToken}, 1, 0, 0)
	if scopeVersion() != base+2 {
		t.Fatal("device status revisions did not advance once per transition")
	}
	r.expectCount(2, "SELECT count(*) FROM device_metrics m JOIN devices d ON d.id=m.device_id WHERE d.status='RETIRED' AND d.retired_at=m.valid_to")
	r.expectCount(2, "SELECT count(*) FROM device_metric_versions v JOIN device_metrics m ON m.id=v.metric_id WHERE v.valid_to=m.valid_to")
	r.expectCount(1, "SELECT count(*) FROM device_channel_versions v JOIN device_channels c ON c.id=v.channel_id JOIN devices d ON d.id=c.device_id WHERE d.retired_at=v.valid_to")
	r.expectCount(0, "SELECT count(*) FROM device_channel_versions WHERE valid_to IS NULL")
	r.expectCount(0, "SELECT count(*) FROM device_metric_versions WHERE valid_to IS NULL")
}
