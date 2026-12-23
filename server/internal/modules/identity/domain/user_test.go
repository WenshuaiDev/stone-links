package domain

import (
	"errors"
	"math"
	"strings"
	"testing"
	"time"
)

func TestFields(t *testing.T) {
	for _, v := range []struct {
		normalize        func(string) (string, error)
		raw, want, field string
	}{
		{Username, " Ab.C-0_1 ", "ab.c-0_1", ""},
		{Username, "ab", "", "username"},
		{Username, "Ａbc", "", "username"},
		{Username, "Key", "", "username"},
		{Username, "ab12\n", "", "username"},
		{DisplayName, "  张  三  ", "张  三", ""},
		{DisplayName, strings.Repeat("测", 65), "", "displayName"},
		{DisplayName, "\u200b", "", "displayName"},
		{DisplayName, "bad\xff", "", "displayName"},
		{DisplayName, "bad\u2028text", "", "displayName"},
		{Email, " Ab.+1@ExAmple.CO.UK ", "Ab.+1@example.co.uk", ""},
		{Email, "..a@example.test", "", "email"},
		{Email, "a@-bad.host", "", "email"},
		{Email, "a@bad.host-", "", "email"},
		{Email, "a@x", "", "email"},
		{Email, "a@@x.y", "", "email"},
		{Phone, " +0123456 ", "+0123456", ""},
		{Phone, "+001-2345", "", "phone"},
		{Phone, "  ", "", ""},
		{Phone, "＋012345678", "", "phone"},
	} {
		actual, err := v.normalize(v.raw)
		if v.field != "" {
			var e *Error
			if !errors.As(err, &e) || e.Field != v.field {
				t.Fatalf("expected field %s", v.field)
			}
		} else if err != nil || actual != v.want {
			t.Fatalf("bad normalization %q", actual)
		}
	}
	for _, id := range []string{"", "00000000-0000-0000-0000-000000000000", "FFFFFFFF-ffff-ffff-ffff-ffffffffffff", "1234"} {
		if ValidID(id) {
			t.Fatal("accepted invalid id")
		}
	}
}

func TestVersionAndLastAdmin(t *testing.T) {
	u := User{Role: Admin, Status: Enabled, Version: 1, AuthVersion: 1}
	if u.Admin() || u.Ready() {
		t.Fatal("unprovisioned administrator counted")
	}
	if err := ProtectAdmins(0); err == nil || err.Error() != "LAST_ADMIN" {
		t.Fatal("missing last admin protection")
	}
	u.PasswordHash = "present"
	if !u.Admin() || ProtectAdmins(1) != nil {
		t.Fatal("enabled admin not counted")
	}
	if err := u.SetStatus(Disabled); err != nil || u.Admin() {
		t.Fatal("disabled counted")
	}
	if u.SetRole(Member) == nil || u.SetStatus(Disabled) == nil {
		t.Fatal("invalid transition")
	}
	if err := u.SetStatus(Enabled); err != nil {
		t.Fatal(err)
	}
	if u.SetRole(Admin) == nil || u.SetRole("UNKNOWN") == nil {
		t.Fatal("invalid role accepted")
	}
	if err := u.SetRole(Member); err != nil {
		t.Fatal(err)
	}
	if err := u.Bump(true, time.Now()); err != nil || u.Version != 2 || u.AuthVersion != 2 {
		t.Fatal("version mismatch")
	}
	for _, v := range [][2]int64{{math.MaxInt64, 1}, {1, math.MaxInt64}} {
		u.Version, u.AuthVersion = v[0], v[1]
		old := u
		if err := u.Bump(true, time.Now()); err == nil || err.Error() != "VERSION_EXHAUSTED" || u != old {
			t.Fatal("overflow partially mutated user")
		}
	}
	if err := u.Bump(false, time.Now()); err != nil || u.AuthVersion != math.MaxInt64 {
		t.Fatal("unmodified version exhaustion blocked edit")
	}
}

func TestPasswordRules(t *testing.T) {
	if Password("short", "password") != nil || Password("", "password") == nil {
		t.Fatal("login policy changed")
	}
	if NewPassword(" "+strings.Repeat("字", 13)+" ", "x", false) != nil {
		t.Fatal("trimmed boundary spaces")
	}
	for _, n := range []int{14, 15, 128, 129} {
		err := NewPassword(strings.Repeat("字", n), "user", false)
		if (err == nil) != (n >= 15 && n <= 128) {
			t.Fatalf("invalid policy at length %d", n)
		}
	}
	for _, v := range []struct {
		s, user string
		denied  bool
	}{
		{strings.Repeat(" ", 15), "user", false},
		{strings.Repeat("x", 15), "user", true},
		{strings.Repeat("a", 15), strings.Repeat("a", 15), false},
		{strings.Repeat("x", 15) + "\x00", "user", false},
	} {
		if err := NewPassword(v.s, v.user, v.denied); err == nil {
			t.Fatal("policy missed a forbidden password")
		}
	}
}

func TestDisplayNameVisibility(t *testing.T) {
	for _, s := range []string{"\u034f", "\ufe0f", "\u0301", "\u115f", "\u1160", "\u3164", "\uffa0", "\u2800", " \u034f \ufe0f\u2800 "} {
		_, err := DisplayName(s)
		var e *Error
		if !errors.As(err, &e) || e.Reason != "INVALID_ARGUMENT" || e.Field != "displayName" {
			t.Errorf("accepted invisible name %U", []rune(s))
		}
	}
	for _, s := range []string{"甲\u034f", "e\u0301", "✈\ufe0f", "1", "。", "\u3164甲"} {
		if normalized, err := DisplayName(" " + s + " "); err != nil || normalized != s {
			t.Errorf("rejected or changed visible name %U", []rune(s))
		}
	}
}
