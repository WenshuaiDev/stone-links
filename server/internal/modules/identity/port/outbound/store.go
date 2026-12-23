// Package outbound contains interfaces consumed by the identity use cases.
package outbound

import (
	"context"
	"time"

	"stone-links/server/internal/modules/identity/domain"
)

type Audit struct {
	Actor                                                      domain.Subject
	TargetReference                                            string
	Subject                                                    domain.Subject
	TargetType, RoleID, GrantID, BatchID, Category, Source     string
	VersionBefore, VersionAfter, RevisionBefore, RevisionAfter int64
	RequestID, ClientRequestID                                 string
	ActorID, TargetID                                          string
	Action, Result, Reason                                     string
	Summary                                                    map[string]any
}

type AuditWriter interface {
	Append(ctx context.Context, event Audit) error
}

type Filter struct {
	RoleSubjects            []string
	Keyword, RoleID, Status string
	PlatformAdmin           *bool
	ID                      string
	Principal               string
	Admin                   bool
	ReadPlan                domain.Plan
	At                      time.Time
	Limit                   int32
	Offset                  int64
}

type UserRepository interface {
	Status(ctx context.Context) (users int64, admins int64, err error)
	ByID(ctx context.Context, id string) (domain.User, error)
	ByName(ctx context.Context, name string) (domain.User, error)
	CatalogReady(context.Context, domain.Catalog) bool
}

type PasswordTokenRepository interface {
	Locate(ctx context.Context, digest []byte) (string, error)
	Cleanup(ctx context.Context) (int64, error)
}

// Tx cannot issue remote calls. Call LockUsers before accessing credentials.
// Every mutating transaction except login first holds the singleton guard.
type Tx interface {
	AccessTx
	AuditWriter
	LockUsers(ids ...string) (map[string]domain.User, error)
	Empty() (bool, error)
	AdminCount() (int64, error)
	Clock() (time.Time, error)
	Insert(user domain.User, creator string) error
	Update(user domain.User) error
	Login(id string) (time.Time, error)
	Grant(user domain.User, digest []byte, expiresAt time.Time) error
	Revoke(userID string) error
	Consume(user domain.User, digest []byte) error
}
type UnitOfWork interface {
	View(ctx context.Context, fn func(Tx) error) error
	Protected(ctx context.Context, fn func(Tx) error) error
	Guarded(ctx context.Context, fn func(Tx) error) error
	LoginTx(ctx context.Context, fn func(Tx) error) error
}
type Store interface {
	NormalizeRoleName(name string) string
	AuditWriter
	UserRepository
	PasswordTokenRepository
	UnitOfWork
}
