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
		if !actor.Ready() || actor.AuthVersion != m.Principal.AuthVersion {
			return d.Fail("SESSION_INVALID")
		}
		if !actor.Admin() && (f.RoleID != "" || f.PlatformAdmin != nil) {
			return d.Fail("FORBIDDEN")
		}
		r, e := v.resolve(summary(actor), actor.Admin())
		if e != nil {
			return e
		}
		if !r.allows(access.UserRead) {
			return d.Fail("FORBIDDEN")
		}
		f.Principal = actor.ID
		f.Admin = actor.Admin()
		f.ReadPlan = r.plans[access.UserRead]
		f.At = v.state.At
		if f.RoleID != "" {
			refs, e := tx.Builtins()
			if e != nil {
				return e
			}
			if !slices.ContainsFunc(refs, func(ref d.RoleRef) bool { return ref.ID == f.RoleID }) {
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
			if actor.Admin() {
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
			user.AllowedActions = userActions(r, u, actor.Admin())
			result.Users = append(result.Users, user)
		}
		return nil
	})
	return result, err
}
func (v *view) checkUser(actor, target d.User, action string) (resolved, error) {
	r, e := v.resolve(summary(actor), actor.Admin())
	if e != nil {
		return r, e
	}
	code := methodPermissions[action]
	if !r.allows(code) {
		return r, d.Fail("FORBIDDEN")
	}
	if action == in.CreateUser {
		return r, nil
	}
	if actor.Admin() && actor.ID == target.ID && !r.target(code, target, true, false) {
		return r, d.Fail("SELF_OPERATION_FORBIDDEN")
	}
	if !r.target(code, target, actor.Admin(), false) {
		return r, d.Fail("TARGET_NOT_FOUND")
	}
	return r, nil
}
func (c *change) userImpact(actor d.User) error {
	q := c.req
	c.impact.AffectedSubjects = 1
	if q.Operation == in.CreateUser {
		if q.InitialIdentity != "INITIAL_IDENTITY_ADMIN" {
			return d.Invalid("initialIdentity")
		}
		if !actor.Admin() {
			return d.Fail("FORBIDDEN")
		}
		name, e := d.Username(q.Username)
		if e != nil {
			return e
		}
		if _, e = d.DisplayName(q.DisplayName); e != nil {
			return e
		}
		if _, e = d.Email(q.Email); e != nil {
			return e
		}
		if _, e = d.Phone(q.Phone); e != nil {
			return e
		}
		if e = c.bind(); e != nil {
			return e
		}
		exists, e := c.tx.UserExists(name)
		if e != nil {
			return e
		}
		if exists {
			return d.Fail("USERNAME_TAKEN")
		}
		c.impact.Added = []string{access.AdminRole}
		c.impact.AffectedGrants = 1
		c.impact.Warnings = []string{"首次设密完成后将获得平台管理权限"}
		return c.confirm()
	}
	if !d.ValidID(q.ID) || q.ExpectedVersion < 1 {
		return d.Invalid("id")
	}
	u, e := c.tx.ReadUser(q.ID)
	if e != nil && failureReason(e) != "USER_NOT_FOUND" {
		return e
	}
	if _, e = c.checkUser(actor, u, q.Operation); e != nil {
		return e
	}
	if u.Version != q.ExpectedVersion {
		return d.Fail("VERSION_CONFLICT")
	}
	if e = c.bind(); e != nil {
		return e
	}
	if q.Operation == in.SetPlatformAdmin {
		if !actor.Admin() {
			return d.Fail("FORBIDDEN")
		}
		role := d.Member
		if q.Enabled {
			role = d.Admin
			c.impact.Added = []string{access.AdminRole}
		} else {
			c.impact.Removed = []string{access.AdminRole}
		}
		if e = u.SetRole(role); e != nil {
			return e
		}
		if !q.Enabled {
			n, e := c.tx.AdminCount()
			if e != nil {
				return e
			}
			if e = d.ProtectAdmins(n - 1); e != nil {
				return e
			}
		}
		c.impact.AffectedGrants = 1
		c.impact.Warnings = []string{"原会话和未用凭证失效，委派用户可见范围将按新身份重新判断"}
	} else {
		if e = u.SetStatus(d.Enabled); e != nil {
			return e
		}
		if actor.Admin() && u.Ready() {
			r, e := c.resolve(summary(u), u.Admin())
			if e != nil {
				return e
			}
			c.impact.Added = slices.Sorted(maps.Keys(r.plans))
			c.limit(r.next)
			c.facts["restored"] = r.revision
		} else {
			c.impact.Warnings = []string{"启用后仍需具备有效凭证才能登录"}
		}
	}
	if e = u.Bump(q.Operation == in.SetPlatformAdmin, c.state.At); e != nil {
		return e
	}
	return c.confirm()
}
func (v *view) project(actor, u d.User, r resolved) (in.User, error) {
	user := public(u)
	if actor.Admin() {
		roles, e := v.userRoles([]string{u.ID})
		if e != nil {
			return in.User{}, e
		}
		user.Roles = roles[u.ID]
	}
	user.AllowedActions = userActions(r, u, actor.Admin())
	return user, nil
}
