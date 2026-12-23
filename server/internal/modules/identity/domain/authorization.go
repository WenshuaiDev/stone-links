package domain

import (
	"context"
	"time"

	"stone-links/server/internal/access"
)

const (
	UserKind        = access.UserKind
	ApplicationKind = access.ApplicationKind
	Scoped          = "BINDING_MODE_SCOPED"
	Global          = "BINDING_MODE_GLOBAL"
	RoleEnabled     = "ROLE_STATUS_ENABLED"
	RoleDisabled    = "ROLE_STATUS_DISABLED"
	Builtin         = "ROLE_TYPE_BUILTIN"
	Custom          = "ROLE_TYPE_CUSTOM"
	Active          = "GRANT_STATUS_ACTIVE"
	Suspended       = "GRANT_STATUS_SUSPENDED"
	Revoked         = "GRANT_STATUS_REVOKED"
)

type Subject struct {
	Kind   string `json:"kind"`
	Issuer string `json:"issuer"`
	ID     string `json:"id"`
}

func UserSubject(id string) Subject { return Subject{Kind: UserKind, Issuer: "identity", ID: id} }

type SubjectSummary struct {
	Subject
	Label       string `json:"label"`
	Available   bool   `json:"available"`
	AuthVersion int64  `json:"-"`
}
type RoleRef struct {
	SystemManaged bool   `json:"systemManaged"`
	ID            string `json:"id"`
	Code          string `json:"code"`
	Name          string `json:"name"`
}
type Role struct {
	HasProtectedGrants bool             `json:"-"`
	HeldByActor        bool             `json:"-"`
	Referenced         bool             `json:"-"`
	Introduced         map[string]int64 `json:"-"`
	Protected          bool             `json:"-"`
	AllowedActions     []string         `json:"allowedActions"`
	RoleRef
	Type                string            `json:"type"`
	Status              string            `json:"status"`
	Description         string            `json:"description"`
	Version             int64             `json:"version,string"`
	PermissionCount     int32             `json:"permissionCount"`
	SubjectCount        int64             `json:"subjectCount,string"`
	GrantCount          int64             `json:"grantCount,string"`
	EffectiveGrantCount int64             `json:"effectiveGrantCount,string"`
	CreatedAt           time.Time         `json:"createdAt"`
	UpdatedAt           time.Time         `json:"updatedAt"`
	Associations        map[string]string `json:"-"` // action -> active generation
	GlobalPermissions   []string          `json:"-"`
	Retired             []string          `json:"-"`
}
type Values struct {
	Values []string `json:"values"`
}
type Interval struct {
	From  string `json:"from"`
	Until string `json:"until"`
}
type Parameters struct {
	None           *struct{} `json:"none,omitempty"`
	Identifier     *string   `json:"identifier,omitempty"`
	IdentifierList *Values   `json:"identifierList,omitempty"`
	StringValue    *string   `json:"stringValue,omitempty"`
	StringList     *Values   `json:"stringList,omitempty"`
	EnumValue      *string   `json:"enumValue,omitempty"`
	EnumList       *Values   `json:"enumList,omitempty"`
	Number         *string   `json:"number,omitempty"`
	NumberRange    *Interval `json:"numberRange,omitempty"`
	Boolean        *bool     `json:"boolean,omitempty"`
	TimeRange      *Interval `json:"timeRange,omitempty"`
}
type Condition struct {
	ScopeCode    string     `json:"scopeCode"`
	ScopeVersion int32      `json:"scopeVersion"`
	Parameters   Parameters `json:"parameters"`
}
type Group struct {
	Conditions []Condition `json:"conditions"`
	ID         string      `json:"-"`
}
type Binding struct {
	PermissionCode string  `json:"permissionCode"`
	Mode           string  `json:"mode"`
	Groups         []Group `json:"groups"`
	Generation     string  `json:"rolePermissionId"`
}
type GrantScope struct {
	RolePermissionID string  `json:"rolePermissionId"`
	Groups           []Group `json:"groups"`
}
type Validity struct {
	ValidFrom  *time.Time `json:"validFrom,omitempty"`
	ValidUntil *time.Time `json:"validUntil,omitempty"`
}
type Draft struct {
	RoleID              string       `json:"roleId"`
	ExpectedRoleVersion int64        `json:"expectedRoleVersion,string"`
	Scopes              []GrantScope `json:"scopes"`
	ValidFrom           *time.Time   `json:"validFrom,omitempty"`
	ValidUntil          *time.Time   `json:"validUntil,omitempty"`
}
type GrantRecord struct {
	RoleStatus          string            `json:"-"`
	Current             map[string]string `json:"-"`
	ID                  string            `json:"id"`
	Subject             SubjectSummary    `json:"subject"`
	Role                RoleRef           `json:"role"`
	AcceptedRoleVersion int64             `json:"acceptedRoleVersion,string"`
	CurrentRoleVersion  int64             `json:"currentRoleVersion,string"`
	Introduced          map[string]int64  `json:"-"`
	Protected           bool              `json:"-"`
	AllowedActions      []string          `json:"allowedActions"`
	Status              string            `json:"status"`
	EffectiveState      string            `json:"effectiveState"`
	Causes              []string          `json:"causes"`
	Version             int64             `json:"version,string"`
	ValidFrom           time.Time         `json:"validFrom"`
	ValidUntil          *time.Time        `json:"validUntil,omitempty"`
	CreatedBy           string            `json:"createdBy"`
	CreatedAt           time.Time         `json:"createdAt"`
	UpdatedAt           time.Time         `json:"updatedAt"`
	RevokedBy           string            `json:"revokedBy,omitempty"`
	RevokedAt           *time.Time        `json:"revokedAt,omitempty"`
	Remark              string            `json:"remark"`
	Bindings            []Binding         `json:"bindings,omitempty"`
	MissingPermissions  []string          `json:"missingPermissions"`
	ScopeSummary        string            `json:"scopeSummary,omitempty"`
	BatchID             string            `json:"-"`
}
type TargetRef struct {
	Domain string `json:"domain"`
	ID     string `json:"id"`
}
type ContextValue struct {
	Name  string     `json:"name"`
	Value Parameters `json:"value"`
}

// Branches are alternatives. Within one grant all required permissions
// must match, each in at least one complete conjunction of its own.
type Branch struct {
	Role         RoleRef
	GrantID      string
	GrantVersion int64
	RoleVersion  int64
	From, Until  *time.Time
	Required     []Binding
}
type Reference func(scopeCode, id string) (blocked bool, actions []string, revision string, err error)

type Plan struct {
	Reference       Reference `json:"-"`
	SessionRevision string    `json:"-"`
	// Related contains same-domain siblings and declared read projections.
	// The plans share this snapshot, with no recursive Related links.
	Related        map[string]Plan
	AllowedActions []string `json:"-"`
	Subject        Subject
	PermissionCode string
	AccessRevision string
	NextChangeAt   *time.Time
	Branches       []Branch
}
type PrincipalProvider interface {
	Issuer() string
	Verify(context.Context, string) (Subject, int64, error)
	Lookup(context.Context, View, string) (SubjectSummary, error)
	Search(context.Context, View, string, int32, int32) ([]SubjectSummary, int64, error)
}

// View is valid only inside the callback. Native is intended solely for
// bridging a module's own database adapter into the existing transaction.
type View interface{ Native() any }
type ScopeProvider interface {
	Validate(context.Context, View, Subject, Subject, Condition) (Condition, error)
	Describe(context.Context, View, Condition) (string, error)
	Options(context.Context, View, Subject, string, access.ScopeDefinition, string, int32, int32) ([]access.Option, int64, error)
	Match(context.Context, View, Subject, Condition, TargetRef, []ContextValue) (bool, error)
	Revision(context.Context, View, Subject) (string, error)
}
type Extension struct {
	UUIDIdentifiers bool
	SessionRevision bool
	Definition      access.Module
	Provider        ScopeProvider
}

type AuditEvent struct {
	OperationID     string    `json:"operationId,omitempty"`
	ItemID          string    `json:"itemId,omitempty"`
	ID              string    `json:"id"`
	OccurredAt      time.Time `json:"occurredAt"`
	RequestID       string    `json:"requestId"`
	ClientRequestID string    `json:"clientRequestId,omitempty"`
	Actor           *Subject  `json:"actor,omitempty"`
	Subject         *Subject  `json:"subject,omitempty"`
	TargetType      string    `json:"targetType"`
	TargetID        string    `json:"targetId,omitempty"`
	Action          string    `json:"action"`
	Result          string    `json:"result"`
	Reason          string    `json:"reason"`
	Source          string    `json:"source"`
	ChangeSummary   string    `json:"changeSummary"`
	VersionBefore   *int64    `json:"versionBefore,string,omitempty"`
	VersionAfter    *int64    `json:"versionAfter,string,omitempty"`
	BatchID         string    `json:"batchId,omitempty"`
	Category        string    `json:"category"`
}
