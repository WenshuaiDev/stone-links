package domain

import "context"

// BindingValidator sees only normalized associations from its own module.
// Keys in the result identify invalid actions. A broken dependency must
// never turn an otherwise independent action into a global grant.
type BindingValidator interface {
	ValidateBindings(subject Subject, purpose string, current map[string]string, bindings map[string]Binding) map[string]string
}

// BranchInspector augments structural authorization with the lifecycle and
// relationship checks of the module. Plan always holds exactly one grant.
type BranchInspector interface {
	ValidateTarget(action string, target TargetRef, fields []ContextValue) error
	InspectBranch(context.Context, View, Plan, TargetRef, []ContextValue) (bool, error)
}

// Coverage compares the two complete unions of authorized objects.
type Coverage struct {
	Added, Removed, Retained, Uncertain bool
	SourcesReduced, SourcesAdded        bool
	// A provider may explain a loss of combined access without exposing targets.
	Notice string
}

// CombinationAdvisor only receives action and scope codes of its own module.
// It cannot inspect targets or grant any authority.
type CombinationAdvisor interface {
	Notices(actions, scopes map[string]bool) []string
}
type CoverageProvider interface {
	CompareCoverage(context.Context, View, Plan, Plan) (Coverage, error)
}
