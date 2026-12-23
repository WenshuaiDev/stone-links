package application

import (
	"context"
	"slices"
	"testing"
	"time"

	a "stone-links/server/internal/access"
	d "stone-links/server/internal/modules/identity/domain"
	in "stone-links/server/internal/modules/identity/port/inbound"
	out "stone-links/server/internal/modules/identity/port/outbound"
)

const (
	archiveRead    = "archive.entry.read"
	archiveMove    = "archive.entry.move"
	archiveMap     = "archive.folder.read"
	archiveBy      = "archive.entry.by_folder"
	archiveTo      = "archive.entry.destination"
	archiveFolders = "archive.folder.selected"
)

type archiveProvider struct {
	d.ScopeProvider
	calls []string
}

func (p *archiveProvider) Validate(_ context.Context, _ d.View, _, _ d.Subject, c d.Condition) (d.Condition, error) {
	return c, nil
}
func (p *archiveProvider) Revision(context.Context, d.View, d.Subject) (string, error) {
	return "14", nil
}
func (p *archiveProvider) ValidateBindings(sub d.Subject, purpose string, current map[string]string, bindings map[string]d.Binding) map[string]string {
	if sub.ID == "" || current[a.SelfRead] != "" || bindings[a.SelfRead].Generation != "" {
		panic("untrusted subject or foreign action")
	}
	p.calls = append(p.calls, purpose)
	if binding, ok := bindings[archiveMove]; ok && (binding.Generation != current[archiveMove] || len(bindings[archiveRead].Groups) == 0) {
		return map[string]string{archiveMove: "groups"}
	}
	return nil
}
func (p *archiveProvider) ValidateTarget(_ string, t d.TargetRef, _ []d.ContextValue) error {
	if t.ID == "invalid" {
		return d.Invalid("targetRef.id")
	}
	return nil
}
func (p *archiveProvider) InspectBranch(_ context.Context, _ d.View, plan d.Plan, t d.TargetRef, _ []d.ContextValue) (bool, error) {
	if len(plan.Branches) != 1 || len(plan.Branches[0].Required) != 2 || plan.PermissionCode != archiveMove || plan.Reference == nil {
		panic("incomplete branch")
	}
	p.calls = append(p.calls, "inspect")
	return t.ID == "visible", nil
}
func (p *archiveProvider) CompareCoverage(_ context.Context, _ d.View, left, right d.Plan) (d.Coverage, error) {
	if len(left.Branches) != 2 || len(right.Branches) != 1 || left.Subject != right.Subject {
		panic("incomplete unions")
	}
	p.calls = append(p.calls, "compare")
	return d.Coverage{Retained: true}, nil
}

func archiveExtension(provider d.ScopeProvider) d.Extension {
	m := a.Module{Module: "archive", Version: 1, RPCs: map[string]string{
		"/archive.v1.Archive/Read": archiveRead, "/archive.v1.Archive/Move": archiveMove, "/archive.v1.Archive/Folders": archiveMap,
	}}
	for _, code := range []string{archiveBy, archiveTo, archiveFolders} {
		domain := "archive.entry"
		if code == archiveFolders {
			domain = "archive.folder"
		}
		m.Scopes = append(m.Scopes, a.ScopeDefinition{Code: code, Module: m.Module, Domain: domain, Name: code, Version: 1,
			Capabilities: []string{"MATCH", "FILTER", "PREVIEW", "REVISION"}, EditorKey: "identity.identifier_list",
			ParameterType: a.ParameterType("identifierList"), Constraints: a.Constraints{MinimumCount: 1, MaximumCount: 100, Searchable: true}})
	}
	for _, code := range []string{archiveRead, archiveMove, archiveMap} {
		p := a.Permission{Code: code, Module: m.Module, Name: code, Version: 1, SubjectKinds: []string{d.UserKind}, ScopeRequired: true, ScopeDomain: "archive.entry"}
		switch code {
		case archiveRead:
			p.ScopeRules = []a.ScopeRule{{Code: archiveBy}}
			p.Projections = []string{archiveMap}
		case archiveMove:
			p.ScopeRules = []a.ScopeRule{{Code: archiveBy, GroupSlot: "origin"}, {Code: archiveTo, GroupSlot: "destination"}}
			p.ReferenceScopes = []string{archiveBy}
			p.Dependencies = []string{archiveRead}
		case archiveMap:
			p.ScopeDomain = "archive.folder"
		}
		m.Permissions = append(m.Permissions, p)
	}
	return d.Extension{Definition: m, Provider: provider}
}

// This fixture runs in the base build without importing any optional module.
func TestExtensionActionPolicy(t *testing.T) {
	provider := &archiveProvider{}
	ext := archiveExtension(provider)
	catalog, err := d.Freeze([]d.Extension{ext})
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []func(*a.Permission){
		func(p *a.Permission) { p.Projections = []string{a.UserRead} },
		func(p *a.Permission) { p.Projections = []string{archiveMap, archiveMap} },
		func(p *a.Permission) { p.ReferenceScopes = []string{archiveBy, archiveBy} },
		func(p *a.Permission) { p.ReferenceScopes = []string{a.SelectedUsers} },
		func(p *a.Permission) { p.ScopeRules = []a.ScopeRule{{Code: archiveFolders}} },
		func(p *a.Permission) { p.Dependencies = []string{archiveMap} },
	} {
		x := archiveExtension(provider)
		bad(&x.Definition.Permissions[0])
		if _, e := d.Freeze([]d.Extension{x}); e == nil {
			t.Fatal("invalid action policy accepted")
		}
	}
	sub := d.UserSubject(newID())
	v := &view{Service: New(nil, nil, nil, time.Now, nil, Policy{Catalog: catalog}), ctx: context.Background(), state: out.State{At: time.Now().UTC()}}
	item := func(scope string) d.Condition {
		return d.Condition{ScopeCode: scope, ScopeVersion: 1, Parameters: d.Parameters{IdentifierList: &d.Values{Values: []string{sub.ID}}}}
	}
	binding := func(code string, scopes ...string) d.Binding {
		g := d.Group{}
		for _, scope := range scopes {
			g.Conditions = append(g.Conditions, item(scope))
		}
		return d.Binding{Mode: d.Scoped, Generation: newID(), PermissionCode: code, Groups: []d.Group{g}}
	}
	if _, err = catalog.NormalizeBinding(binding(archiveRead, archiveTo)); err == nil {
		t.Fatal("unregistered scope accepted")
	}
	if _, err = catalog.NormalizeBinding(binding(archiveMove, archiveBy)); err == nil {
		t.Fatal("missing destination accepted")
	}
	read, move := binding(archiveRead, archiveBy), binding(archiveMove, archiveBy, archiveTo)
	grant := d.GrantRecord{ID: newID(), Subject: d.SubjectSummary{Subject: sub, Available: true}, RoleStatus: d.RoleEnabled, Status: d.Active, AcceptedRoleVersion: 1,
		Current:    map[string]string{archiveRead: read.Generation, archiveMove: move.Generation, a.SelfRead: newID()},
		Introduced: map[string]int64{archiveRead: 1, archiveMove: 1, a.SelfRead: 1}, Bindings: []d.Binding{read, move}}
	branches, err := v.evaluate(&grant)
	if err != nil || len(branches) != 2 {
		t.Fatal("valid branch rejected", err)
	}
	grant.Bindings = []d.Binding{move}
	denied, err := v.evaluate(&grant)
	if err != nil || len(denied) > 0 || !slices.Contains(grant.Causes, "INVALID_SCOPE") {
		t.Fatal("partial grant remained usable", err)
	}
	res := resolved{subject: grant.Subject, plans: map[string]d.Plan{archiveMap: {PermissionCode: archiveMap}, a.UserRead: {PermissionCode: a.UserRead},
		archiveMove: {Subject: sub, PermissionCode: archiveMove, Branches: []d.Branch{branches[archiveMove]}}}}
	related := v.related(res, catalog.Permissions[archiveRead], true)
	if len(related) != 2 || related[archiveMove].PermissionCode != archiveMove || related[archiveMap].PermissionCode != archiveMap {
		t.Fatal("projection scope incorrect")
	}
	guard := v.reference(sub, catalog.Permissions[archiveMove], nil)
	if _, _, _, err = guard(archiveTo, newID()); failureReason(err) != "FORBIDDEN" {
		t.Fatal("unregistered reference accepted")
	}
	c := change{view: v, req: in.Request{PermissionCode: archiveMove, TargetRef: &d.TargetRef{Domain: "archive.entry", ID: "visible"}}, facts: map[string]string{}}
	var result in.Response
	if e := c.match(res, &result); e != nil || result.Inspection.Decision != "INSPECTION_DECISION_ALLOW" {
		t.Fatal("inspection failed", e)
	}
	c.req.TargetRef.ID = "invalid"
	if e := c.match(res, &result); failureReason(e) != "INVALID_ARGUMENT" {
		t.Fatal("invalid target accepted")
	}
	key := impactKey{subject: sub, code: archiveRead}
	delta := &coverageDelta{code: archiveRead, before: branches[archiveRead]}
	union := map[d.Subject]map[string][]d.Branch{sub: {archiveRead: {branches[archiveRead]}}}
	var warnings []string
	if err = c.moduleImpact(map[impactKey][]*coverageDelta{key: {delta}}, nil, union, &warnings); err != nil || delta.lost || len(warnings) != 1 {
		t.Fatal("covered source reported as a loss", err)
	}
	if !slices.Equal(provider.calls, []string{"runtime", "runtime", "inspect", "compare"}) {
		t.Fatal(provider.calls)
	}
	c.policy.Catalog.Providers["archive"] = nil
	if _, e := c.evaluate(&grant); failureReason(e) != "DEPENDENCY_UNAVAILABLE" {
		t.Fatal("missing authoritative provider did not stop resolution")
	}
	if err = c.moduleImpact(map[impactKey][]*coverageDelta{key: {delta}}, nil, union, &warnings); err != nil || !slices.Equal(c.impact.UncertainActions, []string{archiveRead}) {
		t.Fatal("coverage uncertainty suppressed")
	}
}
