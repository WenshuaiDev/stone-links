//go:build integration

package integration

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"stone-links/server/internal/access"
	d "stone-links/server/internal/modules/identity/domain"
	in "stone-links/server/internal/modules/identity/port/inbound"
)

const updateCode = "identity.user.update"

func (f *fixture) manage(who in.Meta, op string, q in.Request, want string) in.Response {
	f.t.Helper()
	m := next(who)
	r, e := f.service.Manage(ctx, m, op, q)
	expect(f.t, e, want)
	f.t.Logf("%s request=%s client=%s result=%s", op, m.RequestID, m.ClientRequestID, reasonOf(e))
	return r
}
func (f *fixture) confirm(q in.Request) in.Request {
	f.t.Helper()
	if q.Reason == "" {
		q.Reason = "验收授权说明"
	}
	r := f.manage(f.admin, "PreviewChange", q, "")
	if r.Preview == nil || len(r.Preview.PreviewToken) != 43 || r.Preview.ExpiresAt.Before(time.Now().Add(-time.Second)) {
		f.t.Fatal("missing preview")
	}
	q.PreviewToken = r.Preview.PreviewToken
	return q
}
func (f *fixture) commit(q in.Request) in.Response {
	f.t.Helper()
	q = f.confirm(q)
	return f.manage(f.admin, q.Operation, q, "")
}
func (f *fixture) role(name string, codes ...string) d.Role {
	f.t.Helper()
	r := f.manage(f.admin, "CreateRole", in.Request{Name: &name}, "")
	return *f.commit(in.Request{Operation: "SetRolePermissions", ID: r.Role.ID, ExpectedVersion: 1, PermissionCodes: codes}).Role
}
func selected(code string, ids ...string) d.Binding {
	return d.Binding{PermissionCode: code, Mode: d.Scoped, Groups: []d.Group{{Conditions: []d.Condition{{ScopeCode: access.SelectedUsers, ScopeVersion: 2, Parameters: d.Parameters{IdentifierList: &d.Values{Values: ids}}}}}}}
}
func usersBy(code, scope string) d.Binding {
	return d.Binding{PermissionCode: code, Mode: d.Scoped, Groups: []d.Group{{Conditions: []d.Condition{{ScopeCode: scope, ScopeVersion: map[bool]int32{true: 1, false: 2}[scope == access.AllAccounts], Parameters: d.Parameters{None: &struct{}{}}}}}}}
}
func scopesFor(role d.Role, bindings ...d.Binding) []d.GrantScope {
	var scopes []d.GrantScope
	for _, b := range bindings {
		if b.Mode != d.Global {
			scopes = append(scopes, d.GrantScope{RolePermissionID: role.Associations[b.PermissionCode], Groups: b.Groups})
		}
	}
	return scopes
}
func grantTo(role d.Role, id string, bindings ...d.Binding) in.Request {
	return in.Request{Operation: "CreateGrant", Subject: d.UserSubject(id), Draft: d.Draft{RoleID: role.ID, ExpectedRoleVersion: role.Version, Scopes: scopesFor(role, bindings...)}, Reason: "按职责授权"}
}
func (f *fixture) list(who in.Meta, q in.Query, want string) in.List {
	f.t.Helper()
	m := next(who)
	p, e := f.service.Authenticate(ctx, m, in.ListUsers, "")
	if e == nil {
		m.Principal = p
		var r in.List
		r, e = f.service.ListUsers(ctx, m, q)
		expect(f.t, e, want)
		return r
	}
	expect(f.t, e, want)
	return in.List{}
}
func TestUS01To10S2Delegation(t *testing.T) {
	f := installed(t)
	if !f.service.CatalogReady(ctx) {
		t.Fatal("baseline catalog not ready")
	}
	other := f.device(f.u)
	ids := make([]string, 45)
	for i := range ids {
		user := f.seed(fmt.Sprintf("u%02d", i+1), false, d.Enabled, true)
		ids[i] = user.ID
	}
	f.exec("UPDATE users SET created_at='2026-12-20T12:00:00Z' WHERE id IN ?", ids)
	f.exec("UPDATE users SET display_name='同名' WHERE id IN ?", []string{ids[8], ids[20]})
	page := in.Query{Page: 1, PageSize: 20}
	f.list(f.member, page, "FORBIDDEN")
	rw := f.role("资料维护员", access.UserRead, updateCode)
	ro := f.role("只读", access.UserRead)
	g1 := f.commit(grantTo(rw, f.u.ID, selected(access.UserRead, ids[:10]...), selected(updateCode, ids[:10]...))).Grant
	g2 := f.commit(grantTo(ro, f.u.ID, selected(access.UserRead, ids[10:30]...))).Grant
	g3 := f.commit(grantTo(ro, f.u.ID, selected(access.UserRead, ids[4]))).Grant
	expected := slices.Clone(ids[:30])
	slices.Sort(expected)
	slices.Reverse(expected)
	for _, who := range []in.Meta{f.member, other} {
		var actual []string
		for i, n := range []int{20, 10, 0} {
			page.Page = int32(i + 1)
			r := f.list(who, page, "")
			if r.Total != 30 || len(r.Users) != n {
				t.Fatal("incorrect visibility count", r.Total, len(r.Users))
			}
			for _, u := range r.Users {
				if len(u.Roles) != 0 || slices.Contains(u.AllowedActions, updateCode) != slices.Contains(ids[:10], u.ID) {
					t.Fatal("incorrect action or role disclosure", u.ID)
				}
				actual = append(actual, u.ID)
			}
		}
		if !slices.Equal(actual, expected) {
			t.Fatal("wrong visible keys")
		}
		t.Logf("S2 ordered read=%v write=%v", actual, ids[:10])
	}
	page.Page = 1
	for key, n := range map[string]int64{"u05": 1, "u15": 1, "u35": 0, "同名": 2, "%": 0, "_": 0} {
		page.Keyword = key
		if f.list(f.member, page, "").Total != n {
			t.Fatal("scope search", key)
		}
	}
	page.Keyword = ""
	page.RoleID = rw.ID
	f.list(f.member, page, "FORBIDDEN")
	if f.list(f.admin, page, "").Total != 1 {
		t.Fatal("effective role filter")
	}
	page.RoleID = ""
	for _, id := range []string{ids[34], f.u.ID, f.a.ID, f.h.ID, uuid.NewString()} {
		_, e := f.service.GetUser(ctx, f.auth(f.member, in.GetUser, id), id)
		expect(t, e, "TARGET_NOT_FOUND")
	}
	for i, id := range []string{ids[4], ids[14], ids[34]} {
		q := in.Request{Subject: d.UserSubject(f.u.ID), PermissionCode: updateCode, TargetRef: &d.TargetRef{Domain: access.UserDomain, ID: id}}
		inspection := f.manage(f.admin, "InspectAccess", q, "").Inspection
		if (inspection.Decision == "INSPECTION_DECISION_ALLOW") != (i == 0) {
			t.Fatal("incorrect simulated update")
		}
		if i == 0 {
			q.PermissionCode = access.UserRead
			if len(f.manage(f.admin, "InspectAccess", q, "").Inspection.MatchedSources) != 2 {
				t.Fatal("U05 read sources")
			}
		}
		_, e := f.service.UpdateUser(ctx, f.auth(f.member, in.UpdateUser, id), id, 1, in.Update{DisplayName: ptr("范围内修改")})
		if i == 0 {
			check(t, e)
		} else {
			expect(t, e, "TARGET_NOT_FOUND")
			f.versions(id, 1, 1)
		}
	}
	stale := f.auth(f.member, in.UpdateUser, ids[4])
	sensitive := f.role("保护对象", access.GrantSuspend)
	control := f.commit(grantTo(sensitive, ids[4])).Grant
	_, e := f.service.UpdateUser(ctx, next(stale), ids[4], 2, in.Update{DisplayName: ptr("不可修改")})
	expect(t, e, "TARGET_NOT_FOUND")
	check(t, f.revokeAs(next(f.admin), control.ID))
	if f.list(other, page, "").Total != 30 {
		t.Fatal("scope did not follow control permissions")
	}
	f.commit(in.Request{Operation: "RevokeGrant", ID: g1.ID, ExpectedVersion: 1})
	_, e = f.service.UpdateUser(ctx, next(stale), ids[4], 4, in.Update{DisplayName: ptr("迟到编辑")})
	expect(t, e, "FORBIDDEN")
	page.PageSize = 50
	remaining := f.list(other, page, "")
	if remaining.Total != 21 {
		t.Fatal("lost independent grants", remaining.Total)
	}
	for _, u := range remaining.Users {
		if slices.Contains(u.AllowedActions, updateCode) {
			t.Fatal("edit resurrected")
		}
	}
	f.commit(in.Request{Operation: "BatchRevokeGrants", Items: []in.GrantVersion{{ID: g2.ID, ExpectedVersion: 1}, {ID: g3.ID, ExpectedVersion: 1}}})
	f.list(f.member, page, "FORBIDDEN")
	f.list(other, page, "FORBIDDEN")
	f.versions(f.u.ID, 1, 1)
	f.auth(f.member, in.GetMe, "")
}
func TestUS06S3CreatedByAndStatus(t *testing.T) {
	f := d1(t)
	creator := f.role("用户维护", access.UserRead, access.UserCreate, "identity.user.enable", "identity.user.disable", "identity.user.revoke_sessions")
	bindings := []d.Binding{usersBy(access.UserRead, access.CreatedUsers), {PermissionCode: access.UserCreate, Mode: d.Global}, usersBy("identity.user.enable", access.CreatedUsers), usersBy("identity.user.disable", access.CreatedUsers), usersBy("identity.user.revoke_sessions", access.CreatedUsers)}
	f.commit(grantTo(creator, f.u.ID, bindings...))
	c := f.auth(f.member, in.CreateUser, "")
	v, g, e := f.service.CreateUser(ctx, next(c), in.Create{Username: "v01", DisplayName: "本人创建"})
	check(t, e)
	f.create("v02")
	if f.list(f.member, in.Query{Page: 1, PageSize: 20}, "").Total != 1 {
		t.Fatal("creator leaked")
	}
	check(t, f.service.SetPassword(ctx, meta(), g.Token, initialPassword))
	_, e = f.service.RevokeUserSessions(ctx, f.auth(f.member, in.RevokeUserSessions, v.ID), v.ID, 2)
	check(t, e)
	_, e = f.service.DisableUser(ctx, f.auth(f.member, in.DisableUser, v.ID), v.ID, 3)
	check(t, e)
	_, e = f.enable(f.auth(f.member, in.EnableUser, v.ID), v.ID, 4)
	check(t, e)
	_, e = f.service.Authenticate(ctx, next(f.member), in.ResetPassword, v.ID)
	expect(t, e, "FORBIDDEN")
}
func TestRL01To12GrantGeneration(t *testing.T) {
	f := d1(t)
	for _, name := range []string{"", strings.Repeat("字", 65), "换\n行", "\u200b"} {
		f.manage(f.admin, "CreateRole", in.Request{Name: &name}, "INVALID_ARGUMENT")
	}
	name := "  e\u0301   Role  "
	role := f.role(name, access.UserRead, updateCode)
	duplicates := []string{"É role"}
	for _, r := range initialCatalog(t).Roles {
		duplicates = append(duplicates, r.Name)
	}
	for _, s := range duplicates {
		f.manage(f.admin, "CreateRole", in.Request{Name: &s}, "ROLE_NAME_TAKEN")
	}
	for code := range initialCatalog(t).Roles {
		var id string
		check(t, owner.Raw("SELECT id FROM roles WHERE code=?", code).Row().Scan(&id))
		f.manage(f.admin, "UpdateRole", in.Request{ID: id, Name: ptr("覆盖"), ExpectedVersion: 1}, "PROTECTED_OPERATION")
		f.manage(f.admin, "CopyRole", in.Request{ID: id, Name: ptr("复制"), ExpectedVersion: 1}, "PROTECTED_OPERATION")
	}
	x := f.seed("target-one", false, d.Enabled, true)
	g := f.commit(grantTo(role, f.u.ID, selected(access.UserRead, x.ID), selected(updateCode, x.ID))).Grant
	clone := f.manage(f.admin, "CopyRole", in.Request{ID: role.ID, ExpectedVersion: role.Version, Name: ptr("副本")}, "").Role
	if clone.Status != d.RoleDisabled || clone.PermissionCount != 2 || clone.GrantCount != 0 {
		t.Fatal("copy polluted")
	}
	f.commit(in.Request{Operation: "DeleteRole", ID: clone.ID, ExpectedVersion: 1})
	f.manage(f.admin, "CreateRole", in.Request{Name: ptr("副本")}, "ROLE_NAME_TAKEN")
	for _, p := range [][]string{{updateCode}, {access.UserRead, access.UserRead}, {"bad.unknown"}} {
		f.manage(f.admin, "PreviewChange", in.Request{Operation: "SetRolePermissions", ID: role.ID, ExpectedVersion: role.Version, PermissionCodes: p, Reason: "依赖检查"}, "INVALID_ARGUMENT")
	}
	f.commit(in.Request{Operation: "SetRolePermissions", ID: role.ID, ExpectedVersion: role.Version, PermissionCodes: []string{access.UserRead}})
	f.commit(in.Request{Operation: "SetRolePermissions", ID: role.ID, ExpectedVersion: role.Version + 1, PermissionCodes: []string{access.UserRead, updateCode}})
	current := f.manage(f.admin, "GetGrant", in.Request{ID: g.ID}, "").Grant
	if current.EffectiveState != "EFFECTIVE_STATE_INCOMPLETE" || !slices.Equal(current.MissingPermissions, []string{updateCode}) {
		t.Fatal("association resurrection")
	}
	_, e := f.service.Authenticate(ctx, next(f.member), in.UpdateUser, x.ID)
	expect(t, e, "FORBIDDEN")
	f.commit(in.Request{Operation: "ReplaceGrant", ID: g.ID, ExpectedVersion: 1, Draft: d.Draft{RoleID: role.ID, ExpectedRoleVersion: role.Version + 2, ValidFrom: &g.ValidFrom, Scopes: scopesFor(*f.manage(f.admin, "GetRole", in.Request{ID: role.ID}, "").Role, g.Bindings...)}})
	f.auth(f.member, in.UpdateUser, x.ID)
	f.commit(in.Request{Operation: "DisableRole", ID: role.ID, ExpectedVersion: role.Version + 2})
	f.list(f.member, in.Query{Page: 1, PageSize: 10}, "FORBIDDEN")
	f.manage(f.admin, "PreviewChange", in.Request{Operation: "DeleteRole", ID: role.ID, ExpectedVersion: role.Version + 3, Reason: "历史保护"}, "ROLE_IN_USE")
	f.commit(in.Request{Operation: "EnableRole", ID: role.ID, ExpectedVersion: role.Version + 3})
	f.auth(f.member, in.UpdateUser, x.ID)
}
func TestGR01To12MutationBoundaries(t *testing.T) {
	f := d1(t)
	role := f.role("资料查看", access.UserRead)
	x := f.seed("target-one", false, d.Enabled, true)
	q := grantTo(role, f.u.ID, selected(access.UserRead, x.ID, f.p.ID))
	p := f.confirm(q)
	p.Reason = "变更后"
	f.manage(f.admin, p.Operation, p, "PREVIEW_STALE")
	p.Reason = q.Reason
	f.manage(f.second, p.Operation, p, "PREVIEW_STALE")
	g := f.manage(f.admin, p.Operation, p, "").Grant
	f.manage(f.admin, p.Operation, p, "PREVIEW_STALE")
	q.Draft.Scopes = scopesFor(role, selected(access.UserRead, f.p.ID, x.ID))
	f.manage(f.admin, "PreviewChange", q, "DUPLICATE_GRANT")
	f.commit(in.Request{Operation: "SuspendGrant", ID: g.ID, ExpectedVersion: 1})
	f.manage(f.admin, "PreviewChange", q, "DUPLICATE_GRANT")
	f.list(f.member, in.Query{Page: 1, PageSize: 10}, "FORBIDDEN")
	f.commit(in.Request{Operation: "ResumeGrant", ID: g.ID, ExpectedVersion: 2})
	f.commit(in.Request{Operation: "RevokeGrant", ID: g.ID, ExpectedVersion: 3})
	f.manage(f.admin, "PreviewChange", in.Request{Operation: "ResumeGrant", ID: g.ID, ExpectedVersion: 4, Reason: "终态拒绝"}, "INVALID_GRANT_STATE")
	for _, id := range []string{f.d.ID, f.p.ID} {
		q.Subject = d.UserSubject(id)
		f.manage(f.admin, "PreviewChange", q, "INVALID_GRANT_STATE")
	}
	q.Subject = d.UserSubject(f.a.ID)
	f.manage(f.admin, "PreviewChange", q, "SELF_OPERATION_FORBIDDEN")
	f.exec("UPDATE authorization_state SET revision=? WHERE id=1", int64(math.MaxInt64))
	q.Subject = d.UserSubject(f.u.ID)
	f.manage(f.admin, "PreviewChange", q, "VERSION_EXHAUSTED")
}

func TestRL02RL04RL12RoleProtection(t *testing.T) {
	f := d1(t)
	for _, v := range []struct {
		n, m int
		want string
	}{{1, 0, ""}, {64, 256, ""}, {63, 257, "INVALID_ARGUMENT"}} {
		name := strings.Repeat("甲", v.n)
		description := strings.Repeat("说", v.m)
		before := f.revision()
		response := f.manage(f.admin, "CreateRole", in.Request{Name: &name, Description: &description}, v.want)
		if v.want != "" {
			continue
		}
		role := response.Role
		if role.Name != name || role.Status != d.RoleEnabled || role.Version != 1 || role.Description != description || role.PermissionCount != 0 {
			t.Fatal("initial role mismatch")
		}
		q := in.Request{ID: role.ID, ExpectedVersion: 1}
		f.manage(f.admin, "UpdateRole", q, "INVALID_ARGUMENT")
		q.Name = &name
		f.manage(f.admin, "UpdateRole", q, "INVALID_ARGUMENT")
		if v.m > 0 {
			q.Name = nil
			q.Description = ptr("")
			cleared := f.manage(f.admin, "UpdateRole", q, "").Role
			if cleared.Version != 2 || cleared.Description != "" || cleared.Name != name {
				t.Fatal("patch changed unrelated fields")
			}
		}
		f.expectCount(before, "SELECT revision FROM authorization_state")
	}
	role := f.role("受保护的未来授权", access.UserRead)
	draft := grantTo(role, f.b.ID, usersBy(access.UserRead, access.AllUsers))
	start := time.Now().UTC().Add(time.Hour).Truncate(time.Microsecond)
	draft.Draft.ValidFrom = &start
	g := f.commit(draft).Grant
	for _, status := range []string{d.Active, d.Suspended} {
		t.Logf("RL12 future grant state=%s holder tries configure, disable, enable and revoke", status)
		for _, action := range []string{"DisableRole", "EnableRole", "SetRolePermissions"} {
			q := in.Request{Operation: action, ID: role.ID, ExpectedVersion: 2, PermissionCodes: []string{}, Reason: "不能自行调权"}
			f.manage(f.second, "PreviewChange", q, "SELF_OPERATION_FORBIDDEN")
		}
		f.manage(f.second, "PreviewChange", in.Request{Operation: "RevokeGrant", ID: g.ID, ExpectedVersion: g.Version, Reason: "禁止自撤"}, "SELF_OPERATION_FORBIDDEN")
		if status == d.Active {
			g = f.commit(in.Request{Operation: "SuspendGrant", ID: g.ID, ExpectedVersion: 1}).Grant
		}
	}
	f.commit(in.Request{Operation: "RevokeGrant", ID: g.ID, ExpectedVersion: 2})
	f.manage(f.second, "PreviewChange", in.Request{Operation: "DisableRole", ID: role.ID, ExpectedVersion: 2, Reason: "已无自身关联"}, "")
	grantID := f.grantOf(f.b.ID, access.GrantCreate)
	for _, op := range []string{"SuspendGrant", "RevokeGrant", "BatchRevokeGrants"} {
		q := in.Request{Operation: op, ID: grantID, ExpectedVersion: 1, Items: []in.GrantVersion{{ID: grantID, ExpectedVersion: 1}}, Reason: "复核维护角色绑定"}
		f.manage(f.admin, "PreviewChange", q, "")
		f.manage(f.second, "PreviewChange", q, "SELF_OPERATION_FORBIDDEN")
	}

}

func TestGR05GR06GR07GR08GR09IntervalsAndReasons(t *testing.T) {
	f := d1(t)
	role := f.role("相邻区间", access.UserRead)
	q := grantTo(role, f.u.ID, usersBy(access.UserRead, access.AllUsers))
	now := time.Now().UTC().Truncate(time.Microsecond)
	from, cut, until := now.Add(-time.Hour), now.Add(time.Hour), now.Add(2*time.Hour)
	for _, bad := range []string{" ", "\n", strings.Repeat("长", 257)} {
		q.Reason = bad
		f.manage(f.admin, "PreviewChange", q, "INVALID_ARGUMENT")
	}
	q.Reason = "合"
	for _, end := range []time.Time{from, from.Add(-time.Microsecond), now, cut.Add(time.Nanosecond)} {
		q.Draft.ValidFrom = &from
		q.Draft.ValidUntil = &end
		f.manage(f.admin, "PreviewChange", q, "INVALID_ARGUMENT")
	}
	q.Draft.ValidUntil = &cut
	a := f.commit(q).Grant
	if a.Remark != q.Reason || !a.ValidFrom.Equal(from) || a.ValidUntil == nil || !a.ValidUntil.Equal(cut) {
		t.Fatal("interval altered")
	}
	q.Reason = strings.Repeat("界", 256)
	q.Draft.ValidFrom = &cut
	q.Draft.ValidUntil = &until
	b := f.commit(q).Grant
	if b.Remark != q.Reason || b.EffectiveState != "EFFECTIVE_STATE_SCHEDULED" {
		t.Fatal("future grant status")
	}
	t.Logf("GR06 adjacent first=%s next=%s, 1 microsecond overlap must fail", a.ID, b.ID)
	crossing := cut.Add(-time.Microsecond)
	q.Draft.ValidFrom = &crossing
	f.manage(f.admin, "PreviewChange", q, "DUPLICATE_GRANT")
	q.Draft.ValidFrom = &cut
	q.Operation = "ReplaceGrant"
	q.ID = b.ID
	q.ExpectedVersion = 1
	f.manage(f.admin, "PreviewChange", q, "INVALID_ARGUMENT")
	reduced := until.Add(-time.Minute)
	q.Draft.ValidUntil = &reduced
	b = f.commit(q).Grant
	if b.Version != 2 || !b.ValidUntil.Equal(reduced) || b.EffectiveState != "EFFECTIVE_STATE_SCHEDULED" {
		t.Fatal("future replacement activated")
	}
	active := f.auth(f.member, in.GetMe, "").Principal
	if active.NextChangeAt == nil || !active.NextChangeAt.Equal(cut) || !slices.Contains(active.Permissions, access.UserRead) {
		t.Fatal("incorrect next boundary")
	}
	f.commit(in.Request{Operation: "SuspendGrant", ID: b.ID, ExpectedVersion: 2})
	q.ExpectedVersion = 3
	f.manage(f.admin, "PreviewChange", q, "INVALID_GRANT_STATE")
	f.commit(in.Request{Operation: "ResumeGrant", ID: b.ID, ExpectedVersion: 3})
	f.exec("UPDATE grants SET valid_until=clock_timestamp()-interval '1 microsecond',version=version+1 WHERE id=?", a.ID)
	f.list(f.member, in.Query{Page: 1, PageSize: 10}, "FORBIDDEN")
	f.manage(f.admin, "PreviewChange", in.Request{Operation: "SuspendGrant", ID: a.ID, ExpectedVersion: 2, Reason: "到期拒绝"}, "INVALID_GRANT_STATE")
	f.commit(in.Request{Operation: "RevokeGrant", ID: a.ID, ExpectedVersion: 2})
	t.Log("GR07/09 elapsed interval denied, suspended interval not editable, expired record remains revocable")
	if got := f.manage(f.admin, "GetGrant", in.Request{ID: a.ID}, "").Grant; got.EffectiveState != "EFFECTIVE_STATE_REVOKED" || !slices.Contains(got.Causes, "EXPIRED") {
		t.Fatal("coexisting states")
	}
	_, err := f.service.DisableUser(ctx, next(f.admin), f.u.ID, 1)
	check(t, err)
	f.commit(in.Request{Operation: "RevokeGrant", ID: b.ID, ExpectedVersion: 4})
}

func TestSC04SC10RL05EffectiveCountsAndLostReferences(t *testing.T) {
	f := d1(t)
	role := f.role("有效记录计数", access.UserRead)
	x := f.seed("visible-x", false, d.Enabled, true)
	y := f.seed("visible-y", false, d.Enabled, true)
	g := f.commit(grantTo(role, f.u.ID, selected(access.UserRead, x.ID, y.ID))).Grant
	f.commit(grantTo(role, f.u.ID, selected(access.UserRead, x.ID)))
	assert := func(want int64) {
		current := f.manage(f.admin, "GetRole", in.Request{ID: role.ID}, "").Role
		if current.GrantCount != 2 || current.SubjectCount != 1 || current.EffectiveGrantCount != want {
			t.Fatal("role count", current.GrantCount, current.SubjectCount, current.EffectiveGrantCount, want)
		}
		list := f.list(f.admin, in.Query{Page: 1, PageSize: 20, RoleID: role.ID}, "")
		if want == 0 && list.Total != 0 || want > 0 && (list.Total != 1 || list.Users[0].ID != f.u.ID) {
			t.Fatal("role filter", list.Total, want)
		}
	}
	assert(2)
	sensitive := f.role("保护对象", access.GrantSuspend)
	f.commit(grantTo(sensitive, x.ID))
	assert(1)
	if got := f.manage(f.admin, "GetGrant", in.Request{ID: g.ID}, "").Grant; got.EffectiveState != "EFFECTIVE_STATE_INVALID_SCOPE" {
		t.Fatal("lost reference was not flagged")
	}
	page := in.Query{Page: 1, PageSize: 20}
	if list := f.list(f.member, page, ""); list.Total != 1 || list.Users[0].ID != y.ID {
		t.Fatal("partial references broadened")
	}
	control := f.commit(grantTo(sensitive, y.ID)).Grant
	assert(0)
	f.list(f.member, page, "FORBIDDEN")
	check(t, f.revokeAs(next(f.admin), control.ID))
	assert(1)
}

func TestGR07PrimaryClockWithoutScanner(t *testing.T) {
	f := d1(t)
	ro := f.role("主库生效时间", access.UserRead)
	x := f.seed("clock-visible", false, d.Enabled, true)
	g := f.commit(grantTo(ro, f.u.ID, selected(access.UserRead, x.ID))).Grant
	// Move only this fixture's timeline. No custom clock, scan job or cache
	// invalidation is involved once the before-start observation is made.
	var start, end time.Time
	check(t, owner.Raw(`WITH sample AS (SELECT clock_timestamp() AS t)
	UPDATE grants g SET valid_from=s.t+interval '400 milliseconds',valid_until=s.t+interval '1.4 seconds',version=version+1
	FROM sample s WHERE g.id=? RETURNING g.valid_from,g.valid_until`, g.ID).Row().Scan(&start, &end))
	query := in.Query{Page: 1, PageSize: 10}
	before := f.auth(f.member, in.GetMe, "").Principal
	if before.NextChangeAt == nil || !before.NextChangeAt.Equal(start) || slices.Contains(before.Permissions, access.UserRead) {
		t.Fatal("before start")
	}
	afterBoundary := func(at time.Time) {
		waitUntil(t, func() bool { return f.count("SELECT (clock_timestamp()>=?)::int", at) == 1 })
	}
	afterBoundary(start)
	live := f.auth(f.member, in.GetMe, "").Principal
	if live.NextChangeAt == nil || !live.NextChangeAt.Equal(end) || live.AccessRevision == before.AccessRevision || !slices.Contains(live.Permissions, access.UserRead) {
		t.Fatal("start was not recognized")
	}
	if page := f.list(f.member, query, ""); page.Total != 1 || page.Users[0].ID != x.ID {
		t.Fatal("active read")
	}
	afterBoundary(end)
	past := f.auth(f.member, in.GetMe, "").Principal
	if past.NextChangeAt != nil || past.AccessRevision == live.AccessRevision || slices.Contains(past.Permissions, access.UserRead) {
		t.Fatal("end was not recognized")
	}
	f.list(f.member, query, "FORBIDDEN")
	if past.AuthorizationVersion != before.AuthorizationVersion || live.AuthorizationVersion != before.AuthorizationVersion {
		t.Fatal("clock transitions mutated state")
	}
	t.Logf("GR07 start=%s end=%s before=DENY active=ALLOW expired=DENY revision=%d", start.UTC().Format(time.RFC3339Nano), end.UTC().Format(time.RFC3339Nano), past.AuthorizationVersion)
}
