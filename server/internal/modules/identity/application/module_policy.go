package application

import (
	"slices"

	"stone-links/server/internal/access"
	d "stone-links/server/internal/modules/identity/domain"
)

func (v *view) bindingIssues(subject d.Subject, purpose string, current map[string]string, bindings map[string]d.Binding) map[string]string {
	var issues map[string]string
	for module, provider := range v.policy.Catalog.Providers {
		validator, ok := provider.(d.BindingValidator)
		if !ok {
			continue
		}
		local := map[string]d.Binding{}
		generations := map[string]string{}
		for code, id := range current {
			if v.policy.Catalog.Permissions[code].Module != module {
				continue
			}
			generations[code] = id
			if b, found := bindings[code]; found {
				local[code] = b
			}
		}
		if len(local) == 0 {
			continue
		}
		for code, field := range validator.ValidateBindings(subject, purpose, generations, local) {
			if _, ok := local[code]; !ok {
				continue
			}
			if issues == nil {
				issues = map[string]string{}
			}
			issues[code] = field
		}
	}
	return issues
}

func (v *view) reference(subject d.Subject, permission access.Permission, exclude []string) d.Reference {
	if len(permission.ReferenceScopes) == 0 {
		return nil
	}
	return func(scope, id string) (bool, []string, string, error) {
		if !slices.Contains(permission.ReferenceScopes, scope) || !d.ValidID(id) {
			return false, nil, "", d.Fail("FORBIDDEN")
		}
		return v.tx.References(subject, scope, id, exclude)
	}
}

// Related plans contain no independent authorities. All come from the
// principal and database view used for the outer call. A declared read
// projection can in turn describe the actions available on its own rows.
func (v *view) related(r resolved, permission access.Permission, includeProjection bool) map[string]d.Plan {
	plans := map[string]d.Plan{}
	for code, p := range r.plans {
		other := v.policy.Catalog.Permissions[code]
		if code == permission.Code || other.Module != permission.Module {
			continue
		}
		same := permission.ScopeDomain != "" && permission.ScopeDomain == other.ScopeDomain
		projected := slices.Contains(permission.Projections, code)
		if !same && !projected {
			continue
		}
		if includeProjection && projected && !same {
			p.Related = v.related(r, other, false)
		}
		plans[code] = p
	}
	return plans
}
