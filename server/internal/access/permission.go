// Package access declares the permission catalog and built-in roles shared by
// the installer and the application. It has no dependency on runtime modules.
package access

import "slices"

const (
	UserKind        = "SUBJECT_KIND_USER"
	ApplicationKind = "SUBJECT_KIND_APPLICATION"
	RiskNormal      = "RISK_LEVEL_NORMAL"
	RiskHigh        = "RISK_LEVEL_HIGH"
	RiskProtected   = "RISK_LEVEL_PROTECTED"
)

// Module describes one selected set of actions. Put new definitions in
// permissions_<module>.go and include them only when assembling that module.
type Module struct {
	Module      string
	Version     int32
	Permissions []Permission
	Roles       []Role
	Scopes      []ScopeDefinition
	RPCs        map[string]string
	Editors     []string
}

type ContextField struct {
	Label         string `json:"label"`
	Name          string `json:"name"`
	ParameterType string `json:"parameterType"`
	Required      bool   `json:"required"`
	Domain        string `json:"domain,omitempty"`
}

// ScopeRule refines a scope for one action. A slot requires exactly one
// condition from its alternatives in every conjunction.
type ScopeRule struct {
	Code           string
	GroupSlot      string
	Standalone     bool
	RequiresSource bool `json:",omitempty"`
}

// A source may select a prerequisite in a different object domain.
// Purpose-based checks apply only when the module performs that operation.
// No conditional prerequisite can ever be borrowed from another grant.
type ConditionalDependency struct {
	PermissionCode string `json:"permissionCode"`
	ScopeCode      string `json:"scopeCode,omitempty"`
	Purpose        string `json:"purpose,omitempty"`
	Domain         string `json:"domain,omitempty"`
	SameGrant      bool   `json:"sameGrant"`
}

type Permission struct {
	// FullScope is one complete, parameterless conjunction for a managed
	// human grant. Global and application-only actions need no template.
	FullScope               []string                `json:"-"`
	ConditionalDependencies []ConditionalDependency `json:"conditionalDependencies,omitempty"`
	TargetDomain            string                  `json:"targetDomain,omitempty"`
	GroupName               string                  `json:"groupName,omitempty"`
	ReadOnly                bool                    `json:"-"`
	DisplayActions          []string                `json:"-"`
	ScopeRules              []ScopeRule             `json:"-"`
	MaxGroups               int32                   `json:"-"`
	Projections             []string                `json:"-"`
	ReferenceScopes         []string                `json:"-"`
	Code                    string                  `json:"code"`
	Module                  string                  `json:"module"`
	Name                    string                  `json:"name"`
	Description             string                  `json:"description"`
	ScopeDomain             string                  `json:"scopeDomain"`
	ScopeRequired           bool                    `json:"scopeRequired"`
	Dependencies            []string                `json:"dependencies"`
	ProtectTarget           bool                    `json:"-"`
	RiskLevel               string                  `json:"riskLevel"`
	SubjectKinds            []string                `json:"subjectKinds"`
	Status                  string                  `json:"status"`
	Version                 int32                   `json:"version"`
	SortOrder               int32                   `json:"sortOrder"`
	InspectionMode          string                  `json:"inspectionMode"`
	ContextFields           []ContextField          `json:"contextFields"`
}

type Option struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

type Constraints struct {
	MinimumCount int32  `json:"minimumCount"`
	MaximumCount int32  `json:"maximumCount"`
	Precision    int32  `json:"precision"`
	Minimum      string `json:"minimum"`
	Maximum      string `json:"maximum"`
	Searchable   bool   `json:"searchable"`
}

type ScopeDefinition struct {
	ManagedOnly        bool        `json:"managedOnly,omitempty"`
	RequiresPermission string      `json:"requiresPermission,omitempty"`
	GroupSlot          string      `json:"groupSlot,omitempty"`
	Standalone         bool        `json:"standalone,omitempty"`
	MaxGroups          int32       `json:"maxGroups,omitempty"`
	Code               string      `json:"code"`
	Module             string      `json:"module"`
	Domain             string      `json:"domain"`
	Name               string      `json:"name"`
	Description        string      `json:"description"`
	Version            int32       `json:"version"`
	ParameterType      string      `json:"parameterType"`
	EditorKey          string      `json:"editorKey"`
	Dynamic            bool        `json:"dynamic"`
	Capabilities       []string    `json:"capabilities"`
	Constraints        Constraints `json:"constraints"`
	Options            []Option    `json:"options"`
}

func (p *Permission) defaults() {
	if p.Status == "" {
		p.Status = "PERMISSION_STATUS_ACTIVE"
	}
	if p.RiskLevel == "" {
		p.RiskLevel = RiskNormal
	}
	if p.InspectionMode == "" {
		p.InspectionMode = "INSPECTION_MODE_GLOBAL"
		if p.ScopeRequired {
			p.InspectionMode = "INSPECTION_MODE_TARGET"
		}
	}
}

func (p Permission) valid(module string, categories map[string]bool) bool {
	if !validCode(p.Code, module) || p.Module != module || p.Version <= 0 || !validLabel(p.Name) || p.GroupName != "" && !validLabel(p.GroupName) ||
		p.ScopeRequired != (p.ScopeDomain != "") || p.ScopeRequired && !categories[p.ScopeDomain] || len(p.SubjectKinds) == 0 {
		return false
	}
	if p.Status != "PERMISSION_STATUS_ACTIVE" || !slices.Contains([]string{RiskNormal, RiskHigh, RiskProtected}, p.RiskLevel) {
		return false
	}
	switch p.InspectionMode {
	case "INSPECTION_MODE_GLOBAL":
		if p.ScopeRequired || (len(p.ContextFields) > 0) != (p.TargetDomain != "") || p.TargetDomain != "" && !validCode(p.TargetDomain, module) {
			return false
		}
	case "INSPECTION_MODE_TARGET":
		if !p.ScopeRequired || p.TargetDomain != "" {
			return false
		}
	case "INSPECTION_MODE_CREATE", "INSPECTION_MODE_TRANSFER":
		if !p.ScopeRequired || p.TargetDomain != "" || len(p.ContextFields) == 0 {
			return false
		}
	default:
		return false
	}
	seen := map[string]bool{}
	for _, k := range p.SubjectKinds {
		if k != UserKind && k != ApplicationKind || seen[k] {
			return false
		}
		seen[k] = true
	}
	for _, f := range p.ContextFields {
		if !validLabel(f.Label) || !segment.MatchString(f.Name) || seen[f.Name] || !validParameterType(f.ParameterType) || f.Domain != "" && !validCode(f.Domain, module) {
			return false
		}
		seen[f.Name] = true
	}
	return true
}
