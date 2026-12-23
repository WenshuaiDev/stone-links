package http

import (
	"context"
	"net/http"
	"time"

	kh "github.com/go-kratos/kratos/v3/transport/http"
	"google.golang.org/protobuf/types/known/timestamppb"
	api "stone-links/server/gen/identity/v1"
	"stone-links/server/internal/middleware"
	"stone-links/server/internal/modules/identity/port/inbound"
)

type adapter struct {
	service inbound.Service
	cookie  string
	secure  bool
}

func Server(s inbound.Service, guard middleware.Guard, local bool) *kh.Server {
	guard.Identity = s
	guard.Route, guard.Policies = routing()
	if guard.Cookie == "" {
		guard.Cookie = "__Host-admin_sid"
	}
	if local {
		guard.Cookie = "admin_local_sid"
	}
	a := &adapter{s, guard.Cookie, !local}
	reject := func(reason string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) { encodeError(w, r, fail(reason)) }
	}
	srv := kh.NewServer(kh.Address(":8080"), kh.Timeout(guard.Budget), kh.StrictSlash(false),
		kh.Filter(guard.Filter(preflight, encodeError)), kh.Middleware(guard.Authorize),
		kh.RequestDecoder(decodeBody), kh.RequestQueryDecoder(decodeQuery), kh.RequestVarsDecoder(decodePath),
		kh.ResponseEncoder(encode), kh.ErrorEncoder(encodeError), kh.NotFoundHandler(reject("ROUTE_NOT_FOUND")),
		kh.MethodNotAllowedHandler(reject("METHOD_NOT_ALLOWED")))
	srv.ReadHeaderTimeout = guard.Budget
	srv.ReadTimeout = guard.Budget
	srv.WriteTimeout = guard.Budget + time.Second
	srv.IdleTimeout = 60 * time.Second
	srv.MaxHeaderBytes = 32 << 10
	api.RegisterAuthServiceHTTPServer(srv, a)
	api.RegisterUserServiceHTTPServer(srv, a)
	api.RegisterRoleServiceHTTPServer(srv, a)
	api.RegisterCatalogServiceHTTPServer(srv, a)
	api.RegisterGrantServiceHTTPServer(srv, a)
	api.RegisterAuthorizationServiceHTTPServer(srv, a)
	api.RegisterAuditServiceHTTPServer(srv, a)

	return srv
}

func toUser(u inbound.User) *api.User {
	v := &api.User{Id: u.ID, Username: u.Username, DisplayName: u.DisplayName, Email: u.Email, Phone: u.Phone,
		PlatformAdmin: u.Role == "USER_ROLE_ADMIN", AllowedActions: u.AllowedActions, Status: api.UserStatus(api.UserStatus_value[u.Status]),
		PasswordSet: u.PasswordSet, Version: u.Version, CreatedAt: timestamppb.New(u.CreatedAt), UpdatedAt: timestamppb.New(u.UpdatedAt)}
	for _, role := range u.Roles {
		v.Roles = append(v.Roles, &api.RoleRef{Id: role.ID, Name: role.Name, Code: role.Code})
	}
	if u.LastLoginAt != nil {
		v.LastLoginAt = timestamppb.New(*u.LastLoginAt)
	}
	return v
}
func grant(g inbound.Grant) *api.PasswordGrant {
	return &api.PasswordGrant{Token: g.Token, ExpiresAt: timestamppb.New(g.ExpiresAt)}
}
func session(s inbound.Session) *api.SessionInfo {
	v := &api.SessionInfo{User: toUser(s.User), CsrfToken: s.CSRF, AbsoluteExpiresAt: timestamppb.New(s.AbsoluteExpiresAt), Permissions: s.Permissions, AuthorizationVersion: s.AuthorizationVersion, AccessRevision: s.AccessRevision}
	if s.NextChangeAt != nil {
		v.NextChangeAt = timestamppb.New(*s.NextChangeAt)
	}
	return v
}
func (a *adapter) setCookie(ctx context.Context, s inbound.Session) {
	c := &http.Cookie{Name: a.cookie, Path: "/", HttpOnly: true, Secure: a.secure, SameSite: http.SameSiteLaxMode,
		Value: s.SID, Expires: s.AbsoluteExpiresAt.UTC()}
	if s.SID == "" {
		c.MaxAge = -1
		c.Expires = time.Unix(1, 0).UTC()
	}
	kh.SetCookie(ctx, c)
}
func (a *adapter) Login(ctx context.Context, r *api.LoginRequest) (*api.LoginResponse, error) {
	s, err := a.service.Login(ctx, middleware.Meta(ctx), r.Username, r.Password)
	if err != nil {
		return nil, err
	}
	a.setCookie(ctx, s)
	return &api.LoginResponse{Session: session(s)}, nil
}
func (a *adapter) GetMe(ctx context.Context, _ *api.GetMeRequest) (*api.GetMeResponse, error) {
	s, err := a.service.GetMe(ctx, middleware.Meta(ctx))
	if err != nil {
		return nil, err
	}
	return &api.GetMeResponse{Session: session(s)}, nil
}
func (a *adapter) Logout(ctx context.Context, _ *api.LogoutRequest) (*api.LogoutResponse, error) {
	if err := a.service.Logout(ctx, middleware.Meta(ctx)); err != nil {
		return nil, err
	}
	a.setCookie(ctx, inbound.Session{})
	return &api.LogoutResponse{}, nil
}
func (a *adapter) ChangePassword(ctx context.Context, r *api.ChangePasswordRequest) (*api.ChangePasswordResponse, error) {
	if err := a.service.ChangePassword(ctx, middleware.Meta(ctx), r.CurrentPassword, r.NewPassword); err != nil {
		return nil, err
	}
	a.setCookie(ctx, inbound.Session{})
	return &api.ChangePasswordResponse{}, nil
}
func (a *adapter) SetPassword(ctx context.Context, r *api.SetPasswordRequest) (*api.SetPasswordResponse, error) {
	if err := a.service.SetPassword(ctx, middleware.Meta(ctx), r.Token, r.NewPassword); err != nil {
		return nil, err
	}
	return &api.SetPasswordResponse{}, nil
}
func (a *adapter) ListUsers(ctx context.Context, r *api.ListUsersRequest) (*api.ListUsersResponse, error) {
	q := inbound.Query{Page: 1, PageSize: 20, Keyword: r.GetKeyword()}
	if r.Page != nil {
		q.Page = *r.Page
	}
	if r.PageSize != nil {
		q.PageSize = *r.PageSize
	}
	q.RoleID = r.GetRoleId()
	q.PlatformAdmin = r.PlatformAdmin
	if r.Status != nil {
		q.Status = r.GetStatus().String()
	}
	page, err := a.service.ListUsers(ctx, middleware.Meta(ctx), q)
	if err != nil {
		return nil, err
	}
	result := &api.ListUsersResponse{Page: page.Page, PageSize: page.PageSize, Total: page.Total}
	for _, u := range page.Users {
		result.Users = append(result.Users, toUser(u))
	}
	return result, nil
}
func (a *adapter) GetUser(ctx context.Context, r *api.GetUserRequest) (*api.GetUserResponse, error) {
	u, err := a.service.GetUser(ctx, middleware.Meta(ctx), r.Id)
	if err != nil {
		return nil, err
	}
	return &api.GetUserResponse{User: toUser(u)}, nil
}
func (a *adapter) CreateUser(ctx context.Context, r *api.CreateUserRequest) (*api.CreateUserResponse, error) {
	m := middleware.Meta(ctx)
	role := "USER_ROLE_MEMBER"
	switch r.InitialIdentity {
	case api.InitialIdentity_INITIAL_IDENTITY_ADMIN:
		if r.Reason == nil || r.PreviewToken == nil || *r.PreviewToken == "" {
			return nil, invalid("previewToken")
		}
		m.Reason, m.PreviewToken = *r.Reason, *r.PreviewToken
		role = "USER_ROLE_ADMIN"
	case api.InitialIdentity_INITIAL_IDENTITY_MEMBER:
		if r.Reason != nil || r.PreviewToken != nil {
			return nil, invalid("initialIdentity")
		}
	default:
		return nil, invalid("initialIdentity")
	}
	u, g, err := a.service.CreateUser(ctx, m, inbound.Create{
		Username: r.Username, DisplayName: r.DisplayName, Role: role, Email: r.GetEmail(), Phone: r.GetPhone()})
	if err != nil {
		return nil, err
	}
	return &api.CreateUserResponse{User: toUser(u), Grant: grant(g)}, nil
}
func (a *adapter) UpdateUser(ctx context.Context, r *api.UpdateUserRequest) (*api.UpdateUserResponse, error) {
	c := r.Change
	u, err := a.service.UpdateUser(ctx, middleware.Meta(ctx), r.Id, c.ExpectedVersion,
		inbound.Update{DisplayName: c.DisplayName, Email: c.Email, Phone: c.Phone})
	if err != nil {
		return nil, err
	}
	return &api.UpdateUserResponse{User: toUser(u)}, nil
}
func (a *adapter) EnableUser(ctx context.Context, r *api.EnableUserRequest) (*api.EnableUserResponse, error) {
	m := middleware.Meta(ctx)
	m.PreviewToken = r.Change.PreviewToken
	u, err := a.service.EnableUser(ctx, m, r.Id, r.Change.ExpectedVersion)
	if err != nil {
		return nil, err
	}
	return &api.EnableUserResponse{User: toUser(u)}, nil
}
func (a *adapter) DisableUser(ctx context.Context, r *api.DisableUserRequest) (*api.DisableUserResponse, error) {
	m := middleware.Meta(ctx)
	u, err := a.service.DisableUser(ctx, m, r.Id, r.Change.ExpectedVersion)
	if err != nil {
		return nil, err
	}
	return &api.DisableUserResponse{User: toUser(u)}, nil
}
func (a *adapter) SetPlatformAdmin(ctx context.Context, r *api.SetPlatformAdminRequest) (*api.SetPlatformAdminResponse, error) {
	m := middleware.Meta(ctx)
	m.Reason, m.PreviewToken = r.Change.Reason, r.Change.PreviewToken
	u, err := a.service.SetPlatformAdmin(ctx, m, r.Id, r.Change.ExpectedVersion, r.Change.Enabled)
	if err != nil {
		return nil, err
	}
	return &api.SetPlatformAdminResponse{User: toUser(u)}, nil
}
func (a *adapter) ResetPassword(ctx context.Context, r *api.ResetPasswordRequest) (*api.ResetPasswordResponse, error) {
	m := middleware.Meta(ctx)
	u, g, err := a.service.ResetPassword(ctx, m, r.Id, r.Change.ExpectedVersion)
	if err != nil {
		return nil, err
	}
	return &api.ResetPasswordResponse{User: toUser(u), Grant: grant(g)}, nil
}
func (a *adapter) RevokeUserSessions(ctx context.Context, r *api.RevokeUserSessionsRequest) (*api.RevokeUserSessionsResponse, error) {
	m := middleware.Meta(ctx)
	u, err := a.service.RevokeUserSessions(ctx, m, r.Id, r.Change.ExpectedVersion)
	if err != nil {
		return nil, err
	}
	if r.Id == m.Principal.User.ID {
		a.setCookie(ctx, inbound.Session{})
	}
	return &api.RevokeUserSessionsResponse{User: toUser(u)}, nil
}
