package outbound

import (
	"time"

	"stone-links/server/internal/modules/identity/domain"
)

type Page struct {
	Limit   int32
	Offset  int64
	Keyword string
}
type RoleQuery struct {
	Page
	ID, Code, Type, Status, ActorID string
	EligibleKind                    string
	Protected                       bool
	At                              time.Time
}
type GrantQuery struct {
	IDs, UserIDs []string
	// CountRoles reuses the associations of an already-read role page.
	// Its candidates are never used for a grant response.
	CountRoles map[string]*domain.Role
	Subjects   []domain.Subject
	Page
	ID, RoleID, Module, ScopeCode, Status, State string
	Subject                                      domain.Subject
	From, Until, ExpiresBefore                   *time.Time
	At                                           time.Time
	Current                                      bool
}
type AuditQuery struct {
	OperationID, ItemID string
	Page
	ID, Category, TargetType, TargetID, Action, Result, RequestID, ClientRequestID, BatchID string
	Actor, Subject                                                                          domain.Subject
	From, Until                                                                             *time.Time
}
type State struct {
	Revision, BrowserMinRevision int64
	CatalogDigest                string
	At                           time.Time
	SensitiveUntil               *time.Time
}
type CoverageComparison struct {
	From, Other domain.Plan
}

type AccessTx interface {
	domain.View
	LockAuthorization(actor string, userIDs, roleIDs, grantIDs []string, roleChange bool) (domain.User, error)
	State() (State, error)
	Advance() error
	ReadUser(id string) (domain.User, error)
	ReadUsers(ids ...string) (map[string]domain.User, error)
	List(Filter) ([]domain.User, int64, error)
	Uncovered([]CoverageComparison) ([]bool, error)
	References(subject domain.Subject, scopeCode, id string, exclude []string) (bool, []string, string, error)
	VisibleUsers(ids []string) (map[string]bool, error)
	Subjects(Page, string, bool, bool) ([]domain.SubjectSummary, int64, error)
	UpdateTarget(domain.User, domain.Plan) error
	Roles(RoleQuery) ([]domain.Role, int64, error)
	SaveRole(role domain.Role, actor string, added, removed []string) error
	OwnsRole(user, role string, at time.Time) (bool, error)
	RoleReferenced(id string) (bool, error)
	Grants(GrantQuery) ([]domain.GrantRecord, int64, error)
	SaveGrant(grant domain.GrantRecord, actor string, rebind bool) error
	Duplicate(grants []domain.GrantRecord) (bool, error)
	Audits(AuditQuery) ([]domain.AuditEvent, int64, error)
}
