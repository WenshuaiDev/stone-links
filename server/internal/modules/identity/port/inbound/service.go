// Package inbound defines transport-independent identity use cases.
package inbound

import (
	"context"
	"time"

	"stone-links/server/internal/modules/identity/domain"
)

// Action names are RPC names, never the untrusted request path.
const (
	Login              = "Login"
	Logout             = "Logout"
	GetMe              = "GetMe"
	ChangePassword     = "ChangePassword"
	SetPassword        = "SetPassword"
	ListUsers          = "ListUsers"
	GetUser            = "GetUser"
	CreateUser         = "CreateUser"
	UpdateUser         = "UpdateUser"
	DisableUser        = "DisableUser"
	EnableUser         = "EnableUser"
	ResetPassword      = "ResetPassword"
	RevokeUserSessions = "RevokeUserSessions"
	BootstrapAdmin     = "BootstrapAdmin"
	TransferAdmin      = "TransferAdmin"
	RecoverAdmin       = "RecoverAdmin"
)

type Error = domain.Error
type Meta struct {
	Passive                        bool
	Reason, PreviewToken           string
	RequestID, ClientRequestID, IP string
	SID, CSRF                      string    // request cookie and submitted CSRF header
	Principal                      Principal // filled by Authenticate only for protected RPCs
}

type User struct {
	Roles                                           []RoleRef
	AllowedActions                                  []string
	ID, Username, DisplayName, Email, Phone, Status string
	PasswordSet                                     bool
	Version                                         int64
	CreatedAt, UpdatedAt                            time.Time
	LastLoginAt                                     *time.Time
}

type Session struct {
	Permissions          []string
	AuthorizationVersion int64
	AccessRevision       string
	NextChangeAt         *time.Time
	User                 User
	SID, CSRF            string // only SID goes into HttpOnly Cookie
	AbsoluteExpiresAt    time.Time
}

type Principal struct {
	Session
	IssuedRevision int64
	AuthVersion    int64
}

type Grant struct {
	Token     string
	ExpiresAt time.Time
}

type Create struct{ Username, DisplayName, Email, Phone string }
type Update struct{ DisplayName, Email, Phone *string }
type Handover struct{ Environment, FromID, ToID, ConfirmID, Reason string }
type Query struct {
	Page, PageSize          int32 // apply defaults for absent fields at bind time
	Keyword, RoleID, Status string
}
type List struct {
	Users          []User
	Total          int64
	Page, PageSize int32
}

type Service interface {
	Authorizer
	// AuthenticateSession validates a browser credential for an extension.
	// The caller must use Execute for permission checks and protected work.
	AuthenticateSession(ctx context.Context, m Meta, write bool) (Principal, error)
	CatalogReady(ctx context.Context) bool
	Manage(ctx context.Context, m Meta, action string, req Request) (Response, error)
	// Authenticate handles protected operations including CSRF and authorization.
	// Failure events are recorded here; RecordFailure is for transport rejection only.
	Authenticate(ctx context.Context, m Meta, action, target string) (Principal, error)
	RecordFailure(ctx context.Context, m Meta, action, target, reason string)
	Login(ctx context.Context, m Meta, username, password string) (Session, error)
	Logout(ctx context.Context, m Meta) error
	GetMe(ctx context.Context, m Meta) (Session, error)
	ChangePassword(ctx context.Context, m Meta, current, next string) error
	SetPassword(ctx context.Context, m Meta, token, next string) error
	ListUsers(ctx context.Context, m Meta, q Query) (List, error)
	GetUser(ctx context.Context, m Meta, id string) (User, error)
	CreateUser(ctx context.Context, m Meta, input Create) (User, Grant, error)
	UpdateUser(ctx context.Context, m Meta, id string, version int64, patch Update) (User, error)
	DisableUser(ctx context.Context, m Meta, id string, version int64) (User, error)
	EnableUser(ctx context.Context, m Meta, id string, version int64) (User, error)
	ResetPassword(ctx context.Context, m Meta, id string, version int64) (User, Grant, error)
	RevokeUserSessions(ctx context.Context, m Meta, id string, version int64) (User, error)
	BootstrapAdmin(ctx context.Context, m Meta, username, displayName, password string) (User, error)
	TransferAdmin(ctx context.Context, m Meta, handover Handover, currentPassword string) error
	RecoverAdmin(ctx context.Context, m Meta, env, id, confirmID, reason, password string) (User, error)
	Cleanup(ctx context.Context) (int64, error)
	Status(ctx context.Context) (users int64, maintainers int64, err error)
}
