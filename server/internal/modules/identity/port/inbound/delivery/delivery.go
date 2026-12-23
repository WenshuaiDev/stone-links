// Package delivery guards multi-step access. The business module owns its
// results and supplies the scoped query and a way to destroy partial output.
package delivery

import (
	"context"
	"slices"
	"sync"
	"time"

	in "stone-links/server/internal/modules/identity/port/inbound"
)

// Select must run the captured filter in the supplied transaction, using the
// current plan. It returns stable object references, never record bodies.
type Select func(context.Context, in.View, in.Plan) ([]string, error)
type Event func(context.Context, in.Subject, string, string) error
type Task struct {
	mu       sync.Mutex
	auth     in.Authorizer
	owner    in.Subject
	version  int64
	rpc      string
	query    Select
	destroy  func()
	record   Event
	upper    []string
	sources  map[string]bool
	revision string
	closed   bool
}

func denied() error { return &in.Error{Reason: "FORBIDDEN"} }
func Start(ctx context.Context, auth in.Authorizer, owner in.Subject, version int64, rpc string, query Select, destroy func(), record Event) (*Task, error) {
	if auth == nil || owner.ID == "" || version <= 0 || rpc == "" || query == nil || destroy == nil || record == nil {
		return nil, denied()
	}
	t := &Task{auth: auth, owner: owner, version: version, rpc: rpc, query: query, record: record, destroy: destroy, sources: map[string]bool{}}
	err := t.check(ctx, true, nil)
	if err != nil {
		return nil, err
	}
	if err = t.record(ctx, owner, rpc, "START"); err != nil {
		t.cancel(ctx)
		return nil, err
	}
	return t, nil
}
func (t *Task) cancel(ctx context.Context) {
	if t.closed {
		return
	}
	t.closed = true
	t.upper = nil
	t.destroy()
	_ = t.record(context.WithoutCancel(ctx), t.owner, t.rpc, "CANCEL")
}

// Losing an original source permanently invalidates the old result even
// if an equivalent new grant exists by the time the next checkpoint runs.
func (t *Task) check(ctx context.Context, first bool, use func(in.View, []string) error) error {
	err := t.auth.Execute(ctx, t.owner, t.version, t.rpc, false, func(v in.View, p in.Plan) error {
		if p.Subject != t.owner || p.AccessRevision == "" {
			return denied()
		}
		if first {
			t.revision = p.AccessRevision
		}
		active := make(map[string]bool, len(p.Branches))
		for _, b := range p.Branches {
			if b.GrantID == "" {
				continue
			}
			if first {
				t.sources[b.GrantID] = true
			}
			active[b.GrantID] = true
		}
		for source := range t.sources {
			if !active[source] {
				return denied()
			}
		}
		if len(t.sources) == 0 {
			return denied()
		}
		ids, err := t.query(ctx, v, p)
		if err != nil {
			return err
		}
		if first {
			t.upper = slices.Clone(ids)
			return nil
		}
		current := make(map[string]bool, len(ids))
		for _, id := range ids {
			current[id] = true
		}
		for _, id := range t.upper {
			if !current[id] {
				return denied()
			}
		}
		if use != nil {
			return use(v, slices.Clone(t.upper))
		}
		return nil
	})
	if err != nil {
		t.cancel(ctx)
	}
	return err
}

// Checkpoint runs before each read, after generation, before download and
// before each further batch. The callback may only use the bounded set.
func (t *Task) Checkpoint(ctx context.Context, caller in.Subject, phase string, use func(in.View, []string) error) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed || caller != t.owner {
		_ = t.record(ctx, caller, t.rpc, "DENY")
		return denied()
	}
	switch phase {
	case "READ", "COMPLETE", "DOWNLOAD", "SEND", "SUBSCRIBE", "IDLE":
	default:
		return denied()
	}
	if phase != "IDLE" {
		if err := t.record(ctx, caller, t.rpc, phase+"_CHECK"); err != nil {
			t.cancel(ctx)
			return err
		}
	}
	if err := t.check(ctx, false, use); err != nil {
		return err
	}
	if phase != "IDLE" {
		if err := t.record(ctx, caller, t.rpc, phase); err != nil {
			t.cancel(ctx)
			return err
		}
	}
	return nil
}

// Monitor rechecks an idle connection and stops it when the owner loses
// access. Active sends and subscription changes still require Checkpoint.
func (t *Task) Monitor(ctx context.Context) error {
	defer t.Close(ctx)
	tick := time.NewTicker(4 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
			guard, cancel := context.WithTimeout(ctx, time.Second)
			err := t.Checkpoint(guard, t.owner, "IDLE", nil)
			cancel()
			if err != nil {
				return err
			}
		}
	}
}
func (t *Task) Close(ctx context.Context) { t.mu.Lock(); defer t.mu.Unlock(); t.cancel(ctx) }

// Revision identifies the initial authorized snapshot for the protected job ledger.
func (t *Task) Revision() string { return t.revision }
