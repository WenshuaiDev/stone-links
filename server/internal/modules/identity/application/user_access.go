package application

import (
	"context"
	"maps"
	"slices"

	"stone-links/server/internal/access"
	d "stone-links/server/internal/modules/identity/domain"
	in "stone-links/server/internal/modules/identity/port/inbound"
	out "stone-links/server/internal/modules/identity/port/outbound"
)

func (s *Service) readUsers(ctx context.Context, m in.Meta, f out.Filter) (result in.List, err error) {
	err = s.store.View(ctx, func(tx out.Tx) error {
		v, e := s.open(ctx, tx)
		if e != nil {
			return e
		}
		actor, e := tx.ReadUser(m.Principal.User.ID)
		if e != nil {
			return e
		}
		r, e := v.browser(m.Principal, actor)
		if e != nil {
			return e
		}
		if !r.allows(access.UserRead) || f.RoleID != "" && !r.allows(access.RoleRead) {
			return d.Fail("FORBIDDEN")
		}
		f.Principal = actor.ID
		f.ReadPlan = r.plans[access.UserRead]
		f.At = v.state.At
		if f.RoleID != "" {
			f.RoleSubjects = []string{}
			_, e = v.effective(out.GrantQuery{RoleID: f.RoleID}, false, func(g d.GrantRecord) {
				if g.Subject.Kind == d.UserKind {
					f.RoleSubjects = append(f.RoleSubjects, g.Subject.ID)
				}
			})
			if e != nil {
				return e
			}
		}
		users, total, e := tx.List(f)
		if e != nil {
			return e
		}
		if f.ID != "" && len(users) == 0 {
			return d.Fail("TARGET_NOT_FOUND")
		}
		var ids []string
		for _, u := range users {
			if r.allows(access.RoleRead) || actor.ID == u.ID {
				ids = append(ids, u.ID)
			}
		}
		roles, e := v.userRoles(ids)
		if e != nil {
			return e
		}
		result.Total = total
		for _, u := range users {
			user := public(u)
			user.Roles = roles[u.ID]
			user.AllowedActions = userActions(r, u)
			result.Users = append(result.Users, user)
		}
		return nil
	})
	return result, err
}
func (r resolved) checkUser(target d.User, action string) error {
	code := methodPermissions[action]
	if !r.allows(code) {
		return d.Fail("FORBIDDEN")
	}
	if action == in.CreateUser {
		return nil
	}
	if r.subject.ID == target.ID && !r.target(code, target, false) {
		return d.Fail("SELF_OPERATION_FORBIDDEN")
	}
	if target.HoldsManagedGrant && (code == access.UserDisable || code == access.UserResetPassword) && r.plans[code].MatchesUser(target) {
		return d.Fail("PROTECTED_OPERATION")
	}
	if !r.target(code, target, false) {
		return d.Fail("TARGET_NOT_FOUND")
	}
	return nil
}
func (c *change) userImpact() error {
	q := c.req
	c.impact.AffectedSubjects = 1
	if !d.ValidID(q.ID) || q.ExpectedVersion < 1 {
		return d.Invalid("id")
	}
	u, e := c.tx.ReadUser(q.ID)
	if e != nil && failureReason(e) != "USER_NOT_FOUND" {
		return e
	}
	if e = c.actor.checkUser(u, q.Operation); e != nil {
		return e
	}
	if u.Version != q.ExpectedVersion {
		return d.Fail("VERSION_CONFLICT")
	}
	if e = c.bind(); e != nil {
		return e
	}
	if e = u.SetStatus(d.Enabled); e != nil {
		return e
	}
	if c.actor.allows(access.GrantInspect) && u.Ready() {
		r, e := c.resolve(summary(u))
		if e != nil {
			return e
		}
		c.impact.EffectiveAdded = slices.Sorted(maps.Keys(r.plans))
		c.limit(r.next)
		c.facts["restored"] = r.revision
	} else {
		c.impact.Warnings = []string{"启用后按已有有效绑定及凭证重新计算权限"}
	}
	if e = u.Bump(false, c.state.At); e != nil {
		return e
	}
	return c.confirm()
}
func (v *view) project(actor, u d.User, r resolved) (in.User, error) {
	user := public(u)
	if r.allows(access.RoleRead) || actor.ID == u.ID {
		roles, e := v.userRoles([]string{u.ID})
		if e != nil {
			return in.User{}, e
		}
		user.Roles = roles[u.ID]
	}
	user.AllowedActions = userActions(r, u)
	return user, nil
}
