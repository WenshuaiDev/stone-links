package domain

import (
	"encoding/json"
	"fmt"
	"math/big"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"stone-links/server/internal/access"
)

var timePattern = regexp.MustCompile("^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}([.][0-9]{1,6})?Z$")

func normalizeDecimal(r *big.Rat) string {
	return strings.TrimRight(strings.TrimRight(r.FloatString(6), "0"), ".")
}
func (p Parameters) Normalize(s access.ScopeDefinition) (Parameters, error) {
	bad := Invalid("parameters")
	raw, _ := json.Marshal(p)
	var keys map[string]json.RawMessage
	if json.Unmarshal(raw, &keys) != nil || len(keys) != 1 {
		return Parameters{}, bad
	}
	for k := range keys {
		if access.ParameterType(k) != s.ParameterType {
			return Parameters{}, bad
		}
	}
	valid := func(v string) bool {
		max := 256
		if strings.HasPrefix(s.ParameterType, "PARAMETER_TYPE_IDENTIFIER") {
			max = 128
		}
		if !ValidText(v) || strings.TrimSpace(v) == "" || utf8.RuneCountInString(v) > max {
			return false
		}
		if strings.HasPrefix(s.ParameterType, "PARAMETER_TYPE_ENUM") {
			return slices.ContainsFunc(s.Options, func(o access.Option) bool { return o.Value == v })
		}
		return true
	}
	for _, v := range []*string{p.Identifier, p.StringValue, p.EnumValue} {
		if v != nil && !valid(*v) {
			return Parameters{}, bad
		}
	}
	for _, ptr := range []**Values{&p.IdentifierList, &p.StringList, &p.EnumList} {
		if *ptr == nil {
			continue
		}
		vs := slices.Clone((*ptr).Values)
		n := len(vs)
		if n < 1 || n > 100 || n < int(s.Constraints.MinimumCount) || s.Constraints.MaximumCount > 0 && n > int(s.Constraints.MaximumCount) {
			return Parameters{}, bad
		}
		slices.Sort(vs)
		for i, v := range vs {
			if !valid(v) || i > 0 && vs[i-1] == v {
				return Parameters{}, bad
			}
		}
		*ptr = &Values{Values: vs}
	}
	if p.Number != nil {
		d, ok := s.Constraints.Decimal(*p.Number)
		if !ok {
			return Parameters{}, bad
		}
		value := normalizeDecimal(d)
		p.Number = &value
	}
	if v := p.NumberRange; v != nil {
		a, aOK := s.Constraints.Decimal(v.From)
		b, bOK := s.Constraints.Decimal(v.Until)
		if !aOK || !bOK || a.Cmp(b) >= 0 {
			return Parameters{}, bad
		}
		p.NumberRange = &Interval{From: normalizeDecimal(a), Until: normalizeDecimal(b)}
	}
	if v := p.TimeRange; v != nil {
		a, e := time.Parse(time.RFC3339Nano, v.From)
		b, f := time.Parse(time.RFC3339Nano, v.Until)
		if !timePattern.MatchString(v.From) || !timePattern.MatchString(v.Until) || e != nil || f != nil || a.Year() == 0 || !a.Before(b) {
			return Parameters{}, bad
		}
		p.TimeRange = &Interval{From: a.UTC().Format(time.RFC3339Nano), Until: b.UTC().Format(time.RFC3339Nano)}
	}
	return p, nil
}
func (c Catalog) NormalizeBinding(b Binding) (Binding, error) {
	p, ok := c.Permissions[b.PermissionCode]
	if !ok {
		return Binding{}, Invalid("permissionCode")
	}
	if !p.ScopeRequired {
		if b.Mode != Global || len(b.Groups) != 0 {
			return Binding{}, Invalid("mode")
		}
		b.Groups = []Group{}
		return b, nil
	}
	if b.Mode != Scoped || len(b.Groups) < 1 || len(b.Groups) > 10 || p.MaxGroups > 0 && len(b.Groups) > int(p.MaxGroups) {
		return Binding{}, Invalid("groups")
	}
	b.Groups = slices.Clone(b.Groups)
	seen := map[string]bool{}
	for i, g := range b.Groups {
		if len(g.Conditions) < 1 || len(g.Conditions) > 8 {
			return Binding{}, Invalid(fmt.Sprintf("groups[%d]", i))
		}
		g.Conditions = slices.Clone(g.Conditions)
		codes := map[string]bool{}
		for j, v := range g.Conditions {
			def, ok := c.Scopes[v.ScopeCode]
			field := fmt.Sprintf("groups[%d].conditions[%d]", i, j)
			if !ok || v.ScopeVersion != def.Version {
				return Binding{}, &Error{Reason: "SCOPE_STALE", Field: field + ".scopeVersion"}
			}
			if _, allowed := p.ScopeFor(def); codes[v.ScopeCode] || !allowed {
				return Binding{}, Invalid(field + ".scopeCode")
			}
			codes[v.ScopeCode] = true
			params, err := v.Parameters.Normalize(def)
			if err != nil {
				return Binding{}, Invalid(field + ".parameters")
			}
			g.Conditions[j].Parameters = params
		}
		if !p.ValidGroup(codes) {
			return Binding{}, Invalid(fmt.Sprintf("groups[%d].conditions", i))
		}
		slices.SortFunc(g.Conditions, func(a, b Condition) int { return strings.Compare(a.ScopeCode, b.ScopeCode) })
		hash := Digest(g)
		if seen[hash] {
			return Binding{}, Invalid(fmt.Sprintf("groups[%d]", i))
		}
		seen[hash] = true
		b.Groups[i] = g
	}
	slices.SortFunc(b.Groups, func(a, b Group) int { return strings.Compare(Digest(a), Digest(b)) })
	return b, nil
}
func HasCreateRead(b Binding) bool {
	for _, g := range b.Groups {
		if len(g.Conditions) == 1 && (g.Conditions[0].ScopeCode == access.CreatedUsers || g.Conditions[0].ScopeCode == access.AllUsers || g.Conditions[0].ScopeCode == access.AllAccounts) {
			return true
		}
	}
	return false
}

// Filter controls grouping, including the intersection with dependencies
// belonging to this grant. A missing branch or leaf can never mean TRUE.
func Filter[T any](p Plan, leaf func(Condition) (T, error), and, or func([]T) T) (T, error) {
	var zero T
	if len(p.Branches) == 0 || p.Subject.ID == "" || p.PermissionCode == "" {
		return zero, Fail("FORBIDDEN")
	}
	var branches []T
	for _, branch := range p.Branches {
		if len(branch.Required) == 0 || branch.Required[0].PermissionCode != p.PermissionCode {
			return zero, Fail("FORBIDDEN")
		}
		var all []T
		for _, b := range branch.Required {
			if b.Mode == Global && len(b.Groups) == 0 {
				continue
			}
			if b.Mode != Scoped || len(b.Groups) == 0 {
				return zero, Fail("FORBIDDEN")
			}
			var alternatives []T
			for _, g := range b.Groups {
				if len(g.Conditions) == 0 {
					return zero, Fail("FORBIDDEN")
				}
				var terms []T
				for _, v := range g.Conditions {
					x, err := leaf(v)
					if err != nil {
						return zero, err
					}
					terms = append(terms, x)
				}
				alternatives = append(alternatives, and(terms))
			}
			all = append(all, or(alternatives))
		}
		if len(all) == 0 {
			return zero, Fail("FORBIDDEN")
		} // global operations have no collection filter
		branches = append(branches, and(all))
	}
	return or(branches), nil
}
