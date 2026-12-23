package domain

import (
	"slices"
	"strings"
	"testing"
)

func TestProfileFieldsAndBoundaries(t *testing.T) {
	for _, f := range []struct {
		name     string
		max      int
		required bool
		set      func(*Profile, string)
	}{
		{"name", 100, true, func(x *Profile, s string) { x.Name = s }},
		{"typeName", 64, true, func(x *Profile, s string) { x.TypeName = s }},
		{"manufacturer", 128, false, func(x *Profile, s string) { x.Manufacturer = s }},
		{"model", 100, false, func(x *Profile, s string) { x.Model = s }},
		{"serialNumber", 128, false, func(x *Profile, s string) { x.SerialNumber = s }},
		{"remark", 500, false, func(x *Profile, s string) { x.Remark = s }},
	} {
		t.Run(f.name, func(t *testing.T) {
			for _, value := range []string{"   ", "　" + strings.Repeat("🔭", f.max) + " ", strings.Repeat("🔭", f.max+1), "x\u2029", "x\u2028", "x\x00", "x\x7f", "x\x85", "x\n", "\xff"} {
				x := Profile{Name: "仪器", TypeName: "类型"}
				f.set(&x, value)
				want := f.name
				if value == "   " && !f.required || strings.HasPrefix(value, "　") {
					want = ""
				}
				if got := x.Normalize(); got != want {
					t.Errorf("Normalize(%q) field %q, want %q", value, got, want)
				}
			}
		})
	}
}

func TestCodesAndManufacturerSerialKeys(t *testing.T) {
	for _, code := range []string{" DEV-a_01.2 ", "0", strings.Repeat("z", 64), "  "} {
		x := Profile{Name: "  名称 ", TypeName: "表", Code: code}
		if err := x.Normalize(); err != "" || x.Code != strings.ToUpper(strings.TrimSpace(code)) || x.Name != "名称" {
			t.Errorf("invalid normalization of %q, field %q", code, err)
		}
	}
	for _, code := range []string{"_", "-ABC", ".1", "号", "a b", "***", "x\n", strings.Repeat("0", 65)} {
		x := Profile{Name: "名", TypeName: "表", Code: code}
		if x.Normalize() != "deviceCode" {
			t.Fatalf("accepted %q", code)
		}
	}
	key := func(maker, serial string) string {
		x := Profile{Name: "仪器", TypeName: "表", Manufacturer: maker, SerialNumber: serial}
		if bad := x.Normalize(); bad != "" {
			t.Fatal(bad)
		}
		return x.DuplicateKey()
	}
	a := key(" é- A  b", " 001a ")
	if a == "" || a != key("é- a  B", "001A") || a == key("É- A  b", "001A") || a == key("é- A  b", "1A") || a == key("é- A b", "001a") || key("M", "") != "" || key("", "001") != "" {
		t.Fatal("key comparison")
	}
}

func TestEditFieldsAndMembership(t *testing.T) {
	x := Profile{Name: "A", TypeName: "传感器", Code: "A1", Model: "初代"}
	y := x
	y.Model = ""
	y.Remark = "=1+2"
	if !slices.Equal(x.Diff(y), []Change{{"model", "初代", ""}, {"remark", "", "=1+2"}}) || len(y.Diff(y)) > 0 {
		t.Fatal("full edit diff")
	}
	if EditStatus(Pending, false, true, "A1") != "" || EditStatus(Pending, false, true, "") != "INVALID_ARGUMENT" || EditStatus(Pending, true, true, "A1") != "CODE_LOCKED" {
		t.Fatal("pending code guard")
	}
	for _, state := range []string{Enabled, Disabled} {
		if EditStatus(state, true, true, "A1") != "CODE_LOCKED" || EditStatus(state, true, false, "") != "" {
			t.Fatal(state)
		}
	}
	if EditStatus(Retired, false, false, "") != "INVALID_STATE" {
		t.Fatal("retired edit")
	}
	for _, state := range []string{Pending, Enabled, Disabled, Retired} {
		for _, join := range []bool{true, false} {
			action := Leave
			if join {
				action = Join
			}
			for _, member := range []bool{true, false} {
				next, event, reason := Transition(state, action, false, member)
				if next != state {
					t.Fatal("membership changed lifecycle")
				}
				switch {
				case join && state == Retired:
					if reason != "INVALID_STATE" {
						t.Fatal("retired join")
					}
				case join == member:
					if reason != "MEMBERSHIP_UNCHANGED" {
						t.Fatal("membership skip")
					}
				default:
					if reason != "" || event != action {
						t.Fatalf("unexpected %q %q", reason, event)
					}
				}
			}
		}
	}
}
