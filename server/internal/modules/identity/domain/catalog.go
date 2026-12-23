package domain

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"

	"stone-links/server/internal/access"
)

type Catalog struct {
	access.Catalog
	Providers        map[string]ScopeProvider
	SessionRevisions map[string]bool
}

// Freeze connects runtime providers to the definitions of the selected modules.
func Freeze(exts []Extension) (Catalog, error) {
	modules := make([]access.Module, 0, len(exts))
	providers := make(map[string]ScopeProvider, len(exts))
	revisions := make(map[string]bool, len(exts))
	for _, ext := range exts {
		m := ext.Definition
		if len(m.Scopes) > 0 && ext.Provider == nil {
			return Catalog{}, fmt.Errorf("missing scope provider for %q", m.Module)
		}
		for _, p := range m.Permissions {
			targetContext := p.ScopeRequired && len(p.ContextFields) > 0 && (p.InspectionMode == "" || p.InspectionMode == "INSPECTION_MODE_TARGET")
			if p.TargetDomain != "" || targetContext || len(p.ConditionalDependencies) > 0 {
				if _, ok := ext.Provider.(BranchInspector); !ok {
					return Catalog{}, fmt.Errorf("missing branch inspector for %q", m.Module)
				}
			}
		}
		modules = append(modules, m)
		providers[m.Module] = ext.Provider
		revisions[m.Module] = ext.SessionRevision
	}
	catalog, err := access.Freeze(modules)
	if err != nil {
		return Catalog{}, err
	}
	return Catalog{Catalog: catalog, Providers: providers, SessionRevisions: revisions}, nil
}

func Digest(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256(b))
}

func (c Catalog) ValidateRole(codes []string) error {
	if len(codes) > 100 {
		return Invalid("permissionCodes")
	}
	set := map[string]bool{}
	kinds := []string{UserKind, ApplicationKind}
	for _, code := range codes {
		p, ok := c.Permissions[code]
		if !ok || set[code] {
			return Invalid("permissionCodes")
		}
		kinds = slices.DeleteFunc(kinds, func(kind string) bool { return !slices.Contains(p.SubjectKinds, kind) })
		if len(kinds) == 0 {
			return Invalid("permissionCodes")
		}
		set[code] = true
	}
	for code := range set {
		if !c.Permissions[code].AllowsRole(func(k string) bool { return set[k] }) {
			return Invalid("permissionCodes")
		}
	}
	return nil
}
