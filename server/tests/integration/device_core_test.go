//go:build integration

package integration

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"database/sql/driver"
	"encoding/base64"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/stdlib"
	"google.golang.org/protobuf/proto"

	pb "stone-links/server/gen/device/v1"
	a "stone-links/server/internal/access"
	bridge "stone-links/server/internal/app"
	"stone-links/server/internal/modules/device"
	"stone-links/server/internal/modules/device/migrations"
	"stone-links/server/internal/modules/device/scope"
	"stone-links/server/internal/modules/device/workbook"
	d "stone-links/server/internal/modules/identity/domain"
	in "stone-links/server/internal/modules/identity/port/inbound"
)

type coreDevice struct {
	*deviceFixture
	module bridge.Module
	types  map[string]string
}

func coreSetup(t *testing.T) *coreDevice {
	t.Helper()
	c := &coreDevice{deviceFixture: policyFixture(t), module: device.Module()}
	c.types = map[string]string{"应变计": c.DeviceTypeID}
	for _, name := range []string{"类型", "监测仪", "传感器", "仪器", "测温", "不联网传感器", "采集器", "批次", "分页样本", strings.Repeat("字", 64)} {
		id := uuid.NewString()
		c.exec("INSERT INTO device_types(id,name,created_by,updated_by) VALUES(?,?,?,?)", id, name, c.a.ID, c.a.ID)
		c.types[name] = id
	}
	pool, err := c.runtime.DB()
	check(t, err)
	check(t, c.module.Start(ctx, pool, redisClient))
	t.Cleanup(c.module.Close)
	return c
}

func (c *coreDevice) allow(subject in.User, name string, codes ...string) *d.GrantRecord {
	c.t.Helper()
	role := c.role(name, codes...)
	var bindings []d.Binding
	for _, code := range codes {
		switch code {
		case a.GroupCreate, a.TypeRead, a.TypeCreate, a.TypeUpdate, a.TypeEnable, a.TypeDisable, a.TypeMove, a.TypeDelete, a.TypeSplit,
			a.ModelRead, a.ModelCreate, a.ModelUpdate, a.ModelEnable, a.ModelDisable, a.ModelClassify, a.ModelCorrect, a.ModelHistory, a.ModelDelete, a.MaterialManage, a.MaterialDelete, a.StandardRead, a.StandardManage, a.StandardDelete, a.CapabilityManage:
		case a.MaterialHistory, a.MaterialPreview, a.MaterialDownload:
			bindings = append(bindings, deviceBinding(code, a.ModelLibrary))
		case a.MembershipManage:
			bindings = append(bindings, deviceMaintenance(devicePair(c.A, deviceCondition(a.AllDevices)),
				devicePair(c.B, deviceCondition(a.AllDevices)), devicePair(c.C, deviceCondition(a.AllDevices))))
		case a.DeviceCreate, a.DeviceImport:
			bindings = append(bindings, deviceBinding(code, a.CreatedDevices))
		case a.GroupRead, a.GroupUpdate, a.GroupDelete:
			bindings = append(bindings, deviceBinding(code, a.AllGroups))
		default:
			bindings = append(bindings, deviceBinding(code, a.AllDevices))
		}
	}
	return c.commit(grantTo(role, subject.ID, bindings...)).Grant
}

// Dispatch generated requests through the actual module, authorization and
// audit transactions. The optional test barrier is inside a successful write,
// before the identity service appends its audit and commits the transaction.
func (c *coreDevice) invoke(actor in.Meta, req proto.Message, barrier func(in.View, *in.ModuleResult)) (proto.Message, error) {
	actor = next(actor)
	rpc := deviceRPC + strings.TrimSuffix(string(req.ProtoReflect().Descriptor().Name()), "Request")
	op := c.module.Operations[rpc]
	h := c.module.Handlers[rpc]
	p, err := c.service.AuthenticateSession(ctx, actor, op.Method == "POST")
	if err != nil {
		return nil, err
	}
	subject := in.UserSubject(p.User.ID)
	trace := in.WithAudit(ctx, actor.RequestID, actor.ClientRequestID, "", c.module.AuditTarget(req))
	trace = in.WithModuleResult(in.WithBrowserSession(trace, p), &in.ModuleResult{})
	run := func(scope context.Context, write bool, fn func(in.View, in.Plan) error) error {
		current, err := c.service.AuthenticateSession(scope, in.Meta{SID: actor.SID, Passive: true, RequestID: actor.RequestID}, false)
		if err != nil {
			return err
		}
		*in.Result(scope) = in.ModuleResult{}
		return c.service.Execute(in.WithBrowserSession(scope, current), subject, p.AuthVersion, rpc, write, func(v in.View, plan in.Plan) error {
			if err := fn(v, plan); err != nil {
				return err
			}
			if barrier != nil && write && !in.Result(scope).SkipAudit {
				barrier(v, in.Result(scope))
			}
			return nil
		})
	}
	trace = in.WithModuleRunner(trace, fmt.Sprintf("%x", sha256.Sum256([]byte(actor.SID))), run)
	if op.Mode == bridge.Segmented || op.Mode == bridge.Task || op.Detached {
		if err := run(trace, false, func(in.View, in.Plan) error { return nil }); err != nil {
			return nil, err
		}
		return h(trace, nil, in.Plan{Subject: subject}, req)
	}
	var out proto.Message
	err = run(trace, op.Mode == bridge.Write, func(v in.View, plan in.Plan) error {
		var err error
		out, err = h(trace, v, plan, req)
		return err
	})
	return out, err
}
func (c *coreDevice) call(actor in.Meta, m proto.Message, want string) proto.Message {
	c.t.Helper()
	response, e := c.invoke(actor, m, nil)
	expect(c.t, e, want)
	return response
}
func (c *coreDevice) direct(name, maker string) *pb.DeviceInput_Direct {
	o := &pb.DirectProfile{TypeId: c.types[name]}
	if maker != "" {
		o.Manufacturer = &maker
	}
	return &pb.DeviceInput_Direct{Direct: o}
}
func editDevice(name, code string) *pb.DevicePatch {
	return &pb.DevicePatch{Name: ptr(name), DeviceCode: ptr(code), ChangedFields: []pb.DeviceField{pb.DeviceField_DEVICE_FIELD_NAME, pb.DeviceField_DEVICE_FIELD_DEVICE_CODE}}
}
func (c *coreDevice) registerPreview(actor in.Meta, code string) *pb.RegisterDeviceRequest {
	c.t.Helper()
	x := c.call(actor, &pb.PreviewRegistrationRequest{Input: &pb.DeviceInput{Name: "独立样本", Profile: c.direct("传感器", ""), DeviceCode: ptr(code)}}, "").(*pb.PreviewRegistrationResponse).Preview
	return &pb.RegisterDeviceRequest{OperationId: uuid.NewString(), PreviewToken: x.PreviewToken}
}
func (c *coreDevice) register(actor in.Meta, code string) *pb.DeviceRow {
	c.t.Helper()
	return c.call(actor, c.registerPreview(actor, code), "").(*pb.RegisterDeviceResponse).Device
}
func (c *coreDevice) coreTarget(id string, version, membership int64) *pb.Target {
	var stamp string
	check(c.t, c.maintenance.Raw("SELECT catalog_stamp FROM device_projection WHERE id=?", id).Scan(&stamp).Error)
	if stamp == "" {
		stamp = "missing"
	}
	return &pb.Target{DeviceId: id, ExpectedVersion: version, ExpectedMembershipVersion: membership, CatalogStamp: stamp}
}
func (c *coreDevice) coreList(ids ...string) []*pb.Target {
	var out []*pb.Target
	for _, id := range ids {
		out = append(out, c.coreTarget(id, 1, 1))
	}
	return out
}
func (c *coreDevice) previewEdit(actor in.Meta, id, code string) *pb.UpdateDeviceRequest {
	c.t.Helper()
	var mv int64
	check(c.t, c.maintenance.Raw("SELECT membership_version FROM devices WHERE id=?", id).Row().Scan(&mv))
	x := c.call(actor, &pb.PreviewDeviceUpdateRequest{Target: c.coreTarget(id, 1, mv), Input: editDevice("已修改", code)}, "").(*pb.PreviewDeviceUpdateResponse).Preview
	return &pb.UpdateDeviceRequest{OperationId: uuid.NewString(), PreviewToken: x.PreviewToken}
}
func (c *coreDevice) enable(actor in.Meta, targets ...*pb.Target) *pb.EnableDevicesRequest {
	c.t.Helper()
	x := c.call(actor, &pb.PreviewEnableRequest{Items: targets}, "").(*pb.PreviewEnableResponse).Preview
	return &pb.EnableDevicesRequest{OperationId: uuid.NewString(), PreviewToken: &x.PreviewToken, BatchId: x.BatchId}
}
func (c *coreDevice) remove(actor in.Meta, targets ...*pb.Target) *pb.DeleteDevicesRequest {
	c.t.Helper()
	x := c.call(actor, &pb.PreviewDeleteRequest{Items: targets}, "").(*pb.PreviewDeleteResponse).Preview
	return &pb.DeleteDevicesRequest{OperationId: uuid.NewString(), PreviewToken: &x.PreviewToken, BatchId: x.BatchId}
}
func (c *coreDevice) members(actor in.Meta, join bool, g string, targets ...*pb.Target) *pb.ChangeMembershipRequest {
	c.t.Helper()
	x := c.call(actor, &pb.PreviewMembershipRequest{Items: targets, GroupId: g, Joining: join}, "").(*pb.PreviewMembershipResponse).Preview
	return &pb.ChangeMembershipRequest{OperationId: uuid.NewString(), PreviewToken: &x.PreviewToken, BatchId: x.BatchId}
}

type coreBatch interface{ GetBatch() *pb.BatchResult }

func (c *coreDevice) checkBatch(actor in.Meta, req proto.Message, success, failed, skipped int32) *pb.BatchResult {
	c.t.Helper()
	b := c.call(actor, req, "").(coreBatch).GetBatch()
	n := b.Counts
	if n.Success != success || n.Failed != failed || n.Skipped != skipped || n.Total != n.Success+n.Failed+n.Skipped+n.Unknown+n.Processing+n.Pending {
		c.t.Fatalf("incorrect counts %+v", n)
	}
	c.t.Logf("operation=%s batch=%s success=%d failed=%d skipped=%d pending=%d", b.OperationId, b.BatchId, n.Success, n.Failed, n.Skipped, n.Pending)
	c.expectCount(int64(success), "SELECT count(*) FROM device_events WHERE batch_id=?", b.BatchId)
	c.expectCount(int64(success), "SELECT count(*) FROM audit_logs WHERE batch_id=? AND item_id IS NOT NULL AND result='SUCCESS'", b.BatchId)
	return b
}

func TestDeviceCoreManagedScopeIncludesFutureGroupsAndOtherOwners(t *testing.T) {
	c := coreSetup(t)
	c.allow(c.u, "登记及指定组维护", a.DeviceRead, a.DeviceCreate, a.GroupRead, a.GroupCreate, a.MembershipManage)
	first := c.register(c.admin, "FIRST-DEVICE")
	other := c.register(c.member, "FOREIGN-DEVICE")
	group := c.call(c.member, &pb.CreateDeviceGroupRequest{OperationId: uuid.NewString(), Name: "后来新增"}, "").(*pb.CreateDeviceGroupResponse).Receipt.GetTargetId()
	c.expectCount(1, "SELECT count(*) FROM devices WHERE id=? AND created_by=?", other.DeviceId, c.u.ID)
	list := c.call(c.admin, &pb.ListDevicesRequest{}, "").(*pb.ListDevicesResponse)
	if list.Total != 6 || !slices.ContainsFunc(list.Items, func(d *pb.DeviceRow) bool { return d.DeviceId == first.DeviceId }) ||
		!slices.ContainsFunc(list.Items, func(d *pb.DeviceRow) bool {
			return d.DeviceId == other.DeviceId && slices.Contains(d.AllowedActions, a.DeviceUpdate)
		}) {
		t.Fatal("managed scope missing items")
	}
	options := c.call(c.admin, &pb.ListMembershipOptionsRequest{}, "").(*pb.ListMembershipOptionsResponse)
	if options.Total != 4 || !slices.ContainsFunc(options.Groups, func(g *pb.GroupLabel) bool { return g.GroupId == group }) {
		t.Fatal("new group not offered")
	}
	choices := &pb.ListMembershipOptionsRequest{GroupId: &group, Joining: true}
	if c.call(c.admin, choices, "").(*pb.ListMembershipOptionsResponse).Total != 6 {
		t.Fatal("dynamic membership SQL missed candidates")
	}
	c.call(c.member, choices, "TARGET_NOT_FOUND")
	for _, actor := range []in.Meta{c.admin, c.member} {
		row := c.call(actor, &pb.GetDeviceGroupRequest{GroupId: group}, "").(*pb.GetDeviceGroupResponse).Group
		if slices.Contains(row.AllowedActions, a.MembershipManage) != (actor.Principal.User.ID == c.a.ID) {
			t.Fatal("target projection differs from the actual membership authority")
		}
	}
	q := c.transfer(group, other.DeviceId, true)
	c.inspect(c.admin, q, false)
	q.Subject = d.UserSubject(c.a.ID)
	c.inspect(c.admin, q, true)
	c.checkBatch(c.admin, c.members(c.admin, true, group, c.coreList(other.DeviceId)...), 1, 0, 0)
	c.call(c.admin, &pb.PreviewGroupDeletionRequest{GroupId: group, ExpectedVersion: 1, ExpectedMemberRevision: 2}, "STATE_CONFLICT")
	c.checkBatch(c.admin, c.members(c.admin, false, group, c.coreTarget(other.DeviceId, 1, 2)), 1, 0, 0)
	c.execute(c.admin, "ListMembershipOptions", "", func(v in.View, p in.Plan) error {
		empty := p
		empty.Branches = nil
		coverage, err := scope.Extension().Provider.(in.CoverageProvider).CompareCoverage(ctx, v, empty, p)
		check(t, err)
		if coverage != (in.Coverage{Added: true}) {
			t.Fatalf("unexpected membership impact: %+v", coverage)
		}
		return nil
	})
	c.call(c.admin, c.previewEdit(c.admin, other.DeviceId, "FOREIGN-EDIT"), "")
	c.expectCount(1, "SELECT count(*) FROM devices WHERE id=? AND created_by=? AND updated_by=? AND version=2", other.DeviceId, c.u.ID, c.a.ID)
}

func TestDeviceCoreU01U02U03U04U05U09U10(t *testing.T) {
	c := coreSetup(t)
	c.allow(c.u, "档案维护", a.DeviceRead, a.DeviceCreate, a.DeviceUpdate, a.DeviceHistory)
	request := func(code, name, kind string) *pb.PreviewRegistrationRequest {
		return &pb.PreviewRegistrationRequest{Input: &pb.DeviceInput{DeviceCode: ptr(code), Name: name, Profile: c.direct(kind, "")}}
	}
	for _, x := range [][2]string{{" ", "1"}, {"1", " "}, {strings.Repeat("字", 101), "1"}, {"1", strings.Repeat("字", 65)}} {
		c.call(c.member, request("", x[0], x[1]), "INVALID_ARGUMENT")
	}
	c.call(c.member, request("", strings.Repeat("字", 100), strings.Repeat("字", 64)), "")
	c.call(c.member, request(" cj-001 ", "名称", "类型"), "STATE_CONFLICT")
	c.expectCount(0, "SELECT is_called::int FROM device_code_seq")
	x := c.register(c.member, " dev-00000001 ")
	if x.DeviceCode != "DEV-00000001" {
		t.Fatal("manual code")
	}
	for i := 2; i <= 33; i++ {
		if c.register(c.member, "").DeviceCode != fmt.Sprintf("DEV-%08d", i) {
			t.Fatalf("auto code %d", i)
		}
	}
	c.expectCount(33, "SELECT count(DISTINCT id) FROM devices WHERE created_by=? AND status='PENDING'", c.u.ID)
	c.expectCount(33, "SELECT count(DISTINCT target_id) FROM audit_logs WHERE result='SUCCESS' AND action=? AND actor_id=?", a.DeviceCreate, c.u.ID)
	seq := request("", "序号", "监测仪")
	seq.Input.GetDirect().Manufacturer = ptr("M")
	seq.Input.SerialNumber = ptr("001")
	first := c.call(c.member, seq, "").(*pb.PreviewRegistrationResponse).Preview
	c.call(c.member, &pb.RegisterDeviceRequest{OperationId: uuid.NewString(), PreviewToken: first.PreviewToken}, "")
	seq.Input.GetDirect().Manufacturer = ptr("m")
	same := c.call(c.member, seq, "").(*pb.PreviewRegistrationResponse).Preview
	if !same.Duplicate || len(same.Matches) != 1 {
		t.Fatal("same key warning")
	}
	next := &pb.RegisterDeviceRequest{OperationId: uuid.NewString(), PreviewToken: same.PreviewToken}
	c.call(c.member, next, "STATE_CONFLICT")
	c.expectCount(1, "SELECT count(*) FROM devices WHERE serial_number='001'")
	next.ConfirmDuplicate = boolRef(true)
	c.call(c.member, next, "")
	for _, v := range [][2]string{{"m", "1"}, {"", "001"}, {"m", ""}, {"n", "001"}, {"", ""}} {
		seq.Input.GetDirect().Manufacturer = ptr(v[0])
		seq.Input.SerialNumber = ptr(v[1])
		if c.call(c.member, seq, "").(*pb.PreviewRegistrationResponse).Preview.Duplicate {
			t.Fatal("unexpected warning")
		}
	}
	firstEdit := c.previewEdit(c.member, x.DeviceId, "NEXT")
	secondEdit := c.previewEdit(c.member, x.DeviceId, "ALT")
	y := c.call(c.member, firstEdit, "").(*pb.UpdateDeviceResponse).Device
	if y.DeviceId != x.DeviceId || y.Version != 2 || y.DeviceCode != "NEXT" {
		t.Fatal("edit")
	}
	c.call(c.member, secondEdit, "VERSION_CONFLICT")
	c.call(c.member, &pb.PreviewDeviceUpdateRequest{Target: c.coreTarget(x.DeviceId, 2, 1), Input: editDevice(y.Name, y.DeviceCode)}, "INVALID_ARGUMENT")
	c.register(c.member, x.DeviceCode)
	history := c.call(c.member, &pb.ListDeviceHistoryRequest{DeviceId: x.DeviceId}, "").(*pb.ListDeviceHistoryResponse)
	if history.Total != 2 || history.Items[0].EventType != "UPDATE" || history.Items[0].OperationId != firstEdit.OperationId || history.Items[0].Actor.Id != c.u.ID {
		t.Fatal("history")
	}
	t.Logf("U01/U04 33 distinct records, first manual code reserved, next 32 sequence values checked. U09/U10 edited ID=%s events=%d", x.DeviceId, history.Total)
}

func TestDeviceCoreU11U12U13U14U15U16U17U18(t *testing.T) {
	c := coreSetup(t)
	c.allow(c.u, "设备状态", a.DeviceRead, a.DeviceEnable, a.DeviceDisable, a.DeviceRetire, a.DeviceDelete, a.DeviceUpdate, a.DeviceCreate, a.MembershipManage)
	c.call(c.member, &pb.PreviewRetireRequest{Items: c.coreList(c.D1), Reason: "   "}, "INVALID_ARGUMENT")
	c.expectCount(0, "SELECT count(*) FROM device_events")
	c.exec("INSERT INTO device_references(device_id,source) VALUES(?,'simulated')", c.D4)
	b := c.checkBatch(c.member, c.remove(c.member, c.coreList(c.D2, c.D4)...), 0, 2, 0)
	for _, item := range b.Items {
		if item.GetReasonCode() != "DEVICE_IN_USE" {
			t.Fatal("association error")
		}
	}
	c.exec("DELETE FROM device_references")
	c.checkBatch(c.member, c.remove(c.member, c.coreList(c.D4)...), 1, 0, 0)
	c.call(c.member, &pb.GetDeviceRequest{DeviceId: c.D4}, "TARGET_NOT_FOUND")
	if x := c.register(c.member, "YB-003"); x.DeviceId == c.D4 {
		t.Fatal("ID reused")
	}
	c.checkBatch(c.member, c.enable(c.member, c.coreList(c.D1)...), 1, 0, 0)
	var first time.Time
	check(t, c.maintenance.Raw("SELECT first_enabled_at FROM devices WHERE id=?", c.D1).Row().Scan(&first))
	disable := func(version int64) {
		r := c.call(c.member, &pb.PreviewDisableRequest{Items: []*pb.Target{c.coreTarget(c.D1, version, 1)}, Reason: ptr("维护")}, "").(*pb.PreviewDisableResponse).Preview
		c.checkBatch(c.member, &pb.DisableDevicesRequest{OperationId: uuid.NewString(), BatchId: r.BatchId, PreviewToken: &r.PreviewToken}, 1, 0, 0)
	}
	disable(2)
	c.call(c.member, &pb.PreviewDeviceUpdateRequest{Target: c.coreTarget(c.D1, 3, 1), Input: editDevice("锁码", "LOCK")}, "STATE_CONFLICT")
	c.checkBatch(c.member, c.enable(c.member, c.coreTarget(c.D1, 3, 1)), 1, 0, 0)
	disable(4)
	c.expectCount(1, "SELECT count(*) FROM devices WHERE id=? AND version=5 AND first_enabled_at=?", c.D1, first)
	r := c.call(c.member, &pb.PreviewRetireRequest{Reason: "永久退役", Items: []*pb.Target{c.coreTarget(c.D1, 5, 1), c.coreTarget(c.D2, 1, 1)}}, "").(*pb.PreviewRetireResponse).Preview
	c.checkBatch(c.member, &pb.RetireDevicesRequest{OperationId: uuid.NewString(), BatchId: r.BatchId, PreviewToken: &r.PreviewToken}, 2, 0, 0)
	c.checkBatch(c.member, c.members(c.member, false, c.A, c.coreTarget(c.D2, 2, 1)), 1, 0, 0)
	c.checkBatch(c.member, c.members(c.member, true, c.A, c.coreTarget(c.D2, 2, 2)), 0, 1, 0)
	c.expectCount(1, "SELECT count(*) FROM devices WHERE id=? AND retired_by=? AND retired_at IS NOT NULL AND retire_reason='永久退役' AND first_enabled_at IS NULL AND jsonb_array_length(retired_groups)=2 AND version=2 AND membership_version=2", c.D2, c.u.ID)
	c.expectCount(1, "SELECT count(*) FROM device_group_members WHERE device_id=? AND group_id=?", c.D2, c.B)
	c.checkBatch(c.member, c.remove(c.member, c.coreTarget(c.D2, 2, 2)), 0, 1, 0)
	c.call(c.member, &pb.PreviewRegistrationRequest{Input: &pb.DeviceInput{DeviceCode: ptr("YB-001"), Name: "重复", Profile: c.direct("类型", "")}}, "STATE_CONFLICT")
}

func TestDeviceCoreG06G07G08G12(t *testing.T) {
	c := coreSetup(t)
	c.allow(c.b, "成员维护", a.DeviceRead, a.MembershipManage)
	c.dataGrant(deviceRead(c.A, c.B))
	c.call(c.second, &pb.ListDeviceGroupsRequest{}, "FORBIDDEN")
	c.call(c.second, &pb.GetDeviceGroupRequest{GroupId: c.C}, "FORBIDDEN")
	options := c.call(c.second, &pb.ListMembershipOptionsRequest{GroupId: &c.C, Joining: true}, "").(*pb.ListMembershipOptionsResponse)
	if options.Total != 4 {
		t.Fatal("options")
	}
	before := c.previewEdit(c.member, c.D2, "YB-001")
	c.checkBatch(c.second, c.members(c.second, false, c.A, c.coreList(c.D2)...), 1, 0, 0)
	c.call(c.member, before, "FORBIDDEN")
	c.call(c.member, &pb.GetDeviceRequest{DeviceId: c.D2}, "")
	c.checkBatch(c.second, c.members(c.second, false, c.A, c.coreTarget(c.D2, 1, 2)), 0, 0, 1)
	c.checkBatch(c.second, c.members(c.second, true, c.B, c.coreTarget(c.D2, 1, 2)), 0, 0, 1)
	c.checkBatch(c.second, c.members(c.second, true, c.A, c.coreList(c.D4)...), 1, 0, 0)
	after := c.call(c.member, &pb.GetDeviceRequest{DeviceId: c.D4}, "").(*pb.GetDeviceResponse).Detail.Device
	if after.Version != 1 || after.MembershipVersion != 2 || !slices.Contains(after.AllowedActions, a.DeviceUpdate) || slices.Contains(after.AllowedActions, a.DeviceExport) {
		t.Fatal("member projection")
	}
	c.checkBatch(c.second, c.members(c.second, false, c.B, c.coreTarget(c.D2, 1, 2)), 1, 0, 0)
	c.call(c.member, &pb.GetDeviceRequest{DeviceId: c.D2}, "TARGET_NOT_FOUND")
	c.expectCount(3, "SELECT count(*) FROM audit_logs WHERE category='AUTHORIZATION' AND action=? AND result='SUCCESS'", a.MembershipManage)
}

// Pause just before a real commit, then wait for the second connection to
// report that exact backend as blocker. A pair of concurrent goroutines
// alone would not establish a meaningful interleaving.
func (c *coreDevice) orderedWrites(actor in.Meta, one proto.Message, other in.Meta, two proto.Message, want string) {
	c.t.Helper()
	entered := make(chan int, 1)
	done := make(chan struct{})
	once := sync.Once{}
	release := func() { once.Do(func() { close(done) }) }
	defer release()
	a := async(func() error {
		_, err := c.invoke(actor, one, func(v in.View, _ *in.ModuleResult) {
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
	case err := <-a:
		c.t.Fatalf("first operation ended before barrier: %s", reasonOf(err))
	case <-time.After(5 * time.Second):
		c.t.Fatal("no commit barrier")
	}
	var loser proto.Message
	b := async(func() error {
		v, err := c.invoke(other, two, nil)
		loser = v
		return err
	})
	var blocked int
	waitUntil(c.t, func() bool {
		return c.maintenance.Raw("SELECT pid FROM pg_stat_activity WHERE ?=ANY(pg_blocking_pids(pid)) LIMIT 1", pid).Row().Scan(&blocked) == nil
	})
	release()
	check(c.t, <-a)
	err := <-b
	if err != nil {
		expect(c.t, err, want)
	} else {
		result, ok := loser.(coreBatch)
		if !ok || result.GetBatch().Counts.Failed != 1 || result.GetBatch().Items[0].GetReasonCode() != want {
			c.t.Fatalf("expected losing result %s, got %T", want, loser)
		}
	}
	c.t.Logf("postgres blocking=%d waiting=%d committed=%T rejected=%T reason=%s", pid, blocked, one, two, want)
}

func TestDeviceCoreC01C02Races(t *testing.T) {
	c := coreSetup(t)
	c.allow(c.u, "登记甲", a.DeviceRead, a.DeviceCreate)
	c.allow(c.b, "登记乙", a.DeviceRead, a.DeviceCreate)
	c.orderedWrites(c.member, c.registerPreview(c.member, "CJ-RACE"), c.second, c.registerPreview(c.second, "cj-race"), "STATE_CONFLICT")
	c.expectCount(1, "SELECT count(*) FROM devices WHERE device_code='CJ-RACE'")
	c.expectCount(1, "SELECT count(*) FROM device_events")
	dup := func(m in.Meta) *pb.RegisterDeviceRequest {
		in := &pb.DeviceInput{Name: "厂商并发", Profile: c.direct("传感器", "M"), SerialNumber: ptr("0001")}
		r := c.call(m, &pb.PreviewRegistrationRequest{Input: in}, "").(*pb.PreviewRegistrationResponse).Preview
		if r.Duplicate {
			t.Fatal("no prior match")
		}
		return &pb.RegisterDeviceRequest{OperationId: uuid.NewString(), PreviewToken: r.PreviewToken}
	}
	first, second := dup(c.member), dup(c.second)
	c.orderedWrites(c.member, first, c.second, second, "PREVIEW_STALE")
	c.expectCount(1, "SELECT count(*) FROM devices WHERE serial_number='0001'")
	c.call(c.member, &pb.RegisterDeviceRequest{OperationId: uuid.NewString(), PreviewToken: first.PreviewToken}, "STATE_CONFLICT")
	c.expectCount(2, "SELECT count(*) FROM device_events")
	// Four independent sessions compete for automatic sequence values.
	accounts := []in.Meta{c.member, c.second}
	for i := range 2 {
		u := c.seed(fmt.Sprintf("registrar-%d", i), false, d.Enabled, true)
		c.allow(u, fmt.Sprintf("并发登记员%d", i), a.DeviceRead, a.DeviceCreate)
		accounts = append(accounts, c.device(u))
	}
	var requests [100]*pb.RegisterDeviceRequest
	for i := range requests {
		requests[i] = c.registerPreview(accounts[i%4], "")
	}
	var workers []<-chan error
	for i, actor := range accounts {
		workers = append(workers, async(func() error {
			for j := i; j < len(requests); j += 4 {
				if _, err := c.invoke(actor, requests[j], nil); err != nil {
					return err
				}
			}
			return nil
		}))
	}
	for _, w := range workers {
		check(t, <-w)
	}
	c.expectCount(101, "SELECT count(DISTINCT device_code) FROM devices WHERE device_code LIKE 'DEV-%'")
	c.expectCount(102, "SELECT count(*) FROM device_events e JOIN audit_logs a ON a.target_id=e.device_id AND a.request_id=e.request_id::text WHERE a.result='SUCCESS'")
	t.Log("100 automatic registrations, four sessions, 100 new IDs/codes and matching history and audit")
}

func TestDeviceCoreC03FirstEnableAgainstEdit(t *testing.T) {
	c := coreSetup(t)
	c.allow(c.u, "编辑甲", a.DeviceRead, a.DeviceUpdate)
	c.allow(c.b, "启用乙", a.DeviceRead, a.DeviceEnable)
	c.orderedWrites(c.member, c.previewEdit(c.member, c.D1, "CHANGED"), c.second, c.enable(c.second, c.coreList(c.D1)...), "VERSION_CONFLICT")
	c.expectCount(1, "SELECT count(*) FROM devices WHERE id=? AND version=2 AND status='PENDING' AND device_code='CHANGED' AND first_enabled_at IS NULL", c.D1)
	c.orderedWrites(c.second, c.enable(c.second, c.coreList(c.D2)...), c.member, c.previewEdit(c.member, c.D2, "CHANGED2"), "VERSION_CONFLICT")
	c.expectCount(1, "SELECT count(*) FROM devices WHERE id=? AND version=2 AND status='ENABLED' AND device_code='YB-001' AND first_enabled_at IS NOT NULL", c.D2)
	c.expectCount(2, "SELECT count(*) FROM device_events")
}

func TestDeviceCoreC04DeletionAgainstMembership(t *testing.T) {
	for _, object := range []string{"group", "device"} {
		for _, first := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s-delete-first-%v", object, first), func(t *testing.T) {
				c := coreSetup(t)
				c.allow(c.u, "删除", a.DeviceRead, a.DeviceDelete, a.GroupRead, a.GroupDelete)
				c.allow(c.b, "入组", a.DeviceRead, a.MembershipManage)
				var remove proto.Message
				if object == "group" {
					x := c.call(c.member, &pb.PreviewGroupDeletionRequest{GroupId: c.C, ExpectedVersion: 1, ExpectedMemberRevision: 1}, "").(*pb.PreviewGroupDeletionResponse)
					remove = &pb.DeleteDeviceGroupRequest{OperationId: uuid.NewString(), PreviewToken: x.Preview.PreviewToken}
				} else {
					remove = c.remove(c.member, c.coreList(c.D4)...)
				}
				add := c.members(c.second, true, c.C, c.coreList(c.D4)...)
				if first {
					c.orderedWrites(c.member, remove, c.second, add, "TARGET_NOT_FOUND")
					c.expectCount(0, "SELECT count(*) FROM device_group_members WHERE device_id=?", c.D4)
				} else {
					c.orderedWrites(c.second, add, c.member, remove, "VERSION_CONFLICT")
					c.expectCount(1, "SELECT count(*) FROM device_group_members m JOIN devices d ON d.id=m.device_id JOIN device_groups g ON g.id=m.group_id WHERE d.deleted_at IS NULL AND g.deleted_at IS NULL AND d.id=? AND g.id=?", c.D4, c.C)
				}
			})
		}
	}
}

func TestDeviceCoreC05MembershipAgainstEditAndDeadline(t *testing.T) {
	c := coreSetup(t)
	c.allow(c.b, "成员办理", a.DeviceRead, a.MembershipManage)
	c.dataGrant(deviceRead(c.A, c.B))
	c.orderedWrites(c.second, c.members(c.second, false, c.A, c.coreList(c.D2)...), c.member, c.previewEdit(c.member, c.D2, "NEW"), "FORBIDDEN")
	c.expectCount(1, "SELECT count(*) FROM devices WHERE id=? AND version=1 AND device_code='YB-001' AND membership_version=2", c.D2)

	operator := c.seed("short-lived", false, d.Enabled, true)
	session := c.device(operator)
	role := c.role("有截止时间的编辑员", a.DeviceRead, a.DeviceUpdate)
	q := grantTo(role, operator.ID, deviceBinding(a.DeviceRead, a.AllDevices), deviceBinding(a.DeviceUpdate, a.AllDevices))
	end := time.Now().UTC().Add(950 * time.Millisecond).Truncate(time.Microsecond)
	q.Draft.ValidUntil = &end
	c.commit(q)
	req := c.previewEdit(session, c.D3, "EXPIRED")
	blocker := c.maintenance.Begin()
	defer blocker.Rollback()
	check(t, blocker.Exec("SELECT id FROM devices WHERE id=? FOR UPDATE", c.D3).Error)
	ch := async(func() error { _, e := c.invoke(session, req, nil); return e })
	waitUntil(t, func() bool { return len(lockWaiters(t)) > 0 })
	t.Logf("waiting PID=%v across authorization cutoff %s", lockWaiters(t), end.UTC())
	time.Sleep(time.Until(end.Add(30 * time.Millisecond)))
	check(t, blocker.Commit().Error)
	expect(t, <-ch, "FORBIDDEN")
	c.expectCount(0, "SELECT count(*) FROM device_events WHERE device_id=?", c.D3)
	c.expectCount(1, "SELECT version FROM devices WHERE id=?", c.D3)
}

func TestDeviceCoreC06FaultRollback(t *testing.T) {
	c := coreSetup(t)
	c.allow(c.u, "受控写入", a.DeviceRead, a.DeviceCreate, a.MembershipManage)
	before := c.count("SELECT revision FROM device_scope_state")
	for _, table := range []string{"device_events", "audit_logs", "device_scope_state"} {
		x := c.registerPreview(c.member, "SAFE")
		clause := ""
		if table == "audit_logs" {
			clause = "WHEN (NEW.result='SUCCESS')"
		}
		restore := c.reject(table, clause)
		c.call(c.member, x, "DEPENDENCY_UNAVAILABLE")
		c.checkBatch(c.member, c.members(c.member, true, c.C, c.coreList(c.D4)...), 0, 1, 0)
		restore()
		c.expectCount(before, "SELECT revision FROM device_scope_state")
		c.expectCount(0, "SELECT count(*) FROM devices WHERE device_code='SAFE'")
		c.expectCount(0, "SELECT count(*) FROM device_events")
		c.expectCount(0, "SELECT count(*) FROM device_group_members WHERE device_id=?", c.D4)
		c.expectCount(1, "SELECT membership_version FROM devices WHERE id=?", c.D4)
		c.expectCount(1, "SELECT member_revision FROM device_groups WHERE id=?", c.C)
		c.expectCount(0, "SELECT count(*) FROM audit_logs WHERE result='SUCCESS' AND operation_id=?", x.OperationId)
		t.Logf("controlled %s failure: no event, relationship, revision, code or successful operation", table)
	}
}

func TestDeviceCoreC07C08ReceiptAndCleanup(t *testing.T) {
	c := coreSetup(t)
	c.allow(c.u, "操作核对", a.DeviceRead, a.DeviceCreate)
	c.allow(c.b, "其他账号", a.DeviceRead, a.DeviceCreate)
	req := c.registerPreview(c.member, "UNKNOWN")
	var schema string
	check(t, c.maintenance.Raw("SELECT current_schema()").Row().Scan(&schema))
	spec := cfg.Copy()
	spec.RuntimeParams["search_path"] = schema
	spec.RuntimeParams["role"] = "stone_app"
	pool := sql.OpenDB(coreReplyConnector{stdlib.GetConnector(*spec)})
	defer pool.Close()
	live := c.service
	c.service = c.makeService(openORM(pool), redisClient)
	c.call(c.member, req, "OUTCOME_UNKNOWN")
	c.service = live
	read := &pb.GetDeviceOperationRequest{OperationId: req.OperationId}
	receipt := c.call(c.member, read, "").(*pb.GetDeviceOperationResponse).Receipt
	if receipt.Outcome != "SUCCESS" || receipt.GetTargetId() == "" {
		t.Fatal("committed receipt not found")
	}
	c.call(c.second, read, "TARGET_NOT_FOUND")
	c.call(c.member, req, "")
	c.call(c.member, &pb.RegisterDeviceRequest{OperationId: req.OperationId, PreviewToken: req.PreviewToken, ConfirmDuplicate: boolRef(true)}, "STATE_CONFLICT")
	c.expectCount(1, "SELECT count(*) FROM audit_logs WHERE operation_id=? AND result='UNKNOWN'", req.OperationId)
	c.expectCount(1, "SELECT count(*) FROM audit_logs WHERE operation_id=? AND result='SUCCESS'", req.OperationId)
	c.expectCount(1, "SELECT count(*) FROM device_events WHERE operation_id=?", req.OperationId)
	t.Logf("commit reply lost: operation=%s request=%s target=%s; receipt checked, one change", receipt.OperationId, receipt.RequestId, receipt.GetTargetId())
	miss := c.registerPreview(c.member, "EXPIRED")
	check(t, redisClient.Del(ctx, "device:preview:"+miss.PreviewToken).Err())
	c.call(c.member, miss, "PREVIEW_STALE")
	c.call(c.member, &pb.GetDeviceOperationRequest{OperationId: miss.OperationId}, "TARGET_NOT_FOUND")
}

func coreUpload(rows ...[]string) *pb.PreviewImportRequest {
	header := []string{"设备编码", "设备名称", "设备类型路径", "型号编码", "设备厂商", "厂商型号", "出厂序列号", "备注"}
	bytes, e := workbook.Export(append([][]string{header}, rows...))
	if e != nil {
		panic(e)
	}
	return &pb.PreviewImportRequest{FileName: "导入.xlsx", ContentBase64: base64.StdEncoding.EncodeToString(bytes)}
}

func TestDeviceCoreB06B08B09B10B11B12(t *testing.T) {
	c := coreSetup(t)
	c.allow(c.u, "导入", a.DeviceRead, a.DeviceImport, a.MembershipManage)
	c.allow(c.b, "另行占号", a.DeviceRead, a.DeviceCreate)
	c.exec("UPDATE devices SET direct_manufacturer='厂商',serial_number='001' WHERE id=?", c.D2)
	initial := c.count("SELECT count(*) FROM devices")
	file := coreUpload([]string{"", "自动", "类型"}, []string{"", "", "", "", "", "", ""}, []string{"I1", "同厂", "类型", "", "厂商", "", "001"},
		[]string{"x", "公式文本", "类型", "", "", "", "", "=A1"}, []string{" X ", "重复编码", "类型"})
	pre := c.call(c.member, file, "").(*pb.PreviewImportResponse).Preview
	if pre.Counts.Ready != 1 || pre.Counts.Duplicate != 1 || pre.Counts.Failed != 2 || pre.Items[1].GetRowNumber() != 4 || pre.Items[1].Input.GetSerialNumber() != "001" {
		t.Fatal("preview")
	}
	c.expectCount(initial, "SELECT count(*) FROM devices")
	c.expectCount(0, "SELECT is_called::int FROM device_code_seq")
	c.expectCount(0, "SELECT count(*) FROM audit_logs WHERE action=? AND result='SUCCESS'", a.DeviceImport)
	req := &pb.ImportDevicesRequest{BatchId: pre.BatchId, OperationId: uuid.NewString(), PreviewToken: &pre.PreviewToken, ConfirmedRowNumbers: []int32{4}}
	result := c.checkBatch(c.member, req, 2, 2, 0)
	c.checkBatch(c.member, req, 2, 2, 0)
	c.expectCount(initial+2, "SELECT count(*) FROM devices WHERE status='PENDING'")
	for _, stage := range []string{"START", "COMPLETE"} {
		c.expectCount(1, "SELECT count(*) FROM audit_logs WHERE batch_id=? AND action=? AND source='MODULE' AND category='SECURITY' AND item_id IS NULL AND result='SUCCESS' AND change_summary->'fields'->>0=?", req.BatchId, a.DeviceImport, stage)
	}
	c.expectCount(2, "SELECT count(*) FROM audit_logs WHERE batch_id=? AND action=? AND source='MODULE' AND category='SECURITY' AND item_id IS NOT NULL AND result='FAILURE'", req.BatchId, a.DeviceImport)
	book := c.call(c.member, &pb.GetImportFailuresRequest{BatchId: req.BatchId}, "").(*pb.GetImportFailuresResponse).Workbook
	bytes, e := base64.StdEncoding.DecodeString(book.ContentBase64)
	check(t, e)
	rows, e := workbook.Read(bytes)
	check(t, e)
	if len(rows) != 2 || rows[0].Cells[7] != "=A1" {
		t.Fatal("failure workbook")
	}
	rows[0].Cells[0] = "FIX1"
	rows[1].Cells[0] = "FIX2"
	retry := c.call(c.member, coreUpload(rows[0].Cells[:], rows[1].Cells[:]), "").(*pb.PreviewImportResponse).Preview
	c.checkBatch(c.member, &pb.ImportDevicesRequest{BatchId: retry.BatchId, OperationId: uuid.NewString(), PreviewToken: &retry.PreviewToken}, 2, 0, 0)
	first, second := result.Items[0].GetDeviceId(), result.Items[1].GetDeviceId()
	move := c.members(c.member, true, c.A, c.coreList(first, second)...)
	c.checkBatch(c.member, c.members(c.member, true, c.B, c.coreList(first)...), 1, 0, 0)
	c.checkBatch(c.member, move, 1, 1, 0)
	c.checkBatch(c.member, c.members(c.member, true, c.A, c.coreTarget(first, 1, 2)), 1, 0, 0)
	c.expectCount(initial+4, "SELECT count(*) FROM devices")
	c.expectCount(4, "SELECT count(*) FROM device_events WHERE event_type='IMPORT'")
	for i, chosen := range [][]int32{{2}, {2, 3}} {
		pair := []string{"", "文件内重复", "仪器", "", "生产商", "", "S" + fmt.Sprint(i)}
		x := c.call(c.member, coreUpload(pair, pair), "").(*pb.PreviewImportResponse).Preview
		if x.Counts.Duplicate != 2 || !slices.Equal(x.Items[0].MatchingRows, []int32{3}) {
			t.Fatal("file duplicate")
		}
		c.checkBatch(c.member, &pb.ImportDevicesRequest{BatchId: x.BatchId, OperationId: uuid.NewString(), PreviewToken: &x.PreviewToken, ConfirmedRowNumbers: chosen}, int32(i+1), 0, int32(1-i))
	}
	c.exec("ALTER SEQUENCE device_code_seq RESTART WITH 500")
	reserved := c.call(c.member, coreUpload([]string{"", "自动", "类型"}, []string{"DEV-00000500", "手填", "类型"}, []string{"LATE", "并发占用", "类型"}), "").(*pb.PreviewImportResponse).Preview
	c.register(c.second, "LATE")
	set := c.checkBatch(c.member, &pb.ImportDevicesRequest{BatchId: reserved.BatchId, OperationId: uuid.NewString(), PreviewToken: &reserved.PreviewToken}, 2, 1, 0)
	if set.Items[0].GetDeviceCode() != "DEV-00000501" || set.Items[1].GetDeviceCode() != "DEV-00000500" {
		t.Fatal("file reservations")
	}
	pool, e := c.runtime.DB()
	check(t, e)
	c.exec("UPDATE device_batches SET confirmed_at=clock_timestamp()-interval '25 hours' WHERE batch_id=?", req.BatchId)
	for range 2 {
		check(t, c.module.Cleanup(ctx, pool))
	}
	c.call(c.member, &pb.GetImportFailuresRequest{BatchId: req.BatchId}, "STATE_CONFLICT")
	c.expectCount(0, "SELECT count(*) FROM device_batch_items WHERE batch_id=? AND payload IS NOT NULL", req.BatchId)
	c.checkBatch(c.member, req, 2, 2, 0)
}

// Preserve pgx's array parameter support when injecting a lost COMMIT
// response, including post-write SELECTs against lists of device UUIDs.
type coreReplyConnector struct{ driver.Connector }
type coreReplyConn struct{ loseReplyConn }

func (c coreReplyConnector) Connect(ctx context.Context) (driver.Conn, error) {
	connection, err := c.Connector.Connect(ctx)
	if err != nil {
		return nil, err
	}
	return coreReplyConn{loseReplyConn{connection}}, nil
}
func (c coreReplyConn) CheckNamedValue(n *driver.NamedValue) error {
	return c.Conn.(driver.NamedValueChecker).CheckNamedValue(n)
}
func (c coreReplyConn) ExecContext(ctx context.Context, sql string, params []driver.NamedValue) (driver.Result, error) {
	return c.Conn.(driver.ExecerContext).ExecContext(ctx, sql, params)
}
func (c coreReplyConn) QueryContext(ctx context.Context, sql string, params []driver.NamedValue) (driver.Rows, error) {
	return c.Conn.(driver.QueryerContext).QueryContext(ctx, sql, params)
}

func TestDeviceCoreU06U07U08Filters(t *testing.T) {
	c := coreSetup(t)
	c.dataGrant(deviceRead(c.A, c.B))
	modelID := uuid.NewString()
	c.exec("INSERT INTO device_models(id,code,name,type_id,manufacturer,vendor_model,status,created_by,updated_by) VALUES(?,'M01','标准型',?,'观测仪器','M01','ENABLED',?,?)", modelID, c.DeviceTypeID, c.a.ID, c.a.ID)
	c.exec("INSERT INTO device_events(device_id,event_type,actor_id,actor_name,source,changes,version,membership_version,operation_id,request_id,client_request_id) VALUES(?,'REGISTER',?,'样本','MANUAL','[]',1,1,gen_random_uuid(),gen_random_uuid(),gen_random_uuid())", c.D2, c.a.ID)
	c.exec("INSERT INTO device_model_first_use SELECT ?,device_id,id,occurred_at,operation_id FROM device_events WHERE device_id=?", modelID, c.D2)
	c.exec("UPDATE devices SET direct_type_id=null,model_id=?,serial_number='0123' WHERE id=?", modelID, c.D2)
	for _, key := range []string{"YB-001", "M01", "观测仪器", "0123", "合成样本 YB-001"} {
		filter := &pb.DeviceFilter{Keyword: &key, GroupIds: []string{c.A, c.B}, TypeIds: []string{c.DeviceTypeID}, ModelIds: []string{modelID}, Manufacturers: []string{"观测仪器"}}
		page := c.call(c.member, &pb.ListDevicesRequest{Filter: filter}, "").(*pb.ListDevicesResponse)
		if page.Total != 1 || page.Items[0].DeviceId != c.D2 || len(page.Items[0].Groups) != 2 {
			t.Fatal("combined filter")
		}
	}
	page := c.call(c.member, &pb.ListDevicesRequest{Filter: &pb.DeviceFilter{GroupIds: []string{c.A, c.B}}}, "").(*pb.ListDevicesResponse)
	if page.Total != 3 {
		t.Fatal("not deduplicated")
	}
	c.call(c.member, &pb.ListDevicesRequest{Filter: &pb.DeviceFilter{GroupIds: []string{c.C}}}, "INVALID_ARGUMENT")
	c.call(c.member, &pb.ListDevicesRequest{Filter: &pb.DeviceFilter{GroupIds: []string{c.A}, Ungrouped: boolRef(true)}}, "INVALID_ARGUMENT")
	c.call(c.member, &pb.GetDeviceRequest{DeviceId: c.D4}, "TARGET_NOT_FOUND")
	c.call(c.member, &pb.GetDeviceRequest{DeviceId: uuid.NewString()}, "TARGET_NOT_FOUND")
	c.call(c.member, &pb.PreviewDeviceUpdateRequest{Target: c.coreTarget(c.D3, 1, 1), Input: editDevice("拒绝", "NEW")}, "FORBIDDEN")
	c.expectCount(1, "SELECT count(*) FROM device_events")
	c.allow(c.b, "完整台账", a.DeviceRead)
	c.exec("INSERT INTO devices(device_code,name,direct_type_id,created_by,updated_by,created_at) SELECT 'PAGE-'||i,'同名',?,?,?,now() FROM generate_series(1,21)i", c.types["分页样本"], c.b.ID, c.b.ID)
	var expected []string
	check(t, c.maintenance.Raw("SELECT id FROM devices WHERE direct_type_id=(SELECT id FROM device_types WHERE name='分页样本') ORDER BY id").Scan(&expected).Error)
	var seen []string
	for n := int32(1); n <= 2; n++ {
		page = c.call(c.second, &pb.ListDevicesRequest{Page: &n, Filter: &pb.DeviceFilter{TypeIds: []string{c.types["分页样本"]}}}, "").(*pb.ListDevicesResponse)
		if page.Total != 21 || len(page.Items) != map[int32]int{1: 20, 2: 1}[n] {
			t.Fatal("wrong page size")
		}
		for _, x := range page.Items {
			seen = append(seen, x.DeviceId)
		}
	}
	if !slices.Equal(expected, seen) {
		t.Fatal("stable sort")
	}
	t.Log("three unique authorized targets, five keyword intersections, hidden group denied; 21 tied rows read in stable UUID order 20+1")
}

func TestDeviceCoreG01G02G03G04G05(t *testing.T) {
	c := coreSetup(t)
	c.allow(c.b, "分组事务", a.GroupRead, a.GroupCreate, a.GroupUpdate, a.GroupDelete, a.DeviceRead, a.MembershipManage)
	role := c.role("单组管理", a.GroupRead, a.GroupDelete)
	c.commit(grantTo(role, c.u.ID, deviceBinding(a.GroupRead, a.SelectedGroups, c.A), deviceBinding(a.GroupDelete, a.SelectedGroups, c.A)))
	limited := c.call(c.member, &pb.GetDeviceGroupRequest{GroupId: c.A}, "").(*pb.GetDeviceGroupResponse)
	if limited.Group.VisibleCount != nil || len(limited.Items) > 0 {
		t.Fatal("hidden total or row")
	}
	c.call(c.member, &pb.PreviewGroupDeletionRequest{GroupId: c.A, ExpectedVersion: 1, ExpectedMemberRevision: 1}, "STATE_CONFLICT")
	c.commit(grantTo(c.role("指定设备查看", a.DeviceRead), c.u.ID, deviceBinding(a.DeviceRead, a.SelectedDevices, c.D2, c.D3, c.D4)))
	limited = c.call(c.member, &pb.GetDeviceGroupRequest{GroupId: c.A}, "").(*pb.GetDeviceGroupResponse)
	if limited.Group.GetVisibleCount() != 1 || limited.Total != 1 || limited.Items[0].DeviceId != c.D2 {
		t.Fatal("incorrect visible count")
	}
	ungrouped := c.call(c.member, &pb.ListDevicesRequest{Filter: &pb.DeviceFilter{Ungrouped: boolRef(true)}}, "").(*pb.ListDevicesResponse)
	if ungrouped.Total != 1 || ungrouped.Items[0].DeviceId != c.D4 {
		t.Fatal("hidden membership treated as ungrouped")
	}
	hidden := c.call(c.member, &pb.GetDeviceRequest{DeviceId: c.D3}, "").(*pb.GetDeviceResponse)
	if len(hidden.Detail.Device.Groups) != 0 {
		t.Fatal("hidden group")
	}
	filters := c.call(c.member, &pb.ListVisibleDeviceGroupsRequest{}, "").(*pb.ListVisibleDeviceGroupsResponse)
	if filters.Total != 1 || filters.Items[0].GroupId != c.A {
		t.Fatal("hidden group filter")
	}
	create := func(name, want string) string {
		r := c.call(c.second, &pb.CreateDeviceGroupRequest{OperationId: uuid.NewString(), Name: name}, want)
		if want != "" {
			return ""
		}
		return r.(*pb.CreateDeviceGroupResponse).Receipt.GetTargetId()
	}
	extra := create("观测一组", "")
	if extra == "" {
		t.Fatal("no group ID")
	}
	create(" 观测一组  ", "STATE_CONFLICT")
	edit := &pb.UpdateDeviceGroupRequest{OperationId: uuid.NewString(), GroupId: c.A, ExpectedVersion: 1, Name: "改名", Description: ptr("更新说明")}
	c.call(c.second, edit, "")
	edit.OperationId = uuid.NewString()
	c.call(c.second, edit, "VERSION_CONFLICT")
	if c.call(c.member, &pb.GetDeviceGroupRequest{GroupId: c.A}, "").(*pb.GetDeviceGroupResponse).Group.Name != "改名" {
		t.Fatal("renamed group lost")
	}
	stale := c.call(c.second, &pb.PreviewGroupDeletionRequest{GroupId: c.C, ExpectedVersion: 1, ExpectedMemberRevision: 1}, "").(*pb.PreviewGroupDeletionResponse)
	c.checkBatch(c.second, c.members(c.second, true, c.C, c.coreList(c.D4)...), 1, 0, 0)
	c.call(c.second, &pb.DeleteDeviceGroupRequest{OperationId: uuid.NewString(), PreviewToken: stale.Preview.PreviewToken}, "VERSION_CONFLICT")
	observer := c.seed("observer", false, d.Enabled, true)
	observerSession := c.device(observer)
	reader := c.role("观察员", a.DeviceRead, a.DeviceExport)
	c.commit(grantTo(reader, observer.ID, deviceRead(c.A, c.B), deviceBinding(a.DeviceExport, a.DevicesByGroup, c.B)))
	c.checkBatch(c.second, c.members(c.second, false, c.B, c.coreList(c.D2, c.D3)...), 2, 0, 0)
	empty := c.call(c.second, &pb.PreviewGroupDeletionRequest{GroupId: c.B, ExpectedVersion: 1, ExpectedMemberRevision: 3}, "").(*pb.PreviewGroupDeletionResponse)
	c.call(c.second, &pb.DeleteDeviceGroupRequest{OperationId: uuid.NewString(), PreviewToken: empty.Preview.PreviewToken}, "")
	replacement := create("实验室", "")
	if c.B == replacement {
		t.Fatal("group UUID reused")
	}
	// A newly created target must be explicitly added to maintenance scope.
	c.commit(grantTo(c.role("新增组维护", a.DeviceRead, a.MembershipManage), c.b.ID, deviceBinding(a.DeviceRead, a.AllDevices), deviceMaintenance(devicePair(replacement, deviceCondition(a.AllDevices)))))
	c.checkBatch(c.second, c.members(c.second, true, replacement, c.coreTarget(c.D4, 1, 2)), 1, 0, 0)
	list := c.call(observerSession, &pb.ListDevicesRequest{}, "").(*pb.ListDevicesResponse)
	if list.Total != 2 {
		t.Fatal("recreated group restored stale authorization")
	}
	for _, r := range list.Items {
		if (r.DeviceId != c.D1 && r.DeviceId != c.D2) || slices.Contains(r.AllowedActions, a.DeviceExport) {
			t.Fatal("invalid restored group")
		}
	}
}

func TestDeviceCoreG09G10G11B03(t *testing.T) {
	c := coreSetup(t)
	maintenance := c.role("按组配对", a.DeviceRead, a.MembershipManage)
	c.commit(grantTo(maintenance, c.u.ID, deviceBinding(a.DeviceRead, a.AllDevices),
		deviceMaintenance(devicePair(c.A, deviceCondition(a.SelectedDevices, c.D1, c.D2, c.D4)), devicePair(c.B, deviceCondition(a.SelectedDevices, c.D3)))))
	c.checkBatch(c.member, c.members(c.member, true, c.A, c.coreList(c.D4, c.D2, c.D3)...), 1, 1, 1)
	c.checkBatch(c.member, c.members(c.member, true, c.B, c.coreList(c.D1)...), 0, 1, 0)
	c.checkBatch(c.member, c.members(c.member, false, c.A, c.coreTarget(c.D4, 1, 2), c.coreTarget(c.D3, 1, 1)), 1, 1, 0)
	c.checkBatch(c.member, c.members(c.member, false, c.A, c.coreTarget(c.D4, 1, 3), c.coreTarget(c.D2, 1, 1), c.coreTarget(c.D3, 1, 1)), 1, 1, 1)
	c.commit(grantTo(maintenance, c.b.ID, deviceRead(c.B), deviceMaintenance(devicePair(c.B, deviceCondition(a.AllDevices)))))
	c.allow(c.b, "额外只读", a.DeviceRead)
	c.checkBatch(c.second, c.members(c.second, false, c.B, c.coreList(c.D3)...), 0, 1, 0)
	c.expectCount(1, "SELECT count(*) FROM device_group_members WHERE device_id=? AND group_id=?", c.D3, c.B)
	c.dataGrant(deviceRead(c.A, c.B))
	c.allow(c.u, "导入后维护", a.DeviceRead, a.DeviceImport, a.MembershipManage)
	importPreview := c.call(c.member, coreUpload([]string{"FILE", "设备", "传感器"}), "").(*pb.PreviewImportResponse)
	op := &pb.ImportDevicesRequest{OperationId: uuid.NewString(), BatchId: importPreview.Preview.BatchId, PreviewToken: &importPreview.Preview.PreviewToken}
	sample := c.checkBatch(c.member, op, 1, 0, 0).Items[0].GetDeviceId()
	for _, targets := range [][]*pb.Target{c.coreList(c.D3), c.coreList(c.D3, sample), c.coreList(sample)} {
		result := c.checkBatch(c.member, c.members(c.member, true, c.A, targets...), 0, int32(len(targets)), 0)
		for _, row := range result.Items {
			if row.GetReasonCode() != "SELF_OPERATION_FORBIDDEN" {
				t.Fatal("self reference protection")
			}
		}
	}
}

func (c *coreDevice) seedDevices(n int) []string {
	c.t.Helper()
	c.exec("INSERT INTO devices(device_code,name,direct_type_id,created_by,updated_by) SELECT 'BATCH-'||i,'样本',?,?,? FROM generate_series(1,?)i", c.types["批次"], c.u.ID, c.u.ID, n)
	var ids []string
	check(c.t, c.maintenance.Raw("SELECT id FROM devices WHERE direct_type_id=(SELECT id FROM device_types WHERE name='批次') ORDER BY id").Scan(&ids).Error)
	return ids
}
func TestDeviceCoreB01B02B04C08(t *testing.T) {
	c := coreSetup(t)
	ids := c.seedDevices(100)
	c.exec("UPDATE devices SET status='RETIRED',retired_at=clock_timestamp(),retired_by=?,retire_reason='待核对',retired_groups='[]',retired_catalog=(SELECT jsonb_build_object('typeId',id,'pathIds',path_ids,'pathNames',path_names,'stamp',tree_stamp,'manufacturer','','updatedAt',path_updated_at) FROM device_type_view WHERE id=?) WHERE id=?", c.u.ID, c.types["批次"], ids[0])
	role := c.role("限定启用", a.DeviceRead, a.DeviceEnable)
	enabled := append([]string{ids[0]}, ids[2:]...)
	c.commit(grantTo(role, c.u.ID, deviceBinding(a.DeviceRead, a.AllDevices), deviceBinding(a.DeviceEnable, a.SelectedDevices, enabled...)))
	c.allow(c.b, "批量核对", a.DeviceRead, a.DeviceUpdate, a.DeviceDisable, a.DeviceDelete, a.DeviceRetire)
	c.call(c.member, &pb.PreviewEnableRequest{}, "INVALID_ARGUMENT")
	c.call(c.member, &pb.PreviewEnableRequest{Items: c.coreList(ids[0], ids[0])}, "INVALID_ARGUMENT")
	c.call(c.member, &pb.PreviewEnableRequest{Items: make([]*pb.Target, 201)}, "INVALID_ARGUMENT")
	req := c.enable(c.member, c.coreList(ids...)...)
	fake := proto.Clone(req).(*pb.EnableDevicesRequest)
	fake.BatchId = uuid.NewString()
	c.call(c.member, fake, "PREVIEW_STALE")
	c.call(c.second, c.previewEdit(c.second, ids[2], "MODIFIED"), "")
	first := c.checkBatch(c.member, req, 17, 3, 0)
	if first.GetContinuation() == "" {
		t.Fatal("first segment")
	}
	c.call(c.second, &pb.GetDeviceOperationRequest{OperationId: req.OperationId}, "TARGET_NOT_FOUND")
	c.checkBatch(c.member, req, 17, 3, 0)
	next := &pb.EnableDevicesRequest{BatchId: req.BatchId, OperationId: req.OperationId, Continuation: first.Continuation}
	second := c.checkBatch(c.member, next, 37, 3, 0)
	repeated := c.checkBatch(c.member, next, 37, 3, 0)
	if second.GetContinuation() != repeated.GetContinuation() {
		t.Fatal("segment replay moved cursor")
	}
	current := second
	for current.GetContinuation() != "" {
		next.Continuation = current.Continuation
		current = c.call(c.member, next, "").(*pb.EnableDevicesResponse).Batch
	}
	if current.Counts.Success != 97 || current.Counts.Failed != 3 || current.Counts.Pending != 0 {
		t.Fatalf("expected 97+3 got %v", current.Counts)
	}
	issues := c.call(c.member, &pb.GetDeviceOperationRequest{OperationId: req.OperationId, Result: ptr("FAILED")}, "").(*pb.GetDeviceOperationResponse).Batch.Items
	if len(issues) != 3 {
		t.Fatal("failure report")
	}
	for i, code := range []string{"INVALID_STATE", "FORBIDDEN", "VERSION_CONFLICT"} {
		if issues[i].Position != int32(i+1) || issues[i].GetReasonCode() != code || issues[i].GetMessage() == "" {
			t.Fatalf("incorrect failure at %d", i)
		}
	}
	c.expectCount(97, "SELECT count(*) FROM devices WHERE status='ENABLED' AND version=2")
	c.expectCount(97, "SELECT count(*) FROM audit_logs WHERE batch_id=? AND result='SUCCESS'", req.BatchId)
	c.expectCount(97, "SELECT count(*) FROM device_events WHERE batch_id=?", req.BatchId)
	t.Logf("100 targets: 97 enabled, 3 explained failures in original order, batch=%s", req.BatchId)
	both := []*pb.Target{c.coreTarget(ids[3], 2, 1), c.coreTarget(ids[1], 1, 1)}
	disable := c.call(c.second, &pb.PreviewDisableRequest{Items: both}, "").(*pb.PreviewDisableResponse).Preview
	c.checkBatch(c.second, &pb.DisableDevicesRequest{BatchId: disable.BatchId, OperationId: uuid.NewString(), PreviewToken: &disable.PreviewToken}, 1, 1, 0)
	retire := c.call(c.second, &pb.PreviewRetireRequest{Items: []*pb.Target{c.coreTarget(ids[3], 3, 1), c.coreTarget(ids[4], 2, 1)}, Reason: "正常退役"}, "").(*pb.PreviewRetireResponse).Preview
	c.checkBatch(c.second, &pb.RetireDevicesRequest{BatchId: retire.BatchId, OperationId: uuid.NewString(), PreviewToken: &retire.PreviewToken}, 1, 1, 0)
	c.checkBatch(c.second, c.remove(c.second, c.coreTarget(ids[3], 4, 1), c.coreTarget(ids[1], 1, 1)), 1, 1, 0)
}

func TestDeviceCoreB05C05RevokeBeforeNextSegment(t *testing.T) {
	c := coreSetup(t)
	ids := c.seedDevices(25)
	c.allow(c.u, "保留台账", a.DeviceRead)
	grant := c.allow(c.u, "批次启用", a.DeviceRead, a.DeviceEnable)
	req := c.enable(c.member, c.coreList(ids...)...)
	first := c.checkBatch(c.member, req, 20, 0, 0)
	q := c.confirm(in.Request{Operation: "RevokeGrant", ID: grant.ID, ExpectedVersion: 1})
	// Hold identity's authorization lock in the owner transaction, queue the
	// real revoke ahead of the next segment and observe both blocked connections.
	blocker := c.maintenance.Begin()
	defer blocker.Rollback()
	check(t, blocker.Exec("SELECT id FROM authorization_state WHERE id=1 FOR UPDATE").Error)
	revoked := async(c.writeRequest(next(c.admin), q))
	waitUntil(t, func() bool { return len(lockWaiters(t)) == 1 })
	next := &pb.EnableDevicesRequest{OperationId: req.OperationId, BatchId: req.BatchId, Continuation: first.Continuation}
	segment := async(func() error { _, e := c.invoke(c.member, next, nil); return e })
	waitUntil(t, func() bool { return len(lockWaiters(t)) == 2 })
	t.Logf("authorization waiters in order %v", lockWaiters(t))
	check(t, blocker.Commit().Error)
	check(t, <-revoked)
	expect(t, <-segment, "FORBIDDEN")
	result := c.call(c.member, &pb.GetDeviceOperationRequest{OperationId: req.OperationId}, "").(*pb.GetDeviceOperationResponse).Batch
	if result.Status != "STOPPED" || result.Counts.Pending != 5 || result.Counts.Success != 20 || result.Continuation != nil {
		t.Fatal("stopped result")
	}
	c.expectCount(20, "SELECT count(*) FROM devices WHERE status='ENABLED'")
	c.expectCount(20, "SELECT count(*) FROM device_events WHERE batch_id=?", req.BatchId)
}

func TestDeviceCoreU15ByIDDeletionDoesNotInvalidateOtherItems(t *testing.T) {
	c := coreSetup(t)
	ids := c.seedDevices(3)
	role := c.role("指定删除", a.DeviceRead, a.DeviceDelete)
	c.commit(grantTo(role, c.u.ID, deviceBinding(a.DeviceRead, a.AllDevices), deviceBinding(a.DeviceDelete, a.SelectedDevices, ids...)))
	batch := c.remove(c.member, c.coreList(ids...)...)
	c.checkBatch(c.member, batch, 3, 0, 0)
	c.expectCount(3, "SELECT count(*) FROM devices WHERE deleted_at IS NOT NULL")
	c.allow(c.b, "新建注册", a.DeviceRead, a.DeviceCreate)
	replacement := c.register(c.second, "BATCH-1")
	if slices.Contains(ids, replacement.DeviceId) {
		t.Fatal("same physical identity reused")
	}
	c.call(c.member, &pb.PreviewDeleteRequest{Items: c.coreList(replacement.DeviceId)}, "FORBIDDEN")
}

func TestDeviceCoreU18FullTransitionMatrix(t *testing.T) {
	c := coreSetup(t)
	c.allow(c.u, "状态矩阵", a.DeviceRead, a.DeviceEnable, a.DeviceDisable, a.DeviceRetire, a.DeviceDelete, a.DeviceUpdate)
	// Expectations are independent of the domain transition implementation.
	matrix := []struct {
		from    string
		targets [4]string
	}{
		{"PENDING", [4]string{"ENABLED", "", "RETIRED", "DELETED"}},
		{"ENABLED", [4]string{"", "DISABLED", "", ""}},
		{"DISABLED", [4]string{"ENABLED", "", "RETIRED", ""}},
		{"RETIRED", [4]string{}},
	}
	for _, test := range matrix {
		for i, name := range []string{"ENABLE", "DISABLE", "RETIRE", "DELETE"} {
			id := uuid.NewString()
			c.exec(`INSERT INTO devices(id,device_code,name,direct_type_id,status,first_enabled_at,retired_at,retired_by,
     retire_reason,retired_groups,created_by,updated_by,retired_catalog)
     VALUES(?,?,'状态样本',?,?,CASE WHEN ? THEN now() END,CASE WHEN ? THEN now() END,
     CASE WHEN ? THEN ?::uuid END,CASE WHEN ? THEN '已退役' END,CASE WHEN ? THEN '[]'::jsonb END,?,?,CASE WHEN ? THEN (SELECT jsonb_build_object('typeId',id,'pathIds',path_ids,'pathNames',path_names,'stamp',tree_stamp,'manufacturer','','updatedAt',path_updated_at) FROM device_type_view WHERE id=?) END)`,
				id, test.from+"-"+name, c.types["传感器"], test.from, test.from == "ENABLED" || test.from == "DISABLED", test.from == "RETIRED", test.from == "RETIRED", c.u.ID,
				test.from == "RETIRED", test.from == "RETIRED", c.u.ID, c.u.ID, test.from == "RETIRED", c.types["传感器"])
			var preview proto.Message
			switch i {
			case 0:
				preview = &pb.PreviewEnableRequest{Items: c.coreList(id)}
			case 1:
				preview = &pb.PreviewDisableRequest{Items: c.coreList(id)}
			case 2:
				preview = &pb.PreviewRetireRequest{Items: c.coreList(id), Reason: "核对退役"}
			case 3:
				preview = &pb.PreviewDeleteRequest{Items: c.coreList(id)}
			}
			x := c.call(c.member, preview, "").(interface{ GetPreview() *pb.BatchPreview }).GetPreview()
			var confirm proto.Message
			op := uuid.NewString()
			switch i {
			case 0:
				confirm = &pb.EnableDevicesRequest{OperationId: op, BatchId: x.BatchId, PreviewToken: &x.PreviewToken}
			case 1:
				confirm = &pb.DisableDevicesRequest{OperationId: op, BatchId: x.BatchId, PreviewToken: &x.PreviewToken}
			case 2:
				confirm = &pb.RetireDevicesRequest{OperationId: op, BatchId: x.BatchId, PreviewToken: &x.PreviewToken}
			case 3:
				confirm = &pb.DeleteDevicesRequest{OperationId: op, BatchId: x.BatchId, PreviewToken: &x.PreviewToken}
			}
			want := test.targets[i]
			var success int32
			if want != "" {
				success = 1
			} else {
				want = test.from
			}
			if x.Counts.Ready != success || x.Counts.Failed != 1-success {
				t.Fatal("matrix preview mismatch")
			}
			c.checkBatch(c.member, confirm, success, 1-success, 0)
			c.expectCount(1, "SELECT count(*) FROM devices WHERE id=? AND version=? AND CASE WHEN deleted_at IS NULL THEN status ELSE 'DELETED' END=?", id, 1+success, want)
			t.Logf("U18 %s %s -> %s, changed=%d", test.from, name, want, success)
		}
	}
}

func TestDeviceCoreV07LeastPrivilege(t *testing.T) {
	c := coreSetup(t)
	c.allow(c.u, "历史登记", a.DeviceRead, a.DeviceCreate, a.DeviceUpdate, a.MembershipManage)
	initial := c.count("SELECT revision FROM device_scope_state")
	x := c.register(c.member, "HISTORY")
	c.expectCount(initial+1, "SELECT revision FROM device_scope_state")
	c.call(c.member, c.previewEdit(c.member, x.DeviceId, "EDITED"), "")
	c.checkBatch(c.member, c.members(c.member, true, c.C, c.coreTarget(x.DeviceId, 2, 1)), 1, 0, 0)
	c.expectCount(initial+2, "SELECT revision FROM device_scope_state")
	for _, query := range []string{
		"UPDATE device_scope_state SET revision=1",
		"UPDATE device_events SET reason='改写'",
		"DELETE FROM device_events",
		"TRUNCATE device_events",
		"UPDATE permissions SET name='跳过安装'",
		"UPDATE devices SET name='缺少审计',version=version+1 WHERE device_code='EDITED'",
		"DELETE FROM device_group_members WHERE group_id='" + c.C + "'",
		"UPDATE device_groups SET name='未记录',version=version+1 WHERE id='" + c.C + "'",
	} {
		if e := c.runtime.Exec(query).Error; e == nil {
			t.Fatal("runtime connection unexpectedly changed protected data")
		}
	}
	c.expectCount(initial+2, "SELECT revision FROM device_scope_state")
	c.expectCount(3, "SELECT count(*) FROM device_events WHERE device_id=?", x.DeviceId)
	c.expectCount(1, "SELECT count(*) FROM devices WHERE id=? AND name='已修改' AND version=2", x.DeviceId)
	c.expectCount(1, "SELECT count(*) FROM device_group_members WHERE device_id=? AND group_id=?", x.DeviceId, c.C)
	c.expectCount(3, `SELECT count(*) FROM device_events e JOIN audit_logs a ON e.request_id::text=a.request_id
 AND e.operation_id=a.operation_id AND e.item_id IS NOT DISTINCT FROM a.item_id AND e.client_request_id=a.client_request_id
 AND e.batch_id IS NOT DISTINCT FROM a.batch_id AND e.actor_id=a.actor_id AND e.device_id=a.target_id
 WHERE e.device_id=? AND a.result='SUCCESS' AND a.source='MODULE'`, x.DeviceId)
	t.Log("V07 runtime role denied event modification, catalog mutation revision rollback and three direct changes without audit; 3 events matched 3 successful audits")
}

func coreRepack(t *testing.T, src string, modify func(string, string) string, extra string) []byte {
	t.Helper()
	raw, e := base64.StdEncoding.DecodeString(src)
	check(t, e)
	reader, e := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	check(t, e)
	var buffer bytes.Buffer
	dest := zip.NewWriter(&buffer)
	for _, f := range reader.File {
		r, e := f.Open()
		check(t, e)
		data, e := io.ReadAll(r)
		check(t, e)
		check(t, r.Close())
		w, e := dest.Create(f.Name)
		check(t, e)
		_, e = io.WriteString(w, modify(f.Name, string(data)))
		check(t, e)
	}
	if extra != "" {
		_, e := dest.Create(extra)
		check(t, e)
	}
	check(t, dest.Close())
	return buffer.Bytes()
}
func TestDeviceCoreB07WorkbookRejections(t *testing.T) {
	c := coreSetup(t)
	c.allow(c.u, "导入预检", a.DeviceRead, a.DeviceImport)
	req := coreUpload([]string{"F1", "公式", "类型"}, []string{"F2", "数字", "类型"}, []string{"F3", strings.Repeat("字", 101), "类型"}, []string{"F4", "正常", "类型"})
	source := req.ContentBase64
	change := func(name, from, to string) []byte {
		return coreRepack(t, source, func(path, body string) string {
			if path == name {
				return strings.Replace(body, from, to, 1)
			}
			return body
		}, "")
	}
	same := func(_ string, body string) string { return body }
	encrypted := coreRepack(t, source, same, "")
	for i := 0; i < len(encrypted)-10; i++ {
		if bytes.Equal(encrypted[i:i+4], []byte{'P', 'K', 1, 2}) {
			encrypted[i+8] |= 1
		}
	}
	sheet := "xl/worksheets/sheet1.xml"
	overRows := make([][]string, 1001)
	for i := range overRows {
		overRows[i] = []string{"", "样本", "设备"}
	}
	c.call(c.member, coreUpload(overRows...), "INVALID_ARGUMENT")
	empty, e := workbook.Template()
	check(t, e)
	for label, raw := range map[string][]byte{
		"empty": empty, "damaged": []byte("damaged"), "encrypted": encrypted,
		"macro":          coreRepack(t, source, same, "xl/vbaProject.bin"),
		"link":           change("_rels/.rels", "Target=", "TargetMode=\"External\" Target="),
		"extra-sheet":    coreRepack(t, source, same, "xl/worksheets/sheet2.xml"),
		"hidden":         change(sheet, `<row r="2"`, `<row hidden="1" r="2"`),
		"merged":         change(sheet, `</worksheet>`, `<mergeCells><mergeCell ref="A2:B2"/></mergeCells></worksheet>`),
		"wrong-column":   change(sheet, "设备类型", "错误列"),
		"row-overflow":   change(sheet, `<row r="2"`, `<row r="10002"`),
		"expanded-limit": change(sheet, "公式", strings.Repeat("x", 16<<20)),
	} {
		req.ContentBase64 = base64.StdEncoding.EncodeToString(raw)
		c.call(c.member, req, "INVALID_ARGUMENT")
		t.Logf("B07 rejected workbook %s with zero writes", label)
	}
	req.ContentBase64 = base64.StdEncoding.EncodeToString(make([]byte, 2<<20+1))
	c.call(c.member, req, "PAYLOAD_TOO_LARGE")
	c.expectCount(4, "SELECT count(*) FROM devices")
	mixed := coreRepack(t, source, func(path, body string) string {
		if path != sheet {
			return body
		}
		body = strings.Replace(body, `<c r="B2" s="1" t="inlineStr"><is><t xml:space="preserve">公式</t></is></c>`, `<c r="B2"><f>1+2</f><v>3</v></c>`, 1)
		return strings.Replace(body, `<c r="B3" s="1" t="inlineStr"><is><t xml:space="preserve">数字</t></is></c>`, `<c r="B3" t="n"><v>42</v></c>`, 1)
	}, "")
	req.ContentBase64 = base64.StdEncoding.EncodeToString(mixed)
	x := c.call(c.member, req, "").(*pb.PreviewImportResponse).Preview
	if x.Counts.Failed != 3 || x.Counts.Ready != 1 {
		t.Fatal("row failures did not remain isolated")
	}
	for i := range 3 {
		if x.Items[i].GetRowNumber() != int32(i+2) || x.Items[i].GetField() != "name" {
			t.Fatal("row or column lost")
		}
	}
	c.checkBatch(c.member, &pb.ImportDevicesRequest{OperationId: uuid.NewString(), BatchId: x.BatchId, PreviewToken: &x.PreviewToken}, 1, 3, 0)
}

func TestDeviceCoreB09ExternalMatchAfterPreview(t *testing.T) {
	c := coreSetup(t)
	c.allow(c.u, "预检重复", a.DeviceRead, a.DeviceImport)
	c.allow(c.b, "外部登记", a.DeviceRead, a.DeviceCreate)
	row := []string{"", "样本", "类型", "", "厂商", "", "00001"}
	p := c.call(c.member, coreUpload(row, row, []string{"", "正常", "类型"}), "").(*pb.PreviewImportResponse).Preview
	reg := c.call(c.second, &pb.PreviewRegistrationRequest{Input: &pb.DeviceInput{Name: "其它", Profile: c.direct("类型", "厂商"), SerialNumber: ptr("00001")}}, "").(*pb.PreviewRegistrationResponse).Preview
	c.call(c.second, &pb.RegisterDeviceRequest{OperationId: uuid.NewString(), PreviewToken: reg.PreviewToken}, "")
	b := c.checkBatch(c.member, &pb.ImportDevicesRequest{OperationId: uuid.NewString(), BatchId: p.BatchId, PreviewToken: &p.PreviewToken, ConfirmedRowNumbers: []int32{2, 3}}, 1, 2, 0)
	if b.Items[0].GetReasonCode() != "PREVIEW_STALE" || b.Items[1].GetReasonCode() != "PREVIEW_STALE" {
		t.Fatal("duplicate changed without reconfirmation")
	}
	c.expectCount(1, "SELECT count(*) FROM devices WHERE direct_manufacturer='厂商' AND serial_number='00001'")
}

func TestDeviceCoreU05U09U10HistoryAndHiddenDuplicates(t *testing.T) {
	c := coreSetup(t)
	role := c.role("登记本人设备", a.DeviceRead, a.DeviceCreate, a.DeviceUpdate)
	c.commit(grantTo(role, c.u.ID, deviceBinding(a.DeviceRead, a.CreatedDevices), deviceBinding(a.DeviceCreate, a.CreatedDevices), deviceBinding(a.DeviceUpdate, a.CreatedDevices)))
	c.exec("UPDATE devices SET direct_manufacturer='X',serial_number='00001' WHERE id=?", c.D2)
	input := &pb.DeviceInput{DeviceCode: ptr("NEW"), Name: "新设备", Profile: c.direct("测温", "x"), SerialNumber: ptr("00001")}
	pre := c.call(c.member, &pb.PreviewRegistrationRequest{Input: input}, "").(*pb.PreviewRegistrationResponse).Preview
	if !pre.Duplicate || len(pre.Matches) > 0 || len(pre.Warnings) != 1 {
		t.Fatal("hidden match must only produce a warning")
	}
	item := c.call(c.member, &pb.RegisterDeviceRequest{OperationId: uuid.NewString(), PreviewToken: pre.PreviewToken, ConfirmDuplicate: boolRef(true)}, "").(*pb.RegisterDeviceResponse).Device
	if item.ModelSummary != nil || item.EffectiveType.Name != "测温" {
		t.Fatal("missing direct profile")
	}
	patch := editDevice("改名", "AFTER")
	patch.Remark = ptr("<p>纯文本</p>")
	patch.DirectTypeId = ptr(c.DeviceTypeID)
	patch.ChangedFields = append(patch.ChangedFields, pb.DeviceField_DEVICE_FIELD_REMARK, pb.DeviceField_DEVICE_FIELD_DIRECT_TYPE_ID)
	update := c.call(c.member, &pb.PreviewDeviceUpdateRequest{Target: c.coreTarget(item.DeviceId, 1, 1), Input: patch}, "").(*pb.PreviewDeviceUpdateResponse).Preview
	if update.Duplicate || len(update.Changes) != 4 {
		t.Fatal("unchanged manufacturer and serial triggered duplicate check")
	}
	edited := c.call(c.member, &pb.UpdateDeviceRequest{OperationId: uuid.NewString(), PreviewToken: update.PreviewToken}, "").(*pb.UpdateDeviceResponse)
	if edited.Device.DeviceId != item.DeviceId || edited.Device.ModelSummary != nil || edited.Device.Version != 2 || edited.Device.DeviceCode != "AFTER" {
		t.Fatal("full input edit")
	}
	c.call(c.member, &pb.PreviewDeviceUpdateRequest{Target: c.coreTarget(item.DeviceId, 2, 1), Input: patch}, "INVALID_ARGUMENT")
	c.expectCount(2, "SELECT count(*) FROM device_events WHERE device_id=?", item.DeviceId)
	c.register(c.member, "NEW")
	grant := c.allow(c.u, "历史可读", a.DeviceRead, a.DeviceHistory)
	c.allow(c.b, "变更追踪", a.DeviceRead, a.DeviceEnable, a.DeviceDisable, a.MembershipManage, a.GroupRead, a.GroupUpdate, a.GroupDelete)
	group := c.call(c.second, &pb.GetDeviceGroupRequest{GroupId: c.C}, "").(*pb.GetDeviceGroupResponse).Group
	if !slices.Contains(group.AllowedActions, a.MembershipManage) {
		t.Fatal("membership action absent on authorized group")
	}
	c.checkBatch(c.second, c.members(c.second, true, c.C, c.coreTarget(item.DeviceId, 2, 1)), 1, 0, 0)
	c.checkBatch(c.second, c.enable(c.second, c.coreTarget(item.DeviceId, 2, 2)), 1, 0, 0)
	dis := c.call(c.second, &pb.PreviewDisableRequest{Items: []*pb.Target{c.coreTarget(item.DeviceId, 3, 2)}, Reason: ptr("现场核对")}, "").(*pb.PreviewDisableResponse).Preview
	c.checkBatch(c.second, &pb.DisableDevicesRequest{BatchId: dis.BatchId, OperationId: uuid.NewString(), PreviewToken: &dis.PreviewToken}, 1, 0, 0)
	c.call(c.second, &pb.UpdateDeviceGroupRequest{OperationId: uuid.NewString(), GroupId: c.C, ExpectedVersion: 1, Name: "新组名"}, "")
	history := &pb.ListDeviceHistoryRequest{DeviceId: item.DeviceId}
	events := c.call(c.member, history, "").(*pb.ListDeviceHistoryResponse)
	if events.Total != 5 || len(events.Items) != 5 || events.Items[0].Reason != "现场核对" || events.Items[2].Group != nil || len(events.Items[3].Changes) != 4 {
		t.Fatal("history projection or difference lost")
	}
	for i, kind := range []string{"DISABLE", "FIRST_ENABLE", "JOIN", "UPDATE", "REGISTER"} {
		e := events.Items[i]
		if e.EventType != kind || e.RequestId == "" || e.Actor.Id == "" || e.OperationId == "" {
			t.Fatalf("missing event metadata for %s", kind)
		}
	}
	history.EventType = ptr("JOIN")
	history.From = events.Items[2].OccurredAt
	history.Until = events.Items[1].OccurredAt
	groupRead := c.allow(c.u, "现存组名", a.GroupRead)
	joins := c.call(c.member, history, "").(*pb.ListDeviceHistoryResponse)
	if joins.Total != 1 || joins.Items[0].GetGroup().GetName() != group.Name {
		t.Fatal("history did not preserve old group name")
	}
	check(t, c.revokeAs(next(c.admin), groupRead.ID))
	if c.call(c.member, history, "").(*pb.ListDeviceHistoryResponse).Items[0].Group != nil {
		t.Fatal("hidden history group after revocation")
	}
	c.allow(c.u, "恢复组名", a.GroupRead)
	c.checkBatch(c.second, c.members(c.second, false, c.C, c.coreTarget(item.DeviceId, 4, 2)), 1, 0, 0)
	empty := c.call(c.second, &pb.PreviewGroupDeletionRequest{GroupId: c.C, ExpectedVersion: 2, ExpectedMemberRevision: 3}, "").(*pb.PreviewGroupDeletionResponse)
	c.call(c.second, &pb.DeleteDeviceGroupRequest{OperationId: uuid.NewString(), PreviewToken: empty.Preview.PreviewToken}, "")
	if c.call(c.member, history, "").(*pb.ListDeviceHistoryResponse).Items[0].Group != nil {
		t.Fatal("deleted group name surfaced through G1")
	}
	check(t, c.revokeAs(next(c.admin), grant.ID))
	c.call(c.member, history, "FORBIDDEN")
	detail := c.call(c.member, &pb.GetDeviceRequest{DeviceId: item.DeviceId}, "").(*pb.GetDeviceResponse).Detail
	if detail.Remark != "<p>纯文本</p>" || slices.Contains(detail.Device.AllowedActions, a.DeviceHistory) {
		t.Fatal("history projection or remark")
	}
}

func TestDeviceCoreB03B04MembershipChangedAfterSkip(t *testing.T) {
	c := coreSetup(t)
	c.allow(c.u, "成员核对", a.DeviceRead, a.MembershipManage, a.DeviceEnable)
	skip := c.members(c.member, true, c.B, c.coreList(c.D2)...)
	c.checkBatch(c.member, c.members(c.member, false, c.B, c.coreList(c.D2)...), 1, 0, 0)
	result := c.checkBatch(c.member, skip, 0, 1, 0)
	if result.Items[0].GetReasonCode() != "VERSION_CONFLICT" {
		t.Fatal("skip remained valid after change")
	}
	c.expectCount(0, "SELECT count(*) FROM device_group_members WHERE group_id=? AND device_id=?", c.B, c.D2)
	c.expectCount(1, "SELECT count(*) FROM device_events WHERE device_id=?", c.D2)
	req := c.enable(c.member, c.coreList(c.D3)...)
	req.Continuation = ptr("")
	c.call(c.member, req, "INVALID_ARGUMENT")
	req.Continuation = ptr(uuid.NewString())
	c.call(c.member, req, "INVALID_ARGUMENT")
	req.Continuation = nil
	c.call(c.member, &pb.ChangeMembershipRequest{BatchId: req.BatchId, OperationId: req.OperationId, PreviewToken: req.PreviewToken}, "PREVIEW_STALE")
	c.checkBatch(c.member, req, 1, 0, 0)
}

func TestDeviceCoreC08ResumptionBoundToOriginalSession(t *testing.T) {
	c := coreSetup(t)
	c.allow(c.u, "会话续办", a.DeviceRead, a.DeviceEnable)
	ids := c.seedDevices(21)
	req := c.enable(c.member, c.coreList(ids...)...)
	secondSession := c.device(c.u)
	c.call(secondSession, req, "PREVIEW_STALE")
	c.expectCount(0, "SELECT count(*) FROM device_batches")
	first := c.checkBatch(c.member, req, 20, 0, 0)
	next := &pb.EnableDevicesRequest{BatchId: req.BatchId, OperationId: req.OperationId, Continuation: first.Continuation}
	operation := &pb.GetDeviceOperationRequest{OperationId: req.OperationId}
	c.call(secondSession, next, "TARGET_NOT_FOUND")
	other := c.call(secondSession, operation, "").(*pb.GetDeviceOperationResponse).Batch
	if other.Status != "STOPPED" || other.Continuation != nil || other.Counts.Pending != 1 {
		t.Fatal("new session took over a pending batch")
	}
	pool, err := c.runtime.DB()
	check(t, err)
	for range 2 {
		check(t, c.module.Cleanup(ctx, pool))
	}
	original := c.call(c.member, operation, "").(*pb.GetDeviceOperationResponse).Batch
	if original.GetContinuation() != first.GetContinuation() || original.Counts.Success != 20 {
		t.Fatal("cleanup changed an active batch")
	}
	c.exec("UPDATE device_batches SET expires_at=clock_timestamp()-interval '1 minute' WHERE batch_id=?", first.BatchId)
	c.call(c.member, next, "STATE_CONFLICT")
	expired := c.call(c.member, operation, "").(*pb.GetDeviceOperationResponse).Batch
	if expired.Status != "STOPPED" || expired.Continuation != nil || expired.Counts.Pending != 1 {
		t.Fatal("expired batch continued")
	}
	c.expectCount(20, "SELECT count(*) FROM device_events WHERE batch_id=?", first.BatchId)
}

// At the commit boundary for the first item the database rolls back, but the
// caller only receives a transport error. The application therefore cannot
// conclude the item failed or redispatch it. The claim transaction is intact.
type coreUncertainConnector struct {
	driver.Connector
	writes atomic.Int32
}
type coreUncertainConn struct {
	coreReplyConn
	writes *atomic.Int32
}
type coreUncertainTx struct{ driver.Tx }

func (c *coreUncertainConnector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := c.Connector.Connect(ctx)
	if err != nil {
		return nil, err
	}
	return &coreUncertainConn{coreReplyConn{loseReplyConn{conn}}, &c.writes}, nil
}
func (c *coreUncertainConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	tx, err := c.Conn.(driver.ConnBeginTx).BeginTx(ctx, opts)
	if err != nil || opts.ReadOnly || c.writes.Add(1) != 2 {
		return tx, err
	}
	return coreUncertainTx{tx}, nil
}
func (tx coreUncertainTx) Commit() error {
	if err := tx.Rollback(); err != nil {
		return err
	}
	return io.ErrUnexpectedEOF
}

func TestDeviceCoreC07KnownRollbackAndUnknownItem(t *testing.T) {
	c := coreSetup(t)
	c.allow(c.u, "明确和不明提交结果", a.DeviceRead, a.DeviceCreate, a.DeviceEnable)
	// The server explicitly rejects COMMIT, proving that the operation failed.
	c.exec("CREATE FUNCTION core_reject_commit() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'controlled failure'; END $$")
	c.exec("CREATE CONSTRAINT TRIGGER core_reject AFTER INSERT ON device_events DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION core_reject_commit()")
	rejected := c.registerPreview(c.member, "REJECT")
	c.call(c.member, rejected, "DEPENDENCY_UNAVAILABLE")
	c.expectCount(0, "SELECT count(*) FROM devices WHERE device_code='REJECT'")
	c.expectCount(0, "SELECT count(*) FROM device_operations WHERE operation_id=?", rejected.OperationId)
	c.expectCount(0, "SELECT count(*) FROM device_events WHERE operation_id=?", rejected.OperationId)
	c.expectCount(1, "SELECT count(*) FROM audit_logs WHERE operation_id=? AND result='FAILURE'", rejected.OperationId)
	c.exec("DROP TRIGGER core_reject ON device_events")
	c.register(c.member, "REJECT")
	// COMMIT now has an uncertain outcome and no committed result to recover.
	req := c.enable(c.member, c.coreList(c.D1, c.D2)...)
	var schema string
	check(t, c.maintenance.Raw("SELECT current_schema()").Row().Scan(&schema))
	spec := cfg.Copy()
	spec.RuntimeParams["search_path"] = schema
	spec.RuntimeParams["role"] = "stone_app"
	pool := sql.OpenDB(&coreUncertainConnector{Connector: stdlib.GetConnector(*spec)})
	defer pool.Close()
	live := c.service
	c.service = c.makeService(openORM(pool), redisClient)
	batch := c.checkBatch(c.member, req, 0, 0, 0)
	c.service = live
	if batch.Counts.Unknown != 1 || batch.Counts.Pending != 1 || batch.Status != "STOPPED" || batch.Continuation != nil || batch.Items[0].GetReasonCode() != "OUTCOME_UNKNOWN" {
		t.Fatalf("unknown incorrectly classified %+v", batch)
	}
	// A repeat with the same operation must not replay either item.
	repeated := c.checkBatch(c.member, req, 0, 0, 0)
	if repeated.Counts.Unknown != 1 || repeated.Counts.Pending != 1 || repeated.Continuation != nil {
		t.Fatal("uncertain operation replayed")
	}
	c.expectCount(1, "SELECT count(*) FROM audit_logs WHERE batch_id=? AND item_id=? AND result='UNKNOWN'", req.BatchId, batch.Items[0].ItemId)
	c.expectCount(2, "SELECT count(*) FROM devices WHERE id IN (?,?) AND status='PENDING' AND version=1", c.D1, c.D2)
	t.Logf("C07 known rejection operation=%s unknown operation=%s batch=%s item=%s", rejected.OperationId, req.OperationId, req.BatchId, batch.Items[0].ItemId)
}

func TestDeviceCoreU01U15U16U17PhysicalAndMembership(t *testing.T) {
	c := coreSetup(t)
	c.allow(c.u, "实物登记", a.DeviceRead, a.DeviceCreate, a.DeviceDelete)
	c.allow(c.b, "实物维护", a.DeviceRead, a.GroupRead, a.DeviceRetire, a.MembershipManage)
	for i := range 33 {
		kind := "不联网传感器"
		if i == 0 {
			kind = "采集器"
		}
		req := &pb.PreviewRegistrationRequest{Input: &pb.DeviceInput{Name: fmt.Sprintf("现场设备%d", i), Profile: c.direct(kind, "")}}
		pre := c.call(c.member, req, "").(*pb.PreviewRegistrationResponse).Preview
		dev := c.call(c.member, &pb.RegisterDeviceRequest{OperationId: uuid.NewString(), PreviewToken: pre.PreviewToken}, "").(*pb.RegisterDeviceResponse).Device
		if dev.Version != 1 || dev.Status != pb.DeviceStatus_DEVICE_STATUS_PENDING {
			t.Fatal("registration")
		}
	}
	c.expectCount(32, "SELECT count(DISTINCT id) FROM devices WHERE created_by=? AND direct_type_id=(SELECT id FROM device_types WHERE name='不联网传感器')", c.u.ID)
	c.expectCount(1, "SELECT count(DISTINCT id) FROM devices WHERE created_by=? AND direct_type_id=(SELECT id FROM device_types WHERE name='采集器')", c.u.ID)
	t.Log("U01 one collector and 32 offline sensors")
	c.checkBatch(c.second, c.members(c.second, false, c.A, c.coreList(c.D2)...), 1, 0, 0)
	hidden := c.call(c.member, &pb.GetDeviceRequest{DeviceId: c.D2}, "").(*pb.GetDeviceResponse).Detail
	if len(hidden.Device.Groups) > 0 {
		t.Fatal("hidden association")
	}
	if c.checkBatch(c.member, c.remove(c.member, c.coreTarget(c.D2, 1, 2)), 0, 1, 0).Items[0].GetReasonCode() != "DEVICE_IN_USE" {
		t.Fatal("U16")
	}
	c.checkBatch(c.second, c.members(c.second, false, c.B, c.coreTarget(c.D2, 1, 2)), 1, 0, 0)
	c.checkBatch(c.member, c.remove(c.member, c.coreTarget(c.D2, 1, 3)), 1, 0, 0)
	c.call(c.member, &pb.GetDeviceRequest{DeviceId: c.D2}, "TARGET_NOT_FOUND")
	options := c.call(c.second, &pb.ListMembershipOptionsRequest{GroupId: &c.B, Joining: true, Keyword: ptr("YB-001")}, "").(*pb.ListMembershipOptionsResponse)
	if options.Total != 0 {
		t.Fatal("deleted item remained in candidate list")
	}
	t.Log("U15/U16 one hidden membership blocked deletion, complete removal permitted deletion, no candidate remained")
	c.checkBatch(c.second, c.members(c.second, true, c.B, c.coreList(c.D1)...), 1, 0, 0)
	x := c.call(c.second, &pb.PreviewRetireRequest{Reason: "复核", Items: []*pb.Target{c.coreTarget(c.D1, 1, 2)}}, "").(*pb.PreviewRetireResponse).Preview
	c.checkBatch(c.second, &pb.RetireDevicesRequest{OperationId: uuid.NewString(), BatchId: x.BatchId, PreviewToken: &x.PreviewToken}, 1, 0, 0)
	c.checkBatch(c.second, c.members(c.second, false, c.A, c.coreTarget(c.D1, 2, 2)), 1, 0, 0)
	detail := c.call(c.second, &pb.GetDeviceRequest{DeviceId: c.D1}, "").(*pb.GetDeviceResponse).Detail
	if len(detail.RetiredGroups) != 2 || len(detail.Device.Groups) != 1 || detail.Device.Groups[0].GroupId != c.B {
		t.Fatal("U17 snapshot changed")
	}
	c.checkBatch(c.second, c.members(c.second, true, c.A, c.coreTarget(c.D1, 2, 3)), 0, 1, 0)
	t.Log("U17 retained two original names with just one active group")
}

func checkMinimalSuccess(t *testing.T, item *pb.ItemResult) {
	t.Helper()
	if item.Result != "SUCCESS" || item.GetRequestId() == "" || item.ItemId == "" || item.GetReasonCode() != "TARGET_NOT_FOUND" ||
		item.DeviceId != nil || item.DeviceCode != nil || item.Name != nil || item.Version != nil ||
		item.MembershipVersion != nil || item.Status != nil || item.Current != nil {
		t.Fatal("receipt disclosed a deleted or unauthorized device")
	}
}

func TestDeviceCoreC07HistoricalStatusAndProfile(t *testing.T) {
	c := coreSetup(t)
	c.allow(c.u, "保留设备资料", a.DeviceRead, a.DeviceCreate, a.DeviceUpdate, a.DeviceDisable)
	enableGrant := c.allow(c.u, "可撤回启用", a.DeviceRead, a.DeviceEnable)
	req := c.enable(c.member, c.coreList(c.D1)...)
	original := c.checkBatch(c.member, req, 1, 0, 0).Items[0]
	if original.GetStatus() != pb.DeviceStatus_DEVICE_STATUS_ENABLED || original.GetVersion() != 2 {
		t.Fatal("enable result")
	}
	stop := c.call(c.member, &pb.PreviewDisableRequest{Items: []*pb.Target{c.coreTarget(c.D1, 2, 1)}}, "").(*pb.PreviewDisableResponse).Preview
	c.checkBatch(c.member, &pb.DisableDevicesRequest{BatchId: stop.BatchId, OperationId: uuid.NewString(), PreviewToken: &stop.PreviewToken}, 1, 0, 0)
	current := c.call(c.member, &pb.GetDeviceRequest{DeviceId: c.D1}, "").(*pb.GetDeviceResponse).Detail.Device
	if current.Status != pb.DeviceStatus_DEVICE_STATUS_DISABLED || current.Version != 3 {
		t.Fatal("current device")
	}
	lookup := &pb.GetDeviceOperationRequest{OperationId: req.OperationId}
	read := func() *pb.ItemResult {
		return c.call(c.member, lookup, "").(*pb.GetDeviceOperationResponse).Batch.Items[0]
	}
	for _, record := range []*pb.ItemResult{read(), c.checkBatch(c.member, req, 1, 0, 0).Items[0]} {
		if record.GetStatus() != original.GetStatus() || record.GetVersion() != original.GetVersion() || record.GetRequestId() != original.GetRequestId() ||
			record.GetCurrent().GetVersion() != current.Version || record.Current.DeviceId != original.GetDeviceId() {
			t.Fatal("current state replaced the historical result")
		}
		t.Logf("C07 request=%s item=%s operation=%s receipt=%s v%d current=%s v%d", record.GetRequestId(), record.ItemId, req.OperationId, record.GetStatus(), record.GetVersion(), current.Status, current.Version)
	}
	check(t, c.revokeAs(next(c.admin), enableGrant.ID))
	c.call(c.member, &pb.GetDeviceRequest{DeviceId: c.D1}, "")
	checkMinimalSuccess(t, read())

	reg := c.registerPreview(c.member, "REGISTERED")
	saved := c.call(c.member, reg, "").(*pb.RegisterDeviceResponse)
	edit := c.previewEdit(c.member, saved.Device.DeviceId, "EDITED")
	updated := c.call(c.member, edit, "").(*pb.UpdateDeviceResponse)
	replay := c.call(c.member, reg, "").(*pb.RegisterDeviceResponse)
	if replay.Device != nil || !proto.Equal(saved.Receipt, replay.Receipt) {
		t.Fatal("replayed registration used later fields")
	}
	c.allow(c.b, "独立成员维护", a.DeviceRead, a.MembershipManage)
	c.checkBatch(c.second, c.members(c.second, true, c.C, c.coreTarget(saved.Device.DeviceId, 2, 1)), 1, 0, 0)
	changed := c.call(c.member, edit, "").(*pb.UpdateDeviceResponse)
	if changed.Device != nil || !proto.Equal(updated.Receipt, changed.Receipt) {
		t.Fatal("replayed edit used later membership")
	}
	for _, rec := range []*pb.Receipt{saved.Receipt, updated.Receipt} {
		got := c.call(c.member, &pb.GetDeviceOperationRequest{OperationId: rec.OperationId}, "").(*pb.GetDeviceOperationResponse).Receipt
		if !proto.Equal(got, rec) {
			t.Fatal("original device receipt changed")
		}
	}
}

func TestDeviceCoreC07ImportAndMembershipReceipts(t *testing.T) {
	c := coreSetup(t)
	c.allow(c.u, "导入和组目录", a.DeviceRead, a.GroupRead, a.DeviceImport, a.DeviceUpdate, a.DeviceDelete)
	role := c.role("精确成员条件", a.DeviceRead, a.MembershipManage)
	grant := c.commit(grantTo(role, c.u.ID, deviceBinding(a.DeviceRead, a.AllDevices), deviceMaintenance(devicePair(c.C, deviceCondition(a.AllDevices))))).Grant
	groups := c.call(c.member, &pb.ListDeviceGroupsRequest{}, "").(*pb.ListDeviceGroupsResponse)
	if len(groups.Items) != 3 {
		t.Fatal("group fixture")
	}
	for _, group := range groups.Items {
		detail := c.call(c.member, &pb.GetDeviceGroupRequest{GroupId: group.GroupId}, "").(*pb.GetDeviceGroupResponse)
		want := group.GroupId == c.C
		if slices.Contains(group.AllowedActions, a.MembershipManage) != want || slices.Contains(detail.Group.AllowedActions, a.MembershipManage) != want {
			t.Fatal("F11/G09 maintenance visibility did not match the authorized group")
		}
	}
	pre := c.call(c.member, coreUpload([]string{"IMPORTED", "原名称", "仪器"}), "").(*pb.PreviewImportResponse).Preview
	req := &pb.ImportDevicesRequest{OperationId: uuid.NewString(), BatchId: pre.BatchId, PreviewToken: &pre.PreviewToken}
	created := c.checkBatch(c.member, req, 1, 0, 0).Items[0]
	id := created.GetDeviceId()
	joined := c.checkBatch(c.member, c.members(c.member, true, c.C, c.coreList(id)...), 1, 0, 0)
	c.checkBatch(c.member, c.members(c.member, false, c.C, c.coreTarget(id, 1, 2)), 1, 0, 0)
	c.call(c.member, c.previewEdit(c.member, id, "RENAMED"), "")
	// Cleaning the workbook and preview data must leave the receipt intact.
	c.exec("UPDATE device_batches SET confirmed_at=clock_timestamp()-interval '25 hours'")
	pool, err := c.runtime.DB()
	check(t, err)
	check(t, c.module.Cleanup(ctx, pool))
	imported := func() *pb.ItemResult {
		return c.call(c.member, &pb.GetImportResultRequest{BatchId: req.BatchId}, "").(*pb.GetImportResultResponse).Batch.Items[0]
	}
	member := func() *pb.ItemResult {
		return c.call(c.member, &pb.GetMembershipResultRequest{BatchId: joined.BatchId}, "").(*pb.GetMembershipResultResponse).Batch.Items[0]
	}
	for i, record := range []*pb.ItemResult{imported(), member()} {
		if record.GetDeviceCode() != "IMPORTED" || record.GetName() != "原名称" || record.GetVersion() != 1 || record.GetMembershipVersion() != int64(i+1) ||
			record.GetStatus() != pb.DeviceStatus_DEVICE_STATUS_PENDING || record.GetCurrent().GetDeviceCode() != "RENAMED" ||
			record.Current.Name != "已修改" || record.Current.Version != 2 || record.Current.MembershipVersion != 3 {
			t.Fatal("receipt and latest versions conflated")
		}
	}
	check(t, c.revokeAs(next(c.admin), grant.ID))
	c.commit(grantTo(role, c.u.ID, deviceBinding(a.DeviceRead, a.AllDevices), deviceMaintenance(devicePair(c.A, deviceCondition(a.AllDevices)))))
	checkMinimalSuccess(t, member())
	c.checkBatch(c.member, c.remove(c.member, c.coreTarget(id, 2, 3)), 1, 0, 0)
	checkMinimalSuccess(t, imported())
}

// Each case changes only its private empty-schema installation.
func TestDeviceCoreV01CatalogReadinessControls(t *testing.T) {
	x := policyFixture(t)
	pool, err := x.runtime.DB()
	check(t, err)
	for _, test := range []struct{ name, remove, restore string }{
		{"table", "ALTER TABLE device_material_objects RENAME TO missing_material_objects", "ALTER TABLE missing_material_objects RENAME TO device_material_objects"},
		{"index", "ALTER INDEX device_model_identity RENAME TO missing_model_identity", "ALTER INDEX missing_model_identity RENAME TO device_model_identity"},
		{"trigger", "ALTER TABLE device_events DISABLE TRIGGER device_record_link", "ALTER TABLE device_events ENABLE TRIGGER device_record_link"},
		{"first-use-identity", "ALTER TABLE device_model_first_use DISABLE TRIGGER device_first_use_identity", "ALTER TABLE device_model_first_use ENABLE TRIGGER device_first_use_identity"},
		{"batch-stamp", "REVOKE UPDATE(model_result_stamp) ON device_batch_items FROM stone_app", "GRANT UPDATE(model_result_stamp) ON device_batch_items TO stone_app"},
		{"identity-write", "GRANT UPDATE(identity_changed_in) ON device_models TO stone_app", "REVOKE UPDATE(identity_changed_in) ON device_models FROM stone_app"},
	} {
		t.Run(test.name, func(t *testing.T) {
			x.exec(test.remove)
			if migrations.Ready(ctx, pool) {
				t.Error("missing installation requirement accepted")
			}
			x.exec(test.restore)
			if !migrations.Ready(ctx, pool) {
				t.Fatal("restored schema unavailable")
			}
		})
	}
	x.exec("UPDATE permissions SET status='RETIRED' WHERE code='device.type.read'")
	if x.service.CatalogReady(ctx) {
		t.Fatal("missing catalog permission accepted")
	}
}

func TestDeviceCoreC06BindingAuditRollback(t *testing.T) {
	c := catalogSetup(t)
	c.allow(c.u, "实物补关联", a.DeviceRead, a.BindModel, a.BatchBindModel)
	model := c.liveModel(c.newType(nil, "关联回滚"), "ROLLBACK")
	pre := c.call(c.member, &pb.PreviewBatchModelBindingRequest{Items: c.coreList(c.D4), Model: modelRef(model)}, "").(*pb.PreviewBatchModelBindingResponse).Preview
	if len(pre.Items) != 1 || !pre.Items[0].DifferenceRequired {
		t.Fatal("expected one type change", pre)
	}
	req := &pb.BatchBindDeviceModelRequest{OperationId: uuid.NewString(), BatchId: pre.BatchId, PreviewToken: &pre.PreviewToken,
		Confirmations: []*pb.BindingDecision{{ItemId: pre.Items[0].ItemId, ConfirmDifference: true}}}
	restore := c.reject("audit_logs", "WHEN (NEW.result='SUCCESS')")
	c.checkBatch(c.member, req, 0, 1, 0)
	restore()
	// Replaying the failed command is a receipt lookup, not a retry.
	c.checkBatch(c.member, req, 0, 1, 0)
	c.expectCount(1, "SELECT count(*) FROM devices WHERE id=? AND model_id IS NULL AND version=1", c.D4)
	c.expectCount(0, "SELECT count(*) FROM device_model_first_use WHERE model_id=?", model.ModelId)
	c.expectCount(0, "SELECT count(*) FROM device_link_intervals WHERE model_id=?", model.ModelId)
	c.expectCount(1, "SELECT count(*) FROM audit_logs WHERE batch_id=? AND result='FAILURE'", pre.BatchId)
}

func TestDeviceFirstUseTransactionOrder(t *testing.T) {
	c := coreSetup(t)
	id := uuid.NewString()
	c.exec("INSERT INTO device_models(id,code,name,type_id,manufacturer,vendor_model,status,created_by,updated_by) VALUES(?,'M01','标准型',?,'仪器厂','M01','ENABLED',?,?)", id, c.DeviceTypeID, c.a.ID, c.a.ID)
	c.exec("UPDATE device_models SET code='FREE',version=version+1 WHERE id=?", id)
	for _, order := range []string{"bind", "change-then-bind", "bind-then-change"} {
		t.Run(order, func(t *testing.T) {
			tx := c.maintenance.Begin()
			check(t, tx.Error)
			defer tx.Rollback()
			change := func() error {
				return tx.Exec("UPDATE device_models SET code='CHANGED',version=version+1 WHERE id=?", id).Error
			}
			if order == "change-then-bind" {
				check(t, change())
			}
			check(t, tx.Exec("UPDATE devices SET direct_type_id=NULL,model_id=?,version=version+1 WHERE id=?", id, c.D1).Error)
			err := tx.Exec(`INSERT INTO device_events(device_id,event_type,actor_id,actor_name,source,changes,version,membership_version,operation_id,request_id,client_request_id)
SELECT id,'BIND_MODEL',updated_by,'样本','MANUAL','[]',version,membership_version,gen_random_uuid(),gen_random_uuid(),gen_random_uuid() FROM devices WHERE id=?`, c.D1).Error
			if order == "bind-then-change" {
				check(t, err)
				err = change()
			}
			if err == nil {
				err = tx.Exec("SET CONSTRAINTS ALL IMMEDIATE").Error
			}
			if order == "bind" {
				check(t, err)
			} else if err == nil || !strings.Contains(err.Error(), "23514") {
				t.Fatalf("expected identity lock, got %v", err)
			}
		})
	}
	c.expectCount(0, "SELECT count(*) FROM device_model_first_use WHERE model_id=?", id)
}
