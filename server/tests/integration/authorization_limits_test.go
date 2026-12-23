//go:build integration

package integration

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"testing"
	"time"

	"gorm.io/gorm"

	"stone-links/server/internal/access"
	"stone-links/server/internal/modules/identity"
	d "stone-links/server/internal/modules/identity/domain"
	in "stone-links/server/internal/modules/identity/port/inbound"
)

// Quantity tests run in an isolated schema with their own base migrations.
// Neither their catalog entries nor their business rows enter the base schema.
type boundaryStore struct{}

const subjectAction = "capacity.item.op_001"
const actionRPC = "/capacity.v1.Items/Apply001"

func limitsCatalog() in.Extension {
	x := access.Module{Module: "capacity", Version: 1, RPCs: map[string]string{}}
	for i := 1; i <= 101; i++ {
		code := fmt.Sprintf("capacity.item.op_%03d", i)
		x.Permissions = append(x.Permissions, access.Permission{Code: code, Name: code, Module: x.Module, FullScope: []string{"capacity.item.all"}, ScopeDomain: "capacity.item", ScopeRequired: true, SubjectKinds: []string{in.UserKind}, Version: 1, SortOrder: int32(i)})
		x.RPCs[fmt.Sprintf("/capacity.v1.Items/Apply%03d", i)] = code
	}
	for i := 1; i <= 9; i++ {
		code := fmt.Sprintf("capacity.item.condition_%d", i)
		x.Scopes = append(x.Scopes, access.ScopeDefinition{Code: code, Name: code, Module: x.Module, Domain: "capacity.item", Version: 1, EditorKey: "identity.identifier_list", ParameterType: "PARAMETER_TYPE_IDENTIFIER_LIST", Constraints: access.Constraints{MinimumCount: 1, MaximumCount: 100, Searchable: true}, Capabilities: []string{"MATCH", "FILTER", "PREVIEW", "REVISION"}})
	}
	x.Scopes = append(x.Scopes, access.ScopeDefinition{Code: "capacity.item.all", Name: "全部", Module: x.Module, Domain: "capacity.item", Version: 1, EditorKey: "identity.none", ParameterType: access.ParameterType("none"), ManagedOnly: true, Capabilities: []string{"MATCH", "FILTER", "ALL"}})
	return in.Extension{Definition: x, Provider: boundaryStore{}}
}
func (boundaryStore) Revision(ctx context.Context, v in.View, _ in.Subject) (string, error) {
	var revision string
	err := v.Native().(*sql.Tx).QueryRowContext(ctx, "SELECT revision::text FROM ownership WHERE id=1").Scan(&revision)
	return revision, err
}
func (boundaryStore) Validate(ctx context.Context, v in.View, _, _ in.Subject, c in.Condition) (in.Condition, error) {
	var n int
	if c.ScopeCode == "capacity.item.all" && c.Parameters.None != nil {
		return c, nil
	}
	if c.Parameters.IdentifierList == nil {
		return c, d.Fail("SCOPE_STALE")
	}
	ids := c.Parameters.IdentifierList.Values
	err := v.Native().(*sql.Tx).QueryRowContext(ctx, "SELECT count(*) FROM choices WHERE id=ANY($1::text[])", ids).Scan(&n)
	if err != nil {
		return c, err
	}
	if n != len(ids) {
		return c, d.Fail("SCOPE_STALE")
	}
	return c, nil
}
func (boundaryStore) Describe(_ context.Context, _ in.View, c in.Condition) (string, error) {
	return c.ScopeCode, nil
}
func (boundaryStore) Options(ctx context.Context, v in.View, _ in.Subject, _ string, _ access.ScopeDefinition, keyword string, page, size int32) ([]access.Option, int64, error) {
	tx := v.Native().(*sql.Tx)
	var total int64
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM choices WHERE strpos(id,$1)>0", keyword).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := tx.QueryContext(ctx, "SELECT id FROM choices WHERE strpos(id,$1)>0 ORDER BY id LIMIT $2 OFFSET $3", keyword, size, (int64(page)-1)*int64(size))
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var options []access.Option
	for rows.Next() {
		var option access.Option
		if err = rows.Scan(&option.Value); err != nil {
			return nil, 0, err
		}
		option.Label = option.Value
		options = append(options, option)
	}
	return options, total, rows.Err()
}
func (boundaryStore) Match(ctx context.Context, v in.View, _ in.Subject, c in.Condition, target in.TargetRef, _ []in.ContextValue) (bool, error) {
	var found bool
	if c.ScopeCode == "capacity.item.all" && c.Parameters.None != nil {
		err := v.Native().(*sql.Tx).QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM choices WHERE id=$1)", target.ID).Scan(&found)
		return found, err
	}
	err := v.Native().(*sql.Tx).QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM choices WHERE id=$1 AND id=ANY($2::text[]))", target.ID, c.Parameters.IdentifierList.Values).Scan(&found)
	return found, err
}
func isolatedCatalog(t *testing.T) (*fixture, *gorm.DB, *gorm.DB) {
	t.Helper()
	db, runtime, catalog := newMigratedSchema(t)
	for _, query := range []string{"SELECT * FROM audit_logs LIMIT 0", "SELECT * FROM users LIMIT 0", "UPDATE users SET version=version WHERE FALSE", "UPDATE grants SET version=version WHERE FALSE", "SELECT * FROM authorization_audits LIMIT 0"} {
		if catalog.Exec(query).Error == nil {
			t.Fatal("maintenance privilege exceeded", query)
		}
	}
	f := newFixtureIn(t, db, runtime)
	f.exec("CREATE TABLE choices(id text PRIMARY KEY)")
	f.exec("INSERT INTO choices SELECT lpad(i::text,3,'0') FROM generate_series(1,101) AS i")
	f.exec("CREATE TABLE ownership(id int PRIMARY KEY, holder uuid, revision bigint NOT NULL)")
	f.exec("INSERT INTO ownership VALUES(1,NULL,1)")
	f.exec("GRANT SELECT ON choices,ownership TO stone_app")
	f.exec("GRANT UPDATE(holder,revision) ON ownership TO stone_app")
	f.config.Extensions = []in.Extension{limitsCatalog()}
	check(t, identity.SyncCatalog(ctx, catalog, f.config.Extensions, nil, nil))
	f.service = f.makeService(runtime, redisClient)
	f.bootstrap()
	f.u = f.seed("limit-member", false, d.Enabled, true)
	f.admin = f.device(f.a)
	f.member = f.device(f.u)
	if !f.service.CatalogReady(ctx) {
		t.Fatal("test extension not ready")
	}
	return f, catalog, runtime
}

func quantityBinding(code string, groups, conditions, values int) d.Binding {
	b := d.Binding{PermissionCode: code, Mode: d.Scoped}
	for i := range groups {
		g := d.Group{}
		for j := range conditions {
			var ids []string
			for k := range values {
				ids = append(ids, fmt.Sprintf("%03d", 1+(i+k)%101))
			}
			g.Conditions = append(g.Conditions, d.Condition{ScopeCode: fmt.Sprintf("capacity.item.condition_%d", j+1), ScopeVersion: 1, Parameters: d.Parameters{IdentifierList: &d.Values{Values: ids}}})
		}
		b.Groups = append(b.Groups, g)
	}
	return b
}

func TestRL07GR04IsolatedQuantityLimits(t *testing.T) {
	f, catalog, runtime := isolatedCatalog(t)
	f.expectCount(101, "SELECT count(*) FROM permissions WHERE module='capacity'")
	f.expectCount(101, "SELECT count(*) FROM choices")
	f.expectCount(0, "SELECT count(*) FROM public.permissions WHERE module='capacity'")
	var codes []string
	for _, p := range f.config.Extensions[0].Definition.Permissions {
		codes = append(codes, p.Code)
	}
	for _, code := range codes {
		if !slices.Contains(f.admin.Principal.Permissions, code) || slices.Contains(f.member.Principal.Permissions, code) {
			t.Fatalf("incomplete or leaked managed role across the 100-action boundary: %s", code)
		}
	}
	f.expectCount(101, "SELECT count(*) FROM grant_scope_conditions WHERE scope_code='capacity.item.all'")
	q := in.Request{Code: "capacity.item.condition_1", PermissionCode: subjectAction, ScopeVersion: 1, Intent: "INTENT_CREATE", PageSize: 100}
	for page, n := range []int{100, 1, 0} {
		q.Page = int32(page + 1)
		r := f.manage(f.admin, "ListScopeOptions", q, "")
		if r.Total != 101 || len(r.Options) != n {
			t.Fatal("incorrect candidate page", page, r.Total, len(r.Options))
		}
	}
	all := f.role("数量边界", codes[:100]...)
	if all.PermissionCount != 100 {
		t.Fatal("100 permissions not applied")
	}
	f.expectCount(100, "SELECT count(*) FROM role_permissions WHERE role_id=? AND retired_at IS NULL", all.ID)
	managedOnly := f.role("不可复制托管专用范围", subjectAction)
	claim := d.Binding{PermissionCode: subjectAction, Mode: d.Scoped, Groups: []d.Group{{Conditions: []d.Condition{{
		ScopeCode: "capacity.item.all", ScopeVersion: 1, Parameters: d.Parameters{None: &struct{}{}},
	}}}}}
	f.manage(f.admin, "PreviewChange", grantTo(managedOnly, f.u.ID, claim), "PROTECTED_OPERATION")
	over := in.Request{Operation: "SetRolePermissions", ID: all.ID, ExpectedVersion: all.Version, PermissionCodes: codes, Reason: "超过 100 条"}
	f.manage(f.admin, "PreviewChange", over, "INVALID_ARGUMENT")
	f.expectCount(100, "SELECT count(*) FROM role_permissions WHERE role_id=? AND retired_at IS NULL", all.ID)
	f.expectCount(all.Version, "SELECT version FROM roles WHERE id=?", all.ID)
	t.Log("RL07 installed=101 submitted=100 committed=100 rejected=101")
	bindings := make([]d.Binding, 100)
	for i := range bindings {
		bindings[i] = quantityBinding(codes[i], 1, 1, 1)
	}
	g := f.commit(grantTo(all, f.u.ID, bindings...)).Grant
	if len(g.Bindings) != 100 {
		t.Fatal("100 bindings not saved")
	}
	f.expectCount(100, "SELECT count(*) FROM grant_scope_groups WHERE grant_id=?", g.ID)
	check(t, f.service.Execute(ctx, d.UserSubject(f.u.ID), 1, actionRPC, false, func(_ in.View, p in.Plan) error {
		if len(p.Related) != 99 {
			t.Fatal("sibling plan count")
		}
		for code, sibling := range p.Related {
			if sibling.PermissionCode != code || sibling.AccessRevision != p.AccessRevision || len(sibling.Related) != 0 {
				t.Fatal("mismatched sibling")
			}
		}
		return nil
	}))
	f.commit(in.Request{Operation: "RevokeGrant", ID: g.ID, ExpectedVersion: 1})
	over.PermissionCodes = []string{}
	if f.commit(over).Role.PermissionCount != 0 {
		t.Fatal("role not cleared")
	}
	one := f.role("单项数量", subjectAction)
	for _, tc := range []struct {
		groups, conditions, values int
		valid                      bool
	}{
		{1, 1, 1, true}, {10, 1, 1, true}, {11, 1, 1, false}, {1, 8, 1, true}, {1, 9, 1, false}, {1, 1, 100, true}, {1, 1, 101, false},
		{0, 1, 1, false}, {1, 0, 1, false}, {1, 1, 0, false},
	} {
		t.Logf("GR04 groups=%d conditions=%d values=%d valid=%t", tc.groups, tc.conditions, tc.values, tc.valid)
		draft := grantTo(one, f.u.ID, quantityBinding(subjectAction, tc.groups, tc.conditions, tc.values))
		if !tc.valid {
			rev := f.revision()
			f.manage(f.admin, "PreviewChange", draft, "INVALID_ARGUMENT")
			f.expectCount(rev, "SELECT revision FROM authorization_state")
			continue
		}
		saved := f.commit(draft).Grant
		f.expectCount(int64(tc.groups*tc.conditions), "SELECT count(*) FROM grant_scope_conditions c JOIN grant_scope_groups x ON x.id=c.group_id WHERE x.grant_id=?", saved.ID)
		f.expectCount(int64(tc.values), "SELECT jsonb_array_length(c.parameters->'identifierList'->'values') FROM grant_scope_conditions c JOIN grant_scope_groups x ON x.id=c.group_id WHERE x.grant_id=? LIMIT 1", saved.ID)
		f.commit(in.Request{Operation: "RevokeGrant", ID: saved.ID, ExpectedVersion: 1})
	}
	duplicate := quantityBinding(subjectAction, 1, 2, 2)
	inverted := duplicate.Groups[0]
	inverted.Conditions = slices.Clone(inverted.Conditions)
	slices.Reverse(inverted.Conditions)
	duplicate.Groups = append(duplicate.Groups, inverted)
	f.manage(f.admin, "PreviewChange", grantTo(one, f.u.ID, duplicate), "INVALID_ARGUMENT")
	if err := identity.SyncCatalog(ctx, catalog, []in.Extension{func() in.Extension {
		other := limitsCatalog()
		other.Definition.Permissions[0].RiskLevel = access.RiskProtected
		return other
	}()}, nil, nil); err == nil {
		t.Fatal("same-version drift allowed")
	}
	if !f.service.CatalogReady(ctx) {
		t.Fatal("rejected catalog changed current version")
	}
	// Simulate and then change the same scope. The old plan must not
	// survive replacement, removal of its provider, or later revocation.
	// An incompatible condition must suppress its whole AND group while
	// retaining the other OR branch. A provider lock timeout must fail closed.
	compound := quantityBinding(subjectAction, 2, 2, 1)
	pair := f.commit(grantTo(one, f.u.ID, compound)).Grant
	f.exec(`UPDATE grant_scope_conditions c SET scope_version=2 FROM grant_scope_groups x
	WHERE x.id=c.group_id AND x.grant_id=? AND c.scope_code='capacity.item.condition_2'
	AND c.parameters->'identifierList'->'values'->>0='001'`, pair.ID)
	for _, id := range []string{"001", "002"} {
		result := f.manage(f.admin, "InspectAccess", in.Request{Subject: d.UserSubject(f.u.ID), PermissionCode: subjectAction, TargetRef: &d.TargetRef{Domain: "capacity.item", ID: id}}, "").Inspection
		if (result.Decision == "INSPECTION_DECISION_ALLOW") != (id == "002") {
			t.Fatal("partial conjunction accepted")
		}
		t.Logf("SC10 target=%s decision=%s", id, result.Decision)
	}
	blocker := f.maintenance.Begin()
	defer blocker.Rollback()
	check(t, blocker.Exec("LOCK TABLE choices IN ACCESS EXCLUSIVE MODE").Error)
	limited, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancel()
	err := f.service.Execute(limited, d.UserSubject(f.u.ID), 1, actionRPC, false, func(in.View, in.Plan) error { t.Fatal("provider failure ran handler"); return nil })
	expect(t, err, "DEPENDENCY_UNAVAILABLE")
	check(t, blocker.Rollback().Error)
	t.Log("SC10 driver deadline while locked provider rejected request, no handler executed")
	f.commit(in.Request{Operation: "RevokeGrant", ID: pair.ID, ExpectedVersion: 1})
	first := f.commit(grantTo(one, f.u.ID, quantityBinding(subjectAction, 1, 1, 1))).Grant
	checkAccess := func(id string, allow bool) {
		r := f.manage(f.admin, "InspectAccess", in.Request{Subject: d.UserSubject(f.u.ID), PermissionCode: subjectAction, TargetRef: &d.TargetRef{Domain: "capacity.item", ID: id}}, "").Inspection
		if (r.Decision == "INSPECTION_DECISION_ALLOW") != allow {
			t.Fatal("stale inspection")
		}
		t.Logf("AX06 id=%s decision=%s", id, r.Decision)
	}
	checkAccess("001", true)
	nextScope := quantityBinding(subjectAction, 1, 1, 1)
	nextScope.Groups[0].Conditions[0].Parameters.IdentifierList.Values = []string{"002"}
	f.commit(in.Request{Operation: "ReplaceGrant", ID: first.ID, ExpectedVersion: 1, Draft: d.Draft{RoleID: one.ID, ExpectedRoleVersion: one.Version, ValidFrom: &first.ValidFrom, Scopes: scopesFor(one, nextScope)}})
	checkAccess("001", false)
	checkAccess("002", true)
	if err := identity.SyncCatalog(ctx, catalog, nil, nil, nil); err == nil || !f.service.CatalogReady(ctx) {
		t.Fatal("missing module must not implicitly retire active permissions")
	}
	check(t, identity.SyncCatalog(ctx, catalog, nil, []string{"capacity"}, nil))
	f.expectCount(0, "SELECT count(*) FROM permissions WHERE module='capacity' AND status='ACTIVE'")
	f.expectCount(101, "SELECT count(*) FROM permissions WHERE module='capacity' AND status='RETIRED'")
	if f.service.CatalogReady(ctx) {
		t.Fatal("mixed catalog accepted")
	}
	f.config.Extensions = nil
	f.service = f.makeService(runtime, redisClient)
	if !f.service.CatalogReady(ctx) {
		t.Fatal("base not ready after removal")
	}
	before := f.manage(f.admin, "GetGrant", in.Request{ID: first.ID}, "").Grant
	if !slices.Contains(before.Causes, "ROLE_UNAVAILABLE") || len(before.Bindings) != 0 || before.AcceptedRoleVersion != one.Version {
		t.Fatal("retired generation contributed or lost accepted version")
	}
	history := f.manage(f.admin, "GetRolePermissions", in.Request{ID: one.ID}, "")
	if !slices.Contains(history.RetiredCodes, subjectAction) {
		t.Fatal("missing retired action")
	}
	if slices.Contains(f.auth(f.member, in.GetMe, "").Principal.Permissions, subjectAction) {
		t.Fatal("retired action active")
	}
	expect(t, f.service.Execute(ctx, d.UserSubject(f.u.ID), 1, actionRPC, false, func(in.View, in.Plan) error {
		t.Fatal("retired handler called")
		return nil
	}), "FORBIDDEN")
	f.commit(in.Request{Operation: "RevokeGrant", ID: first.ID, ExpectedVersion: 2})
	t.Logf("AX06 GR15 provider removed, historical causes=%v visible, execution rejected, revoked", before.Causes)
}

func TestXC14BatchTransferAndDisable(t *testing.T) {
	f, _, _ := isolatedCatalog(t)
	first := f.role("转移操作", subjectAction)
	const secondAction = "capacity.item.op_002"
	second := f.role("批量操作", secondAction)
	for round := range 20 {
		u := f.seed(fmt.Sprintf("owner-%02d", round), false, d.Enabled, true)
		dst := f.seed(fmt.Sprintf("destination-%02d", round), false, d.Enabled, true)
		f.exec("UPDATE ownership SET holder=?,revision=revision+1 WHERE id=1", u.ID)
		start := f.count("SELECT revision FROM ownership WHERE id=1")
		f.commit(grantTo(first, u.ID, quantityBinding(subjectAction, 1, 1, 2)))
		session := f.device(u)
		auth, e := f.service.AuthenticateSession(ctx, next(session), true)
		check(t, e)
		invalid := next(session)
		invalid.CSRF = ""
		_, e = f.service.AuthenticateSession(ctx, invalid, true)
		expect(t, e, "CSRF_REJECTED")
		q := grantTo(second, u.ID, quantityBinding(secondAction, 1, 1, 1))
		q.Subject = in.Subject{}
		q.Operation = "BatchCreateGrants"
		q.Subjects = []in.Subject{d.UserSubject(u.ID), d.UserSubject(dst.ID)}
		batchMeta, transferMeta, disableMeta := next(f.admin), next(session), next(f.admin)
		batch := f.writeRequest(batchMeta, f.confirm(q))
		disable := func() error {
			_, e := f.service.DisableUser(ctx, disableMeta, u.ID, 1)
			return e
		}
		transfer := func() error {
			observed := in.WithAudit(ctx, transferMeta.RequestID, transferMeta.ClientRequestID, "capacity.item", dst.ID)
			return f.service.Execute(observed, d.UserSubject(auth.User.ID), auth.AuthVersion, actionRPC, true, func(v in.View, p in.Plan) error {
				tx := v.Native().(*sql.Tx)
				var current string
				var revision int64
				if e := tx.QueryRowContext(ctx, "SELECT holder,revision FROM ownership WHERE id=1 FOR UPDATE").Scan(&current, &revision); e != nil {
					return e
				}
				if current != p.Subject.ID || revision != start {
					return d.Fail("TARGET_NOT_FOUND")
				}
				ok, e := in.Filter(p, func(c in.Condition) (bool, error) {
					if c.ScopeCode == "capacity.item.all" && c.Parameters.None != nil {
						return true, nil
					}
					if c.Parameters.IdentifierList == nil {
						return false, d.Fail("FORBIDDEN")
					}
					values := c.Parameters.IdentifierList.Values
					return slices.Contains(values, "001") && slices.Contains(values, "002"), nil
				}, func(v []bool) bool { return !slices.Contains(v, false) }, func(v []bool) bool { return slices.Contains(v, true) })
				if e != nil || !ok {
					return d.Fail("FORBIDDEN")
				}
				updated, e := tx.ExecContext(ctx, "UPDATE ownership SET holder=$1,revision=revision+1 WHERE holder=$2 AND id=1 AND revision=$3", dst.ID, p.Subject.ID, revision)
				if e != nil {
					return e
				}
				if count, e := updated.RowsAffected(); e != nil || count != 1 {
					return d.Fail("TARGET_NOT_FOUND")
				}
				return nil
			})
		}
		orders := [][]string{{"transfer", "batch", "disable"}, {"batch", "transfer", "disable"}, {"disable", "batch", "transfer"}, {"disable", "transfer", "batch"}}
		order := orders[round%len(orders)]
		work := map[string]request{"transfer": transfer, "batch": batch, "disable": disable}
		tasks := map[string]<-chan error{}
		blocker := f.maintenance.Begin()
		check(t, blocker.Exec("SELECT id FROM authorization_state WHERE id=1 FOR UPDATE").Error)
		var waiting []int
		func() {
			defer blocker.Rollback()
			for i, action := range order {
				tasks[action] = async(work[action])
				waitUntil(t, func() bool { waiting = lockWaiters(t); return len(waiting) == i+1 })
			}
			check(t, blocker.Commit().Error)
		}()
		move, assign, stop := <-tasks["transfer"], <-tasks["batch"], <-tasks["disable"]
		t.Logf("round=%d blocked=%v order=%v transfer=%s batch=%s disable=%s", round, waiting, order, reasonOf(move), reasonOf(assign), reasonOf(stop))
		check(t, stop)
		f.versions(u.ID, 2, 2)
		if order[0] == "disable" {
			expect(t, move, "SESSION_INVALID")
			f.expectCount(1, "SELECT count(*) FROM ownership WHERE holder=? AND revision=?", u.ID, start)
			f.expectCount(0, "SELECT count(*) FROM audit_logs WHERE request_id=? AND result='SUCCESS'", transferMeta.RequestID)
		} else {
			check(t, move)
			f.expectCount(1, "SELECT count(*) FROM ownership WHERE holder=? AND revision=?", dst.ID, start+1)
			f.expectCount(1, "SELECT count(*) FROM audit_logs WHERE request_id=? AND result='SUCCESS'", transferMeta.RequestID)
		}
		n := int64(0)
		if order[0] == "batch" {
			check(t, assign)
			n = 2
		} else {
			expect(t, assign, "PREVIEW_STALE")
		}
		f.expectCount(n, "SELECT count(*) FROM grants WHERE role_id=? AND user_id IN ?", second.ID, []string{u.ID, dst.ID})
		f.expectCount(n, "SELECT count(*) FROM audit_logs WHERE request_id=? AND result='SUCCESS'", batchMeta.RequestID)
		if len(lockWaiters(t)) != 0 {
			t.Fatal("lock leak")
		}
	}
}
