package scope

import (
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	pb "stone-links/server/gen/device/v1"
	a "stone-links/server/internal/access"
	in "stone-links/server/internal/modules/identity/port/inbound"
)

func condition(code string, values ...string) in.Condition {
	p := in.Parameters{None: &struct{}{}}
	if len(values) > 0 {
		p = in.Parameters{IdentifierList: &in.Values{Values: values}}
	}
	return in.Condition{ScopeCode: code, ScopeVersion: 1, Parameters: p}
}
func conjunction(cs ...in.Condition) in.Group { return in.Group{ID: uuid.NewString(), Conditions: cs} }
func binding(action string, groups ...in.Group) in.Binding {
	return in.Binding{Generation: uuid.NewString(), Mode: in.Scoped, PermissionCode: action, Groups: groups}
}
func plan(bs ...in.Binding) in.Plan {
	return in.Plan{Subject: in.UserSubject(uuid.NewString()), PermissionCode: bs[0].PermissionCode, Branches: []in.Branch{{GrantID: uuid.NewString(), Required: bs}}}
}

func TestA01A05V04Catalog(t *testing.T) {
	m := a.Device()
	if m.Version != 3 || len(m.Scopes) != 10 || len(m.Permissions) != 51 || len(m.RPCs) != 148 {
		t.Fatal("device catalog incomplete")
	}
	catalog, e := a.Freeze([]a.Module{m})
	if e != nil {
		t.Fatal(e)
	}
	service := pb.File_device_v1_device_proto.Services().ByName("DeviceService")
	if service.Methods().Len() != len(m.RPCs) {
		t.Fatal("method count mismatch")
	}
	for i := 0; i < service.Methods().Len(); i++ {
		name := "/" + string(service.FullName()) + "/" + string(service.Methods().Get(i).Name())
		if m.RPCs[name] == "" {
			t.Fatal("unregistered method", name)
		}
	}
	for _, role := range catalog.Roles {
		for _, code := range role.Permissions {
			if role.Code != a.SuperRole && strings.HasPrefix(code, "device.") {
				t.Fatal("default assignment", code)
			}
		}
	}
	for _, p := range m.Permissions {
		if !slices.Contains(catalog.Roles[a.SuperRole].Permissions, p.Code) {
			t.Fatal("missing managed action", p.Code)
		}
		protected := slices.Contains([]string{a.MembershipManage, a.TypeSplit, a.ModelCorrect, a.MaterialDelete, a.StandardDelete}, p.Code)
		scoped := p.SortOrder < 16 && p.Code != a.GroupCreate || p.SortOrder >= 33 && p.SortOrder <= 39 || p.SortOrder >= 46
		if p.ProtectTarget != protected || (p.RiskLevel == a.RiskProtected) != protected || p.ScopeRequired != scoped || !slices.Equal(p.SubjectKinds, []string{in.UserKind}) {
			t.Fatal(p.Code)
		}
		var expected []string
		switch p.Code {
		case a.DeviceCreate, a.DeviceImport:
			expected = []string{a.CreatedDevices}
		case a.GroupRead, a.GroupUpdate, a.GroupDelete:
			expected = []string{a.AllGroups}
		case a.MaterialPreview, a.MaterialDownload, a.MaterialHistory:
			expected = []string{a.ModelLibrary}
		case a.MembershipManage:
			expected = []string{a.AllDevices, a.AllTargetGroups}
		default:
			if scoped {
				expected = []string{a.AllDevices}
			}
		}
		if !slices.Equal(p.FullScope, expected) {
			t.Fatal("incorrect managed scope", p.Code)
		}
		for _, s := range m.Scopes {
			if s.ManagedOnly != (s.Code == a.AllTargetGroups) {
				t.Fatal("incorrect scope availability", s.Code)
			}
			_, allowed := p.ScopeFor(s)
			switch p.Code {
			case a.DeviceCreate, a.DeviceImport:
				if allowed != (s.Code == a.CreatedDevices) {
					t.Fatal(p.Code, s.Code)
				}
			case a.MembershipManage:
				if allowed != (s.Domain == a.DeviceDomain) {
					t.Fatal(p.Code, s.Code)
				}
			default:
				if allowed != (s.Domain == p.ScopeDomain && s.Code != a.TargetGroups && s.Code != a.AllTargetGroups) {
					t.Fatal(p.Code, s.Code)
				}
			}
		}
	}
	if catalog.Permissions[a.DeviceRead].ValidGroup(map[string]bool{a.AllDevices: true, a.CreatedDevices: true}) {
		t.Fatal("all cannot be combined")
	}
	for _, bad := range []map[string]bool{{a.AllDevices: true}, {a.TargetGroups: true}, {a.TargetGroups: true, a.CreatedDevices: true, a.SelectedDevices: true},
		{a.AllTargetGroups: true}, {a.TargetGroups: true, a.AllTargetGroups: true, a.AllDevices: true}} {
		if catalog.Permissions[a.MembershipManage].ValidGroup(bad) {
			t.Fatal("incomplete pair")
		}
	}
}

func TestAcquisitionDependenciesAndProjections(t *testing.T) {
	catalog, err := a.Freeze([]a.Module{a.Device()})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []struct {
		code         string
		dependencies []string
		read         bool
	}{
		{a.StandardRead, nil, true},
		{a.StandardManage, []string{a.StandardRead}, false},
		{a.StandardDelete, []string{a.StandardRead}, false},
		{a.CapabilityManage, []string{a.ModelRead}, false},
		{a.AcquisitionRead, []string{a.DeviceRead}, true},
		{a.ChannelManage, []string{a.AcquisitionRead}, false},
		{a.MetricManage, []string{a.AcquisitionRead}, false},
		{a.ConnectionRead, []string{a.AcquisitionRead}, true},
		{a.ConnectionManage, []string{a.ConnectionRead}, false},
		{a.AcquisitionHistory, []string{a.AcquisitionRead, a.DeviceHistory}, true},
	} {
		p := catalog.Permissions[want.code]
		expected := slices.Sorted(slices.Values(want.dependencies))
		if p.ReadOnly != want.read || !slices.Equal(slices.Sorted(slices.Values(p.Dependencies)), expected) {
			t.Fatal("invalid read mode or dependency", want.code, p.Dependencies)
		}
	}
	for _, code := range []string{a.StandardRead, a.StandardManage} {
		p := catalog.Permissions[code]
		if !slices.Equal(p.Projections, []string{a.ModelRead, a.AcquisitionRead, a.AcquisitionHistory}) {
			t.Fatal("standard visibility", code, p.Projections)
		}
	}
	for _, code := range []string{a.ModelRead, a.CapabilityManage} {
		if !slices.Contains(catalog.Permissions[code].Projections, a.AcquisitionRead) {
			t.Fatal("missing device impact projection", code)
		}
	}
	for code, expected := range map[string][]string{
		a.ChannelManage: {a.MetricManage, a.ConnectionManage},
		a.MetricManage:  {a.ConnectionManage},
	} {
		p := catalog.Permissions[code]
		var got []string
		for _, d := range p.ConditionalDependencies {
			if !d.SameGrant || d.Purpose == "" || d.Domain != a.DeviceDomain {
				t.Fatal("incomplete compound action", code)
			}
			got = append(got, d.PermissionCode)
		}
		if !slices.Equal(got, expected) {
			t.Fatal("incorrect combinations", code, got)
		}
	}
}

func TestManagedMaterialScopesRequireLibraryAccessInSameGrant(t *testing.T) {
	catalog, err := a.Freeze([]a.Module{a.Device()})
	if err != nil {
		t.Fatal(err)
	}
	subject := in.UserSubject(uuid.NewString())
	generations := map[string]string{}
	bindings := map[string]in.Binding{}
	for _, code := range catalog.Roles[a.SuperRole].Permissions {
		p := catalog.Permissions[code]
		if p.Module != "device" {
			continue
		}
		b := in.Binding{PermissionCode: code, Mode: in.Global, Generation: uuid.NewString()}
		if p.ScopeRequired {
			b.Mode = in.Scoped
			group := conjunction()
			for _, scope := range p.FullScope {
				c, err := (provider{}).Validate(t.Context(), nil, subject, subject, condition(scope))
				if err != nil {
					t.Fatal(code, scope, err)
				}
				group.Conditions = append(group.Conditions, c)
			}
			b.Groups = []in.Group{group}
		}
		generations[code], bindings[code] = b.Generation, b
	}
	if issues := (provider{}).ValidateBindings(subject, "strict", generations, bindings); len(issues) != 0 {
		t.Fatal("managed grant rejected", issues)
	}
	delete(bindings, a.ModelRead)
	issues := (provider{}).ValidateBindings(subject, "runtime", generations, bindings)
	for _, code := range []string{a.MaterialPreview, a.MaterialDownload, a.MaterialHistory} {
		if issues[code] == "" {
			t.Fatal("device access substituted for model library access", code)
		}
		m := a.Device()
		i := slices.IndexFunc(m.Permissions, func(p a.Permission) bool { return p.Code == code })
		m.Permissions[i].FullScope = []string{a.ModelViaDevice}
		if _, err := a.Freeze([]a.Module{m}); err == nil {
			t.Fatal("device-only source accepted as complete model library", code)
		}
	}
}

func TestDynamicTargetsStillRequirePairedDeviceScope(t *testing.T) {
	group, other := uuid.NewString(), uuid.NewString()
	d1, d2 := uuid.NewString(), uuid.NewString()
	p := plan(binding(a.MembershipManage,
		conjunction(condition(a.AllTargetGroups), condition(a.SelectedDevices, d1)),
		conjunction(condition(a.TargetGroups, group), condition(a.SelectedDevices, d2))),
		binding(a.DeviceRead, conjunction(condition(a.AllDevices))))
	if !AllTargets(p) || !CanTarget(p, other) || CanTarget(p, "") {
		t.Fatal("invalid dynamic target selection")
	}
	if !Transfer(p, d1, "", nil, other, true) || !Transfer(p, d2, "", nil, group, true) ||
		Transfer(p, d2, "", nil, other, true) || Transfer(p, d1, "", nil, "invalid", true) {
		t.Fatal("dynamic group crossed the paired device scope")
	}
	if _, _, err := Predicate(p, "d", 1); err == nil {
		t.Fatal("target scope accepted without a target")
	}
	if _, _, err := TransferPredicate(p, "d", 1, other, true); err != nil {
		t.Fatal(err)
	}
}

func TestG09G10TransferEndpoints(t *testing.T) {
	groupA, groupB := uuid.NewString(), uuid.NewString()
	d1, d2, d3 := uuid.NewString(), uuid.NewString(), uuid.NewString()
	manage := binding(a.MembershipManage,
		conjunction(condition(a.TargetGroups, groupA), condition(a.SelectedDevices, d1, d2)),
		conjunction(condition(a.TargetGroups, groupB), condition(a.SelectedDevices, d3)))
	p := plan(manage, binding(a.DeviceRead, conjunction(condition(a.AllDevices))))
	for _, d := range []string{d1, d2, d3} {
		for _, group := range []string{groupA, groupB} {
			if Transfer(p, d, "", nil, group, true) != (d == d3 && group == groupB || d != d3 && group == groupA) {
				t.Fatal("condition groups crossed")
			}
		}
	}
	// A different grant sees the device independently but lacks this I5.
	read := binding(a.DeviceRead, conjunction(condition(a.DevicesByGroup, groupB)))
	p = plan(manage, read)
	other := plan(binding(a.MembershipManage, conjunction(condition(a.TargetGroups, groupA), condition(a.AllDevices))),
		binding(a.DeviceRead, conjunction(condition(a.AllDevices))))
	p.Branches = append(p.Branches, other.Branches...)
	old := target{id: d3, group: groupB, members: []string{groupB}, subject: p.Subject.ID}
	next := old
	next.members = nil
	if !old.allows(p) || next.allows(p) {
		t.Fatal("expected old match only")
	}
	if Transfer(p, d3, "", []string{groupB}, groupB, false) {
		t.Fatal("new dependency not satisfied")
	}
	if Transfer(p, d3, "", nil, groupB, true) {
		t.Fatal("initial dependency not satisfied")
	}
	if _, _, e := TransferPredicate(p, "d", 1, groupB, false); e != nil {
		t.Fatal(e)
	}
}

func TestE04PerObjectSourceSwap(t *testing.T) {
	groupA, groupB := uuid.NewString(), uuid.NewString()
	source := func(id string) in.Plan {
		return plan(binding(a.DeviceExport, conjunction(condition(a.DevicesByGroup, id))),
			binding(a.DeviceRead, conjunction(condition(a.AllDevices))))
	}
	p := source(groupA)
	p.Branches = append(p.Branches, source(groupB).Branches...)
	before, after := Sources(p, "D1", "", []string{groupA}), Sources(p, "D1", "", []string{groupB})
	if len(before) != 2 || len(after) != 2 || slices.Equal(before, after) {
		t.Fatal("swapping sources was not detected")
	}
	enlarged := Sources(p, "D1", "", []string{groupA, groupB})
	for _, fingerprint := range before {
		if !slices.Contains(enlarged, fingerprint) {
			t.Fatal("stable source lost")
		}
	}
}

func TestA06A15CreateReadDependency(t *testing.T) {
	for _, create := range []string{a.DeviceCreate, a.DeviceImport} {
		own := condition(a.CreatedDevices)
		for _, test := range []struct {
			read in.Group
			ok   bool
		}{
			{conjunction(own), true}, {conjunction(condition(a.AllDevices)), true},
			{conjunction(condition(a.SelectedDevices, uuid.NewString())), false},
			{conjunction(own, condition(a.DevicesByGroup, uuid.NewString())), false},
		} {
			p := plan(binding(create, conjunction(own)), binding(a.DeviceRead, test.read))
			b := map[string]in.Binding{}
			g := map[string]string{}
			for _, binding := range p.Branches[0].Required {
				b[binding.PermissionCode] = binding
				g[binding.PermissionCode] = binding.Generation
			}
			issues := provider{}.ValidateBindings(p.Subject, "runtime", g, b)
			if (issues[create] == "") != test.ok {
				t.Fatal("create with restricted read", create)
			}
		}
	}
}

func TestCatalogGlobalSourcesAndExtraRequirements(t *testing.T) {
	global := func(code string) in.Binding {
		return in.Binding{Mode: in.Global, PermissionCode: code, Generation: uuid.NewString()}
	}
	read := global(a.TypeRead)
	p := plan(global(a.TypeMove), read)
	activation := plan(global(a.TypeEnable), read)
	activation.Subject = p.Subject
	p.Related = map[string]in.Plan{a.TypeEnable: activation}
	if len(WithRequirement(p, a.TypeEnable).Branches) != 0 {
		t.Fatal("borrowed enable from another grant")
	}
	activation.Branches[0].GrantID = p.Branches[0].GrantID
	matched := WithRequirement(p, a.TypeEnable)
	if len(matched.Branches) != 1 || len(matched.Branches[0].Required) != 3 {
		t.Fatal("missing enable requirement")
	}
	keys := Sources(matched, "", "", nil)
	if len(keys) != 3 {
		t.Fatal("missing global sources", keys)
	}
	matched.Branches[0].GrantVersion++
	if slices.Equal(keys, Sources(matched, "", "", nil)) {
		t.Fatal("resumed grant reused old authorization proof")
	}
	matched.Branches[0].GrantVersion--
	matched.Branches[0].RoleVersion++
	if slices.Equal(keys, Sources(matched, "", "", nil)) {
		t.Fatal("resumed role reused old authorization proof")
	}
	activation.Branches[0].Required[1].Generation = uuid.NewString()
	if len(WithRequirement(p, a.TypeEnable).Branches) != 0 {
		t.Fatal("used grant of a different generation")
	}
}
