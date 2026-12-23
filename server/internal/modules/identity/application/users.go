package application

import (
	"context"
	"strings"
	"unicode/utf8"

	"stone-links/server/internal/access"
	"stone-links/server/internal/modules/identity/domain"
	in "stone-links/server/internal/modules/identity/port/inbound"
	out "stone-links/server/internal/modules/identity/port/outbound"
)

func (s *Service) ListUsers(ctx context.Context, m in.Meta, q in.Query) (result in.List, err error) {
	defer s.failed(ctx, m, in.ListUsers, "", &err)
	if err = checkPrincipal(m.Principal, in.ListUsers); err != nil {
		return result, err
	}
	if q.Page < 1 || q.Page > 1000000 {
		return result, domain.Invalid("page")
	}
	if q.PageSize < 1 || q.PageSize > 100 {
		return result, domain.Invalid("pageSize")
	}
	if q.RoleID != "" && !domain.ValidID(q.RoleID) {
		return result, domain.Invalid("roleId")
	}
	if q.Status != "" && !domain.ValidStatus(q.Status) {
		return result, domain.Invalid("status")
	}
	keyword := strings.TrimSpace(q.Keyword)
	if !domain.ValidText(q.Keyword) || utf8.RuneCountInString(keyword) > 64 {
		return result, domain.Invalid("keyword")
	}
	result, err = s.readUsers(ctx, m, out.Filter{Keyword: keyword, RoleID: q.RoleID, Status: q.Status, Limit: q.PageSize, Offset: int64(q.Page-1) * int64(q.PageSize)})
	result.Page = q.Page
	result.PageSize = q.PageSize
	return result, err
}

func (s *Service) GetUser(ctx context.Context, m in.Meta, id string) (result in.User, err error) {
	defer s.failed(ctx, m, in.GetUser, id, &err)
	if err = checkPrincipal(m.Principal, in.GetUser); err != nil {
		return result, err
	}
	if !domain.ValidID(id) {
		return result, domain.Invalid("id")
	}
	rows, err := s.readUsers(ctx, m, out.Filter{ID: id, Limit: 1})
	if err != nil {
		return result, err
	}
	return rows.Users[0], nil
}

func (s *Service) issue(tx out.Tx, u domain.User) (in.Grant, error) {
	g := in.Grant{Token: secret(), ExpiresAt: u.UpdatedAt.Add(s.policy.TokenTTL)}
	if err := tx.Grant(u, digest(g.Token), g.ExpiresAt); err != nil {
		return in.Grant{}, err
	}
	return g, nil
}

func (s *Service) CreateUser(ctx context.Context, m in.Meta, input in.Create) (result in.User, grant in.Grant, err error) {
	var target string
	defer func() { s.failed(ctx, m, in.CreateUser, target, &err) }()
	if err = checkPrincipal(m.Principal, in.CreateUser); err != nil {
		return result, grant, err
	}
	u := domain.User{ID: newID(), Status: domain.Enabled, Version: 1, AuthVersion: 1}
	if u.Username, err = domain.Username(input.Username); err != nil {
		return result, grant, err
	}
	if u.DisplayName, err = domain.DisplayName(input.DisplayName); err != nil {
		return result, grant, err
	}
	if u.Email, err = domain.Email(input.Email); err != nil {
		return result, grant, err
	}
	if u.Phone, err = domain.Phone(input.Phone); err != nil {
		return result, grant, err
	}
	var issued in.Grant
	err = s.store.Guarded(ctx, func(tx out.Tx) error {
		users, e := tx.LockUsers(m.Principal.User.ID)
		if e != nil {
			return e
		}
		v, e := s.open(ctx, tx)
		if e != nil {
			return e
		}
		actor := users[m.Principal.User.ID]
		r, e := v.browser(m.Principal, actor)
		if e != nil {
			return e
		}
		if e = r.checkUser(domain.User{}, in.CreateUser); e != nil {
			return e
		}
		u.CreatedBy = actor.ID
		if u.CreatedAt, e = tx.Clock(); e != nil {
			return e
		}
		u.UpdatedAt = u.CreatedAt
		if !r.plans[access.UserRead].MatchesUser(u) || r.next != nil && !u.CreatedAt.Before(*r.next) {
			return domain.Fail("FORBIDDEN")
		}
		if e = tx.Insert(u, m.Principal.User.ID); e != nil {
			return e
		}
		target = u.ID
		audit := success(m, in.CreateUser, domain.User{}, u)
		if e = v.initial(u, actor.ID, v.policy.Catalog.Ordinary, &audit); e != nil {
			return e
		}
		if issued, e = s.issue(tx, u); e != nil {
			return e
		}
		if e = tx.Advance(); e != nil {
			return e
		}
		result, e = v.project(actor, u, r)
		if e != nil {
			return e
		}

		audit.RevisionBefore = v.state.Revision
		audit.RevisionAfter = v.state.Revision + 1
		return tx.Append(ctx, audit)
	})
	if err != nil {
		return in.User{}, in.Grant{}, err
	}
	return result, issued, nil
}

func (s *Service) mutate(ctx context.Context, m in.Meta, id string, version int64, action string, patch in.Update) (result in.User, grant in.Grant, err error) {
	defer s.failed(ctx, m, action, id, &err)
	if err = checkPrincipal(m.Principal, action); err != nil {
		return result, grant, err
	}
	if !domain.ValidID(id) {
		return result, grant, domain.Invalid("id")
	}
	if version < 1 {
		return result, grant, domain.Invalid("expectedVersion")
	}
	var ticket proof
	if action == in.EnableUser {
		ticket, err = s.proofFor(ctx, m.PreviewToken)
		if err != nil {
			return result, grant, err
		}
	}
	var changed domain.User
	var issued in.Grant
	err = s.store.Guarded(ctx, func(tx out.Tx) error {
		users, e := tx.LockUsers(m.Principal.User.ID, id)
		if e != nil {
			return e
		}
		actor, before := users[m.Principal.User.ID], users[id]
		v, e := s.open(ctx, tx)
		if e != nil {
			return e
		}
		r, e := v.browser(m.Principal, actor)
		if e == nil {
			e = r.checkUser(before, action)
		}
		if e != nil {
			return e
		}
		if before.Version != version {
			return domain.Fail("VERSION_CONFLICT")
		}
		if action == in.EnableUser {
			c := change{actor: r, view: v, m: m, req: in.Request{Operation: action, ID: id, ExpectedVersion: version}, proof: ticket}
			if e = c.userImpact(); e != nil {
				return e
			}
		}
		changed = before
		switch action {
		case in.UpdateUser:
			e = changed.Edit(patch.DisplayName, patch.Email, patch.Phone)
		case in.EnableUser:
			e = changed.SetStatus(domain.Enabled)
		case in.DisableUser:
			e = changed.SetStatus(domain.Disabled)
		case in.ResetPassword:
			if changed.Status != domain.Enabled {
				return domain.Fail("INVALID_USER_STATE")
			}
			changed.PasswordHash = ""
		case in.RevokeUserSessions:
			if !changed.Ready() {
				return domain.Fail("INVALID_USER_STATE")
			}
		default:
			return domain.Fail("FORBIDDEN")
		}
		if e != nil {
			return e
		}
		at, e := tx.Clock()
		if e != nil {
			return e
		}
		invalidate := action != in.UpdateUser && action != in.EnableUser
		if e = changed.Bump(invalidate, at); e != nil {
			return e
		}
		if !at.Before(m.Principal.AbsoluteExpiresAt) || r.next != nil && !at.Before(*r.next) {
			return domain.Fail("FORBIDDEN")
		}
		if e = tx.UpdateTarget(changed, r.plans[methodPermissions[action]]); e != nil {
			return e
		}
		if invalidate {
			if e = tx.Revoke(id); e != nil {
				return e
			}
		}
		if action == in.ResetPassword {
			if issued, e = s.issue(tx, changed); e != nil {
				return e
			}
		}
		audit := success(m, action, before, changed)
		audit.RevisionBefore = v.state.Revision
		audit.RevisionAfter = v.state.Revision
		if action != in.UpdateUser && action != in.RevokeUserSessions {
			if e = tx.Advance(); e != nil {
				return e
			}
			audit.RevisionAfter++
		}
		result, e = v.project(actor, changed, r)
		if e != nil {
			return e
		}
		return tx.Append(ctx, audit)
	})
	if err != nil {
		return in.User{}, in.Grant{}, err
	}
	return result, issued, nil
}

func (s *Service) UpdateUser(ctx context.Context, m in.Meta, id string, v int64, patch in.Update) (in.User, error) {
	u, _, err := s.mutate(ctx, m, id, v, in.UpdateUser, patch)
	return u, err
}
func (s *Service) EnableUser(ctx context.Context, m in.Meta, id string, v int64) (in.User, error) {
	u, _, err := s.mutate(ctx, m, id, v, in.EnableUser, in.Update{})
	return u, err
}
func (s *Service) DisableUser(ctx context.Context, m in.Meta, id string, v int64) (in.User, error) {
	u, _, err := s.mutate(ctx, m, id, v, in.DisableUser, in.Update{})
	return u, err
}
func (s *Service) ResetPassword(ctx context.Context, m in.Meta, id string, v int64) (in.User, in.Grant, error) {
	return s.mutate(ctx, m, id, v, in.ResetPassword, in.Update{})
}
func (s *Service) RevokeUserSessions(ctx context.Context, m in.Meta, id string, v int64) (in.User, error) {
	u, _, err := s.mutate(ctx, m, id, v, in.RevokeUserSessions, in.Update{})
	return u, err
}
