package inbound

import (
	"context"
	"errors"
)

// ModuleRunner is bound to one mounted RPC and a verified browser session.
// It is only installed on the outer orchestration context, never on a plan.
type ModuleRunner func(context.Context, bool, func(View, Plan) error) error
type moduleKey struct{}
type binding struct {
	run     ModuleRunner
	session string
}

func WithModuleRunner(ctx context.Context, session string, run ModuleRunner) context.Context {
	return context.WithValue(ctx, moduleKey{}, binding{run, session})
}
func SessionKey(ctx context.Context) string {
	b, _ := ctx.Value(moduleKey{}).(binding)
	return b.session
}
func RunModule(ctx context.Context, write bool, fn func(View, Plan) error) error {
	b, _ := ctx.Value(moduleKey{}).(binding)
	if b.run == nil || fn == nil {
		return &Error{Reason: "FORBIDDEN"}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if Result(ctx) == nil {
		return errors.New("missing audit context")
	}
	return b.run(ctx, write, fn)
}

type taskKey struct{}
type FailureSink func(context.Context, ModuleResult)

// Task failures are bound to the original RPC and subject by the HTTP bridge.
func WithFailureSink(ctx context.Context, f FailureSink) context.Context {
	return context.WithValue(ctx, taskKey{}, f)
}
func ReportTaskFailure(ctx context.Context, r ModuleResult) {
	if f, ok := ctx.Value(taskKey{}).(FailureSink); ok {
		f(ctx, r)
	}
}

// Background tasks retain only the session recheck capability and the audit
// identifiers. Do not retain a request, its body or transport context.
func TaskContext(ctx context.Context) context.Context {
	c := context.Background()
	for _, k := range []any{taskKey{}, moduleKey{}, auditKey{}} {
		if x := ctx.Value(k); x != nil {
			c = context.WithValue(c, k, x)
		}
	}
	return WithModuleResult(c, &ModuleResult{})
}
