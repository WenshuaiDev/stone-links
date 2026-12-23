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
	if m.Version != 2 || len(m.Scopes) != 9 || len(m.Permissions) != 41 || len(m.RPCs) != 114 {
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
			if strings.HasPrefix(code, "device.") {
				t.Fatal("default assignment", code)
			}
		}
	}
	for _, p := range m.Permissions {
		protected := slices.Contains([]string{a.MembershipManage, a.TypeSplit, a.ModelCorrect, a.MaterialDelete}, p.Code)
		scoped := p.SortOrder < 16 && p.Code != a.GroupCreate || p.SortOrder >= 33 && p.SortOrder <= 39
		if p.ProtectTarget != protected || (p.RiskLevel == a.RiskProtected) != protected || p.ScopeRequired != scoped || !slices.Equal(p.SubjectKinds, []string{in.UserKind}) {
			t.Fatal(p.Code)
		}
		for _, s := range m.Scopes {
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
				if allowed != (s.Domain == p.ScopeDomain && s.Code != a.TargetGroups) {
					t.Fatal(p.Code, s.Code)
				}
			}
		}
	}
	if catalog.Permissions[a.DeviceRead].ValidGroup(map[string]bool{a.AllDevices: true, a.CreatedDevices: true}) {
		t.Fatal("all cannot be combined")
	}
	for _, bad := range []map[string]bool{{a.AllDevices: true}, {a.TargetGroups: true}, {a.TargetGroups: true, a.CreatedDevices: true, a.SelectedDevices: true}} {
		if catalog.Permissions[a.MembershipManage].ValidGroup(bad) {
			t.Fatal("incomplete pair")
		}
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
