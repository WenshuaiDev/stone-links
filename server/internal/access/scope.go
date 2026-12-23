package access

import (
	"math/big"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

func validLabel(s string) bool {
	return strings.TrimSpace(s) != "" && utf8.ValidString(s) && strings.IndexFunc(s, func(r rune) bool {
		return unicode.IsControl(r) || r == '\u2028' || r == '\u2029'
	}) < 0
}

var typeNames = map[string]string{
	"none":           "NONE",
	"identifier":     "IDENTIFIER",
	"identifierList": "IDENTIFIER_LIST",
	"stringValue":    "STRING",
	"stringList":     "STRING_LIST",
	"boolean":        "BOOLEAN",
	"enumValue":      "ENUM",
	"enumList":       "ENUM_LIST",
	"number":         "NUMBER",
	"numberRange":    "NUMBER_RANGE",
	"timeRange":      "TIME_RANGE",
}

// ParameterType returns the type declared for a scope value's wire field.
func ParameterType(field string) string {
	if typ, ok := typeNames[field]; ok {
		return "PARAMETER_TYPE_" + typ
	}
	return ""
}

func validParameterType(t string) bool {
	for _, v := range typeNames {
		if "PARAMETER_TYPE_"+v == t {
			return true
		}
	}
	return false
}

var decimalPattern = regexp.MustCompile("^-?(0|[1-9][0-9]{0,11})([.][0-9]{1,6})?$")

// Decimal applies the same bounds to declarations and runtime scope values.
func (c Constraints) Decimal(value string) (*big.Rat, bool) {
	if !decimalPattern.MatchString(value) {
		return nil, false
	}
	r, ok := new(big.Rat).SetString(value)
	if !ok || r.Sign() == 0 && value[0] == '-' {
		return nil, false
	}
	if _, fraction, yes := strings.Cut(value, "."); yes && c.Precision > 0 && len(fraction) > int(c.Precision) {
		return nil, false
	}
	for i, bound := range []string{c.Minimum, c.Maximum} {
		if bound != "" {
			b, ok := new(big.Rat).SetString(bound)
			if !ok || i == 0 && r.Cmp(b) < 0 || i == 1 && r.Cmp(b) > 0 {
				return nil, false
			}
		}
	}
	return r, true
}

func (s ScopeDefinition) valid(module string, editors map[string]bool) bool {
	// These constraints belong to one permission, never to a shared scope.
	if s.RequiresPermission != "" || s.MaxGroups != 0 || s.GroupSlot != "" || s.Standalone {
		return false
	}
	if !validCode(s.Code, module) || !validCode(s.Domain, module) || s.Module != module || s.Version <= 0 ||
		!validLabel(s.Name) || !validParameterType(s.ParameterType) ||
		!slices.Contains(s.Capabilities, "MATCH") || !slices.Contains(s.Capabilities, "FILTER") {
		return false
	}
	if !editors[s.EditorKey] && s.EditorKey != "identity."+strings.ToLower(strings.TrimPrefix(s.ParameterType, "PARAMETER_TYPE_")) {
		return false
	}
	p := s.Constraints
	if p.MinimumCount < 0 || p.MaximumCount > 100 || p.MaximumCount < p.MinimumCount || p.Precision < 0 || p.Precision > 6 {
		return false
	}
	if strings.HasSuffix(s.ParameterType, "_LIST") {
		if p.MinimumCount < 1 || p.MaximumCount == 0 {
			return false
		}
	} else if p.MinimumCount != 0 || p.MaximumCount != 0 {
		return false
	}
	if p.Minimum != "" || p.Maximum != "" || p.Precision != 0 {
		if s.ParameterType != "PARAMETER_TYPE_NUMBER" && s.ParameterType != "PARAMETER_TYPE_NUMBER_RANGE" {
			return false
		}
		for _, bound := range []string{p.Minimum, p.Maximum} {
			if bound != "" {
				if _, ok := p.Decimal(bound); !ok {
					return false
				}
			}
		}
	}
	if strings.HasPrefix(s.ParameterType, "PARAMETER_TYPE_ENUM") && len(s.Options) == 0 {
		return false
	}
	seen := map[string]bool{}
	for _, o := range s.Options {
		if !validLabel(o.Value) || !validLabel(o.Label) || seen[o.Value] {
			return false
		}
		seen[o.Value] = true
	}
	return !slices.Contains(s.Capabilities, "ALL") || s.ParameterType == "PARAMETER_TYPE_NONE"
}
