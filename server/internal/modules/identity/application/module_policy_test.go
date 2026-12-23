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
	archiveAll     = "archive.entry.all"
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
	for _, code := range []string{archiveAll, "archive.entry.any_target", "archive.folder.all"} {
		domain := "archive.entry"
		if code == "archive.folder.all" {
			domain = "archive.folder"
		}
		m.Scopes = append(m.Scopes, a.ScopeDefinition{Code: code, Domain: domain, Module: m.Module, Name: code, Version: 1, ParameterType: a.ParameterType("none"), EditorKey: "identity.none", Capabilities: []string{"MATCH", "FILTER", "ALL"}})
	}
	for _, code := range []string{archiveRead, archiveMove, archiveMap} {
		p := a.Permission{Code: code, Module: m.Module, Name: code, Version: 1, SubjectKinds: []string{d.UserKind}, ScopeRequired: true, ScopeDomain: "archive.entry"}
		switch code {
		case archiveRead:
			p.FullScope = []string{archiveAll}
			p.ScopeRules = []a.ScopeRule{{Code: archiveBy}, {Code: archiveAll}}
			p.Projections = []string{archiveMap}
		case archiveMove:
			p.FullScope = []string{archiveAll, "archive.entry.any_target"}
			p.ScopeRules = []a.ScopeRule{{Code: archiveBy, GroupSlot: "origin"}, {Code: archiveTo, GroupSlot: "destination"}, {Code: archiveAll, GroupSlot: "origin"}, {Code: "archive.entry.any_target", GroupSlot: "destination"}}
			p.ReferenceScopes = []string{archiveBy}
			p.Dependencies = []string{archiveRead}
		case archiveMap:
			p.ScopeDomain = "archive.folder"
			p.FullScope = []string{"archive.folder.all"}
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

// Exercise the extension point without installing a business module. The two
// sources require a global action or an action from a different scoped domain.
func TestConditionalArchiveSources(t *testing.T) {
	const (
		readAll  = "archive.library.read"
		download = "archive.entry.download"
	)
	example := func() d.Extension {
		ext := archiveExtension(&archiveProvider{})
		m := &ext.Definition
		m.RPCs["/archive.v1.Archive/Library"] = readAll
		m.RPCs["/archive.v1.Archive/Download"] = download
		m.Permissions = append(m.Permissions,
			a.Permission{Code: readAll, Name: readAll, Module: m.Module, Version: 1, SubjectKinds: []string{d.UserKind}, ReadOnly: true},
			a.Permission{Code: download, Name: download, Module: m.Module, Version: 1, SubjectKinds: []string{d.UserKind}, ScopeRequired: true, ScopeDomain: "archive.entry",
				FullScope: []string{archiveAll}, MaxGroups: 1, ScopeRules: []a.ScopeRule{{Code: archiveBy, Standalone: true, RequiresSource: true}, {Code: archiveAll, Standalone: true, RequiresSource: true}},
				ConditionalDependencies: []a.ConditionalDependency{
					{ScopeCode: archiveBy, PermissionCode: archiveMap, Domain: "archive.folder", SameGrant: true},
					{ScopeCode: archiveAll, PermissionCode: readAll, SameGrant: true},
				},
			})
		m.Permissions[0].Projections = append(m.Permissions[0].Projections, readAll)
		return ext
	}
	catalog, err := d.Freeze([]d.Extension{example()})
	if err != nil {
		t.Fatal(err)
	}
	for name, mutate := range map[string]func(*a.Module){
		"source": func(m *a.Module) {
			deps := m.Permissions[4].ConditionalDependencies
			deps[0].ScopeCode, deps[1].ScopeCode = deps[1].ScopeCode, deps[0].ScopeCode
		},
		"required version": func(m *a.Module) { m.Permissions[3].Version++ },
		"scope":            func(m *a.Module) { m.Scopes[0].Version++ },
	} {
		x := example()
		mutate(&x.Definition)
		updated, err := d.Freeze([]d.Extension{x})
		if err != nil || updated.Digest == catalog.Digest || updated.Digests[download] == catalog.Digests[download] {
			t.Fatal("missing semantic change", name, err)
		}
		if name == "required version" && updated.Digests[archiveRead] == catalog.Digests[archiveRead] {
			t.Fatal("required version missing from projection digest")
		}
	}
	for name, mutate := range map[string]func(*a.Permission){
		"unknown":      func(p *a.Permission) { p.ConditionalDependencies[1].PermissionCode = "archive.nonexistent" },
		"module":       func(p *a.Permission) { p.ConditionalDependencies[1].PermissionCode = a.SelfRead },
		"cross domain": func(p *a.Permission) { p.ConditionalDependencies[0].Domain = "archive.entry" },
		"cycle": func(p *a.Permission) {
			p.ConditionalDependencies[0].PermissionCode = download
			p.ConditionalDependencies[0].Domain = p.ScopeDomain
		},
		"duplicate":       func(p *a.Permission) { p.ConditionalDependencies[1].ScopeCode = archiveBy },
		"missing":         func(p *a.Permission) { p.ConditionalDependencies = p.ConditionalDependencies[:1] },
		"no sources":      func(p *a.Permission) { p.ConditionalDependencies = nil },
		"no generation":   func(p *a.Permission) { p.ConditionalDependencies[0].SameGrant = false },
		"multiple groups": func(p *a.Permission) { p.MaxGroups = 2 },
		"partial source":  func(p *a.Permission) { p.FullScope = []string{archiveBy} },
	} {
		x := example()
		mutate(&x.Definition.Permissions[4])
		if _, e := d.Freeze([]d.Extension{x}); e == nil {
			t.Fatal("accepted", name)
		}
	}
	x := example()
	x.Definition.Permissions[3].ReadOnly = false
	if _, e := d.Freeze([]d.Extension{x}); e == nil {
		t.Fatal("projected mutable global action")
	}
	op := catalog.Permissions[download]
	if op.AllowsRole(func(string) bool { return false }) || !op.AllowsRole(func(k string) bool { return k == archiveMap }) || !op.AllowsRole(func(k string) bool { return k == readAll }) {
		t.Fatal("source alternatives incorrectly evaluated")
	}
	sub := d.UserSubject(newID())
	required := d.Binding{PermissionCode: readAll, Generation: newID(), Mode: d.Global}
	file := d.Binding{PermissionCode: download, Generation: newID(), Mode: d.Scoped, Groups: []d.Group{{Conditions: []d.Condition{{ScopeCode: archiveAll, ScopeVersion: 1, Parameters: d.Parameters{None: &struct{}{}}}}}}}
	g := d.GrantRecord{ID: newID(), Version: 4, CurrentRoleVersion: 3, AcceptedRoleVersion: 1, Subject: d.SubjectSummary{Subject: sub, Available: true}, RoleStatus: d.RoleEnabled, Status: d.Active,
		Current: map[string]string{download: file.Generation, readAll: required.Generation}, Introduced: map[string]int64{download: 1, readAll: 1}}
	valid := map[string]d.Binding{download: file, readAll: required}
	branch := catalog.Evaluate(&g, time.Now(), valid, false)[download]
	if len(branch.Required) != 2 || branch.Required[1].Generation != required.Generation || branch.GrantVersion != 4 || branch.RoleVersion != 3 {
		t.Fatal("incomplete source receipt")
	}
	g.Introduced[readAll] = 2
	if len(catalog.Evaluate(&g, time.Now(), valid, false)) > 0 {
		t.Fatal("accepted a later generation")
	}
	g.Introduced[readAll] = 1
	file.Groups[0].Conditions[0].ScopeCode = archiveBy
	if len(catalog.Evaluate(&g, time.Now(), valid, false)[download].Required) > 0 {
		t.Fatal("substituted an unrelated alternative")
	}
}
