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

// Each protected RPC must be explicitly registered. This check is repeated
// by use cases and, for mutations, against locked primary rows.
func (s *Service) authorize(p in.Principal, action, target string) error {
	if p.User.ID == "" || p.User.Status != domain.Enabled || !p.User.PasswordSet || p.AuthVersion <= 0 {
		return domain.Fail("SESSION_INVALID")
	}
	if !domain.ValidRole(p.User.Role) {
		return domain.Fail("FORBIDDEN")
	}
	if action == "PreviewChange" {
		return nil
	}
	code, ok := methodPermissions[action]
	if !ok {
		return domain.Fail("FORBIDDEN")
	}
	if s.policy.Catalog.Roles[access.MemberRole].Allows(code) {
		return nil
	}
	if p.User.Role == domain.Admin && s.policy.Catalog.Roles[access.AdminRole].Allows(code) {
		if target == p.User.ID && (action == in.DisableUser || action == in.EnableUser || action == in.SetPlatformAdmin || action == in.ResetPassword) {
			return domain.Fail("SELF_OPERATION_FORBIDDEN")
		}
		return nil
	}
	if !s.policy.Catalog.Permissions[code].Assignable || !slices.Contains(p.Permissions, code) {
		return domain.Fail("FORBIDDEN")
	}
	return nil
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
	in.SetPlatformAdmin:       access.UserManageAdmin,
	in.ResetPassword:          access.UserResetPassword,
	"ListRoles":               access.RoleRead,
	"GetRole":                 access.RoleRead,
	"CreateRole":              access.RoleCreate,
	"UpdateRole":              access.RoleUpdate,
	"GetRolePermissions":      access.RoleRead,
	"SetRolePermissions":      access.RoleConfigure,
	"CopyRole":                access.RoleCreate,
	"EnableRole":              access.RoleEnable,
	"DisableRole":             access.RoleDisable,
	"DeleteRole":              access.RoleDelete,
	"ListPermissions":         access.RoleRead,
	"ListScopeDefinitions":    access.GrantCreate,
	"ListScopeOptions":        access.GrantCreate,
	"ValidateScope":           access.GrantCreate,
	"ListGrantSubjects":       access.GrantCreate,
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
	"ListAuthorizationAudits": access.AuditAuthorizationRead,
	"GetAuthorizationAudit":   access.AuditAuthorizationRead,
}

func readMethod(action string) bool {
	switch action {
	case in.GetMe, in.ListUsers, in.GetUser, "ListRoles", "GetRole", "GetRolePermissions", "ListPermissions", "ListScopeDefinitions", "ListScopeOptions", "ListGrantSubjects", "ListGrants", "GetGrant", "GetMyPermissions", "GetEffectivePermissions", "ListAuthorizationAudits", "GetAuthorizationAudit":
		return true
	}
	return false
}
func (s *Service) resolve(ctx context.Context, sid string) (in.Principal, out.Session, error) {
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
	u, err := s.store.ByID(ctx, state.UserID)
	if err != nil {
		if failureReason(err) == "USER_NOT_FOUND" {
			err = domain.Fail("SESSION_INVALID")
		}
		return p, state, err
	}
	if !u.Ready() || state.AuthVersion != u.AuthVersion {
		return p, state, domain.Fail("SESSION_INVALID")
	}
	p.Session = in.Session{SID: sid, CSRF: state.CSRF, User: public(u), AbsoluteExpiresAt: time.UnixMilli(state.AbsoluteExpiresAt).UTC()}
	p.AuthVersion = u.AuthVersion
	return p, state, nil
}

func (s *Service) signedOut(ctx context.Context, m in.Meta) error {
	if m.SID == "" {
		return nil
	}
	_, _, err := s.resolve(ctx, m.SID)
	if err == nil {
		return domain.Fail("ALREADY_SIGNED_IN")
	}
	if failureReason(err) == "SESSION_INVALID" {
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
	p, state, err := s.resolve(ctx, m.SID)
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
	p, state, err := s.resolve(ctx, m.SID)
	if err != nil {
		return in.Principal{}, err
	}
	m.Principal = p
	if !readMethod(action) &&
		subtle.ConstantTimeCompare([]byte(m.CSRF), []byte(state.CSRF)) != 1 {
		return in.Principal{}, domain.Fail("CSRF_REJECTED")
	}
	if action == in.GetMe || p.User.Role != domain.Admin && action != in.Logout && action != in.ChangePassword {
		err = s.store.View(ctx, func(tx out.Tx) error {
			v, e := s.open(ctx, tx)
			if e != nil {
				return e
			}
			u, e := tx.ReadUser(p.User.ID)
			if e != nil {
				return e
			}
			if !u.Ready() || u.AuthVersion != p.AuthVersion {
				return domain.Fail("SESSION_INVALID")
			}
			return v.session(u, &p.Session)
		})
		if err != nil {
			return in.Principal{}, err
		}
		m.Principal = p
	}
	if err = s.authorize(p, action, target); err != nil {
		return in.Principal{}, err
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
	if err = s.authorize(m.Principal, in.GetMe, ""); err != nil {
		return session, err
	}
	return m.Principal.Session, nil
}
func (s *Service) Logout(ctx context.Context, m in.Meta) (err error) {
	id := m.Principal.User.ID
	defer s.failed(ctx, m, in.Logout, id, &err)
	if err = s.authorize(m.Principal, in.Logout, id); err != nil {
		return err
	}
	if err = s.cache.Delete(ctx, m.Principal.SID); err != nil {
		return err
	}
	s.report(ctx, event(m, in.Logout, id))
	return nil
}
