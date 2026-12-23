package inbound

import (
	"time"

	"stone-links/server/internal/access"
	"stone-links/server/internal/modules/identity/domain"
)

type GrantVersion struct {
	ID              string `json:"id"`
	ExpectedVersion int64  `json:"expectedVersion,string"`
}

// Request is the transport-independent input following operation selection.
// The adapter admits only the fields declared on the selected method.
type Request struct {
	OperationID     string           `json:"operationId,omitempty"`
	ItemID          string           `json:"itemId,omitempty"`
	Validity        *domain.Validity `json:"validity,omitempty"`
	GrantID         string           `json:"grantId"`
	Operation       string           `json:"operation"`
	ID              string           `json:"id"`
	Code            string           `json:"code"`
	ExpectedVersion int64            `json:"expectedVersion,string"`
	Reason          string           `json:"reason"`
	PreviewToken    string           `json:"previewToken"`
	Page            int32            `json:"page"`
	PageSize        int32            `json:"pageSize"`
	Keyword         string           `json:"keyword"`
	Name            *string          `json:"name"`
	Description     *string          `json:"description"`
	Type            string           `json:"type"`
	Status          string           `json:"status"`

	PermissionCodes []string `json:"permissionCodes"`
	PermissionCode  string   `json:"permissionCode"`
	Module          string   `json:"module"`
	ScopeDomain     string   `json:"scopeDomain"`

	Intent          string         `json:"intent"`
	ScopeVersion    int32          `json:"scopeVersion"`
	Parameters      Parameters     `json:"parameters"`
	Subject         Subject        `json:"subject"`
	Subjects        []Subject      `json:"subjects"`
	Draft           Draft          `json:"draft"`
	Items           []GrantVersion `json:"items"`
	Kind            string         `json:"kind"`
	Issuer          string         `json:"issuer"`
	SubjectID       string         `json:"subjectId"`
	RoleID          string         `json:"roleId"`
	ScopeCode       string         `json:"scopeCode"`
	EffectiveState  string         `json:"effectiveState"`
	From            *time.Time     `json:"from"`
	Until           *time.Time     `json:"until"`
	ExpiresBefore   *time.Time     `json:"expiresBefore"`
	TargetRef       *TargetRef     `json:"targetRef"`
	Context         []ContextValue `json:"context"`
	Category        string         `json:"category"`
	ActorKind       string         `json:"actorKind"`
	ActorIssuer     string         `json:"actorIssuer"`
	ActorID         string         `json:"actorId"`
	SubjectKind     string         `json:"subjectKind"`
	SubjectIssuer   string         `json:"subjectIssuer"`
	TargetType      string         `json:"targetType"`
	TargetID        string         `json:"targetId"`
	Action          string         `json:"action"`
	Result          string         `json:"result"`
	RequestID       string         `json:"requestId"`
	ClientRequestID string         `json:"clientRequestId"`
	BatchID         string         `json:"batchId"`
}

type RoleCandidate struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Version int64  `json:"version,string"`
}
type BindingCandidate struct {
	RolePermissionID string `json:"rolePermissionId"`
	Code             string `json:"code"`
	Name             string `json:"name"`
	ScopeDomain      string `json:"scopeDomain"`
	ScopeRequired    bool   `json:"scopeRequired"`
	Version          int32  `json:"version"`
}
type SimulationCandidate struct {
	TargetDomain   string                `json:"targetDomain,omitempty"`
	Code           string                `json:"code"`
	Name           string                `json:"name"`
	ScopeDomain    string                `json:"scopeDomain"`
	InspectionMode string                `json:"inspectionMode"`
	ContextFields  []access.ContextField `json:"contextFields"`
	ScopeRequired  bool                  `json:"scopeRequired"`
}
type RolePermission struct {
	access.Permission
	RolePermissionID string `json:"rolePermissionId,omitempty"`
}
type Response struct {
	Candidate    *RoleCandidate           `json:"candidate,omitempty"`
	Candidates   any                      `json:"candidates,omitempty"`
	Page         int32                    `json:"page,omitempty"`
	PageSize     int32                    `json:"pageSize,omitempty"`
	Total        int64                    `json:"total,string,omitempty"`
	Roles        []domain.Role            `json:"roles,omitempty"`
	Role         *domain.Role             `json:"role,omitempty"`
	DeletedID    string                   `json:"deletedId,omitempty"`
	Version      int64                    `json:"version,string,omitempty"`
	Permissions  []RolePermission         `json:"permissions,omitempty"`
	RetiredCodes []string                 `json:"retiredCodes,omitempty"`
	Definitions  []access.ScopeDefinition `json:"definitions,omitempty"`
	Options      []access.Option          `json:"options,omitempty"`
	Normalized   *Condition               `json:"normalized,omitempty"`
	Description  string                   `json:"description,omitempty"`
	Warnings     []string                 `json:"warnings,omitempty"`
	Subjects     []SubjectSummary         `json:"subjects,omitempty"`
	BatchID      string                   `json:"batchId,omitempty"`
	Grants       []domain.GrantRecord     `json:"grants,omitempty"`
	Grant        *domain.GrantRecord      `json:"grant,omitempty"`
	Preview      *Preview                 `json:"preview,omitempty"`
	Access       *Access                  `json:"access,omitempty"`
	Inspection   *Inspection              `json:"inspection,omitempty"`
	Events       []domain.AuditEvent      `json:"events,omitempty"`
	Event        *domain.AuditEvent       `json:"event,omitempty"`
}
type Preview struct {
	UncertainActions     []string  `json:"uncertainActions"`
	EffectiveAdded       []string  `json:"effectiveAdded"`
	EffectiveRemoved     []string  `json:"effectiveRemoved"`
	PreviewToken         string    `json:"previewToken"`
	ExpiresAt            time.Time `json:"expiresAt"`
	AuthorizationVersion int64     `json:"authorizationVersion,string"`
	Added                []string  `json:"added"`
	Removed              []string  `json:"removed"`
	AffectedSubjects     int64     `json:"affectedSubjects,string"`
	AffectedGrants       int64     `json:"affectedGrants,string"`
	AffectedObjects      *int64    `json:"affectedObjects,string,omitempty"`
	Warnings             []string  `json:"warnings"`
	RequiresRebind       []string  `json:"requiresRebind"`
}
type Source struct {
	Role       RoleRef    `json:"role"`
	GrantID    string     `json:"grantId,omitempty"`
	ValidFrom  *time.Time `json:"validFrom,omitempty"`
	ValidUntil *time.Time `json:"validUntil,omitempty"`
	GroupIDs   []string   `json:"groupIds"`
}
type AccessGroup struct {
	ID           string      `json:"id"`
	GrantID      string      `json:"grantId"`
	Conditions   []Condition `json:"conditions"`
	Dependencies []string    `json:"dependencies"`
	Description  string      `json:"description"`
}
type AccessAction struct {
	Code        string        `json:"code"`
	Domain      string        `json:"domain"`
	Decision    string        `json:"decision"`
	Groups      []AccessGroup `json:"groups"`
	Sources     []Source      `json:"sources"`
	Limitations []string      `json:"limitations"`
}
type Access struct {
	Subject              SubjectSummary `json:"subject"`
	AsOf                 time.Time      `json:"asOf"`
	AuthorizationVersion int64          `json:"authorizationVersion,string"`
	AccessRevision       string         `json:"accessRevision"`
	NextChangeAt         *time.Time     `json:"nextChangeAt,omitempty"`
	Actions              []AccessAction `json:"actions"`
}
type Inspection struct {
	AsOf             time.Time `json:"asOf"`
	Decision         string    `json:"decision"`
	ReasonCodes      []string  `json:"reasonCodes"`
	MatchedSources   []Source  `json:"matchedSources"`
	FailedConditions []string  `json:"failedConditions"`
	AccessRevision   string    `json:"accessRevision"`
}
