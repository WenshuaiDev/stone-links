//go:build integration

package integration

import (
	"database/sql"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	pb "stone-links/server/gen/device/v1"
	a "stone-links/server/internal/access"
	migration "stone-links/server/internal/modules/device/migrations"
	"stone-links/server/internal/modules/device/scope"
	"stone-links/server/internal/modules/identity"
	d "stone-links/server/internal/modules/identity/domain"
	in "stone-links/server/internal/modules/identity/port/inbound"
)

const deviceRPC = "/device.v1.DeviceService/"

type deviceFixture struct {
	*fixture
	runtime, catalog                      *gorm.DB
	A, B, C, D1, D2, D3, D4, DeviceTypeID string
}

func policyFixture(t *testing.T) *deviceFixture {
	t.Helper()
	db, runtime, catalog := newEmptySchema(t)
	pool, err := db.DB()
	check(t, err)
	ext := []in.Extension{scope.Extension()}
	for range 3 {
		check(t, migration.Migrate(ctx, pool))
		check(t, identity.SyncCatalog(ctx, catalog, ext, nil, nil))
	}
	f := newFixtureIn(t, db, runtime)
	f.config.Extensions = ext
	f.service = f.makeService(runtime, redisClient)
	if !f.service.CatalogReady(ctx) {
		t.Fatal("catalog not ready")
	}
	f.bootstrap()
	f.u = f.seed("zhangsan", false, d.Enabled, true)
	f.member = f.device(f.u)
	f.b = f.seed("second", true, d.Enabled, true)
	f.second = f.device(f.b)
	x := &deviceFixture{fixture: f, runtime: runtime, catalog: catalog, A: uuid.NewString(), B: uuid.NewString(), C: uuid.NewString(), D1: uuid.NewString(), D2: uuid.NewString(), D3: uuid.NewString(), D4: uuid.NewString()}
	for id, name := range map[string]string{x.A: "野外观测站", x.B: "实验室", x.C: "空组"} {
		f.exec("INSERT INTO device_groups(id,name,created_by,updated_by) VALUES(?,?,?,?)", id, name, f.a.ID, f.a.ID)
	}
	x.DeviceTypeID = uuid.NewString()
	f.exec("INSERT INTO device_types(id,name,created_by,updated_by) VALUES(?,'应变计',?,?)", x.DeviceTypeID, f.a.ID, f.a.ID)
	for id, code := range map[string]string{x.D1: "CJ-001", x.D2: "YB-001", x.D3: "YB-002", x.D4: "YB-003"} {
		f.exec("INSERT INTO devices(id,device_code,name,direct_type_id,created_by,updated_by) VALUES(?,?,?,?,?,?)", id, code, "合成样本 "+code, x.DeviceTypeID, f.a.ID, f.a.ID)
	}
	for _, pair := range [][2]string{{x.A, x.D1}, {x.A, x.D2}, {x.B, x.D2}, {x.B, x.D3}} {
		f.exec("INSERT INTO device_group_members(group_id,device_id,joined_by) VALUES(?,?,?)", pair[0], pair[1], f.a.ID)
	}
	f.exec("UPDATE device_scope_state SET revision=revision+1")
	t.Logf("independent sample A=%s B=%s C=%s D1=%s D2=%s D3=%s D4=%s", x.A, x.B, x.C, x.D1, x.D2, x.D3, x.D4)
	return x
}

func deviceCondition(scopeCode string, ids ...string) d.Condition {
	p := d.Parameters{None: &struct{}{}}
	if len(ids) > 0 {
		p = d.Parameters{IdentifierList: &d.Values{Values: ids}}
	}
	return d.Condition{ScopeCode: scopeCode, ScopeVersion: 1, Parameters: p}
}
func deviceBinding(action, scopeCode string, ids ...string) d.Binding {
	return d.Binding{PermissionCode: action, Mode: d.Scoped, Groups: []d.Group{{Conditions: []d.Condition{deviceCondition(scopeCode, ids...)}}}}
}
func devicePair(group string, deviceSet d.Condition) d.Group {
	return d.Group{Conditions: []d.Condition{deviceCondition(a.TargetGroups, group), deviceSet}}
}
func deviceMaintenance(groups ...d.Group) d.Binding {
	return d.Binding{PermissionCode: a.MembershipManage, Mode: d.Scoped, Groups: groups}
}
func deviceRead(groups ...string) d.Binding {
	return deviceBinding(a.DeviceRead, a.DevicesByGroup, groups...)
}
func (x *deviceFixture) inspect(who in.Meta, q in.Request, allow bool) {
	x.t.Helper()
	r := x.manage(who, "InspectAccess", q, "").Inspection
	if (r.Decision == "INSPECTION_DECISION_ALLOW") != allow || (len(r.MatchedSources) > 0) != allow || r.AccessRevision == "" {
		x.t.Fatalf("simulation action=%s expected=%v got=%s matched=%d", q.PermissionCode, allow, r.Decision, len(r.MatchedSources))
	}
	x.t.Logf("inspection %s target=%v decision=%s matched=%d", q.PermissionCode, q.TargetRef, r.Decision, len(r.MatchedSources))
}
func (x *deviceFixture) target(action, id string) in.Request {
	return in.Request{Subject: d.UserSubject(x.u.ID), PermissionCode: action, TargetRef: &d.TargetRef{Domain: a.DeviceDomain, ID: id}}
}
func (x *deviceFixture) transfer(group, id string, joining bool) in.Request {
	q := x.target(a.MembershipManage, id)
	q.Context = []d.ContextValue{{Name: "target_group", Value: d.Parameters{Identifier: &group}}, {Name: "joining", Value: d.Parameters{Boolean: &joining}}}
	return q
}
func (x *deviceFixture) execute(m in.Meta, rpc, want string, fn func(in.View, in.Plan) error) {
	x.t.Helper()
	m = x.auth(m, in.GetMe, "")
	c := in.WithBrowserSession(in.WithAudit(ctx, m.RequestID, m.ClientRequestID, "", ""), m.Principal)
	called := false
	err := x.service.Execute(c, d.UserSubject(m.Principal.User.ID), m.Principal.AuthVersion, deviceRPC+rpc, false, func(v in.View, p in.Plan) error {
		called = true
		if p.SessionRevision != m.Principal.AccessRevision || p.AccessRevision == "" {
			x.t.Fatalf("session revision mismatch %s", rpc)
		}
		if fn == nil {
			return nil
		}
		return fn(v, p)
	})
	expect(x.t, err, want)
	if called != (want == "") {
		x.t.Fatal("unexpected callback", rpc)
	}
}
func (x *deviceFixture) selected(rpc string, expected ...string) {
	x.t.Helper()
	x.execute(x.member, rpc, "", func(v in.View, p in.Plan) error {
		predicate, args, e := scope.Predicate(p, "d", 1)
		check(x.t, e)
		rows, e := v.Native().(*sql.Tx).QueryContext(ctx, "SELECT id FROM devices d WHERE d.deleted_at IS NULL AND "+predicate+" ORDER BY id", args...)
		check(x.t, e)
		defer rows.Close()
		var got []string
		for rows.Next() {
			var id string
			check(x.t, rows.Scan(&id))
			got = append(got, id)
		}
		check(x.t, rows.Err())
		slices.Sort(expected)
		if !slices.Equal(got, expected) {
			x.t.Fatalf("%s expected %v got %v", rpc, expected, got)
		}
		x.t.Logf("%s target IDs %v sources=%d", rpc, got, len(p.Branches))
		return nil
	})
}
func (x *deviceFixture) dataGrant(read d.Binding) *d.GrantRecord {
	role := x.role("设备资料员", a.DeviceRead, a.DeviceUpdate, a.DeviceExport)
	return x.commit(grantTo(role, x.u.ID, read, deviceBinding(a.DeviceUpdate, a.DevicesByGroup, x.A), deviceBinding(a.DeviceExport, a.DevicesByGroup, x.B))).Grant
}
func (x *deviceFixture) grant(who in.User, roleName string, codes ...string) *d.GrantRecord {
	role := x.role(roleName, codes...)
	return x.commit(grantTo(role, who.ID)).Grant
}

func TestDevicePolicyManagedTargetScopeCannotBeDelegated(t *testing.T) {
	x := policyFixture(t)
	query := in.Request{Intent: "INTENT_CREATE", PermissionCode: a.MembershipManage}
	defs := x.manage(x.admin, "ListScopeDefinitions", query, "").Definitions
	if slices.ContainsFunc(defs, func(s a.ScopeDefinition) bool { return s.Code == a.AllTargetGroups }) ||
		!slices.ContainsFunc(defs, func(s a.ScopeDefinition) bool { return s.Code == a.TargetGroups }) {
		t.Fatal("incorrect scopes offered by assignment editor")
	}
	r := x.role("不可复制全部目标组", a.DeviceRead, a.MembershipManage)
	pair := d.Group{Conditions: []d.Condition{deviceCondition(a.AllDevices), deviceCondition(a.AllTargetGroups)}}
	req := grantTo(r, x.u.ID, deviceBinding(a.DeviceRead, a.AllDevices), deviceMaintenance(pair))
	x.manage(x.admin, "PreviewChange", req, "PROTECTED_OPERATION")
	x.execute(x.member, "ListMembershipOptions", "FORBIDDEN", nil)
}

func TestDevicePolicyA01A09A14G07G08(t *testing.T) {
	x := policyFixture(t)
	x.expectCount(51, "SELECT count(*) FROM permissions WHERE module='device' AND status='ACTIVE'")
	x.expectCount(10, "SELECT count(*) FROM scope_versions WHERE scope_domain LIKE 'device.%'")
	x.expectCount(51, "SELECT count(*) FROM role_permissions rp JOIN permissions p ON p.id=rp.permission_id WHERE p.module='device'")
	for _, who := range []in.Meta{x.member, x.second} {
		x.execute(who, "ListDevices", "FORBIDDEN", nil)
	}
	x.execute(x.admin, "ListDevices", "", nil)
	for _, action := range a.Device().Permissions {
		if !slices.Contains(x.admin.Principal.Permissions, action.Code) || slices.Contains(x.second.Principal.Permissions, action.Code) {
			t.Fatal("unexpected initial device permission", action.Code)
		}
	}
	inspector := x.seed("inspector", false, d.Enabled, true)
	x.grant(inspector, "仅模拟", a.GrantSimulate)
	checkSession := x.device(inspector)
	x.execute(checkSession, "ListDevices", "FORBIDDEN", nil)
	x.manage(checkSession, "GetEffectivePermissions", in.Request{Kind: d.UserKind, Issuer: "identity", SubjectID: x.u.ID}, "FORBIDDEN")
	x.inspect(checkSession, x.target(a.DeviceRead, x.D1), false)
	x.manage(x.member, "InspectAccess", x.target(a.DeviceRead, x.D4), "FORBIDDEN")
	x.dataGrant(deviceRead(x.A, x.B))
	x.selected("ListDevices", x.D1, x.D2, x.D3)
	x.selected("PreviewDeviceUpdate", x.D1, x.D2)
	x.selected("PreviewExport", x.D2, x.D3)
	for i, id := range []string{x.D1, x.D2, x.D3, x.D4} {
		x.inspect(checkSession, x.target(a.DeviceRead, id), i < 3)
		x.inspect(checkSession, x.target(a.DeviceUpdate, id), i < 2)
		x.inspect(checkSession, x.target(a.DeviceExport, id), i == 1 || i == 2)
	}
	x.exec("DELETE FROM device_group_members WHERE group_id=? AND device_id=?", x.A, x.D2)
	x.exec("UPDATE device_scope_state SET revision=revision+1")
	x.selected("ListDevices", x.D1, x.D2, x.D3)
	x.selected("PreviewDeviceUpdate", x.D1)
	x.selected("PreviewExport", x.D2, x.D3)
	x.exec("INSERT INTO device_group_members(group_id,device_id,joined_by) VALUES(?,?,?)", x.A, x.D4, x.a.ID)
	x.exec("UPDATE device_scope_state SET revision=revision+1")
	x.selected("ListDevices", x.D1, x.D2, x.D3, x.D4)
	x.selected("PreviewDeviceUpdate", x.D1, x.D4)
	x.selected("PreviewExport", x.D2, x.D3)
}

func TestDevicePolicyA12Coverage(t *testing.T) {
	for _, scenario := range []string{"fully-covered", "partial", "empty", "batch", "deadline"} {
		t.Run(scenario, func(t *testing.T) {
			x := policyFixture(t)
			role := x.role("设备可见性", a.DeviceRead)
			grant := func(b d.Binding) *d.GrantRecord { return x.commit(grantTo(role, x.u.ID, b)).Grant }
			first := deviceRead(x.A)
			if scenario == "empty" {
				first = deviceRead(x.C)
			}
			holder := grant(first)
			q := in.Request{Operation: "RevokeGrant", ID: holder.ID, ExpectedVersion: holder.Version, Reason: "覆盖核验"}
			var expected []string
			switch scenario {
			case "fully-covered":
				grant(deviceRead(x.A, x.B))
				expected = []string{x.D1, x.D2, x.D3}
			case "partial":
				grant(deviceRead(x.B))
				expected = []string{x.D2, x.D3}
			case "batch":
				second := grant(deviceRead(x.B))
				grant(deviceBinding(a.DeviceRead, a.SelectedDevices, x.D2))
				q = in.Request{Operation: "BatchRevokeGrants", Items: []in.GrantVersion{{ID: holder.ID, ExpectedVersion: 1}, {ID: second.ID, ExpectedVersion: 1}}, Reason: "覆盖核验"}
				expected = []string{x.D2}
			case "deadline":
				end := time.Now().UTC().Add(time.Hour).Truncate(time.Microsecond)
				q.Operation = "ReplaceGrant"
				q.Validity = &d.Validity{ValidFrom: &holder.ValidFrom, ValidUntil: &end}
				expected = []string{x.D1, x.D2}
			}
			p := x.impact(q)
			partial := scenario == "partial" || scenario == "batch"
			if len(p.UncertainActions)+len(p.EffectiveAdded) != 0 || slices.Contains(p.EffectiveRemoved, a.DeviceRead) != partial || strings.Contains(strings.Join(p.Warnings, " "), "部分目标失去权限") != partial {
				t.Fatalf("incorrect preview %s effectiveAdded=%v effectiveRemoved=%v warnings=%v", scenario, p.EffectiveAdded, p.EffectiveRemoved, p.Warnings)
			}
			t.Logf("%s effectiveAdded=%v effectiveRemoved=%v warnings=%v", scenario, p.EffectiveAdded, p.EffectiveRemoved, p.Warnings)
			q.PreviewToken = p.PreviewToken
			x.manage(x.admin, q.Operation, q, "")
			if len(expected) > 0 {
				x.selected("ListDevices", expected...)
			} else {
				x.execute(x.member, "ListDevices", "FORBIDDEN", nil)
			}
		})
	}
}

func TestDevicePolicyA02A03CandidatesA04A05(t *testing.T) {
	x := policyFixture(t)
	role := x.role("项目管理员", a.DeviceRead)
	for _, code := range []string{a.DeviceUpdate, a.DeviceDelete, a.DeviceExport} {
		q := in.Request{ID: role.ID, Operation: "SetRolePermissions", ExpectedVersion: role.Version, Reason: "缺少依赖", PermissionCodes: []string{code}}
		x.manage(x.admin, "PreviewChange", q, "INVALID_ARGUMENT")
	}
	sender := x.seed("sender", false, d.Enabled, true)
	x.grant(sender, "授权操作", a.GrantCreate)
	who := x.device(sender)
	x.manage(who, "ListRoles", in.Request{}, "FORBIDDEN")
	x.list(who, in.Query{Page: 1, PageSize: 20}, "FORBIDDEN")
	x.execute(who, "ListDevices", "FORBIDDEN", nil)
	x.manage(who, "GetRolePermissions", in.Request{Intent: "INTENT_CREATE", ID: role.ID}, "")
	x.manage(who, "ListGrantSubjects", in.Request{Intent: "INTENT_CREATE", Kind: d.UserKind}, "")
	x.manage(x.admin, "ListScopeDefinitions", in.Request{PermissionCode: a.DeviceRead, Intent: "INTENT_UPDATE", GrantID: uuid.NewString()}, "TARGET_NOT_FOUND")
	q := in.Request{Intent: "INTENT_CREATE", PermissionCode: a.DeviceRead}
	defs := x.manage(who, "ListScopeDefinitions", q, "").Definitions
	if len(defs) != 4 || slices.ContainsFunc(defs, func(s a.ScopeDefinition) bool { return s.Code == a.TargetGroups }) {
		t.Fatal("read options")
	}
	q.Code = a.TargetGroups
	q.ScopeVersion = 1
	x.manage(who, "ListScopeOptions", q, "INVALID_ARGUMENT")
	x.manage(who, "ValidateScope", q, "INVALID_ARGUMENT")
	q.Code = a.DevicesByGroup
	q.Keyword = x.A
	options := x.manage(who, "ListScopeOptions", q, "").Options
	if len(options) != 1 || options[0].Value != x.A || options[0].Label != "野外观测站" {
		t.Fatal("group rehydration")
	}
	x.exec("UPDATE device_groups SET name='新名称',version=version+1 WHERE id=?", x.A)
	if x.manage(who, "ListScopeOptions", q, "").Options[0].Label != "新名称" {
		t.Fatal("stale candidate")
	}
	q.Keyword = ""
	q.Parameters = deviceCondition(a.DevicesByGroup, x.A).Parameters
	description := x.manage(who, "ValidateScope", q, "").Description
	if !strings.Contains(description, "包含今后入组设备") || !strings.Contains(description, "新名称") {
		t.Fatal("dynamic grant label missing")
	}
	valid := grantTo(role, x.u.ID, deviceRead(x.A))
	p := x.manage(who, "PreviewChange", valid, "").Preview
	valid.PreviewToken = p.PreviewToken
	x.manage(who, valid.Operation, valid, "")
	x.selected("ListDevices", x.D1, x.D2)
	x.manage(x.admin, "UpdateRole", in.Request{ID: role.ID, ExpectedVersion: role.Version, Name: ptr("超级管理员")}, "ROLE_NAME_TAKEN")
	role = *x.manage(x.admin, "UpdateRole", in.Request{ID: role.ID, ExpectedVersion: role.Version, Name: ptr("项目超级管理员")}, "").Role
	x.selected("ListDevices", x.D1, x.D2)
	x.execute(x.member, "UpdateDevice", "FORBIDDEN", nil)
	blank := grantTo(role, x.u.ID)
	second := x.role("独立只读", a.DeviceRead)
	wrongRole := grantTo(second, x.u.ID, deviceRead(x.A))
	wrongRole.Draft.RoleID = role.ID
	wrongRole.Draft.ExpectedRoleVersion = role.Version
	duplicate := grantTo(role, x.u.ID, deviceRead(x.A), deviceRead(x.B))
	wrongID := grantTo(role, x.u.ID, deviceRead(x.B))
	wrongID.Draft.Scopes[0].RolePermissionID = a.DeviceRead
	global := x.role("可创建分组", a.GroupCreate)
	pseudoGlobal := grantTo(global, x.u.ID, deviceBinding(a.GroupCreate, a.AllGroups))
	badVersion := grantTo(role, x.u.ID, deviceRead(x.B))
	badVersion.Draft.Scopes[0].Groups[0].Conditions[0].ScopeVersion++
	empty := grantTo(role, x.u.ID, d.Binding{PermissionCode: a.DeviceRead, Groups: []d.Group{{Conditions: []d.Condition{{ScopeCode: a.SelectedDevices, ScopeVersion: 1, Parameters: d.Parameters{IdentifierList: &d.Values{}}}}}}})
	oldRole := grantTo(role, x.u.ID, deviceRead(x.A))
	oldRole.Draft.ExpectedRoleVersion--
	forbidden := []in.Request{blank, duplicate, wrongID, wrongRole, pseudoGlobal, empty, grantTo(role, x.u.ID, deviceBinding(a.DeviceRead, a.TargetGroups, x.A)), grantTo(role, x.u.ID, deviceBinding(a.DeviceRead, a.AllGroups))}
	count := x.count("SELECT count(*) FROM grants")
	for _, request := range forbidden {
		x.manage(x.admin, "PreviewChange", request, "INVALID_ARGUMENT")
	}
	x.manage(x.admin, "PreviewChange", badVersion, "SCOPE_STALE")
	x.manage(x.admin, "PreviewChange", oldRole, "VERSION_CONFLICT")
	x.expectCount(count, "SELECT count(*) FROM grants")

	many := deviceBinding(a.DeviceRead, a.SelectedDevices, x.D1)
	x.exec("INSERT INTO devices(device_code,name,direct_type_id,created_by,updated_by) SELECT 'BOUND-'||i,'样本',?,?,? FROM generate_series(1,101)i", x.DeviceTypeID, x.a.ID, x.a.ID)
	var ids []string
	check(t, x.maintenance.Raw("SELECT id FROM devices WHERE device_code LIKE 'BOUND-%' ORDER BY id").Scan(&ids).Error)
	many.Groups = nil
	for i := 0; i < 11; i++ {
		many.Groups = append(many.Groups, d.Group{Conditions: []d.Condition{deviceCondition(a.SelectedDevices, ids[i])}})
	}
	x.manage(x.admin, "PreviewChange", grantTo(role, x.u.ID, many), "INVALID_ARGUMENT")
	many.Groups = many.Groups[:10]
	x.impact(grantTo(role, x.u.ID, many))
	for _, set := range [][]string{ids, {x.D1, x.D1}} {
		x.manage(x.admin, "PreviewChange", grantTo(role, x.u.ID, deviceBinding(a.DeviceRead, a.SelectedDevices, set...)), "INVALID_ARGUMENT")
	}
	x.impact(grantTo(role, x.u.ID, deviceBinding(a.DeviceRead, a.SelectedDevices, ids[:100]...)))
	for _, n := range []int{2, 9} {
		repeated := deviceRead(x.A)
		for i := 1; i < n; i++ {
			repeated.Groups[0].Conditions = append(repeated.Groups[0].Conditions, deviceCondition(a.DevicesByGroup, x.B))
		}
		x.manage(x.admin, "PreviewChange", grantTo(role, x.u.ID, repeated), "INVALID_ARGUMENT")
	}
	x.expectCount(count, "SELECT count(*) FROM grants")
}

func TestDevicePolicyA06A15Modes(t *testing.T) {
	core := coreSetup(t)
	x := core.deviceFixture
	create := x.role("登记员", a.DeviceRead, a.DeviceCreate)
	importer := x.role("导入员", a.DeviceRead, a.DeviceImport)
	readAll := deviceBinding(a.DeviceRead, a.AllDevices)
	reader := x.commit(grantTo(x.role("独立读取", a.DeviceRead), x.u.ID, readAll)).Grant
	for _, r := range []struct {
		role      d.Role
		code, rpc string
	}{{importer, a.DeviceImport, "PreviewImport"}, {create, a.DeviceCreate, "PreviewRegistration"}} {
		own := deviceBinding(r.code, a.CreatedDevices)
		intersection := deviceRead(x.A)
		intersection.Groups[0].Conditions = append(intersection.Groups[0].Conditions, deviceCondition(a.CreatedDevices))
		for _, unreadable := range []d.Binding{deviceRead(x.A), deviceBinding(a.DeviceRead, a.SelectedDevices, x.D1), intersection} {
			x.manage(x.admin, "PreviewChange", grantTo(r.role, x.u.ID, unreadable, own), "INVALID_ARGUMENT")
		}
		x.manage(x.admin, "PreviewChange", grantTo(r.role, x.u.ID, readAll, deviceBinding(r.code, a.AllDevices)), "INVALID_ARGUMENT")
		if r.code == a.DeviceCreate {
			x.execute(x.member, r.rpc, "FORBIDDEN", nil)
		}
		x.commit(grantTo(r.role, x.u.ID, deviceBinding(a.DeviceRead, a.CreatedDevices), own))
		x.execute(x.member, r.rpc, "", nil)
		q := in.Request{Subject: d.UserSubject(x.u.ID), PermissionCode: r.code}
		x.manage(x.admin, "InspectAccess", q, "INVALID_ARGUMENT")
		q.Context = []d.ContextValue{{Name: "ungrouped", Value: d.Parameters{Boolean: boolRef(false)}}}
		x.manage(x.admin, "InspectAccess", q, "INVALID_ARGUMENT")
		q.Context[0].Value.Boolean = boolRef(true)
		x.inspect(x.admin, q, true)
		q.TargetRef = &d.TargetRef{Domain: a.DeviceDomain, ID: x.D1}
		x.manage(x.admin, "InspectAccess", q, "INVALID_ARGUMENT")
	}
	x.commit(in.Request{Operation: "RevokeGrant", ID: reader.ID, ExpectedVersion: 1})
	x.selected("ListDevices")
	registered := core.register(x.member, "OWN-01")
	x.selected("ListDevices", registered.DeviceId)
	core.call(x.member, &pb.GetDeviceRequest{DeviceId: registered.DeviceId}, "")
	x.grant(x.u, "创建空组", a.GroupCreate)
	global := in.Request{PermissionCode: a.GroupCreate, Subject: d.UserSubject(x.u.ID)}
	x.inspect(x.admin, global, true)
	global.TargetRef = &d.TargetRef{Domain: a.GroupDomain, ID: x.A}
	x.manage(x.admin, "InspectAccess", global, "INVALID_ARGUMENT")
	groupRole := x.role("删除空组", a.GroupDelete, a.GroupRead)
	x.commit(grantTo(groupRole, x.u.ID, deviceBinding(a.GroupRead, a.AllGroups), deviceBinding(a.GroupDelete, a.SelectedGroups, x.A, x.C)))
	x.inspect(x.admin, in.Request{Subject: d.UserSubject(x.u.ID), PermissionCode: a.GroupDelete, TargetRef: &d.TargetRef{Domain: a.GroupDomain, ID: x.A}}, false)
	x.inspect(x.admin, in.Request{Subject: d.UserSubject(x.u.ID), PermissionCode: a.GroupDelete, TargetRef: &d.TargetRef{Domain: a.GroupDomain, ID: x.C}}, true)
}

func TestDevicePolicyA07A08ProtectedAndSelf(t *testing.T) {
	x := policyFixture(t)
	operator := x.seed("operator", false, d.Enabled, true)
	x.grant(operator, "配置和授权", a.RoleConfigure, a.GrantCreate, a.GrantUpdate, a.GrantRevoke)
	who := x.device(operator)
	role := x.role("维护员", a.DeviceRead)
	config := in.Request{Operation: "SetRolePermissions", Reason: "维护", ExpectedVersion: role.Version, ID: role.ID, PermissionCodes: []string{a.DeviceRead, a.MembershipManage}}
	x.manage(who, "PreviewChange", config, "PROTECTED_OPERATION")
	role = *x.commit(config).Role
	config.ExpectedVersion = role.Version
	config.PermissionCodes = []string{a.DeviceRead}
	x.manage(who, "PreviewChange", config, "PROTECTED_OPERATION")
	grant := grantTo(role, x.u.ID, deviceBinding(a.DeviceRead, a.AllDevices), deviceMaintenance(devicePair(x.A, deviceCondition(a.AllDevices))))
	x.manage(who, "PreviewChange", grant, "PROTECTED_OPERATION")
	g := x.commit(grant).Grant
	replace := in.Request{Operation: "ReplaceGrant", ID: g.ID, ExpectedVersion: 1, Reason: "变更", Draft: grant.Draft}
	revoke := in.Request{Operation: "RevokeGrant", ID: g.ID, ExpectedVersion: 1, Reason: "撤销"}
	for _, q := range []in.Request{replace, revoke} {
		x.manage(who, "PreviewChange", q, "PROTECTED_OPERATION")
	}
	gate := x.seed("only-gate", false, d.Enabled, true)
	x.grant(gate, "受保护管理", a.GrantManageProtected)
	x.manage(x.device(gate), "PreviewChange", grant, "FORBIDDEN")
	mixed := x.role("混合授权", a.DeviceRead, a.UserRead)
	x.manage(who, "PreviewChange", grantTo(mixed, x.u.ID, usersBy(a.UserRead, a.AllAccounts), deviceRead(x.A)), "PROTECTED_OPERATION")
	x.grant(operator, "提升受保护范围", a.GrantManageProtected)
	replace.Draft.Scopes = scopesFor(role, deviceBinding(a.DeviceRead, a.AllDevices), deviceMaintenance(devicePair(x.B, deviceCondition(a.AllDevices))))
	for _, q := range []in.Request{replace, {Operation: "RevokeGrant", ID: g.ID, ExpectedVersion: 2, Reason: "撤销"}, grant, config} {
		q.PreviewToken = x.manage(who, "PreviewChange", q, "").Preview.PreviewToken
		x.manage(who, q.Operation, q, "")
	}
	read := x.role("本人保护", a.DeviceRead)
	create := grantTo(read, x.a.ID, deviceRead(x.A))
	grants := x.count("SELECT count(*) FROM grants")
	x.manage(x.admin, "PreviewChange", create, "SELF_OPERATION_FORBIDDEN")
	create.Operation = "BatchCreateGrants"
	create.Subjects = []d.Subject{d.UserSubject(x.u.ID), create.Subject}
	create.Subject = d.Subject{}
	x.manage(x.admin, "PreviewChange", create, "SELF_OPERATION_FORBIDDEN")
	create.Subjects[1] = d.UserSubject(uuid.NewString())
	x.manage(x.admin, "PreviewChange", create, "FORBIDDEN")
	x.expectCount(grants, "SELECT count(*) FROM grants")
	future := time.Now().UTC().Add(time.Hour).Truncate(time.Microsecond)
	held := grantTo(read, operator.ID, deviceRead(x.A))
	held.Draft.ValidFrom = &future
	holder := x.commit(held).Grant
	change := in.Request{Operation: "SetRolePermissions", ID: read.ID, ExpectedVersion: read.Version, Reason: "本人保护", PermissionCodes: []string{a.DeviceRead, a.DeviceUpdate}}
	x.manage(who, "PreviewChange", change, "SELF_OPERATION_FORBIDDEN")
	x.commit(in.Request{Operation: "SuspendGrant", ID: holder.ID, ExpectedVersion: 1})
	x.manage(who, "PreviewChange", change, "SELF_OPERATION_FORBIDDEN")
}

func (x *deviceFixture) update(id, want string) in.ModuleResult {
	x.t.Helper()
	session := x.auth(x.member, in.GetMe, "")
	result := &in.ModuleResult{OperationID: uuid.NewString(), BatchID: uuid.NewString(), ItemID: uuid.NewString(), TargetType: a.DeviceDomain, TargetID: id, Summary: "remark", Category: "SECURITY"}
	c := in.WithModuleResult(in.WithBrowserSession(in.WithAudit(ctx, session.RequestID, session.ClientRequestID, a.DeviceDomain, id), session.Principal), result)
	previous := x.count("SELECT version FROM devices WHERE id=?", id)
	e := x.service.Execute(c, d.UserSubject(x.u.ID), session.Principal.AuthVersion, deviceRPC+"UpdateDevice", true, func(v in.View, p in.Plan) error {
		sqlFilter, args, err := scope.Predicate(p, "d", 3)
		if err != nil {
			return err
		}
		query := "UPDATE devices d SET version=version+1,updated_by=$2,remark='测试修改' WHERE d.id=$1 AND d.deleted_at IS NULL AND " + sqlFilter + " RETURNING version"
		err = v.Native().(*sql.Tx).QueryRowContext(ctx, query, append([]any{id, x.u.ID}, args...)...).Scan(&result.VersionAfter)
		if err == sql.ErrNoRows {
			return d.Fail("FORBIDDEN")
		}
		result.VersionBefore = previous
		return err
	})
	expect(x.t, e, want)
	changed := int64(0)
	if want == "" {
		changed = 1
	}
	x.expectCount(previous+changed, "SELECT version FROM devices WHERE id=?", id)
	x.expectCount(changed, "SELECT count(*) FROM audit_logs WHERE request_id=? AND result='SUCCESS' AND operation_id=? AND target_id=?", session.RequestID, result.OperationID, id)
	x.t.Logf("scope write operation=%s request=%s target=%s version=%d -> %d result=%s", result.OperationID, session.RequestID, id, previous, previous+changed, reasonOf(e))
	return *result
}
func TestDevicePolicyA09NoStitchingAndA12Remainder(t *testing.T) {
	core := coreSetup(t)
	x := core.deviceFixture
	g := x.dataGrant(deviceRead(x.B))
	readRole := x.role("专读", a.DeviceRead)
	other := x.commit(grantTo(readRole, x.u.ID, deviceRead(x.A))).Grant
	x.selected("ListDevices", x.D1, x.D2, x.D3)
	x.selected("PreviewDeviceUpdate", x.D2)
	page := core.call(x.member, &pb.ListDevicesRequest{}, "").(*pb.ListDevicesResponse)
	if page.Total != 3 || len(page.Items) != 3 {
		t.Fatal("unexpected visibility")
	}
	for _, row := range page.Items {
		if slices.Contains(row.AllowedActions, a.DeviceUpdate) != (row.DeviceId == x.D2) {
			t.Fatal("row stitched read and update grants")
		}
		if row.DeviceId == x.D2 {
			core.call(x.member, core.previewEdit(x.member, x.D2, "YB-001"), "")
		} else {
			core.call(x.member, &pb.PreviewDeviceUpdateRequest{Target: core.coreTarget(row.DeviceId, row.Version, row.MembershipVersion), Input: editDevice("不可见操作", row.DeviceCode)}, "FORBIDDEN")
		}
	}
	x.expectCount(1, "SELECT count(*) FROM device_events WHERE event_type='UPDATE' AND device_id=?", x.D2)
	for _, id := range []string{x.D1, x.D2, x.D3} {
		x.inspect(x.admin, x.target(a.DeviceUpdate, id), id == x.D2)
		result := "FORBIDDEN"
		if id == x.D2 {
			result = ""
		}
		x.update(id, result)
	}
	x.execute(x.member, "ListDevices", "", func(v in.View, p in.Plan) error {
		if scope.Matches(p.Related[a.DeviceUpdate], x.D1, "", []string{x.A}) || !scope.Matches(p.Related[a.DeviceUpdate], x.D2, "", []string{x.A, x.B}) {
			t.Fatal("related plan stitched unrelated grants")
		}
		return nil
	})
	x.commit(in.Request{Operation: "RevokeGrant", ID: other.ID, ExpectedVersion: 1})
	x.commit(grantTo(readRole, x.u.ID, deviceBinding(a.DeviceRead, a.SelectedDevices, x.D2)))
	preview := in.Request{Operation: "RevokeGrant", ID: g.ID, ExpectedVersion: 1, Reason: "保留单台"}
	impact := x.impact(preview)
	if !slices.Equal(impact.EffectiveRemoved, []string{a.DeviceExport, a.DeviceRead, a.DeviceUpdate}) {
		t.Fatal(impact.EffectiveRemoved)
	}
	preview.PreviewToken = impact.PreviewToken
	x.manage(x.admin, "RevokeGrant", preview, "")
	x.selected("ListDevices", x.D2)
	x.execute(x.member, "PreviewDeviceUpdate", "FORBIDDEN", nil)
	x.execute(x.member, "PreviewExport", "FORBIDDEN", nil)

	// Intersection of ID, ownership and current membership, across both leaves
	// and the action dependency. The same human owns a second device outside A.
	x.exec("UPDATE devices SET created_by=? WHERE id IN ?", x.u.ID, []string{x.D1, x.D3})
	combined := deviceRead(x.A)
	combined.Groups[0].Conditions = append(combined.Groups[0].Conditions, deviceCondition(a.SelectedDevices, x.D1, x.D2, x.D3), deviceCondition(a.CreatedDevices))
	writer := x.role("交集", a.DeviceRead, a.DeviceUpdate)
	x.commit(grantTo(writer, x.u.ID, combined, deviceBinding(a.DeviceUpdate, a.AllDevices)))
	x.selected("PreviewDeviceUpdate", x.D1)
	x.inspect(x.admin, x.target(a.DeviceUpdate, x.D1), true)
	x.inspect(x.admin, x.target(a.DeviceUpdate, x.D2), false)
	x.update(x.D1, "")
	x.update(x.D2, "FORBIDDEN")
	x.exec("UPDATE devices SET status='RETIRED',retired_at=clock_timestamp(), retired_by=?, retire_reason='停用',retired_groups='[]', retired_catalog=(SELECT jsonb_build_object('typeId',id,'pathIds',path_ids,'pathNames',path_names,'stamp',tree_stamp,'manufacturer','') FROM device_type_view WHERE id=devices.direct_type_id) WHERE id=?", x.a.ID, x.D1)
	x.inspect(x.admin, x.target(a.DeviceUpdate, x.D1), false)
}

func TestDevicePolicyA10A11BindingGeneration(t *testing.T) {
	x := policyFixture(t)
	role := x.role("关联代次", a.DeviceRead)
	g := x.commit(grantTo(role, x.u.ID, deviceRead(x.A))).Grant
	change := func(actions ...string) {
		role = *x.commit(in.Request{Operation: "SetRolePermissions", ID: role.ID, PermissionCodes: actions, ExpectedVersion: role.Version}).Role
	}
	change(a.DeviceRead, a.DeviceUpdate)
	x.execute(x.member, "UpdateDevice", "FORBIDDEN", nil)
	end := time.Now().UTC().Add(time.Hour).Truncate(time.Microsecond)
	x.commit(in.Request{Operation: "ReplaceGrant", ID: g.ID, ExpectedVersion: 1, Validity: &d.Validity{ValidFrom: &g.ValidFrom, ValidUntil: &end}})
	x.execute(x.member, "UpdateDevice", "FORBIDDEN", nil)
	draft := grantTo(role, x.u.ID, deviceRead(x.A), deviceBinding(a.DeviceUpdate, a.AllDevices)).Draft
	x.commit(in.Request{Operation: "ReplaceGrant", ID: g.ID, ExpectedVersion: 2, Draft: draft})
	x.selected("UpdateDevice", x.D1, x.D2)
	previous := role.Associations[a.DeviceUpdate]
	change(a.DeviceRead)
	x.execute(x.member, "UpdateDevice", "FORBIDDEN", nil)
	change(a.DeviceRead, a.DeviceUpdate)
	if role.Associations[a.DeviceUpdate] == previous {
		t.Fatal("association reused")
	}
	x.execute(x.member, "UpdateDevice", "FORBIDDEN", nil)
	x.commit(in.Request{Operation: "SuspendGrant", ID: g.ID, ExpectedVersion: 3})
	x.manage(x.admin, "PreviewChange", in.Request{Operation: "ResumeGrant", ID: g.ID, ExpectedVersion: 4, Reason: "不完整授权"}, "SCOPE_STALE")

	controlled := x.role("按时生效", a.DeviceRead)
	q := grantTo(controlled, x.u.ID, deviceRead(x.B))
	from := time.Now().UTC().Add(600 * time.Millisecond).Truncate(time.Microsecond)
	until := from.Add(750 * time.Millisecond)
	q.Draft.ValidFrom = &from
	q.Draft.ValidUntil = &until
	x.commit(q)
	x.execute(x.member, "ListDevices", "FORBIDDEN", nil)
	time.Sleep(time.Until(from.Add(20 * time.Millisecond)))
	x.selected("ListDevices", x.D2, x.D3)
	time.Sleep(time.Until(until.Add(20 * time.Millisecond)))
	x.execute(x.member, "ListDevices", "FORBIDDEN", nil)
	active := x.commit(grantTo(controlled, x.u.ID, deviceRead(x.B))).Grant
	x.commit(in.Request{Operation: "DisableRole", ID: controlled.ID, ExpectedVersion: controlled.Version})
	x.execute(x.member, "ListDevices", "FORBIDDEN", nil)
	x.commit(in.Request{Operation: "EnableRole", ID: controlled.ID, ExpectedVersion: controlled.Version + 1})
	x.selected("ListDevices", x.D2, x.D3)
	for version, op := range []string{"SuspendGrant", "ResumeGrant", "RevokeGrant"} {
		x.commit(in.Request{Operation: op, ID: active.ID, ExpectedVersion: int64(version + 1)})
		if op == "ResumeGrant" {
			x.selected("ListDevices", x.D2, x.D3)
		} else {
			x.execute(x.member, "ListDevices", "FORBIDDEN", nil)
		}
	}
	x.manage(x.admin, "PreviewChange", in.Request{Operation: "ResumeGrant", ID: active.ID, ExpectedVersion: 4, Reason: "不可恢复"}, "INVALID_GRANT_STATE")
}

func TestDevicePolicyA13PreviewBoundaries(t *testing.T) {
	x := policyFixture(t)
	role := x.role("预览核验", a.DeviceRead)
	fresh := func() in.Request { return x.confirm(grantTo(role, x.u.ID, deviceRead(x.A))) }
	grants := x.count("SELECT count(*) FROM grants")
	q := fresh()
	q.Subject = d.UserSubject(x.b.ID)
	x.manage(x.admin, "CreateGrant", q, "PREVIEW_STALE")
	x.manage(x.second, "CreateGrant", fresh(), "PREVIEW_STALE")
	q = fresh()
	x.exec("UPDATE device_scope_state SET revision=revision+1")
	x.exec("DELETE FROM device_group_members WHERE group_id=? AND device_id=?", x.A, x.D1)
	x.manage(x.admin, "CreateGrant", q, "PREVIEW_STALE")
	q = x.confirm(grantTo(role, x.u.ID, deviceRead(x.C)))
	x.exec("UPDATE device_groups SET deleted_at=clock_timestamp(),deleted_by=? WHERE id=?", x.a.ID, x.C)
	x.exec("UPDATE device_scope_state SET revision=revision+1")
	x.manage(x.admin, "CreateGrant", q, "PREVIEW_STALE")
	x.manage(x.admin, "PreviewChange", grantTo(role, x.u.ID, deviceRead(x.C)), "SCOPE_STALE")
	q = fresh()
	role = *x.commit(in.Request{Operation: "SetRolePermissions", ID: role.ID, ExpectedVersion: role.Version, PermissionCodes: []string{a.DeviceRead, a.GroupCreate}}).Role
	x.manage(x.admin, "CreateGrant", q, "PREVIEW_STALE")
	short := x.admin
	short.Principal.AbsoluteExpiresAt = time.Now().UTC().Add(350 * time.Millisecond)
	q = grantTo(role, x.u.ID, deviceRead(x.A))
	p := x.manage(short, "PreviewChange", q, "").Preview
	if p.ExpiresAt.After(short.Principal.AbsoluteExpiresAt) {
		t.Fatal("preview outlived session")
	}
	time.Sleep(time.Until(p.ExpiresAt.Add(20 * time.Millisecond)))
	q.PreviewToken = p.PreviewToken
	x.manage(x.admin, "CreateGrant", q, "PREVIEW_STALE")
	x.expectCount(grants, "SELECT count(*) FROM grants")
	x.commit(grantTo(role, x.u.ID, deviceRead(x.A)))
	x.selected("ListDevices", x.D2)
}

func TestDevicePolicyA15G09G10G12Transfer(t *testing.T) {
	x := policyFixture(t)
	role := x.role("配对维护", a.DeviceRead, a.MembershipManage)
	holder := x.commit(grantTo(role, x.u.ID, deviceBinding(a.DeviceRead, a.AllDevices), deviceMaintenance(
		devicePair(x.A, deviceCondition(a.SelectedDevices, x.D1, x.D2)),
		devicePair(x.B, deviceCondition(a.SelectedDevices, x.D3)),
		devicePair(x.C, deviceCondition(a.SelectedDevices, x.D4)),
	))).Grant
	for _, rpc := range []string{"ListDeviceGroups", "GetDeviceGroup"} {
		x.execute(x.member, rpc, "FORBIDDEN", nil)
	}
	x.execute(x.member, "ListMembershipOptions", "", func(v in.View, p in.Plan) error {
		if _, ok := p.Related[a.GroupRead]; ok {
			t.Fatal("I5 granted P11")
		}
		for group, want := range map[string][]string{x.A: {x.D1, x.D2}, x.B: {x.D3}, x.C: {x.D4}} {
			filter, args, err := scope.TransferPredicate(p, "d", 1, group, true)
			check(t, err)
			rows, e := v.Native().(*sql.Tx).QueryContext(ctx, "SELECT d.id FROM devices d WHERE "+filter+" ORDER BY d.id", args...)
			check(t, e)
			var got []string
			for rows.Next() {
				var id string
				check(t, rows.Scan(&id))
				got = append(got, id)
			}
			check(t, rows.Err())
			check(t, rows.Close())
			slices.Sort(want)
			if !slices.Equal(got, want) {
				t.Fatalf("paired transfer %s got %v want %v", group, got, want)
			}
		}
		return nil
	})
	x.inspect(x.admin, x.transfer(x.A, x.D3, true), false)
	x.inspect(x.admin, x.transfer(x.B, x.D1, true), false)
	x.inspect(x.admin, x.transfer(x.C, x.D4, true), true)
	x.inspect(x.admin, x.transfer(x.B, x.D3, false), true)
	x.inspect(x.admin, x.transfer(x.C, uuid.NewString(), true), false)
	q := x.transfer(x.A, x.D3, true)
	q.TargetRef.Domain = a.GroupDomain
	x.manage(x.admin, "InspectAccess", q, "INVALID_ARGUMENT")
	q = x.transfer(x.A, x.D3, true)
	q.Context[1].Value = d.Parameters{Identifier: &x.A}
	x.manage(x.admin, "InspectAccess", q, "INVALID_ARGUMENT")
	q.Context = q.Context[:1]
	x.manage(x.admin, "InspectAccess", q, "INVALID_ARGUMENT")
	q.Context = nil
	x.manage(x.admin, "InspectAccess", q, "INVALID_ARGUMENT")
	x.commit(in.Request{Operation: "RevokeGrant", ID: holder.ID, ExpectedVersion: 1})
	x.execute(x.member, "ListMembershipOptions", "FORBIDDEN", nil)

	// In addition to the independent condition test, exercise SQL before
	// applying the self-reference veto. The other read cannot supply P01.
	x.commit(grantTo(role, x.u.ID, deviceRead(x.B), deviceMaintenance(devicePair(x.B, deviceCondition(a.AllDevices)))))
	x.commit(grantTo(x.role("可查看 D3", a.DeviceRead), x.u.ID, deviceBinding(a.DeviceRead, a.SelectedDevices, x.D3)))
	x.execute(x.member, "PreviewMembership", "", func(v in.View, p in.Plan) error {
		if scope.Transfer(p, x.D3, x.a.ID, []string{x.B}, x.B, false) {
			t.Fatal("post-removal condition was bypassed")
		}
		for _, joining := range []bool{true, false} {
			filter, args, e := scope.TransferPredicate(p, "d", 2, x.B, joining)
			check(t, e)
			var got bool
			check(t, v.Native().(*sql.Tx).QueryRowContext(ctx, "SELECT "+filter+" FROM devices d WHERE d.id=$1", append([]any{x.D3}, args...)...).Scan(&got))
			if got != joining {
				t.Fatalf("transfer predicate joining=%v yielded %v", joining, got)
			}
		}
		return nil
	})
	x.inspect(x.admin, x.transfer(x.B, x.D3, false), false)
}

func TestDevicePolicyA16G11References(t *testing.T) {
	x := policyFixture(t)
	role := x.role("本人引用核对", a.DeviceRead, a.MembershipManage, a.DeviceImport)
	x.commit(grantTo(role, x.u.ID, deviceBinding(a.DeviceRead, a.AllDevices), deviceBinding(a.DeviceImport, a.CreatedDevices),
		deviceMaintenance(devicePair(x.A, deviceCondition(a.AllDevices)))))
	x.execute(x.member, "PreviewImport", "", nil)
	verify := func(label string, want bool) {
		t.Helper()
		for _, rpc := range []string{"ListMembershipOptions", "PreviewMembership", "ChangeMembership"} {
			x.execute(x.member, rpc, "", func(_ in.View, p in.Plan) error {
				if !scope.Transfer(p, x.D3, x.a.ID, []string{x.B}, x.A, true) {
					t.Fatal("incomplete maintenance grant")
				}
				blocked, actions, revision, e := p.Reference(a.DevicesByGroup, x.A)
				check(t, e)
				if blocked != want || revision == "" || want && len(actions) == 0 {
					t.Fatalf("%s blocked=%v wanted=%v actions=%v", label, blocked, want, actions)
				}
				_, _, _, e = p.Reference(a.TargetGroups, x.A)
				expect(t, e, "FORBIDDEN")
				return nil
			})
		}
		x.inspect(x.admin, x.transfer(x.A, x.D3, true), !want)
		t.Logf("K04 %s blocked=%v", label, want)
	}
	verify("I5 only", false)
	groupRole := x.role("组资料", a.GroupRead)
	x.commit(grantTo(groupRole, x.u.ID, deviceBinding(a.GroupRead, a.SelectedGroups, x.A)))
	verify("G2 only", false)
	editor := x.role("登记范围", a.DeviceRead, a.DeviceUpdate)
	draft := func() in.Request {
		return grantTo(editor, x.u.ID, deviceBinding(a.DeviceRead, a.AllDevices), deviceBinding(a.DeviceUpdate, a.DevicesByGroup, x.A, x.B))
	}
	foreign := draft()
	foreign.Subject = d.UserSubject(x.b.ID)
	x.commit(foreign)
	verify("other user's I4", false)
	impact := x.impact(draft())
	if !slices.Contains(impact.EffectiveRemoved, a.MembershipManage) {
		t.Fatal("new reference failed to restrict existing transfer")
	}
	g := x.commit(draft()).Grant
	verify("active multi-ID I4", true)
	x.commit(in.Request{Operation: "SuspendGrant", ID: g.ID, ExpectedVersion: 1})
	verify("suspended I4", true)
	impact = x.impact(in.Request{Operation: "RevokeGrant", ID: g.ID, ExpectedVersion: 2})
	if !slices.Contains(impact.EffectiveAdded, a.MembershipManage) {
		t.Fatal("revoking suspended reference failed to unblock transfer")
	}
	x.commit(in.Request{Operation: "RevokeGrant", ID: g.ID, ExpectedVersion: 2})
	verify("revoked I4", false)
	future := draft()
	start := time.Now().UTC().Add(time.Hour).Truncate(time.Microsecond)
	future.Draft.ValidFrom = &start
	impact = x.impact(future)
	if !slices.Contains(impact.EffectiveRemoved, a.MembershipManage) {
		t.Fatal("future reference ignored")
	}
	g = x.commit(future).Grant
	verify("future I4", true)
	x.commit(in.Request{Operation: "RevokeGrant", ID: g.ID, ExpectedVersion: 1})
	short := draft()
	end := time.Now().UTC().Add(700 * time.Millisecond).Truncate(time.Microsecond)
	short.Draft.ValidUntil = &end
	x.commit(short)
	time.Sleep(time.Until(end.Add(20 * time.Millisecond)))
	verify("expired I4", false)
	x.commit(draft())
	x.commit(in.Request{Operation: "DisableRole", ID: editor.ID, ExpectedVersion: editor.Version})
	verify("disabled role I4", true)
	editor = *x.commit(in.Request{Operation: "EnableRole", ID: editor.ID, ExpectedVersion: editor.Version + 1}).Role
	editor = *x.commit(in.Request{Operation: "SetRolePermissions", ID: editor.ID, ExpectedVersion: editor.Version, PermissionCodes: []string{a.DeviceRead}}).Role
	verify("retired I4", false)
	x.commit(in.Request{Operation: "SetRolePermissions", ID: editor.ID, ExpectedVersion: editor.Version, PermissionCodes: []string{a.DeviceRead, a.DeviceUpdate}})
	verify("new unconfirmed association", false)
	self := x.role("维护条件也受限", a.DeviceRead, a.MembershipManage)
	x.commit(grantTo(self, x.u.ID, deviceBinding(a.DeviceRead, a.AllDevices),
		deviceMaintenance(devicePair(x.C, deviceCondition(a.DevicesByGroup, x.A)))))
	verify("maintenance device-side I4", true)
}

func TestDevicePolicyA17G05InvalidReferences(t *testing.T) {
	x := policyFixture(t)
	partial := x.dataGrant(deviceRead(x.A, x.B))
	role := x.role("保留完整合取条件", a.DeviceRead)
	old := deviceRead(x.B)
	old.Groups[0].Conditions = append(old.Groups[0].Conditions, deviceCondition(a.SelectedDevices, x.D3, x.D4))
	old.Groups = append(old.Groups, d.Group{Conditions: []d.Condition{deviceCondition(a.SelectedDevices, x.D2)}})
	x.commit(grantTo(role, x.u.ID, old))
	x.exec("DELETE FROM device_group_members WHERE group_id=?", x.B)
	x.exec("UPDATE device_groups SET deleted_at=clock_timestamp(),deleted_by=? WHERE id=?", x.a.ID, x.B)
	replacement := uuid.NewString()
	x.exec("INSERT INTO device_groups(id,name,created_by,updated_by) VALUES(?,'实验室',?,?)", replacement, x.a.ID, x.a.ID)
	x.exec("INSERT INTO device_group_members(group_id,device_id,joined_by) VALUES(?,?,?)", replacement, x.D4, x.a.ID)
	x.exec("UPDATE device_scope_state SET revision=revision+1")
	x.selected("ListDevices", x.D1, x.D2)
	x.execute(x.member, "PreviewExport", "FORBIDDEN", nil)
	x.inspect(x.admin, x.target(a.DeviceRead, x.D4), false)
	grant := x.manage(x.admin, "GetGrant", in.Request{ID: partial.ID}, "").Grant
	if !slices.Contains(grant.Causes, "INVALID_SCOPE") {
		t.Fatal(grant.Causes)
	}
	x.manage(x.admin, "PreviewChange", grantTo(role, x.u.ID, deviceRead(x.A, x.B)), "SCOPE_STALE")
	x.exec("ALTER TABLE device_groups RENAME TO unavailable_groups")
	x.manage(x.admin, "InspectAccess", x.target(a.DeviceRead, x.D1), "DEPENDENCY_UNAVAILABLE")
	x.manage(x.admin, "GetGrant", in.Request{ID: partial.ID}, "DEPENDENCY_UNAVAILABLE")
	x.exec("ALTER TABLE unavailable_groups RENAME TO device_groups")
	x.selected("ListDevices", x.D1, x.D2)
}

func TestDevicePolicyA18SecurityAndAuthorization(t *testing.T) {
	x := policyFixture(t)
	_, before, err := x.service.Status(ctx)
	check(t, err)
	viewer := x.seed("reader", false, d.Enabled, true)
	who := x.device(viewer)
	r := x.role("账号维护", a.UserRead, a.UserUpdate)
	x.commit(grantTo(r, viewer.ID, usersBy(a.UserRead, a.AllUsers), usersBy(a.UserUpdate, a.AllUsers)))
	stale := x.auth(who, in.UpdateUser, x.u.ID)
	member := x.role("分组维护", a.DeviceRead, a.MembershipManage)
	holder := x.commit(grantTo(member, x.u.ID, deviceBinding(a.DeviceRead, a.AllDevices),
		deviceMaintenance(devicePair(x.A, deviceCondition(a.AllDevices))))).Grant
	rows := x.list(who, in.Query{Page: 1, PageSize: 20}, "")
	if slices.ContainsFunc(rows.Users, func(u in.User) bool { return u.ID == x.u.ID }) {
		t.Fatal("protected target visible")
	}
	_, err = x.service.UpdateUser(ctx, next(stale), x.u.ID, x.u.Version, in.Update{DisplayName: ptr("接管")})
	expect(t, err, "TARGET_NOT_FOUND")
	_, after, err := x.service.Status(ctx)
	check(t, err)
	if after != before || after != 2 {
		t.Fatalf("maintenance changed %d to %d", before, after)
	}
	authorizations := x.seed("authorize-audit", false, d.Enabled, true)
	security := x.seed("security-audit", false, d.Enabled, true)
	x.grant(authorizations, "审计授权", a.AuditAuthorizationRead)
	x.grant(security, "审计安全", a.AuditSecurityRead)
	auth, sec := x.device(authorizations), x.device(security)
	x.execute(sec, "ListDevices", "FORBIDDEN", nil)
	x.execute(auth, "ListDevices", "FORBIDDEN", nil)
	history := x.role("设备历史", a.DeviceRead, a.DeviceHistory, a.DeviceUpdate)
	x.commit(grantTo(history, x.u.ID, deviceBinding(a.DeviceRead, a.AllDevices),
		deviceBinding(a.DeviceHistory, a.AllDevices), deviceBinding(a.DeviceUpdate, a.AllDevices)))
	mark := x.update(x.D1, "")
	var prior bool
	guard := "SELECT module_change_audited(?,?,?,?,?)"
	check(t, x.runtime.Raw(guard, x.u.ID, a.DeviceUpdate, x.D1, mark.VersionBefore, mark.VersionAfter).Scan(&prior).Error)
	if prior {
		t.Fatal("audit guard accepted a different transaction")
	}
	if x.catalog.Raw(guard, x.u.ID, a.DeviceUpdate, x.D1, mark.VersionBefore, mark.VersionAfter).Scan(&prior).Error == nil {
		t.Fatal("catalog can access the audit guard")
	}
	securityFilter := in.Request{Category: "AUDIT_CATEGORY_SECURITY", Action: a.DeviceUpdate, OperationID: mark.OperationID,
		ItemID: mark.ItemID, BatchID: mark.BatchID, TargetType: a.DeviceDomain, TargetID: x.D1,
		SubjectID: x.u.ID, SubjectKind: d.UserKind, SubjectIssuer: "identity"}
	authFilter := in.Request{Category: "AUDIT_CATEGORY_AUTHORIZATION", Action: "CreateGrant", TargetType: "GRANT", TargetID: holder.ID}
	for _, probe := range []struct {
		allowed, denied in.Meta
		filter          in.Request
	}{{sec, auth, securityFilter}, {auth, sec, authFilter}} {
		x.manage(probe.denied, "ListAuthorizationAudits", probe.filter, "FORBIDDEN")
		x.manage(x.member, "ListAuthorizationAudits", probe.filter, "FORBIDDEN")
		list := x.manage(probe.allowed, "ListAuthorizationAudits", probe.filter, "")
		if len(list.Events) != 1 {
			t.Fatalf("%s got %d events", probe.filter.Action, list.Total)
		}
		q := in.Request{ID: list.Events[0].ID}
		x.manage(probe.denied, "GetAuthorizationAudit", q, "TARGET_NOT_FOUND")
		x.manage(x.member, "GetAuthorizationAudit", q, "FORBIDDEN")
		detail := x.manage(probe.allowed, "GetAuthorizationAudit", q, "").Event
		if detail.Category != probe.filter.Category || detail.TargetID != probe.filter.TargetID || detail.Action != probe.filter.Action {
			t.Fatal("audit category or target mismatch")
		}
		if probe.filter.ItemID != "" && (detail.Source != "MODULE" || detail.OperationID != mark.OperationID || detail.ItemID != mark.ItemID || detail.BatchID != mark.BatchID ||
			detail.VersionBefore == nil || detail.VersionAfter == nil || *detail.VersionAfter != mark.VersionAfter || *detail.VersionBefore != mark.VersionBefore || !strings.Contains(detail.ChangeSummary, "remark") || strings.Contains(detail.ChangeSummary, "测试修改")) {
			t.Fatal("audit projection mismatch")
		}
	}
	securityFilter.OperationID = uuid.NewString()
	if x.manage(sec, "ListAuthorizationAudits", securityFilter, "").Total != 0 {
		t.Fatal("operation ID ignored")
	}
	restore := x.reject("audit_logs", "WHEN (NEW.action='device.item.update' AND NEW.result='SUCCESS')")
	x.update(x.D1, "DEPENDENCY_UNAVAILABLE")
	restore()
	taskRecorder, ok := x.service.(in.TaskRecorder)
	if !ok {
		t.Fatal("missing task recorder")
	}
	task := in.ModuleResult{OperationID: uuid.NewString(), TargetID: uuid.NewString(), TargetType: "EXPORT", Category: "AUTHORIZATION", Summary: "DENIED"}
	taskRecorder.RecordTask(ctx, d.UserSubject(x.u.ID), deviceRPC+"StartExport", task)
	task.Summary = "SUCCESS"
	taskRecorder.RecordTask(ctx, d.UserSubject(x.u.ID), deviceRPC+"StartExport", task)
	x.expectCount(1, "SELECT count(*) FROM audit_logs WHERE operation_id=?", task.OperationID)
	x.expectCount(1, "SELECT count(*) FROM audit_logs WHERE operation_id=? AND result='FAILURE' AND category='SECURITY' AND source='MODULE' AND reason='DENIED'", task.OperationID)
}

func TestDevicePolicyV02V03Reinstallation(t *testing.T) {
	x := policyFixture(t)
	r := x.role("混合装配", a.RoleRead, a.DeviceRead)
	holder := x.commit(grantTo(r, x.u.ID, deviceRead(x.A))).Grant
	x.selected("ListDevices", x.D1, x.D2)
	rev := x.revision()
	for range 2 {
		check(t, identity.SyncCatalog(ctx, x.catalog, x.config.Extensions, nil, nil))
		x.expectCount(rev, "SELECT revision FROM authorization_state")
		x.expectCount(1, "SELECT count(*) FROM grants WHERE id=? AND version=1", holder.ID)
		x.expectCount(51, "SELECT count(*) FROM permissions WHERE module='device' AND status='ACTIVE'")
	}
	// Two additional modules share the same local method name and target
	// reference. Only the full RPC can select the corresponding action.
	sample := func(name string) in.Extension {
		code := name + ".asset.read"
		return in.Extension{Definition: a.Module{Module: name, Version: 1, Permissions: []a.Permission{{Module: name, Code: code, Name: "查阅", Version: 1, SubjectKinds: []string{a.UserKind}}}, RPCs: map[string]string{"/" + name + ".v1.Asset/ListDevices": code}}}
	}
	others := []in.Extension{sample("alpha"), sample("beta")}
	all := append(slices.Clone(others), scope.Extension())
	install := func(extensions []in.Extension, removed ...string) {
		check(t, identity.SyncCatalog(ctx, x.catalog, extensions, removed, nil))
		x.config.Extensions = extensions
		x.service = x.makeService(x.runtime, redisClient)
		if !x.service.CatalogReady(ctx) {
			t.Fatal("catalog is not ready")
		}
		x.admin = x.device(x.a)
		x.member = x.device(x.u)
	}
	install(all)
	automatic := func() {
		t.Helper()
		for _, name := range []string{"alpha", "beta"} {
			code := name + ".asset.read"
			if !slices.Contains(x.admin.Principal.Permissions, code) {
				t.Fatalf("installed permission not visible in the original account: %s", code)
			}
			called := false
			trace := in.WithAudit(ctx, uuid.NewString(), uuid.NewString(), "asset", x.D1)
			err := x.service.Execute(trace, d.UserSubject(x.a.ID), x.admin.Principal.AuthVersion, "/"+name+".v1.Asset/ListDevices", false, func(_ in.View, p in.Plan) error {
				called = true
				if p.PermissionCode != code || len(p.Branches) != 1 || p.Branches[0].Role.Code != a.SuperRole || p.Branches[0].GrantID == "" {
					t.Fatal("missing managed grant for", code)
				}
				return nil
			})
			check(t, err)
			if !called {
				t.Fatal("managed action not dispatched", code)
			}
		}
	}
	automatic()
	x.grant(x.u, "模块甲", "alpha.asset.read")
	probe := func() {
		t.Helper()
		x.manage(x.member, "ListRoles", in.Request{}, "")
		sub := d.UserSubject(x.u.ID)
		trace := in.WithAudit(ctx, uuid.NewString(), uuid.NewString(), "asset", x.D1)
		for _, name := range []string{"alpha", "beta"} {
			called := false
			err := x.service.Execute(trace, sub, x.member.Principal.AuthVersion, "/"+name+".v1.Asset/ListDevices", false, func(_ in.View, p in.Plan) error {
				called = true
				if p.PermissionCode != name+".asset.read" || len(p.Related) > 0 {
					t.Fatal("shared local RPC leaked plans")
				}
				return nil
			})
			if name == "alpha" {
				check(t, err)
			} else {
				expect(t, err, "FORBIDDEN")
			}
			if called != (name == "alpha") {
				t.Fatal(name, "improper RPC dispatch")
			}
		}
	}
	probe()
	x.selected("ListDevices", x.D1, x.D2)
	if identity.SyncCatalog(ctx, x.catalog, others, nil, nil) == nil {
		t.Fatal("implicit device retirement accepted")
	}
	install(others, "device")
	automatic()
	if slices.Contains(x.admin.Principal.Permissions, a.DeviceRead) {
		t.Fatal("retired module still granted")
	}
	probe()
	x.execute(x.member, "ListDevices", "FORBIDDEN", nil)
	x.expectCount(0, "SELECT count(*) FROM permissions WHERE module='device' AND status='ACTIVE'")
	x.expectCount(1, "SELECT count(*) FROM role_permissions WHERE id=? AND retired_at IS NOT NULL", r.Associations[a.DeviceRead])
	install(all)
	automatic()
	x.execute(x.admin, "ListDevices", "", nil)
	x.inspect(x.admin, in.Request{Subject: d.UserSubject(x.a.ID), PermissionCode: a.DeviceRead, TargetRef: &d.TargetRef{Domain: a.DeviceDomain, ID: x.D1}}, true)
	probe()
	x.execute(x.member, "ListDevices", "FORBIDDEN", nil)
	updated := x.commit(in.Request{Operation: "SetRolePermissions", ID: r.ID, ExpectedVersion: r.Version, PermissionCodes: []string{a.RoleRead, a.DeviceRead}}).Role
	if updated.Associations[a.DeviceRead] == r.Associations[a.DeviceRead] || updated.Associations[a.RoleRead] != r.Associations[a.RoleRead] {
		t.Fatal("invalid association lifecycle")
	}
	x.execute(x.member, "ListDevices", "FORBIDDEN", nil)
	x.commit(in.Request{Operation: "ReplaceGrant", ID: holder.ID, ExpectedVersion: holder.Version, Draft: grantTo(*updated, x.u.ID, deviceRead(x.A)).Draft})
	x.selected("ListDevices", x.D1, x.D2)
	probe()
}

// D22-D24 must work without D16 or D17, while preserving the exact I5/I2
// pairing and binding the confirmation to the displayed group name.
func TestDevicePolicyG12RestrictedMembership(t *testing.T) {
	x := coreSetup(t)
	holder := x.commit(grantTo(x.role("限定单组单台", a.DeviceRead, a.MembershipManage), x.u.ID, deviceBinding(a.DeviceRead, a.AllDevices),
		deviceMaintenance(devicePair(x.C, deviceCondition(a.SelectedDevices, x.D4))))).Grant
	x.allow(x.b, "组管理员", a.GroupRead, a.GroupUpdate, a.GroupDelete)
	x.call(x.member, &pb.ListDeviceGroupsRequest{}, "FORBIDDEN")
	x.call(x.member, &pb.GetDeviceGroupRequest{GroupId: x.C}, "FORBIDDEN")
	groups := x.call(x.member, &pb.ListMembershipOptionsRequest{}, "").(*pb.ListMembershipOptionsResponse)
	if groups.Total != 1 || len(groups.Groups) != 1 || groups.Groups[0].GroupId != x.C {
		t.Fatal("unrelated groups offered")
	}
	x.call(x.member, &pb.ListMembershipOptionsRequest{GroupId: &x.A, Joining: true}, "TARGET_NOT_FOUND")
	options := x.call(x.member, &pb.ListMembershipOptionsRequest{GroupId: &x.C, Joining: true}, "").(*pb.ListMembershipOptionsResponse)
	if options.Total != 1 || len(options.Devices) != 1 || options.Devices[0].DeviceId != x.D4 {
		t.Fatal("unrelated devices offered")
	}
	stale := x.members(x.member, true, x.C, x.coreList(x.D4)...)
	x.call(x.second, &pb.UpdateDeviceGroupRequest{OperationId: uuid.NewString(), GroupId: x.C, ExpectedVersion: 1, Name: "仅限四号"}, "")
	failed := x.checkBatch(x.member, stale, 0, 1, 0)
	if failed.Items[0].GetReasonCode() != "PREVIEW_STALE" {
		t.Fatal(failed.Items[0].GetReasonCode())
	}
	x.checkBatch(x.member, x.members(x.member, true, x.C, x.coreList(x.D4)...), 1, 0, 0)
	x.call(x.second, &pb.PreviewGroupDeletionRequest{GroupId: x.C, ExpectedVersion: 2, ExpectedMemberRevision: 2}, "STATE_CONFLICT")
	x.checkBatch(x.member, x.members(x.member, false, x.C, x.coreTarget(x.D4, 1, 2)), 1, 0, 0)
	denied := x.members(x.member, true, x.C, x.coreTarget(x.D4, 1, 3))
	x.commit(in.Request{Operation: "RevokeGrant", ID: holder.ID, ExpectedVersion: 1})
	x.call(x.member, denied, "FORBIDDEN")
	x.call(x.member, &pb.ListMembershipOptionsRequest{}, "FORBIDDEN")
	del := x.call(x.second, &pb.PreviewGroupDeletionRequest{GroupId: x.C, ExpectedVersion: 2, ExpectedMemberRevision: 3}, "").(*pb.PreviewGroupDeletionResponse)
	x.call(x.second, &pb.DeleteDeviceGroupRequest{OperationId: uuid.NewString(), PreviewToken: del.Preview.PreviewToken}, "")
	x.expectCount(1, "SELECT count(*) FROM devices WHERE id=? AND deleted_at IS NULL AND version=1 AND membership_version=3", x.D4)
}

func (x *deviceFixture) policyModels() (string, string) {
	x.t.Helper()
	one, two := uuid.NewString(), uuid.NewString()
	for id, code := range map[string]string{one: "M1", two: "M2"} {
		x.exec("INSERT INTO device_models(id,code,name,type_id,manufacturer,vendor_model,status,created_by,updated_by) VALUES(?,?,?,?,?,?, 'ENABLED',?,?)", id, code, code, x.DeviceTypeID, "示例厂", code, x.a.ID, x.a.ID)
	}
	check(x.t, x.maintenance.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("UPDATE devices SET model_id=?,direct_type_id=NULL WHERE id IN (?,?)", one, x.D1, x.D2).Error; err != nil {
			return err
		}
		return tx.Exec(`INSERT INTO device_events(device_id,event_type,actor_id,actor_name,source,changes,version,membership_version,operation_id,request_id,client_request_id)
            SELECT id,'BIND_MODEL',?,'样本管理','MANUAL','[]',version,membership_version,gen_random_uuid(),gen_random_uuid(),gen_random_uuid() FROM devices WHERE model_id=?`, x.a.ID, one).Error
	}))
	return one, two
}

// A scoped source depends on its own read branch. A permission in another
// grant cannot complete a missing dependency, even for the same recipient.
func TestDevicePolicyCatalogA02A06A07(t *testing.T) {
	x := policyFixture(t)
	m1, m2 := x.policyModels()
	restricted := x.role("关联实物", a.DeviceRead, a.MaterialPreview, a.ReplaceModel)
	independent := x.role("独立型号", a.ModelRead, a.MaterialPreview)
	l1, l2 := deviceBinding(a.MaterialPreview, a.ModelLibrary), deviceBinding(a.MaterialPreview, a.ModelViaDevice)
	both := l1
	both.Groups = append(slices.Clone(l1.Groups), l2.Groups...)
	replace := deviceBinding(a.ReplaceModel, a.DevicesByGroup, x.A)
	for _, q := range []in.Request{
		grantTo(restricted, x.u.ID, deviceRead(x.B), l1, replace),
		grantTo(independent, x.u.ID, l2),
		grantTo(independent, x.u.ID, both),
	} {
		x.manage(x.admin, "PreviewChange", q, "INVALID_ARGUMENT")
	}
	for _, codes := range [][]string{{a.MaterialDownload}, {a.MaterialHistory}, {a.MaterialPreview}, {a.BindModel}, {a.DeviceRead, a.BatchBindModel}, {a.ModelCorrect}} {
		x.manage(x.admin, "PreviewChange", in.Request{ID: independent.ID, Operation: "SetRolePermissions", PermissionCodes: codes, ExpectedVersion: independent.Version, Reason: "依赖缺失"}, "INVALID_ARGUMENT")
	}
	x.commit(grantTo(restricted, x.u.ID, deviceRead(x.B), l2, replace))
	x.commit(grantTo(x.role("另一条读权", a.DeviceRead), x.u.ID, deviceRead(x.A)))
	x.selected("PreviewModelReplacement", x.D2)
	for _, row := range []struct {
		source, id, model string
		allowed           bool
	}{
		{"L2", x.D1, m1, false}, {"L2", x.D2, m1, true}, {"L2", x.D3, m1, false}, {"L2", x.D2, m2, false}, {"L1", "", m1, false},
	} {
		x.execute(x.member, "GetLinkedModel", "", func(v in.View, p in.Plan) error {
			q, err := scope.MaterialAccess(ctx, v, p.Related[a.MaterialPreview], row.source, row.id, row.model, false)
			if (len(q.Branches) > 0) != row.allowed {
				t.Fatal("stitched read", row)
			}
			return err
		})
	}
	for _, id := range []string{x.D1, x.D2, x.D3} {
		q := x.target(a.ReplaceModel, id)
		x.manage(x.admin, "InspectAccess", q, "INVALID_ARGUMENT")
		q.Context = []d.ContextValue{{Name: "model_id", Value: d.Parameters{Identifier: &m2}}}
		x.inspect(x.admin, q, id == x.D2)
		q.Context[0].Value.Identifier = &m1
		x.inspect(x.admin, q, false)
	}
}

func TestDevicePolicyCatalogA08A09Impact(t *testing.T) {
	x := policyFixture(t)
	m1, _ := x.policyModels()
	role := x.role("经设备读取", a.DeviceRead, a.MaterialDownload)
	link := deviceBinding(a.MaterialDownload, a.ModelViaDevice)
	g1 := x.commit(grantTo(role, x.u.ID, deviceRead(x.A), link)).Grant
	g2 := x.commit(grantTo(role, x.u.ID, deviceRead(x.B), link)).Grant
	p := x.impact(in.Request{Operation: "RevokeGrant", ID: g1.ID, ExpectedVersion: 1})
	if slices.Contains(p.EffectiveRemoved, a.MaterialDownload) || !strings.Contains(strings.Join(p.Warnings, " "), "访问来源减少") {
		t.Fatal("one model still covered by D2", p.EffectiveRemoved, p.Warnings)
	}
	q := in.Request{Operation: "BatchRevokeGrants", Items: []in.GrantVersion{{ID: g1.ID, ExpectedVersion: 1}, {ID: g2.ID, ExpectedVersion: 1}}}
	if p = x.impact(q); !slices.Contains(p.EffectiveRemoved, a.MaterialDownload) {
		t.Fatal("last route to M1 not reported", p.EffectiveRemoved, p.Warnings)
	}
	x.commit(q)
	role = x.role("历史资料", a.ModelRead, a.MaterialDownload, a.MaterialHistory)
	x.commit(grantTo(role, x.u.ID, deviceBinding(a.MaterialDownload, a.ModelLibrary), deviceBinding(a.MaterialHistory, a.ModelLibrary)))
	q = in.Request{Operation: "SetRolePermissions", ID: role.ID, ExpectedVersion: role.Version, PermissionCodes: []string{a.ModelRead, a.MaterialDownload}}
	if p = x.impact(q); !slices.Contains(p.EffectiveRemoved, a.MaterialDownload) || !slices.Contains(p.EffectiveRemoved, a.MaterialHistory) {
		t.Fatal("historical purpose loss not reported", p.EffectiveRemoved, p.Warnings)
	}
	x.commit(q)
	x.commit(grantTo(x.role("独立历史元数据", a.ModelRead, a.MaterialHistory), x.u.ID, deviceBinding(a.MaterialHistory, a.ModelLibrary)))
	x.execute(x.member, "ListDownloadMaterials", "", func(v in.View, p in.Plan) error {
		for _, history := range []bool{false, true} {
			chosen, err := scope.MaterialAccess(ctx, v, p, "L1", "", m1, history)
			check(t, err)
			if (len(chosen.Branches) > 0) == history {
				t.Fatal("stitched old content from two grants", history)
			}
		}
		return nil
	})
}

func TestDevicePolicyCatalogA14GlobalTarget(t *testing.T) {
	x := policyFixture(t)
	m1, _ := x.policyModels()
	other, parent := uuid.NewString(), uuid.NewString()
	x.exec("INSERT INTO device_types(id,name,enabled,created_by,updated_by) VALUES(?, '可用目标',true,?,?),(?, '停用祖先',false,?,?)", other, x.a.ID, x.a.ID, parent, x.a.ID, x.a.ID)
	x.exec("UPDATE device_types SET parent_id=? WHERE id=?", parent, x.DeviceTypeID)
	x.grant(x.u, "移动及调类", a.TypeRead, a.TypeMove, a.ModelRead, a.ModelClassify)
	x.grant(x.u, "独立启用", a.TypeRead, a.TypeEnable, a.ModelRead, a.ModelEnable)
	move := in.Request{Subject: d.UserSubject(x.u.ID), PermissionCode: a.TypeMove, TargetRef: &d.TargetRef{Domain: a.TypeDomain, ID: x.DeviceTypeID},
		Context: []d.ContextValue{{Name: "to_root", Value: d.Parameters{Boolean: boolRef(true)}}}}
	classify := in.Request{Subject: d.UserSubject(x.u.ID), PermissionCode: a.ModelClassify, TargetRef: &d.TargetRef{Domain: a.ModelDomain, ID: m1},
		Context: []d.ContextValue{{Name: "type_id", Value: d.Parameters{Identifier: &other}}}}
	for _, q := range []in.Request{move, classify} {
		x.inspect(x.admin, q, false)
		q.Context = nil
		x.manage(x.admin, "InspectAccess", q, "INVALID_ARGUMENT")
		q.TargetRef = nil
		result := x.manage(x.admin, "InspectAccess", q, "").Inspection
		if !slices.Contains(result.ReasonCodes, "FEATURE_ONLY") {
			t.Fatal("missing global-only warning", result.ReasonCodes)
		}
	}
	x.grant(x.u, "同一来源", a.TypeRead, a.TypeEnable, a.TypeMove, a.ModelRead, a.ModelEnable, a.ModelClassify)
	x.inspect(x.admin, move, true)
	x.inspect(x.admin, classify, true)
}

// A dependency failure must not become a false denial or a zero-impact preview.
func TestDevicePolicyCatalogA15MissingFacts(t *testing.T) {
	x := policyFixture(t)
	_, m2 := x.policyModels()
	role := x.role("校正与资料", a.DeviceRead, a.ReplaceModel, a.MaterialDownload)
	g := x.commit(grantTo(role, x.u.ID, deviceRead(x.A), deviceBinding(a.ReplaceModel, a.AllDevices), deviceBinding(a.MaterialDownload, a.ModelViaDevice))).Grant
	inspect := x.target(a.ReplaceModel, x.D1)
	inspect.Context = []d.ContextValue{{Name: "model_id", Value: d.Parameters{Identifier: &m2}}}
	x.inspect(x.admin, inspect, true)
	// The private schema is discarded with the fixture.
	x.exec("REVOKE SELECT ON device_model_view FROM stone_app")
	x.manage(x.admin, "InspectAccess", inspect, "DEPENDENCY_UNAVAILABLE")
	x.exec("REVOKE SELECT ON device_models FROM stone_app")
	x.manage(x.admin, "PreviewChange", in.Request{Operation: "RevokeGrant", ID: g.ID, ExpectedVersion: g.Version, Reason: "核对影响"}, "DEPENDENCY_UNAVAILABLE")
}

func TestDevicePolicyCatalogRoleCounts(t *testing.T) {
	x := policyFixture(t)
	global := x.role("核算全局", a.ModelRead)
	scoped := x.role("核算条件", a.DeviceRead, a.MaterialPreview)
	x.commit(grantTo(global, x.u.ID))
	link := deviceBinding(a.MaterialPreview, a.ModelViaDevice)
	combined := deviceRead(x.A)
	combined.Groups = append(combined.Groups, deviceRead(x.B).Groups...)
	g := x.commit(grantTo(scoped, x.u.ID, combined, link)).Grant
	x.commit(grantTo(scoped, x.u.ID, deviceRead(x.B), link))
	assert := func(count int64) {
		t.Helper()
		page := x.manage(x.admin, "ListRoles", in.Request{Keyword: "核算", Page: 1, PageSize: 20}, "")
		if len(page.Roles) != 2 {
			t.Fatal("role page size", len(page.Roles))
		}
		for _, role := range page.Roles {
			expected := map[string]int64{global.ID: 1, scoped.ID: count}[role.ID]
			detail := x.manage(x.admin, "GetRole", in.Request{ID: role.ID}, "").Role
			if role.EffectiveGrantCount != expected || detail.EffectiveGrantCount != expected {
				t.Fatalf("%s grants: list=%d detail=%d want=%d", role.Name, role.EffectiveGrantCount, detail.EffectiveGrantCount, expected)
			}
		}
	}
	assert(2)
	x.commit(in.Request{Operation: "SuspendGrant", ID: g.ID, ExpectedVersion: g.Version})
	assert(1)
	// Retire all scoped associations, then introduce an unaccepted global
	// permission. The old groups must not supply either generation.
	x.commit(in.Request{Operation: "SetRolePermissions", ID: scoped.ID, ExpectedVersion: scoped.Version, PermissionCodes: []string{a.TypeRead}})
	assert(0)
}
