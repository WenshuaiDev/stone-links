package access

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// Catalog is a detached snapshot. Treat its maps as read-only after assembly.
type Catalog struct {
	Permissions     map[string]Permission
	Scopes          map[string]ScopeDefinition
	RPCs            map[string]string
	Roles           map[string]Role
	Ordinary, First []InitialGrant
	Digests         map[string]string // authorization semantics by permission
	ScopeDigests    map[string]string // authorization semantics by scope
	Digest          string            // complete catalog, including display metadata
}

var segment = regexp.MustCompile("^[a-z][a-z0-9_]{0,31}$")
var rpcPath = regexp.MustCompile("^/[a-z][a-z0-9_]*([.][a-zA-Z][a-zA-Z0-9_]*)+/[a-zA-Z][a-zA-Z0-9_]*$")

func validCode(code, module string) bool {
	if len(code) > 128 || len(code) < 3 || !strings.HasPrefix(code, module+".") {
		return false
	}
	for _, part := range strings.Split(code, ".") {
		if !segment.MatchString(part) {
			return false
		}
	}
	return true
}

func ValidModule(v string) bool {
	return segment.MatchString(v) && v != "identity" && v != "common" && v != "system"
}

func invalid(key string) error {
	return fmt.Errorf("invalid or conflicting authorization definition %q", key)
}

// Freeze validates and copies the built-ins plus only the selected modules.
// Its result contains no provider, handler or caller-owned mutable slice.
func Freeze(selected []Module) (Catalog, error) {
	return build(append([]Module{identityModule()}, selected...), builtinRoles())
}

func build(modules []Module, roles []Role) (Catalog, error) {
	c := Catalog{
		Permissions:  map[string]Permission{},
		Scopes:       map[string]ScopeDefinition{},
		RPCs:         map[string]string{},
		Roles:        map[string]Role{},
		Digests:      map[string]string{},
		ScopeDigests: map[string]string{},
	}
	type moduleInfo struct {
		Version int32
		Editors []string
	}
	definitions := map[string]moduleInfo{}
	for i, m := range modules {
		if definitions[m.Module].Version != 0 || m.Version < 1 || len(m.Permissions) == 0 ||
			i > 0 && (!ValidModule(m.Module) || len(m.RPCs) == 0) {
			return Catalog{}, invalid(m.Module)
		}
		editors := slices.Clone(m.Editors)
		slices.Sort(editors)
		definitions[m.Module] = moduleInfo{m.Version, editors}
		for _, role := range m.Roles {
			if !validCode(role.Code, m.Module) {
				return Catalog{}, invalid(role.Code)
			}
			roles = append(roles, role)
		}
		if err := c.register(m); err != nil {
			return Catalog{}, err
		}
	}
	if err := c.checkDependencies(); err != nil {
		return Catalog{}, err
	}
	// The installer owns this single definition. A module cannot opt a
	// second role into automatic expansion or the special issuance path.
	for _, r := range roles {
		if r.SystemManaged || r.Code == SuperRole {
			return Catalog{}, invalid(r.Code)
		}
	}
	managed := Role{Code: SuperRole, Name: "超级管理员", Description: "由系统维护，自动获得全部用户权限及相应的完整数据范围。仅可通过维护命令交接。", SystemManaged: true}
	managed.Permissions = c.HumanPermissions()
	if err := c.registerRoles(append(roles, managed)); err != nil {
		return Catalog{}, err
	}
	c.Ordinary, c.First = initialGrants()
	if err := c.validateInitial(c.Ordinary, []string{SelfRead, SelfLogout, SelfChangePassword, SelfPermissions}, true); err != nil {
		return Catalog{}, err
	}
	if err := c.validateInitial(c.First, MaintenancePermissions(), false); err != nil {
		return Catalog{}, err
	}
	byDomain := map[string]map[string]string{}
	for code, s := range c.Scopes {
		semantic, err := s.semanticDigest()
		if err != nil {
			return Catalog{}, err
		}
		c.ScopeDigests[code] = semantic
		if byDomain[s.Domain] == nil {
			byDomain[s.Domain] = map[string]string{}
		}
		byDomain[s.Domain][code] = semantic
	}
	for code, p := range c.Permissions {
		semantic, err := c.semanticDigest(p, byDomain[p.ScopeDomain])
		if err != nil {
			return Catalog{}, err
		}
		c.Digests[code] = semantic
	}
	full, err := digest([]any{definitions, c.Permissions, c.Scopes, c.RPCs, c.Roles, c.Ordinary, c.First, c.Digests, MaintenancePermissions()})
	if err != nil {
		return Catalog{}, err
	}
	c.Digest = full
	return c, nil
}

func (c Catalog) register(m Module) error {
	editors := map[string]bool{}
	for _, key := range m.Editors {
		if editors[key] || !validCode(key, m.Module) {
			return invalid(key)
		}
		editors[key] = true
	}
	categories := map[string]bool{}
	for _, s := range m.Scopes {
		if !s.valid(m.Module, editors) || c.Scopes[s.Code].Code != "" {
			return invalid(s.Code)
		}
		s.Options = slices.Clone(s.Options)
		s.Capabilities = slices.Clone(s.Capabilities)
		categories[s.Domain] = true
		c.Scopes[s.Code] = s
	}
	for _, p := range m.Permissions {
		p.defaults()
		p.FullScope = slices.Clone(p.FullScope)
		slices.Sort(p.FullScope)
		p.ScopeRules = slices.Clone(p.ScopeRules)
		p.Projections = slices.Clone(p.Projections)
		p.ConditionalDependencies = slices.Clone(p.ConditionalDependencies)
		p.DisplayActions = slices.Clone(p.DisplayActions)
		p.ReferenceScopes = slices.Clone(p.ReferenceScopes)
		if !c.validRules(p) || !c.validFullScope(p) {
			return invalid(p.Code)
		}
		if !p.valid(m.Module, categories) || c.Permissions[p.Code].Code != "" {
			return invalid(p.Code)
		}
		p.ContextFields = slices.Clone(p.ContextFields)
		p.Dependencies = slices.Clone(p.Dependencies)
		p.SubjectKinds = slices.Clone(p.SubjectKinds)
		slices.Sort(p.SubjectKinds)
		slices.Sort(p.Dependencies)
		c.Permissions[p.Code] = p
	}
	for rpc, code := range m.RPCs {
		if !rpcPath.MatchString(rpc) || !strings.HasPrefix(rpc, "/"+m.Module+".") || c.RPCs[rpc] != "" || c.Permissions[code].Module != m.Module {
			return invalid(rpc)
		}
		c.RPCs[rpc] = code
	}
	return nil
}

func (c Catalog) checkDependencies() error {
	mark := map[string]int{}
	var visit func(string) bool
	visit = func(code string) bool {
		p, ok := c.Permissions[code]
		if !ok || mark[code] == 1 {
			return false
		}
		if mark[code] == 2 {
			return true
		}
		for _, projection := range p.Projections {
			sibling := c.Permissions[projection]
			if sibling.Module != p.Module || projection == code ||
				(sibling.InspectionMode != "INSPECTION_MODE_TARGET" && !(sibling.ReadOnly && sibling.InspectionMode == "INSPECTION_MODE_GLOBAL")) ||
				!supportsKinds(p, sibling) {
				return false
			}
		}
		for _, key := range p.DisplayActions {
			hint := c.Permissions[key]
			if key == code || hint.Module != p.Module || hint.ScopeRequired || !supportsKinds(p, hint) {
				return false
			}
		}
		mark[code] = 1
		seen := map[string]bool{}
		for _, key := range p.Dependencies {
			d := c.Permissions[key]
			if seen[key] || d.Module != p.Module ||
				!supportsKinds(p, d) ||
				d.ScopeRequired && d.ScopeDomain != p.ScopeDomain && !(code == UserCreate && key == UserRead) ||
				!visit(key) {
				return false
			}
			seen[key] = true
		}
		if !c.validConditional(p, seen, visit) {
			return false
		}
		mark[code] = 2
		return true
	}
	for code := range c.Permissions {
		if !visit(code) {
			return invalid(code)
		}
	}
	return nil
}

// Presentation changes must propagate without invalidating existing grants.
// Clone nested slices before omitting labels from the semantic representation.
func (s ScopeDefinition) semanticDigest() (string, error) {
	s.Name, s.Description, s.EditorKey = "", "", ""
	s.Options = slices.Clone(s.Options)
	for i := range s.Options {
		s.Options[i].Label = ""
	}
	return digest(s)
}

func (c Catalog) semanticDigest(p Permission, scopes map[string]string) (string, error) {
	p.Name, p.Description, p.GroupName, p.SortOrder = "", "", "", 0
	p.ContextFields = slices.Clone(p.ContextFields)
	for i := range p.ContextFields {
		p.ContextFields[i].Label = ""
	}
	// Each dependency version is part of the caller's contract. A version
	// change thus requires upgrading every dependent before catalog sync.
	versions := make(map[string]int32, len(p.Dependencies))
	for _, code := range p.Dependencies {
		versions[code] = c.Permissions[code].Version
	}
	for _, dep := range p.ConditionalDependencies {
		versions[dep.PermissionCode] = c.Permissions[dep.PermissionCode].Version
	}
	for _, code := range p.Projections {
		versions[code] = c.Permissions[code].Version
	}
	for _, code := range p.DisplayActions {
		versions[code] = c.Permissions[code].Version
	}
	parts := []any{p, p.ProtectTarget, scopes, versions, p.FullScope}
	if p.ReadOnly || len(p.DisplayActions) > 0 {
		parts = append(parts, p.ReadOnly, p.DisplayActions)
	}
	if len(p.ScopeRules) > 0 || p.MaxGroups > 0 || len(p.ReferenceScopes) > 0 || len(p.Projections) > 0 {
		parts = append(parts, p.ScopeRules, p.MaxGroups, p.ReferenceScopes, p.Projections)
	}
	return digest(parts)
}

func digest(v any) (string, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256(b)), nil
}
