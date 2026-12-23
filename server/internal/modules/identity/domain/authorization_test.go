package domain

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"stone-links/server/internal/access"
)

func val(s string) *string { return &s }
func TestCT08SC03TypedParameters(t *testing.T) {
	truth := false
	for _, test := range []struct {
		name      string
		good, bad Parameters
	}{
		{"NONE", Parameters{None: &struct{}{}}, Parameters{}},
		{"IDENTIFIER", Parameters{Identifier: val(strings.Repeat("值", 128))}, Parameters{Identifier: val(strings.Repeat("值", 129))}},
		{"IDENTIFIER_LIST", Parameters{IdentifierList: &Values{[]string{"a", "b"}}}, Parameters{IdentifierList: &Values{[]string{"a", "a"}}}},
		{"STRING", Parameters{StringValue: val(strings.Repeat("a", 256))}, Parameters{StringValue: val(strings.Repeat("a", 257))}},
		{"STRING_LIST", Parameters{StringList: &Values{[]string{"abc"}}}, Parameters{StringList: &Values{[]string{}}}},
		{"NUMBER", Parameters{Number: val("-999999999999.999999")}, Parameters{Number: val("1000000000000")}},
		{"NUMBER_RANGE", Parameters{NumberRange: &Interval{"-1", "0"}}, Parameters{NumberRange: &Interval{"2", "2"}}},
		{"BOOLEAN", Parameters{Boolean: &truth}, Parameters{StringValue: val("false")}},
		{"ENUM", Parameters{EnumValue: val("one")}, Parameters{EnumValue: val("unknown")}},
		{"ENUM_LIST", Parameters{EnumList: &Values{[]string{"one"}}}, Parameters{EnumList: &Values{[]string{"unknown"}}}},
		{"TIME_RANGE", Parameters{TimeRange: &Interval{"2026-01-01T00:00:00Z", "2026-01-01T00:00:00.000001Z"}}, Parameters{TimeRange: &Interval{"2026-01-01T00:00:00Z", "2026-01-01T00:00:00Z"}}},
	} {
		t.Run(test.name, func(t *testing.T) {
			def := access.ScopeDefinition{ParameterType: "PARAMETER_TYPE_" + test.name, Options: []access.Option{{Value: "one", Label: "一"}}}
			if _, err := test.good.Normalize(def); err != nil {
				t.Fatal(err)
			}
			if _, err := test.bad.Normalize(def); err == nil {
				t.Fatal("accepted invalid parameters")
			}
			for _, p := range []Parameters{{}, {Boolean: &truth, Number: val("0")}} {
				if _, e := p.Normalize(def); e == nil {
					t.Fatal("ambiguous oneof")
				}
			}
		})
	}
	for _, v := range []string{"-0", "-0.0", "1e6", "0.0000001", "00", "-01.2", ".1", "+1", "1.", "Infinity", "1/2"} {
		if _, ok := (access.Constraints{}).Decimal(v); ok {
			t.Fatalf("accepted decimal %q", v)
		}
	}
}

type sampleProvider struct{}

func (sampleProvider) Validate(_ context.Context, _ View, _, _ Subject, c Condition) (Condition, error) {
	return c, nil
}
func (sampleProvider) Describe(context.Context, View, Condition) (string, error) {
	return "范围", nil
}
func (sampleProvider) Options(context.Context, View, Subject, string, access.ScopeDefinition, string, int32, int32) ([]access.Option, int64, error) {
	return nil, 0, nil
}
func (sampleProvider) Match(context.Context, View, Subject, Condition, TargetRef, []ContextValue) (bool, error) {
	return true, nil
}
func (sampleProvider) Revision(context.Context, View, Subject) (string, error) { return "1", nil }

func moduleForTest() Extension {
	return Extension{
		Provider: sampleProvider{},
		Definition: access.Module{
			Module: "other", Version: 1,
			Permissions: []access.Permission{{
				Code: "other.view", Module: "other", Name: "查看", ScopeDomain: "other.item",
				ScopeRequired: true, FullScope: []string{"other.item.all"}, SubjectKinds: []string{UserKind}, Version: 1,
			}},
			Scopes: []access.ScopeDefinition{{
				Code: "other.item.flag", Domain: "other.item", Module: "other", Name: "旗标", Version: 1,
				ParameterType: "PARAMETER_TYPE_BOOLEAN", EditorKey: "identity.boolean", Capabilities: []string{"MATCH", "FILTER"},
			}, {Code: "other.item.all", Domain: "other.item", Module: "other", Name: "全部", Version: 1, ParameterType: access.ParameterType("none"), EditorKey: "identity.none", Capabilities: []string{"MATCH", "FILTER", "ALL"}}},
			RPCs: map[string]string{"/other.v1.Data/Get": "other.view"},
		},
	}
}

func TestCT07SC02Registry(t *testing.T) {
	ext := moduleForTest()
	c, e := Freeze([]Extension{ext})
	if e != nil {
		t.Fatal(e)
	}
	ext.Definition.Permissions[0].SubjectKinds[0] = ApplicationKind
	if c.Permissions["other.view"].SubjectKinds[0] != UserKind {
		t.Fatal("mutable registration")
	}
	for name, modify := range map[string]func(*Extension){
		"reserved":             func(e *Extension) { e.Definition.Module = "system" },
		"length":               func(e *Extension) { e.Definition.Module = strings.Repeat("a", 33) },
		"unknown":              func(e *Extension) { e.Definition.Permissions[0].ScopeDomain = "other.unknown" },
		"cycle":                func(e *Extension) { e.Definition.Permissions[0].Dependencies = []string{"other.view"} },
		"no filter":            func(e *Extension) { e.Definition.Scopes[0].Capabilities = []string{"MATCH"} },
		"no validator":         func(e *Extension) { e.Provider = nil },
		"no handler":           func(e *Extension) { e.Definition.RPCs = nil },
		"invalid bounds":       func(e *Extension) { e.Definition.Scopes[0].Constraints.MaximumCount = 101 },
		"unknown version":      func(e *Extension) { e.Definition.Scopes[0].Version = 0 },
		"editor type mismatch": func(e *Extension) { e.Definition.Scopes[0].EditorKey = "identity.string" },
		"invalid decimal bounds": func(e *Extension) {
			e.Definition.Scopes[0].ParameterType = "PARAMETER_TYPE_NUMBER"
			e.Definition.Scopes[0].EditorKey = "identity.number"
			e.Definition.Scopes[0].Constraints = access.Constraints{Minimum: "-2", Maximum: "-3"}
		},
		"unknown editor": func(e *Extension) { e.Definition.Scopes[0].EditorKey = "other.not_registered" },
		"duplicate": func(e *Extension) {
			e.Definition.Permissions = append(e.Definition.Permissions, e.Definition.Permissions[0])
		},
	} {
		t.Run(name, func(t *testing.T) {
			bad := moduleForTest()
			modify(&bad)
			if _, err := Freeze([]Extension{bad}); err == nil {
				t.Fatal("invalid catalog accepted")
			}
		})
	}
}
func TestSC05SC06SC07SameGrantAndDependencies(t *testing.T) {
	catalog, _ := Freeze(nil)
	makeBinding := func(code string, groups ...[]string) Binding {
		b := Binding{PermissionCode: code, Mode: Scoped, Generation: code}
		for _, ids := range groups {
			b.Groups = append(b.Groups, Group{Conditions: []Condition{{ScopeCode: access.SelectedUsers, ScopeVersion: 2, Parameters: Parameters{IdentifierList: &Values{Values: ids}}}}})
		}
		return b
	}
	update := access.UserUpdate
	read := makeBinding(access.UserRead, []string{"a", "b"}, []string{"c"})
	write := makeBinding(update, []string{"a", "d"}, []string{"b"})
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	end := now.Add(time.Second)
	grant := GrantRecord{Subject: SubjectSummary{Available: true, Subject: UserSubject("actor")}, AcceptedRoleVersion: 1, Introduced: map[string]int64{access.UserRead: 1, update: 1}, Status: Active, RoleStatus: RoleEnabled, ValidFrom: now, ValidUntil: &end, Bindings: []Binding{read, write}, Current: map[string]string{access.UserRead: access.UserRead, update: update}}
	valid := map[string]Binding{access.UserRead: read, update: write}
	for _, delta := range []time.Duration{-time.Microsecond, 0, time.Second - time.Microsecond, time.Second, time.Second + time.Microsecond} {
		actions := catalog.Evaluate(&grant, now.Add(delta), valid, false)
		expected := delta >= 0 && delta < time.Second
		if (len(actions) > 0) != expected {
			t.Fatal("half-open boundary", delta)
		}
		if !expected {
			continue
		}
		plan := Plan{Subject: grant.Subject.Subject, PermissionCode: update, Branches: []Branch{actions[update]}}
		for _, id := range []string{"a", "b", "c", "d", "none"} {
			if plan.MatchesUser(User{ID: id}) != slices.Contains([]string{"a", "b"}, id) {
				t.Fatal("dependency crossing", id)
			}
		}
	}
	delete(valid, access.UserRead)
	if len(catalog.Evaluate(&grant, now, valid, true)) != 0 {
		t.Fatal("missing dependency must deny")
	}
	if _, e := Filter(Plan{}, func(Condition) (bool, error) { return true, nil }, nil, nil); e == nil {
		t.Fatal("empty plan must deny")
	}
}
