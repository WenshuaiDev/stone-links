package application

import (
	"context"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"stone-links/server/internal/access"
	d "stone-links/server/internal/modules/identity/domain"
	in "stone-links/server/internal/modules/identity/port/inbound"
	out "stone-links/server/internal/modules/identity/port/outbound"
)

type view struct {
	*Service
	ctx      context.Context
	tx       out.Tx
	state    out.State
	validIDs map[string]bool
	// Local to one module, subject and transaction. A binding used by both
	// read and update must not issue two identical reference lookups.
	checked map[string]checkedCondition
}

func (s *Service) open(ctx context.Context, tx out.Tx) (*view, error) {
	state, e := tx.State()
	if e != nil || state.Revision < 1 || state.CatalogDigest != s.policy.Catalog.Digest {
		return nil, d.Fail("DEPENDENCY_UNAVAILABLE")
	}
	state.At = state.At.UTC()
	return &view{Service: s, ctx: context.WithValue(ctx, resolving{}, true), tx: tx, state: state}, nil
}
func validSubject(ref d.Subject) bool {
	if ref.Kind == d.UserKind {
		return ref.Issuer == "identity" && d.ValidID(ref.ID)
	}
	return ref.Kind == d.ApplicationKind && access.ValidModule(ref.Issuer) && d.ValidText(ref.ID) && strings.TrimSpace(ref.ID) != "" && utf8.RuneCountInString(ref.ID) <= 128
}
func summary(u d.User) d.SubjectSummary {
	return d.SubjectSummary{Subject: d.UserSubject(u.ID), Label: u.DisplayName + "（" + u.Username + "）", Available: u.Ready(), AuthVersion: u.AuthVersion}
}
func (v *view) lookup(ref d.Subject) (d.SubjectSummary, error) {
	unknown := d.SubjectSummary{Subject: ref}
	if !validSubject(ref) {
		return unknown, d.Invalid("subject")
	}
	if ref.Kind == d.UserKind {
		u, e := v.tx.ReadUser(ref.ID)
		if e != nil {
			if failureReason(e) == "USER_NOT_FOUND" {
				return unknown, nil
			}
			return unknown, e
		}
		return summary(u), nil
	}
	p := v.policy.Providers[ref.Issuer]
	if p == nil {
		return unknown, nil
	}
	sub, e := p.Lookup(v.ctx, v.tx, ref.ID)
	if e != nil {
		return unknown, d.Fail("DEPENDENCY_UNAVAILABLE")
	}
	if sub.Subject != ref || sub.AuthVersion < 1 {
		return unknown, nil
	}
	return sub, nil
}
func (v *view) prepare(rows []d.GrantRecord) error {
	var ids []string
	for _, g := range rows {
		for _, b := range g.Bindings {
			for _, grp := range b.Groups {
				for _, c := range grp.Conditions {
					if c.ScopeCode == access.SelectedUsers && c.Parameters.IdentifierList != nil {
						for _, id := range c.Parameters.IdentifierList.Values {
							if d.ValidID(id) {
								ids = append(ids, id)
							}
						}
					}
				}
			}
		}
	}
	var e error
	v.validIDs, e = v.tx.VisibleUsers(ids)
	return e
}

type checkedCondition struct {
	condition d.Condition
	complete  bool
	err       error
}

func (v *view) validate(actor, subject d.Subject, c d.Condition, strict bool) (d.Condition, bool, error) {
	if v.checked == nil || strict {
		return v.checkCondition(actor, subject, c, strict)
	}
	key := d.Digest([]any{actor, subject, c})
	if previous, ok := v.checked[key]; ok {
		return previous.condition, previous.complete, previous.err
	}
	result, complete, err := v.checkCondition(actor, subject, c, false)
	v.checked[key] = checkedCondition{result, complete, err}
	return result, complete, err
}
func (v *view) checkCondition(actor, subject d.Subject, c d.Condition, strict bool) (d.Condition, bool, error) {
	def, ok := v.policy.Catalog.Scopes[c.ScopeCode]
	if !ok || def.Version != c.ScopeVersion {
		return c, false, d.Fail("SCOPE_STALE")
	}
	p, e := c.Parameters.Normalize(def)
	if e != nil {
		return c, false, e
	}
	c.Parameters = p
	if c.ScopeCode == access.SelectedUsers {
		ids := p.IdentifierList.Values
		var keep []string
		for _, id := range ids {
			if v.validIDs[id] && id != subject.ID {
				keep = append(keep, id)
			}
		}
		if len(keep) == 0 || strict && len(keep) != len(ids) {
			return c, false, d.Fail("SCOPE_STALE")
		}
		c.Parameters.IdentifierList = &d.Values{Values: keep}
		return c, len(keep) == len(ids), nil
	}
	if def.Module == "identity" {
		return c, true, nil
	}
	adapter := v.policy.Catalog.Providers[def.Module]
	if adapter == nil {
		return c, false, d.Fail("SCOPE_STALE")
	}
	next, err := adapter.Validate(v.ctx, v.tx, actor, subject, c)
	if err != nil {
		if r := failureReason(err); r == "SCOPE_STALE" || r == "INVALID_ARGUMENT" || r == "FORBIDDEN" {
			return c, false, err
		}
		return c, false, d.Fail("DEPENDENCY_UNAVAILABLE")
	}
	if next.ScopeCode != c.ScopeCode || next.ScopeVersion != c.ScopeVersion {
		return c, false, d.Fail("DEPENDENCY_UNAVAILABLE")
	}
	if next.Parameters, err = next.Parameters.Normalize(def); err != nil {
		return c, false, d.Fail("DEPENDENCY_UNAVAILABLE")
	}
	same := d.Digest(c) == d.Digest(next)
	if strict && !same {
		return c, false, d.Fail("SCOPE_STALE")
	}
	return next, same, nil
}
func (v *view) evaluate(g *d.GrantRecord) (map[string]d.Branch, error) {
	if g.Subject.Kind == d.ApplicationKind {
		sub, err := v.lookup(g.Subject.Subject)
		if err != nil {
			return nil, err
		}
		g.Subject = sub
	}
	valid := map[string]d.Binding{}
	stale := false
	for _, b := range g.Bindings {
		code := b.PermissionCode
		if b.Generation == "" || b.Generation != g.Current[code] {
			continue
		}
		perm, ok := v.policy.Catalog.Permissions[code]
		if !ok || !perm.Assignable || !slices.Contains(perm.SubjectKinds, g.Subject.Kind) {
			stale = true
			continue
		}
		if b.Mode == d.Global && !perm.ScopeRequired && len(b.Groups) == 0 {
			valid[code] = b
			continue
		}
		if b.Mode != d.Scoped || !perm.ScopeRequired || len(b.Groups) == 0 || len(b.Groups) > 10 {
			stale = true
			continue
		}
		original := b.Groups
		b.Groups = nil
		for _, group := range original {
			seen := map[string]bool{}
			good := len(group.Conditions) > 0 && len(group.Conditions) <= 8
			group.Conditions = slices.Clone(group.Conditions)
			for j, c := range group.Conditions {
				if seen[c.ScopeCode] || v.policy.Catalog.Scopes[c.ScopeCode].Domain != perm.ScopeDomain {
					good = false
					break
				}
				seen[c.ScopeCode] = true
				normalized, complete, e := v.validate(d.Subject{}, g.Subject.Subject, c, false)
				if e != nil {
					if failureReason(e) == "DEPENDENCY_UNAVAILABLE" {
						return nil, e
					}
					good = false
					break
				}
				if !complete {
					stale = true
				}
				group.Conditions[j] = normalized
			}
			if good {
				b.Groups = append(b.Groups, group)
			} else {
				stale = true
			}
		}
		if len(b.Groups) > 0 {
			valid[code] = b
		}
	}
	return v.policy.Catalog.Evaluate(g, v.state.At, valid, stale), nil
}

type resolved struct {
	subject  d.SubjectSummary
	plans    map[string]d.Plan
	roles    []d.RoleRef
	revision string
	next     *time.Time
}

func (r *resolved) allows(code string) bool { _, ok := r.plans[code]; return ok }
func (r *resolved) boundary(at, timeValue time.Time) {
	if at.Before(timeValue) && (r.next == nil || timeValue.Before(*r.next)) {
		r.next = &timeValue
	}
}
func (v *view) facts(sub d.Subject) (map[string]string, error) {
	return v.moduleFacts(sub, "")
}
func (v *view) moduleFacts(sub d.Subject, only string) (map[string]string, error) {
	facts := map[string]string{}
	for module, p := range v.policy.Catalog.Providers {
		if p == nil || only != "" && only != module {
			continue
		}
		stamp, e := p.Revision(v.ctx, v.tx, sub)
		if e != nil {
			return nil, d.Fail("DEPENDENCY_UNAVAILABLE")
		}
		facts[module] = stamp
	}
	return facts, nil
}
func (v *view) resolve(sub d.SubjectSummary, admin bool) (resolved, error) {
	return v.resolveModule(sub, admin, "")
}
func (v *view) resolveModule(sub d.SubjectSummary, admin bool, module string) (resolved, error) {
	r := resolved{subject: sub, plans: map[string]d.Plan{}}
	roles := map[string]d.RoleRef{}
	if sub.Available && sub.Kind == d.UserKind && module == "" {
		refs, e := v.tx.Builtins()
		if e != nil {
			return r, e
		}
		if len(refs) != len(v.policy.Catalog.Roles) {
			return r, d.Fail("DEPENDENCY_UNAVAILABLE")
		}
		for _, ref := range refs {
			role, ok := v.policy.Catalog.Roles[ref.Code]
			if !ok || ref.ID == "" || ref.Name != role.Name {
				return r, d.Fail("DEPENDENCY_UNAVAILABLE")
			}
			if role.Kind != access.MemberKind && !(role.Kind == access.AdminKind && admin) {
				continue
			}
			roles[ref.Code] = ref
			for _, code := range role.Permissions {
				r.plans[code] = d.Plan{Subject: sub.Subject, PermissionCode: code, Branches: []d.Branch{{Role: ref}}}
			}
		}
	}
	var active []string
	if sub.Available {
		grants, _, e := v.tx.Grants(out.GrantQuery{Subject: sub.Subject, Current: true, At: v.state.At, Module: module})
		if e != nil {
			return r, e
		}
		// Registration disallows cross-module dependencies. Drop unrelated
		// bindings before resolving dynamic facts in a mixed role.
		if module != "" {
			v.checked = make(map[string]checkedCondition)
			for i := range grants {
				grants[i].Bindings = slices.DeleteFunc(grants[i].Bindings, func(b d.Binding) bool {
					return v.policy.Catalog.Permissions[b.PermissionCode].Module != module
				})
			}
		}
		if e = v.prepare(grants); e != nil {
			return r, e
		}
		for i := range grants {
			g := &grants[i]
			g.Subject = sub
			if g.Kind == d.AdminGrant {
				continue
			}
			r.boundary(v.state.At, g.ValidFrom)
			if g.ValidUntil != nil {
				r.boundary(v.state.At, *g.ValidUntil)
			}
			branches, e := v.evaluate(g)
			if e != nil {
				return r, e
			}
			if len(branches) > 0 {
				roles[g.Role.Code] = g.Role
				active = append(active, g.ID)
			}
			for code, b := range branches {
				plan := r.plans[code]
				plan.Subject = sub.Subject
				plan.PermissionCode = code
				plan.Branches = append(plan.Branches, b)
				r.plans[code] = plan
			}
		}
	}
	for _, key := range slices.Sorted(maps.Keys(roles)) {
		r.roles = append(r.roles, roles[key])
	}
	facts, e := v.moduleFacts(sub.Subject, module)
	if e != nil {
		return r, e
	}
	r.revision = d.Digest([]any{sub.Subject, sub.AuthVersion, v.state.Revision, v.state.CatalogDigest, active, r.next, facts})
	for code, p := range r.plans {
		p.AccessRevision = r.revision
		p.NextChangeAt = r.next
		r.plans[code] = p
	}
	return r, nil
}
func (v *view) session(u d.User, x *in.Session) error {
	r, e := v.resolve(summary(u), u.Admin())
	if e != nil {
		return e
	}
	x.User = public(u)
	x.User.Roles = r.roles
	x.User.AllowedActions = userActions(r, u, u.Admin())
	x.Permissions = slices.Sorted(maps.Keys(r.plans))
	x.AuthorizationVersion = v.state.Revision
	x.AccessRevision = r.revision
	x.NextChangeAt = r.next
	return nil
}
func userActions(r resolved, u d.User, admin bool) []string {
	var result []string
	for _, code := range []string{access.UserRead, access.UserUpdate, access.UserEnable, access.UserDisable, access.UserResetPassword, access.UserRevokeSessions, access.UserManageAdmin} {
		if r.target(code, u, admin, true) {
			result = append(result, code)
		}
	}
	return result
}
func (r resolved) target(code string, u d.User, admin, status bool) bool {
	if !r.allows(code) || u.ID == "" {
		return false
	}
	if admin {
		if r.subject.ID == u.ID && !slices.Contains([]string{access.UserRead, access.UserUpdate, access.UserRevokeSessions}, code) {
			return false
		}
	} else if !r.plans[code].MatchesUser(u) {
		return false
	}
	if !status {
		return true
	}
	switch code {
	case access.UserDisable, access.UserResetPassword:
		return u.Status == d.Enabled
	case access.UserEnable:
		return u.Status == d.Disabled
	case access.UserManageAdmin, access.UserRevokeSessions:
		return u.Ready()
	}
	return true
}

// The target set and counts use the same generation and dependency test as
// an actual request. Resolve candidates in one batch before SQL pagination.
func (v *view) effective(query out.GrantQuery, enable bool, accept func(d.GrantRecord)) (*time.Time, error) {
	query.Current = true
	query.At = v.state.At
	rows, _, err := v.tx.Grants(query)
	if err != nil {
		return nil, err
	}
	if err = v.prepare(rows); err != nil {
		return nil, err
	}
	var bounds resolved
	for i := range rows {
		g := &rows[i]
		if g.Kind != d.CustomGrant {
			continue
		}
		if enable {
			g.RoleStatus = d.RoleEnabled
		}
		bounds.boundary(v.state.At, g.ValidFrom)
		if g.ValidUntil != nil {
			bounds.boundary(v.state.At, *g.ValidUntil)
		}
		branches, e := v.evaluate(g)
		if e != nil {
			return nil, e
		}
		if len(branches) > 0 {
			accept(*g)
		}
	}
	return bounds.next, nil
}
func (v *view) userRoles(ids []string) (map[string][]d.RoleRef, error) {
	roles, e := v.tx.UserRoles(ids, v.state.At)
	if e != nil || len(ids) == 0 {
		return roles, e
	}
	_, e = v.effective(out.GrantQuery{UserIDs: ids}, false, func(g d.GrantRecord) {
		if !slices.Contains(roles[g.Subject.ID], g.Role) {
			roles[g.Subject.ID] = append(roles[g.Subject.ID], g.Role)
		}
	})
	return roles, e
}
func (v *view) countEffective(roles []d.Role) error {
	// With only the built-in user domain the SQL aggregate checks whether
	// any read group is usable. All assignable account actions depend on read.
	if len(v.policy.Catalog.Providers) == 0 {
		return nil
	}
	byID := map[string]*d.Role{}
	for i := range roles {
		if roles[i].Type == d.Custom && roles[i].GrantCount > 0 {
			roles[i].EffectiveGrantCount = 0
			byID[roles[i].ID] = &roles[i]
		}
	}
	if len(byID) == 0 {
		return nil
	}
	_, e := v.effective(out.GrantQuery{RoleIDs: slices.Sorted(maps.Keys(byID))}, false, func(g d.GrantRecord) {
		byID[g.Role.ID].EffectiveGrantCount++
	})
	return e
}
