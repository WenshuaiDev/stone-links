// Package domain contains device invariants independent of storage and access policy.
package domain

import (
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

var codePattern = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$")

func Text(s string, required bool, limit int) (string, bool) {
	if !utf8.ValidString(s) || strings.IndexFunc(s, func(r rune) bool { return unicode.IsControl(r) || unicode.In(r, unicode.Zl, unicode.Zp) }) >= 0 {
		return "", false
	}
	s = strings.TrimSpace(s)
	return s, (!required || s != "") && utf8.RuneCountInString(s) <= limit
}

type Profile struct {
	Code, Name, Manufacturer, SerialNumber, Remark                             string
	TypeID, ModelID, ModelCode, ModelName, VendorModel, HardwareVersion, Stamp string
	PathIDs, PathNames                                                         []string
	CatalogUpdated                                                             time.Time
	MatchedBy                                                                  string
}

func (p *Profile) Normalize() string {
	fields := []struct {
		value    *string
		name     string
		limit    int
		required bool
	}{
		{&p.Code, "deviceCode", 64, false}, {&p.Name, "name", 100, true},
		{&p.Manufacturer, "manufacturer", 128, false},
		{&p.SerialNumber, "serialNumber", 128, false}, {&p.Remark, "remark", 500, false},
	}
	var invalid string
	for _, f := range fields {
		v, ok := Text(*f.value, f.required, f.limit)
		if !ok {
			if invalid == "" {
				invalid = f.name
			}
			continue
		}
		*f.value = v
	}
	if p.Code != "" && !codePattern.MatchString(p.Code) {
		return "deviceCode"
	}
	p.Code = strings.ToUpper(p.Code)
	return invalid
}

func Fold(s string) string {
	return strings.Map(func(c rune) rune {
		if c >= 'a' && c <= 'z' {
			return c - 'a' + 'A'
		}
		return c
	}, s)
}

func (p Profile) Key() (string, string) { return Fold(p.Manufacturer), Fold(p.SerialNumber) }
func (p Profile) DuplicateKey() string {
	if p.Manufacturer == "" || p.SerialNumber == "" {
		return ""
	}
	maker, serial := p.Key()
	return maker + "\x1f" + serial
}

type Change struct{ Field, Before, After string }

func (p Profile) Diff(next Profile) []Change {
	var out []Change
	for _, c := range []Change{
		{"deviceCode", p.Code, next.Code}, {"name", p.Name, next.Name}, {"typePath", strings.Join(p.PathNames, " / "), strings.Join(next.PathNames, " / ")},
		{"manufacturer", p.Manufacturer, next.Manufacturer}, {"modelCode", p.ModelCode, next.ModelCode}, {"modelName", p.ModelName, next.ModelName},
		{"vendorModel", p.VendorModel, next.VendorModel}, {"hardwareVersion", p.HardwareVersion, next.HardwareVersion},
		{"serialNumber", p.SerialNumber, next.SerialNumber}, {"remark", p.Remark, next.Remark},
	} {
		if c.Before != c.After {
			out = append(out, c)
		}
	}
	return out
}

const (
	Pending  = "PENDING"
	Enabled  = "ENABLED"
	Disabled = "DISABLED"
	Retired  = "RETIRED"
	Enable   = "ENABLE"
	Disable  = "DISABLE"
	Retire   = "RETIRE"
	Delete   = "DELETE"
	Join     = "JOIN"
	Leave    = "LEAVE"
)

// Reject an edit that would either change a locked code or assign a new
// generated code implicitly. A locked field must be absent even if unchanged.
func EditStatus(status string, hasFirstEnable, codePresent bool, code string) string {
	if status == Retired {
		return "INVALID_STATE"
	}
	if status != Pending || hasFirstEnable {
		if codePresent {
			return "CODE_LOCKED"
		}
	} else if codePresent && code == "" {
		return "INVALID_ARGUMENT"
	}
	return ""
}
func Transition(status, action string, inUse, member bool) (next, event, reason string) {
	switch action {
	case Enable:
		if status == Pending {
			return Enabled, "FIRST_ENABLE", ""
		}
		if status == Disabled {
			return Enabled, "RE_ENABLE", ""
		}
	case Disable:
		if status == Enabled {
			return Disabled, action, ""
		}
	case Retire:
		if status == Pending || status == Disabled {
			return Retired, action, ""
		}
	case Delete:
		if status == Pending {
			if inUse {
				return status, "", "DEVICE_IN_USE"
			}
			return status, action, ""
		}
	case Join, Leave:
		if action == Join && status == Retired {
			break
		}
		if member == (action == Join) {
			return status, "", "MEMBERSHIP_UNCHANGED"
		}
		return status, action, ""
	}
	return status, "", "INVALID_STATE"
}
