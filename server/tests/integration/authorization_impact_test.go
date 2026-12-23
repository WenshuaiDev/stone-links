//go:build integration

package integration

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"stone-links/server/internal/access"
	d "stone-links/server/internal/modules/identity/domain"
	in "stone-links/server/internal/modules/identity/port/inbound"
)

func (f *fixture) impact(q in.Request) *in.Preview {
	f.t.Helper()
	if q.Reason == "" {
		q.Reason = "影响核验"
	}
	return f.manage(f.admin, "PreviewChange", q, "").Preview
}

func (f *fixture) auditedDelta(id, op string, added, removed, changed []string) {
	f.t.Helper()
	list := f.manage(f.admin, "ListAuthorizationAudits", in.Request{Category: "AUDIT_CATEGORY_AUTHORIZATION", TargetType: "GRANT", TargetID: id, Action: op}, "")
	if list.Total != 1 {
		f.t.Fatal("grant audit count", list.Total)
	}
	var audit struct {
		Added, Removed []string
		Scopes         struct{ Changed []string }
	}
	check(f.t, json.Unmarshal([]byte(list.Events[0].ChangeSummary), &audit))
	if !slices.Equal(audit.Added, added) || !slices.Equal(audit.Removed, removed) || !slices.Equal(audit.Scopes.Changed, changed) {
		f.t.Fatalf("incorrect grant delta %s added=%v removed=%v scopeChanged=%v", op, audit.Added, audit.Removed, audit.Scopes.Changed)
	}
	f.t.Logf("AX07 %s grant=%s added=%v removed=%v scopeChanged=%v", op, id, audit.Added, audit.Removed, audit.Scopes.Changed)
}

func TestR39AX07GrantDifferencesAndRemainingSources(t *testing.T) {
	f := d1(t)
	rw := f.role("维护范围", access.UserRead, updateCode)
	ro := f.role("只读范围", access.UserRead)
	x := f.seed("visible-x", false, d.Enabled, true)
	y := f.seed("visible-y", false, d.Enabled, true)
	z := f.seed("visible-z", false, d.Enabled, true)
	g1 := f.commit(grantTo(rw, f.u.ID, selected(access.UserRead, x.ID, y.ID), selected(updateCode, x.ID, y.ID))).Grant
	g2 := f.commit(grantTo(ro, f.u.ID, selected(access.UserRead, z.ID))).Grant
	g3 := f.commit(grantTo(ro, f.u.ID, selected(access.UserRead, x.ID))).Grant
	end := time.Now().UTC().Add(time.Hour).Truncate(time.Microsecond)
	replace := in.Request{Operation: "ReplaceGrant", ID: g2.ID, ExpectedVersion: 1, Reason: "调整期限", Draft: d.Draft{RoleID: ro.ID, ExpectedRoleVersion: ro.Version, Scopes: scopesFor(ro, g2.Bindings...), ValidFrom: &g2.ValidFrom, ValidUntil: &end}}
	p := f.impact(replace)
	notes := strings.Join(p.Warnings, "\n")
	if len(p.Added) != 0 || len(p.Removed) != 0 || !strings.Contains(notes, "有效期变更") || strings.Contains(notes, "范围变更") {
		t.Fatal("time edit reported a permission change", notes)
	}
	t.Logf("R39 time-only added=%v removed=%v warnings=%s", p.Added, p.Removed, notes)
	replace.PreviewToken = p.PreviewToken
	f.manage(f.admin, replace.Operation, replace, "")
	f.auditedDelta(g2.ID, replace.Operation, nil, nil, nil)

	revoke := func(g *d.GrantRecord) in.Request {
		return in.Request{Operation: "RevokeGrant", ID: g.ID, ExpectedVersion: g.Version, Reason: "核对剩余来源"}
	}
	one := revoke(g3)
	p = f.impact(one)
	notes = strings.Join(p.Warnings, "\n")
	if !strings.Contains(notes, "其他有效来源 · "+access.UserRead+" · 授权 "+g1.ID+" · 覆盖本次全部 1 个指定目标") || !strings.Contains(notes, g2.ID+" · 范围不同，不覆盖本次指定目标") || strings.Contains(notes, g3.ID) || strings.Contains(notes, updateCode) {
		t.Fatal("full/disjoint sources", notes)
	}
	t.Logf("R39 revoke narrow grant %s warnings=%s", g3.ID, notes)
	two := revoke(g1)
	notes = strings.Join(f.impact(two).Warnings, "\n")
	if !strings.Contains(notes, g3.ID+" · 范围部分重叠") || strings.Contains(notes, g1.ID) || !strings.Contains(notes, "无其他有效来源 · "+updateCode) {
		t.Fatal("partial overlap", notes)
	}
	t.Logf("R39 revoke broad grant %s warnings=%s", g1.ID, notes)
	for _, roleAction := range []string{"DisableRole", "SetRolePermissions"} {
		change := in.Request{Operation: roleAction, ID: rw.ID, ExpectedVersion: rw.Version, PermissionCodes: []string{}}
		impact := f.impact(change)
		note := strings.Join(impact.Warnings, "\n")
		if !strings.Contains(note, g3.ID+" · 范围部分重叠") || !strings.Contains(note, "无其他有效来源 · "+updateCode) {
			t.Fatal("role-level losses", note)
		}
		t.Logf("R39 %s warnings=%s", roleAction, note)
	}
	replace.PreviewToken = ""
	replace.ExpectedVersion = 2
	replace.Draft.Scopes = scopesFor(ro, selected(access.UserRead, y.ID, z.ID))
	p = f.impact(replace)
	notes = strings.Join(p.Warnings, "\n")
	if len(p.Added) != 0 || len(p.Removed) != 0 || !strings.Contains(notes, "范围变更 · "+access.UserRead+" · 指定用户增加 1 个、移除 0 个") {
		t.Fatal("scope-only edit", notes)
	}
	// This ticket was bound to g1, g2's old scope and the current revision.
	one.PreviewToken = f.impact(one).PreviewToken
	replace.PreviewToken = p.PreviewToken
	f.manage(f.admin, replace.Operation, replace, "")
	f.manage(f.admin, one.Operation, one, "PREVIEW_STALE")
	batch := in.Request{Operation: "BatchRevokeGrants", Items: []in.GrantVersion{{ID: g1.ID, ExpectedVersion: 1}, {ID: g3.ID, ExpectedVersion: 1}}, Reason: "整批撤销"}
	p = f.impact(batch)
	notes = strings.Join(p.Warnings, "\n")
	if strings.Contains(notes, g1.ID) || strings.Contains(notes, g3.ID) || !strings.Contains(notes, g2.ID) || strings.Contains(notes, updateCode+" · 授权") {
		t.Fatal("removed batch treated as a survivor", notes)
	}
	t.Logf("R39 batch revoke warnings=%s", notes)
	batch.PreviewToken = p.PreviewToken
	f.manage(f.admin, batch.Operation, batch, "")
	f.auditedDelta(g1.ID, batch.Operation, nil, []string{access.UserRead, updateCode}, nil)
	f.auditedDelta(g3.ID, batch.Operation, nil, []string{access.UserRead}, nil)
	if list := f.list(f.member, in.Query{Page: 1, PageSize: 20}, ""); list.Total != 2 {
		t.Fatal("remaining actual scope", list.Total)
	}
}

func TestR39AX07UnavailableSourcesAndScopeChange(t *testing.T) {
	f := d1(t)
	role := f.role("排除无效来源", access.UserRead)
	other := f.role("停用来源", access.UserRead)
	x := f.seed("visible-x", false, d.Enabled, true)
	y := f.seed("visible-y", false, d.Enabled, true)
	z := f.seed("visible-z", false, d.Enabled, true)
	b := selected(access.UserRead, x.ID)
	g := f.commit(grantTo(role, f.u.ID, b)).Grant
	paused := f.commit(grantTo(role, f.u.ID, selected(access.UserRead, y.ID))).Grant
	f.commit(in.Request{Operation: "SuspendGrant", ID: paused.ID, ExpectedVersion: 1})
	disabled := f.commit(grantTo(other, f.u.ID, b)).Grant
	f.commit(in.Request{Operation: "DisableRole", ID: other.ID, ExpectedVersion: other.Version})
	foreign := f.commit(grantTo(role, f.b.ID, b)).Grant
	future := grantTo(role, f.u.ID, selected(access.UserRead, z.ID))
	start := time.Now().UTC().Add(time.Minute).Truncate(time.Microsecond)
	future.Draft.ValidFrom = &start
	scheduled := f.commit(future).Grant
	q := in.Request{Operation: "ReplaceGrant", ID: g.ID, ExpectedVersion: 1, Reason: "更换范围", Draft: d.Draft{RoleID: role.ID, ExpectedRoleVersion: role.Version, ValidFrom: &g.ValidFrom, Scopes: scopesFor(role, selected(access.UserRead, x.ID, z.ID))}}
	p := f.impact(q)
	notes := strings.Join(p.Warnings, "\n")
	for _, target := range []string{paused.ID, disabled.ID, foreign.ID, scheduled.ID} {
		if strings.Contains(notes, target) {
			t.Fatal("inactive or foreign source included", notes)
		}
	}
	if p.ExpiresAt.After(start) {
		t.Fatal("ticket outlives next boundary")
	}
	q.PreviewToken = p.PreviewToken
	f.manage(f.admin, q.Operation, q, "")
	f.auditedDelta(g.ID, q.Operation, nil, nil, []string{access.UserRead})
}
