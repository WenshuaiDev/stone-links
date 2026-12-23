package inbound

import (
	"context"
	"stone-links/server/internal/modules/identity/domain"
)

type Extension = domain.Extension
type ContextValue = domain.ContextValue
type TargetRef = domain.TargetRef
type Subject = domain.Subject
type SubjectSummary = domain.SubjectSummary
type ScopeProvider = domain.ScopeProvider
type PrincipalProvider = domain.PrincipalProvider
type View = domain.View
type Plan = domain.Plan
type Branch = domain.Branch
type Binding = domain.Binding
type Group = domain.Group
type Condition = domain.Condition
type Parameters = domain.Parameters
type Values = domain.Values
type Interval = domain.Interval
type RoleRef = domain.RoleRef
type Draft = domain.Draft

const (
	UserKind        = domain.UserKind
	ApplicationKind = domain.ApplicationKind
	Scoped          = domain.Scoped
	Global          = domain.Global
)

func UserSubject(id string) Subject { return domain.UserSubject(id) }

type Authorizer interface {
	VerifyApplication(ctx context.Context, issuer, credential string) (Subject, int64, error)
	Execute(ctx context.Context, principal Subject, authVersion int64, rpc string, write bool, fn func(View, Plan) error) error
}

func Filter[T any](plan Plan, leaf func(Condition) (T, error), and, or func([]T) T) (T, error) {
	return domain.Filter(plan, leaf, and, or)
}

type auditKey struct{}
type AuditContext struct{ RequestID, ClientRequestID, TargetType, TargetID string }

func WithAudit(ctx context.Context, requestID, clientRequestID, targetType, targetID string) context.Context {
	return context.WithValue(ctx, auditKey{}, AuditContext{requestID, clientRequestID, targetType, targetID})
}
func AuditFrom(ctx context.Context) AuditContext {
	v, _ := ctx.Value(auditKey{}).(AuditContext)
	return v
}

type browserSessionKey struct{}

// WithBrowserSession carries server-verified issuance facts through the
// module call. The action is still resolved inside Execute.
func WithBrowserSession(ctx context.Context, p Principal) context.Context {
	return context.WithValue(ctx, browserSessionKey{}, p)
}
func BrowserSession(ctx context.Context) (Principal, bool) {
	p, ok := ctx.Value(browserSessionKey{}).(Principal)
	return p, ok
}

type Reference = domain.Reference

// ModuleResult is populated by the trusted handler within Execute. Summary
// contains only field names or lifecycle labels, never raw input values.
type ModuleResult struct {
	TargetType, TargetID, BatchID, OperationID, ItemID, Category, Summary string
	VersionBefore, VersionAfter, Count                                    int64
	SkipAudit                                                             bool
}

type moduleResultKey struct{}

func WithModuleResult(ctx context.Context, r *ModuleResult) context.Context {
	return context.WithValue(ctx, moduleResultKey{}, r)
}
func Result(ctx context.Context) *ModuleResult {
	r, _ := ctx.Value(moduleResultKey{}).(*ModuleResult)
	return r
}

type Coverage = domain.Coverage
type CoverageProvider = domain.CoverageProvider
type BindingValidator = domain.BindingValidator
type BranchInspector = domain.BranchInspector

// TaskRecorder records a failed or canceled job after its authorization has
// ended. A successful outcome always goes through Execute's transaction.
type TaskRecorder interface {
	RecordTask(context.Context, Subject, string, ModuleResult)
}
