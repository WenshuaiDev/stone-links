package outbound

import (
	"stone-links/server/internal/modules/identity/domain"
	"time"
)

type Page struct {
	Limit   int32
	Offset  int64
	Keyword string
}
type RoleQuery struct {
	Page
	ID, Type, Status string
	At               time.Time
}
type GrantQuery struct {
	UserIDs, RoleIDs []string
	Page
	ID, RoleID, Module, ScopeCode, Status, State string
	Subject                                      domain.Subject
	From, Until, ExpiresBefore                   *time.Time
	At                                           time.Time
	Current                                      bool
}
type AuditQuery struct {
	Page
	ID, Category, TargetType, TargetID, Action, Result, RequestID, ClientRequestID, BatchID string
	Actor, Subject                                                                          domain.Subject
	From, Until                                                                             *time.Time
}
type State struct {
	Revision      int64
	CatalogDigest string
	At            time.Time
}
type AccessTx interface {
	Builtins() ([]domain.RoleRef, error)
	domain.View
	State() (State, error)
	Advance() error
	ReadUser(id string) (domain.User, error)
	UserExists(name string) (bool, error)
	List(Filter) ([]domain.User, int64, error)
	UserRoles(ids []string, at time.Time) (map[string][]domain.RoleRef, error)
	VisibleUsers(ids []string) (map[string]bool, error)
	Subjects(Page, string, bool, bool) ([]domain.SubjectSummary, int64, error)
	UpdateTarget(domain.User, domain.Plan, bool) error
	SetAdmin(id, actor string, enabled bool, reason string) error
	Roles(RoleQuery) ([]domain.Role, int64, error)
	Associations(roleIDs []string) (map[string]map[string]string, error)
	SaveRole(role domain.Role, actor string, added, removed []string) error
	OwnsRole(user, role string, at time.Time) (bool, error)
	RoleReferenced(id string) (bool, error)
	Grants(GrantQuery) ([]domain.GrantRecord, int64, error)
	SaveGrant(grant domain.GrantRecord, actor string, rebind bool) error
	Duplicate(grant domain.GrantRecord) (bool, error)
	Audits(AuditQuery) ([]domain.AuditEvent, int64, error)
}
