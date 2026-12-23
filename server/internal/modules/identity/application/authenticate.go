package application

import (
	"context"
	"crypto/subtle"
	"slices"
	"time"

	"stone-links/server/internal/access"
	"stone-links/server/internal/modules/identity/domain"
	in "stone-links/server/internal/modules/identity/port/inbound"
	out "stone-links/server/internal/modules/identity/port/outbound"
)

// The transport can reject requests early. Use cases always resolve again
// from the transaction that reads or changes the resource.
func checkPrincipal(p in.Principal, action string) error {
	if p.User.ID == "" || p.AuthVersion <= 0 {
		return domain.Fail("SESSION_INVALID")
	}
	if _, ok := methodPermissions[action]; !ok {
		return domain.Fail("FORBIDDEN")
	}
	return nil
}

func (v *view) browser(p in.Principal, u domain.User) (resolved, error) {
	return v.browserScope(p, u, "identity")
}
func (v *view) browserScope(p in.Principal, u domain.User, module string) (resolved, error) {
	if u.ID != p.User.ID || !u.Ready() || u.AuthVersion != p.AuthVersion || p.IssuedRevision < v.state.BrowserMinRevision || p.IssuedRevision > v.state.Revision || !v.state.At.Before(p.AbsoluteExpiresAt) {
		return resolved{}, domain.Fail("SESSION_INVALID")
	}
	r, err := v.resolveModule(summary(u), module)
	if err == nil && !r.browserAllowed() {
		return resolved{}, domain.Fail("SESSION_INVALID")
	}
	return r, err
}

func (s *Service) self(ctx context.Context, m in.Meta, action string) (in.Session, error) {
	p := m.Principal
	err := s.store.View(ctx, func(tx out.Tx) error {
		v, e := s.open(ctx, tx)
		if e != nil {
			return e
		}
		u, e := tx.ReadUser(p.User.ID)
		if e != nil {
			return e
		}
		module := "identity"
		if action == in.GetMe {
			module = ""
		}
		r, e := v.browserScope(p, u, module)
		if e != nil {
			return e
		}
		if !r.allows(methodPermissions[action]) {
			return domain.Fail("FORBIDDEN")
		}
		if action == in.GetMe {
			return v.projectSession(u, r, &p.Session)
		}
		return nil
	})
	return p.Session, err
}

var methodPermissions = map[string]string{
	in.GetMe:                  access.SelfRead,
	in.Logout:                 access.SelfLogout,
	in.ChangePassword:         access.SelfChangePassword,
	"GetMyPermissions":        access.SelfPermissions,
	in.ListUsers:              access.UserRead,
	in.GetUser:                access.UserRead,
	in.CreateUser:             access.UserCreate,
	in.UpdateUser:             access.UserUpdate,
	in.EnableUser:             access.UserEnable,
	in.DisableUser:            access.UserDisable,
	in.RevokeUserSessions:     access.UserRevokeSessions,
	"PreviewChange":           "",
	in.ResetPassword:          access.UserResetPassword,
	"ListRoles":               "",
	"GetRole":                 access.RoleRead,
	"CreateRole":              access.RoleCreate,
	"UpdateRole":              access.RoleUpdate,
	"GetRolePermissions":      "",
	"SetRolePermissions":      access.RoleConfigure,
	"CopyRole":                access.RoleCreate,
	"EnableRole":              access.RoleEnable,
	"DisableRole":             access.RoleDisable,
	"DeleteRole":              access.RoleDelete,
	"ListPermissions":         "",
	"ListScopeDefinitions":    "",
	"ListScopeOptions":        "",
	"ValidateScope":           "",
	"ListGrantSubjects":       "",
	"ListGrants":              access.GrantRead,
	"GetGrant":                access.GrantRead,
	"CreateGrant":             access.GrantCreate,
	"BatchCreateGrants":       access.GrantCreate,
	"ReplaceGrant":            access.GrantUpdate,
	"SuspendGrant":            access.GrantSuspend,
	"ResumeGrant":             access.GrantResume,
	"RevokeGrant":             access.GrantRevoke,
	"BatchRevokeGrants":       access.GrantRevoke,
	"GetEffectivePermissions": access.GrantInspect,
	"InspectAccess":           access.GrantSimulate,
	"ListAuthorizationAudits": "",
	"GetAuthorizationAudit":   "",
}

func readMethod(action string) bool {
	switch action {
	case in.GetMe, in.ListUsers, in.GetUser, "ListRoles", "GetRole", "GetRolePermissions", "ListPermissions", "ListScopeDefinitions", "ListScopeOptions", "ListGrantSubjects", "ListGrants", "GetGrant", "GetMyPermissions", "GetEffectivePermissions", "ListAuthorizationAudits", "GetAuthorizationAudit":
		return true
	}
	return false
}
func (s *Service) resolve(ctx context.Context, sid, action string) (in.Principal, out.Session, error) {
	var p in.Principal
	if !validSecret(sid) {
		return p, out.Session{}, domain.Fail("SESSION_INVALID")
	}
	state, err := s.cache.Read(ctx, sid)
	if err != nil {
		return p, state, err
	}
	if !validSecret(state.CSRF) || state.AbsoluteExpiresAt <= s.now().UnixMilli() {
		return p, state, domain.Fail("SESSION_INVALID")
	}
	p.Session = in.Session{SID: sid, CSRF: state.CSRF, User: in.User{ID: state.UserID}, AbsoluteExpiresAt: time.UnixMilli(state.AbsoluteExpiresAt).UTC()}
	p.AuthVersion = state.AuthVersion
	p.IssuedRevision = state.IssuedRevision
	err = s.store.View(ctx, func(tx out.Tx) error {
		v, e := s.open(ctx, tx)
		if e != nil {
			return e
		}
		u, e := tx.ReadUser(state.UserID)
		if failureReason(e) == "USER_NOT_FOUND" {
			return domain.Fail("SESSION_INVALID")
		}
		if e != nil {
			return e
		}
		module := "identity"
		if action != "" {
			module = ""
		}
		r, e := v.browserScope(p, u, module)
		if e != nil {
			return e
		}
		if action == in.GetMe {
			return v.projectSession(u, r, &p.Session)
		}
		if action != "" {
			p.AccessRevision = r.revision
		}
		p.User = public(u)
		for code := range r.plans {
			p.Permissions = append(p.Permissions, code)
		}
		return nil
	})
	return p, state, err
}

func (s *Service) signedOut(ctx context.Context, m in.Meta) error {
	if m.SID == "" {
		return nil
	}
	_, _, err := s.resolve(ctx, m.SID, "")
	if err == nil {
		return domain.Fail("ALREADY_SIGNED_IN")
	}
	if failureReason(err) == "SESSION_INVALID" {
		if validSecret(m.SID) {
			_ = s.cache.Delete(ctx, m.SID)
		}
		return nil
	}
	return err
}

// AuthenticateSession checks only the current browser identity, CSRF and
// idle expiry. Execute resolves the selected module inside its own snapshot.
func (s *Service) AuthenticateSession(ctx context.Context, m in.Meta, write bool) (p in.Principal, err error) {
	defer func() { s.failed(ctx, m, "AuthenticateSession", "", &err) }()
	if ctx.Value(resolving{}) != nil {
		return in.Principal{}, domain.Fail("FORBIDDEN")
	}
	p, state, err := s.resolve(ctx, m.SID, "")
	if err != nil {
		return in.Principal{}, err
	}
	m.Principal = p
	if write && subtle.ConstantTimeCompare([]byte(m.CSRF), []byte(state.CSRF)) != 1 {
		return in.Principal{}, domain.Fail("CSRF_REJECTED")
	}
	if !m.Passive {
		if err = s.cache.Renew(ctx, m.SID, state, s.policy.IdleTTL); err != nil {
			return in.Principal{}, err
		}
	}
	return p, nil
}

func (s *Service) Authenticate(ctx context.Context, m in.Meta, action, target string) (p in.Principal, err error) {
	defer func() { s.failed(ctx, m, action, target, &err) }()
	if ctx.Value(resolving{}) != nil {
		return in.Principal{}, domain.Fail("FORBIDDEN")
	}
	p, state, err := s.resolve(ctx, m.SID, action)
	if err != nil {
		return in.Principal{}, err
	}
	m.Principal = p
	if !readMethod(action) &&
		subtle.ConstantTimeCompare([]byte(m.CSRF), []byte(state.CSRF)) != 1 {
		return in.Principal{}, domain.Fail("CSRF_REJECTED")
	}
	if err = checkPrincipal(p, action); err != nil {
		return in.Principal{}, err
	}
	if code := methodPermissions[action]; code != "" && !slices.Contains(p.Permissions, code) {
		return in.Principal{}, domain.Fail("FORBIDDEN")
	}
	if !m.Passive && action != in.Logout && action != in.ChangePassword && !(action == in.RevokeUserSessions && p.User.ID == target) {
		if err = s.cache.Renew(ctx, m.SID, state, s.policy.IdleTTL); err != nil {
			return in.Principal{}, err
		}
	}
	return p, nil
}

func (s *Service) GetMe(ctx context.Context, m in.Meta) (session in.Session, err error) {
	defer s.failed(ctx, m, in.GetMe, m.Principal.User.ID, &err)
	if err = checkPrincipal(m.Principal, in.GetMe); err != nil {
		return session, err
	}
	return s.self(ctx, m, in.GetMe)
}
func (s *Service) Logout(ctx context.Context, m in.Meta) (err error) {
	id := m.Principal.User.ID
	defer s.failed(ctx, m, in.Logout, id, &err)
	if err = checkPrincipal(m.Principal, in.Logout); err != nil {
		return err
	}
	if _, err = s.self(ctx, m, in.Logout); err != nil {
		return err
	}
	if err = s.cache.Delete(ctx, m.Principal.SID); err != nil {
		return err
	}
	s.report(ctx, event(m, in.Logout, id))
	return nil
}
