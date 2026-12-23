//go:build integration

package integration

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"
	"time"

	"stone-links/server/internal/access"
	"stone-links/server/internal/modules/identity/adapter/outbound/postgres"
	d "stone-links/server/internal/modules/identity/domain"
	in "stone-links/server/internal/modules/identity/port/inbound"
)

func TestA05OnlyCurrentScopedAssociationIDs(t *testing.T) {
	f := d1(t)
	first := f.role("第一组", access.UserRead, access.AuditAuthorizationRead)
	other := f.role("第二组", access.UserRead)
	one := selected(access.UserRead, f.seed("target-05", false, d.Enabled, true).ID)
	q := grantTo(first, f.u.ID, one)
	version := f.revision()
	before := f.count("select count(*) from grants")
	global := q.Draft.Scopes[0]
	global.RolePermissionID = first.Associations[access.AuditAuthorizationRead]
	for _, scopes := range [][]d.GrantScope{nil, scopesFor(other, one), {q.Draft.Scopes[0], global}, {q.Draft.Scopes[0], q.Draft.Scopes[0]}} {
		bad := q
		bad.Draft.Scopes = scopes
		f.manage(f.admin, "PreviewChange", bad, "INVALID_ARGUMENT")
	}
	if version != f.revision() || before != f.count("select count(*) from grants") {
		t.Fatal("invalid scope persisted")
	}
	f.commit(q)
}

func TestA06ScheduledActivationAndOverlappingUnion(t *testing.T) {
	f := d1(t)
	x := f.seed("visible-1", false, d.Enabled, true)
	y := f.seed("visible-2", false, d.Enabled, true)
	z := f.seed("visible-3", false, d.Enabled, true)
	r := f.role("范围阅读", access.UserRead)
	grant := func(ids ...string) in.Request { return grantTo(r, f.u.ID, selected(access.UserRead, ids...)) }
	a := f.commit(grant(x.ID, y.ID)).Grant
	future := grant(y.ID, z.ID)
	now := time.Now().UTC().Truncate(time.Microsecond)
	tomorrow := now.Add(24 * time.Hour)
	future.Draft.ValidFrom = &tomorrow
	if p := f.impact(future); len(p.EffectiveAdded) != 0 || !slices.Equal(p.Added, []string{access.UserRead}) {
		t.Fatal("future grant already effective", p)
	}
	b := f.commit(future).Grant
	advance := in.Request{Operation: "ReplaceGrant", ID: b.ID, ExpectedVersion: 1, Validity: &d.Validity{ValidFrom: &now}}
	if p := f.impact(advance); len(p.Added)+len(p.Removed)+len(p.EffectiveRemoved) != 0 || !slices.Equal(p.EffectiveAdded, []string{access.UserRead}) {
		t.Fatal("activation differs from configuration", p)
	}
	f.commit(advance)
	if list := f.list(f.member, in.Query{Page: 1, PageSize: 20}, ""); list.Total != 3 {
		t.Fatal("union", list.Total)
	}
	advance.ExpectedVersion++
	advance.Validity.ValidUntil = &tomorrow
	if p := f.impact(advance); len(p.Added)+len(p.Removed)+len(p.EffectiveRemoved)+len(p.EffectiveAdded) != 0 {
		t.Fatal("future expiry changed current coverage", p)
	}
	c := f.commit(grant(x.ID)).Grant
	pause := in.Request{Operation: "SuspendGrant", ID: a.ID, ExpectedVersion: 1}
	if p := f.impact(pause); len(p.EffectiveRemoved) != 0 {
		t.Fatal("survivors jointly cover grant", p)
	}
	batch := in.Request{Operation: "BatchRevokeGrants", Items: []in.GrantVersion{{ID: a.ID, ExpectedVersion: 1}, {ID: c.ID, ExpectedVersion: 1}}}
	if p := f.impact(batch); !slices.Equal(p.EffectiveRemoved, []string{access.UserRead}) {
		t.Fatal("batch retained selected grant", p)
	}
}

func TestA08NoImplicitExpansionEvenAfterValidityChange(t *testing.T) {
	f := d1(t)
	alt := f.seed("alternate", false, d.Enabled, true)
	peer := f.device(alt)
	target := f.seed("test-obj", false, d.Enabled, true)
	r := f.role("逐次确认", access.UserRead, access.AuditAuthorizationRead)
	read := selected(access.UserRead, target.ID)
	x := f.commit(grantTo(r, f.u.ID, read)).Grant
	y := f.commit(grantTo(r, alt.ID, read)).Grant
	configure := func(codes ...string) {
		r = *f.commit(in.Request{Operation: "SetRolePermissions", ID: r.ID, ExpectedVersion: r.Version, PermissionCodes: codes}).Role
	}
	original := r.Associations[access.AuditAuthorizationRead]
	configure(access.UserRead, access.UserUpdate, access.RoleRead)
	configure(access.UserRead, access.UserUpdate, access.RoleRead, access.AuditAuthorizationRead)
	if original == r.Associations[access.AuditAuthorizationRead] {
		t.Fatal("retired association was reopened")
	}
	assert := func(m in.Meta, completed bool) {
		t.Helper()
		permissions := f.auth(m, in.GetMe, "").Principal.Permissions
		if !slices.Contains(permissions, access.UserRead) {
			t.Fatal("unchanged permission was lost")
		}
		for _, c := range []string{access.RoleRead, access.UserUpdate, access.AuditAuthorizationRead} {
			if slices.Contains(permissions, c) != completed {
				t.Fatalf("bad permission %s after role update", c)
			}
		}
	}
	assert(f.member, false)
	assert(peer, false)
	end := time.Now().UTC().Add(time.Hour).Truncate(time.Microsecond)
	changed := f.commit(in.Request{Operation: "ReplaceGrant", ID: x.ID, ExpectedVersion: 1, Validity: &d.Validity{ValidUntil: &end}}).Grant
	if changed.AcceptedRoleVersion != x.AcceptedRoleVersion || len(changed.MissingPermissions) != 3 {
		t.Fatal("validity confirmed new role", changed.AcceptedRoleVersion, changed.MissingPermissions)
	}
	assert(f.member, false)
	full := grantTo(r, alt.ID, read, selected(access.UserUpdate, target.ID))
	f.commit(in.Request{Operation: "ReplaceGrant", ID: x.ID, ExpectedVersion: 2, Draft: full.Draft})
	assert(f.member, true)
	f.commit(in.Request{Operation: "SuspendGrant", ID: y.ID, ExpectedVersion: 1})
	f.manage(f.admin, "PreviewChange", in.Request{Operation: "ResumeGrant", ID: y.ID, ExpectedVersion: 2, Reason: "恢复检查"}, "SCOPE_STALE")
	f.manage(f.admin, "PreviewChange", in.Request{Operation: "ReplaceGrant", ID: y.ID, ExpectedVersion: 2, Draft: full.Draft, Reason: "暂停检查"}, "INVALID_GRANT_STATE")
	f.commit(in.Request{Operation: "RevokeGrant", ID: y.ID, ExpectedVersion: 2})
	f.commit(full)
	assert(peer, true)
}

func TestA12ConcurrentRemovalCannotEliminateBothMaintainers(t *testing.T) {
	f := d1(t)
	ready := make(chan struct{})
	results := make(chan error, 2)
	for _, pair := range []struct {
		actor  in.Meta
		target string
	}{{f.admin, f.b.ID}, {f.second, f.a.ID}} {
		q := in.Request{Operation: "RevokeGrant", ID: f.grantOf(pair.target, access.GrantCreate), ExpectedVersion: 1, Reason: "交接维护权限"}
		q.PreviewToken = f.manage(pair.actor, "PreviewChange", q, "").Preview.PreviewToken
		go func() { <-ready; _, err := f.service.Manage(ctx, next(pair.actor), q.Operation, q); results <- err }()
	}
	close(ready)
	successes := 0
	for range 2 {
		if err := <-results; err == nil {
			successes++
		} else if !slices.Contains([]string{"PREVIEW_STALE", "FORBIDDEN", "PROTECTED_OPERATION"}, reasonOf(err)) {
			t.Fatal(reasonOf(err))
		}
	}
	remaining := 0
	for _, m := range []in.Meta{f.admin, f.second} {
		if slices.Contains(f.auth(m, in.GetMe, "").Principal.Permissions, access.GrantCreate) {
			remaining++
		}
	}
	if remaining != 1 || successes != 1 {
		t.Fatal("maintenance race", successes, remaining)
	}
}

func TestA18IndependentLoginConditionsAndOldSID(t *testing.T) {
	for _, lost := range []string{access.SelfRead, access.SelfLogout} {
		t.Run(lost, func(t *testing.T) {
			f := d1(t)
			original := f.grantOf(f.u.ID, access.SelfRead)
			roles := map[string]d.Role{}
			grants := map[string]string{}
			for _, code := range []string{access.SelfRead, access.SelfLogout, access.SelfChangePassword} {
				roles[code] = f.role("单项"+code, code)
				grants[code] = f.commit(grantTo(roles[code], f.u.ID)).Grant.ID
			}
			check(t, f.revokeAs(f.admin, original))
			f.versions(f.u.ID, 1, 1)
			f.auth(f.member, in.GetMe, "")
			f.auth(f.member, in.ChangePassword, "")
			_, err := f.service.Authenticate(ctx, next(f.member), "GetMyPermissions", "")
			expect(t, err, "FORBIDDEN")
			session := f.login(f.u.Username, initialPassword)
			check(t, f.revokeAs(f.admin, grants[lost]))
			f.versions(f.u.ID, 1, 2)
			_, err = f.service.Login(ctx, meta(), f.u.Username, initialPassword)
			expect(t, err, "FORBIDDEN")
			f.commit(grantTo(roles[lost], f.u.ID))
			f.invalid(f.member)
			f.invalid(session)
			if _, err = f.cache.Read(ctx, session.SID); reasonOf(err) != "SESSION_INVALID" {
				t.Fatal("revoked SID still present", err)
			}
			f.login(f.u.Username, initialPassword)
		})
	}
}

func TestA18LatestCurrentExpiryExcludesFutureGrant(t *testing.T) {
	f := d1(t)
	original := f.grantOf(f.u.ID, access.SelfRead)
	r := f.role("短期会话", access.SelfRead, access.SelfLogout)
	long := f.role("较长会话", access.SelfRead, access.SelfLogout)
	scheduled := f.role("未来会话", access.SelfRead, access.SelfLogout)
	now := time.Now().UTC().Truncate(time.Millisecond)
	early, late := now.Add(time.Second), now.Add(2200*time.Millisecond)
	q := grantTo(r, f.u.ID)
	q.Draft.ValidUntil = &early
	f.commit(q)
	q = grantTo(long, f.u.ID)
	q.Draft.ValidUntil = &late
	f.commit(q)
	q = grantTo(scheduled, f.u.ID)
	q.Draft.ValidFrom = &early
	q.Draft.ValidUntil = nil
	f.commit(q)
	check(t, f.revokeAs(f.admin, original))
	m := f.login(f.u.Username, initialPassword)
	if !late.Equal(m.Principal.AbsoluteExpiresAt) {
		t.Fatal("incorrect session deadline", m.Principal.AbsoluteExpiresAt, late)
	}
	time.Sleep(time.Until(late) + 30*time.Millisecond)
	f.invalid(m)
	f.login(f.u.Username, initialPassword)
}

func TestA02RoleOriginAndNameAreNotAuthority(t *testing.T) {
	db, runtime, installer := newMigratedSchema(t)
	f := newFixtureIn(t, db, runtime)
	f.bootstrap()
	f.u = f.seed("observer", false, d.Enabled, true)
	f.member = f.device(f.u)
	target := f.seed("object", false, d.Enabled, true)
	const code = "identity.archive_clerk"
	catalog, err := d.Freeze(nil)
	check(t, err)
	builtin := access.Role{Code: code, Name: "内置资料维护", Permissions: []string{access.UserRead, access.UserUpdate}}
	catalog.Roles[code] = builtin
	sync := func() {
		catalog.Digest = d.Digest(catalog.Catalog)
		check(t, postgres.SyncCatalog(ctx, installer, catalog, nil, nil))
		f.policy.Catalog = catalog
		f.service = f.withPorts(f.store, f.cache)
	}
	sync()
	role := func(name string) d.Role {
		roles := f.manage(f.admin, "ListRoles", in.Request{Keyword: name}, "").Roles
		if len(roles) != 1 {
			t.Fatal(name, len(roles))
		}
		return *f.manage(f.admin, "GetRole", in.Request{ID: roles[0].ID}, "").Role
	}
	custom := f.role("项目资料维护", builtin.Permissions...)
	start := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	end := start.Add(2 * time.Hour)
	version := int64(1)
	testRole := func(current d.Role) {
		t.Helper()
		q := grantTo(current, f.u.ID, selected(access.UserRead, target.ID), selected(access.UserUpdate, target.ID))
		q.Draft.ValidFrom = &start
		q.Draft.ValidUntil = &end
		grant := f.commit(q).Grant
		list := f.list(f.member, in.Query{Page: 1, PageSize: 20}, "")
		if list.Total != 1 || list.Users[0].ID != target.ID || !slices.Contains(list.Users[0].AllowedActions, access.UserUpdate) {
			t.Fatal("list or action mismatch", current.Code)
		}
		user, e := f.service.GetUser(ctx, f.auth(f.member, in.GetUser, target.ID), target.ID)
		check(t, e)
		if !slices.Equal(user.AllowedActions, list.Users[0].AllowedActions) {
			t.Fatal("inconsistent detail")
		}
		sim := f.manage(f.admin, "InspectAccess", in.Request{Subject: d.UserSubject(f.u.ID), PermissionCode: access.UserUpdate, TargetRef: &d.TargetRef{Domain: access.UserDomain, ID: target.ID}}, "")
		if sim.Inspection.Decision != "INSPECTION_DECISION_ALLOW" || len(sim.Inspection.MatchedSources) != 1 {
			t.Fatal("incorrect simulation", current.Code)
		}
		_, e = f.service.UpdateUser(ctx, f.auth(f.member, in.UpdateUser, target.ID), target.ID, version, in.Update{DisplayName: ptr(fmt.Sprintf("资料更新%d", version))})
		check(t, e)
		version++
		check(t, f.revokeAs(f.admin, grant.ID))
		f.list(f.member, in.Query{Page: 1, PageSize: 20}, "FORBIDDEN")
	}
	testRole(role(builtin.Name))
	testRole(custom)
	builtin.Name = "新的资料维护名称"
	catalog.Roles[code] = builtin
	sync()
	testRole(role(builtin.Name))
	renamed := f.manage(f.admin, "UpdateRole", in.Request{ID: custom.ID, Name: ptr("档案整理员"), ExpectedVersion: custom.Version}, "")
	testRole(*renamed.Role)
}

func TestA11BatchSelfAndProtectedDelegation(t *testing.T) {
	f := d1(t)
	role := f.role("受托分配", access.GrantCreate)
	manager := f.role("附加权限", access.GrantManageProtected)
	reader := f.role("内部阅读", access.UserRead)
	f.commit(grantTo(role, f.u.ID))
	delegate := grantTo(reader, f.b.ID, usersBy(access.UserRead, access.AllUsers))
	f.manage(f.member, "PreviewChange", delegate, "")
	full := grantTo(reader, f.b.ID, usersBy(access.UserRead, access.AllAccounts))
	f.manage(f.member, "PreviewChange", full, "PROTECTED_OPERATION")
	f.manage(f.member, "PreviewChange", grantTo(manager, f.b.ID), "PROTECTED_OPERATION")
	solo := f.seed("protected-only", false, d.Enabled, true)
	f.commit(grantTo(manager, solo.ID))
	actor := f.device(solo)
	f.manage(actor, "PreviewChange", delegate, "FORBIDDEN")
	f.list(actor, in.Query{Page: 1, PageSize: 20}, "FORBIDDEN")
	f.manage(actor, "ListAuthorizationAudits", in.Request{Category: "AUDIT_CATEGORY_AUTHORIZATION"}, "FORBIDDEN")
	batch := in.Request{Operation: "BatchCreateGrants", Reason: "混入本人", Draft: delegate.Draft}
	for n := range 49 {
		who := f.seed(fmt.Sprintf("mixed%02d", n), false, d.Enabled, true)
		batch.Subjects = append(batch.Subjects, d.UserSubject(who.ID))
	}
	batch.Subjects = append(batch.Subjects, d.UserSubject(f.u.ID))
	revision := f.revision()
	f.manage(f.member, "PreviewChange", batch, "SELF_OPERATION_FORBIDDEN")
	batch.PreviewToken = random()
	f.manage(f.member, batch.Operation, batch, "SELF_OPERATION_FORBIDDEN")
	f.expectCount(0, "select count(*) from grants where role_id=?", reader.ID)
	if revision != f.revision() {
		t.Fatal("batch partially advanced")
	}
}

func TestA14LoginAndPreviewRecheck(t *testing.T) {
	db, runtime, installer := newMigratedSchema(t)
	f := newFixtureIn(t, db, runtime)
	f.bootstrap()
	f.u = f.seed("login-race", false, d.Enabled, true)
	reader := f.role("有效期核对", access.AuditAuthorizationRead)
	q := grantTo(reader, f.u.ID)
	end := time.Now().UTC().Add(900 * time.Millisecond).Truncate(time.Microsecond)
	q.Draft.ValidUntil = &end
	temporary := f.commit(q).Grant
	ticket := f.confirm(in.Request{Operation: "RevokeGrant", ID: temporary.ID, ExpectedVersion: 1})
	time.Sleep(time.Until(end) + 25*time.Millisecond)
	f.manage(f.admin, ticket.Operation, ticket, "PREVIEW_STALE")
	f.expectCount(1, "select count(*) from grants where id=? and status='ACTIVE'", temporary.ID)
	gate := pausedLogin{f.store, make(chan struct{}), make(chan struct{})}
	svc := f.withPorts(gate, f.cache)
	var session in.Session
	done := async(func() error {
		var err error
		session, err = svc.Login(ctx, meta(), f.u.Username, initialPassword)
		return err
	})
	select {
	case <-gate.started:
	case <-time.After(3 * time.Second):
		close(gate.release)
		t.Fatal("login did not reach check")
	}
	catalog, err := d.Freeze(nil)
	check(t, err)
	const code = "identity.new_cursor"
	catalog.Roles[code] = access.Role{Code: code, Name: "目录追加", Permissions: []string{access.RoleRead}}
	catalog.Digest = d.Digest(catalog.Catalog)
	err = postgres.SyncCatalog(ctx, installer, catalog, nil, nil)
	close(gate.release)
	check(t, err)
	expect(t, <-done, "DEPENDENCY_UNAVAILABLE")
	if session.SID != "" {
		t.Fatal("issued session across catalogs")
	}
	f.policy.Catalog = catalog
	f.service = f.withPorts(f.store, f.cache)
	login := f.login(f.u.Username, initialPassword)
	if login.Principal.AuthorizationVersion != f.revision() {
		t.Fatal("wrong catalog revision")
	}
}

func TestA06DynamicCoverageAndAuditPerSubject(t *testing.T) {
	f := d1(t)
	// Removal and addition of a subset do not change coverage when another
	// branch supplies the entire manageable directory.
	target := f.seed("owned", false, d.Enabled, true)
	f.exec("update users set created_by=? where id=?", f.u.ID, target.ID)
	reader := f.role("动态管辖范围", access.UserRead)
	f.commit(grantTo(reader, f.u.ID, usersBy(access.UserRead, access.AllUsers)))
	subset := grantTo(reader, f.u.ID, usersBy(access.UserRead, access.CreatedUsers))
	if p := f.impact(subset); len(p.EffectiveAdded) != 0 {
		t.Fatal("creation duplicated current coverage")
	}
	part := f.commit(subset).Grant
	if p := f.impact(in.Request{Operation: "RevokeGrant", ID: part.ID, ExpectedVersion: 1}); len(p.EffectiveRemoved) != 0 {
		t.Fatal("managed directory covers owned records")
	}
	role := f.role("独立安全审计", access.AuditSecurityRead)
	batch := f.commit(in.Request{Operation: "BatchCreateGrants", Subjects: []d.Subject{d.UserSubject(f.b.ID), d.UserSubject(f.u.ID)}, Draft: grantTo(role, f.u.ID).Draft})
	verify := func(batchID string, add bool) {
		t.Helper()
		events := f.manage(f.admin, "ListAuthorizationAudits", in.Request{Category: "AUDIT_CATEGORY_AUTHORIZATION", BatchID: batchID}, "").Events
		if len(events) != 2 {
			t.Fatal("missing events")
		}
		for _, ev := range events {
			var x struct{ Added, Removed, EffectiveAdded, EffectiveRemoved []string }
			check(t, json.Unmarshal([]byte(ev.ChangeSummary), &x))
			config, effective := x.Removed, x.EffectiveRemoved
			if add {
				config, effective = x.Added, x.EffectiveAdded
			}
			if !slices.Equal(config, []string{access.AuditSecurityRead}) || (ev.Subject.ID == f.u.ID) != slices.Contains(effective, access.AuditSecurityRead) {
				t.Fatal("batch attributed a sibling's change to this user", ev.Subject.ID, config, effective)
			}
		}
	}
	verify(batch.BatchID, true)
	var items []in.GrantVersion
	for _, g := range batch.Grants {
		items = append(items, in.GrantVersion{ID: g.ID, ExpectedVersion: g.Version})
	}
	verify(f.commit(in.Request{Operation: "BatchRevokeGrants", Items: items}).BatchID, false)
}

func TestA07EffectiveImpactRequiresAnAccessibleTarget(t *testing.T) {
	f := d1(t)
	x := f.seed("read-target", false, d.Enabled, true)
	y := f.seed("update-target", false, d.Enabled, true)
	r := f.role("不相交的读取与修改", access.UserRead, access.UserUpdate)
	for _, update := range []d.Binding{selected(access.UserUpdate, y.ID), usersBy(access.UserUpdate, access.CreatedUsers)} {
		q := grantTo(r, f.u.ID, selected(access.UserRead, x.ID), update)
		add := f.impact(q)
		if !slices.Contains(add.Added, access.UserUpdate) || !slices.Equal(add.EffectiveAdded, []string{access.UserRead}) {
			t.Fatal("configured but unreachable edit", add.Added, add.EffectiveAdded)
		}
		g := f.commit(q).Grant
		page := f.list(f.member, in.Query{Page: 1, PageSize: 10}, "")
		if page.Total != 1 || page.Users[0].ID != x.ID || slices.Contains(page.Users[0].AllowedActions, access.UserUpdate) {
			t.Fatal("unexpected editable target")
		}
		revoke := in.Request{Operation: "RevokeGrant", ID: g.ID, ExpectedVersion: 1}
		if p := f.impact(revoke); !slices.Equal(p.EffectiveRemoved, []string{access.UserRead}) {
			t.Fatal("empty edit intersection counted as a loss", p.EffectiveRemoved)
		}
		f.commit(revoke)
	}
}

func TestA10EditHelpersBoundToOriginalGrant(t *testing.T) {
	f := d1(t)
	edit := f.role("仅调整授权", access.GrantUpdate)
	f.commit(grantTo(edit, f.u.ID))
	r := f.role("用户查阅调整", access.UserRead)
	who := f.seed("subject", false, d.Enabled, true)
	g := f.commit(grantTo(r, who.ID, usersBy(access.UserRead, access.AllUsers))).Grant
	for _, test := range []in.Request{
		{Operation: "ListGrantSubjects", Kind: d.UserKind},
		{Operation: "ListScopeDefinitions", PermissionCode: access.UserRead},
		{Operation: "ListScopeOptions", PermissionCode: access.UserRead, Code: access.SelectedUsers, ScopeVersion: 2},
		{Operation: "ValidateScope", PermissionCode: access.UserRead, Code: access.AllUsers, ScopeVersion: 2, Subject: d.UserSubject(who.ID), Parameters: d.Parameters{None: &struct{}{}}},
	} {
		test.Intent = "INTENT_UPDATE"
		f.manage(f.member, test.Operation, test, "INVALID_ARGUMENT")
		test.GrantID = g.ID
		result := f.manage(f.member, test.Operation, test, "")
		if test.Operation == "ListGrantSubjects" {
			if len(result.Subjects) != 1 || result.Subjects[0].ID != who.ID {
				t.Fatal("subject selection escaped original grant")
			}
		} else {
			if test.Operation == "ListScopeOptions" {
				own := test
				own.Keyword = who.ID
				if options := f.manage(f.member, test.Operation, own, ""); options.Total != 0 || len(options.Options) != 0 {
					t.Fatal("scope suggestions include the original recipient")
				}
				own.Operation = "ValidateScope"
				own.Subject = d.UserSubject(who.ID)
				own.Keyword = ""
				own.Parameters = d.Parameters{IdentifierList: &d.Values{Values: []string{who.ID}}}
				f.manage(f.member, own.Operation, own, "SCOPE_STALE")
			}
			if test.Operation == "ValidateScope" {
				changed := test
				changed.Subject = d.UserSubject(f.b.ID)
				f.manage(f.member, test.Operation, changed, "INVALID_ARGUMENT")
			}
			test.PermissionCode = access.UserUpdate
			f.manage(f.member, test.Operation, test, "TARGET_NOT_FOUND")
		}
	}
}

func TestA14SensitivityExpiryBoundsUserPlanAndPreview(t *testing.T) {
	f := d1(t)
	ordinary := f.seed("visible-user", false, d.Enabled, true)
	temp := f.seed("finite-control", false, d.Enabled, true)
	role := f.role("两名劳动者", access.UserRead)
	g := f.commit(grantTo(role, f.u.ID, selected(access.UserRead, temp.ID, ordinary.ID))).Grant
	protected := f.role("临时授权操作", access.GrantSuspend)
	until := time.Now().UTC().Add(1500 * time.Millisecond).Truncate(time.Microsecond)
	q := grantTo(protected, temp.ID)
	q.Draft.ValidUntil = &until
	f.commit(q)
	initial := f.auth(f.member, in.GetMe, "").Principal
	revoke := in.Request{Operation: "RevokeGrant", ID: g.ID, ExpectedVersion: 1, Reason: "重新核对覆盖"}
	p := f.impact(revoke)
	if initial.NextChangeAt == nil || !initial.NextChangeAt.Equal(until) || p.ExpiresAt.After(until) {
		t.Fatal("unbounded sensitivity", initial.NextChangeAt, p.ExpiresAt, until)
	}
	page := in.Query{Page: 1, PageSize: 20}
	if f.list(f.member, page, "").Total != 1 {
		t.Fatal("control target was visible")
	}
	time.Sleep(time.Until(until) + 30*time.Millisecond)
	if f.list(f.member, page, "").Total != 2 {
		t.Fatal("expired protection did not release target")
	}
	revoke.PreviewToken = p.PreviewToken
	f.manage(f.admin, revoke.Operation, revoke, "PREVIEW_STALE")
}

func TestA11BatchPreviewReadsDoNotScaleWithSubjectCount(t *testing.T) {
	f := d1(t)
	f.exec("CREATE EXTENSION IF NOT EXISTS pg_stat_statements")
	role := f.role("整批查阅", access.UserRead)
	q := in.Request{Operation: "BatchCreateGrants", Draft: grantTo(role, f.u.ID, selected(access.UserRead, f.u.ID)).Draft}
	for i := range 15 {
		u := f.seed(fmt.Sprintf("batched-%02d", i), false, d.Enabled, true)
		q.Subjects = append(q.Subjects, d.UserSubject(u.ID))
	}
	checkQueries := func(q in.Request) {
		n := func() int64 {
			return f.count("select coalesce(sum(calls),0) from pg_stat_statements where userid='stone_app'::regrole and query ilike 'select%'")
		}
		counts := []int64{}
		for _, size := range []int{1, 15} {
			change := q
			if len(q.Subjects) > 0 {
				change.Subjects = q.Subjects[:size]
			} else {
				change.Items = q.Items[:size]
			}
			before := n()
			f.impact(change)
			counts = append(counts, n()-before)
		}
		t.Log(q.Operation, "1 and 15 subjects", counts)
		if counts[0] < 1 || counts[1] > counts[0]+1 {
			t.Fatal("per-item queries", counts)
		}
	}
	checkQueries(q)
	rv := in.Request{Operation: "BatchRevokeGrants"}
	for _, g := range f.commit(q).Grants {
		rv.Items = append(rv.Items, in.GrantVersion{ID: g.ID, ExpectedVersion: g.Version})
	}
	checkQueries(rv)

	// Overlap with an ownership-based branch needs actual directory facts.
	// Its comparisons must also be batched across the 15 subjects.
	q.Draft = grantTo(role, f.u.ID, usersBy(access.UserRead, access.CreatedUsers)).Draft
	checkQueries(q)
	f.commit(q)
	checkQueries(rv)
}
