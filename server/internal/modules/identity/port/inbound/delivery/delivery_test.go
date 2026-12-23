package delivery

import (
	"context"
	"slices"
	in "stone-links/server/internal/modules/identity/port/inbound"
	"testing"
)

type source struct {
	in.Authorizer
	id string
}

func (s *source) Execute(_ context.Context, owner in.Subject, _ int64, _ string, _ bool, fn func(in.View, in.Plan) error) error {
	if s.id == "" {
		return denied()
	}
	return fn(nil, in.Plan{Subject: owner, AccessRevision: "1", Branches: []in.Branch{{GrantID: s.id}}})
}
func TestXC12Checkpoints(t *testing.T) {
	for _, phase := range []string{"READ", "COMPLETE", "DOWNLOAD", "SEND", "IDLE", "SUBSCRIBE"} {
		t.Run(phase, func(t *testing.T) {
			ctx := context.Background()
			ids := []string{"allowed"}
			s := &source{id: "original"}
			a := in.UserSubject("first")
			cleared := 0
			task, err := Start(ctx, s, a, 1, "/module.v1.Test/Read", func(context.Context, in.View, in.Plan) ([]string, error) { return ids, nil }, func() { cleared++ }, func(context.Context, in.Subject, string, string) error { return nil })
			if err != nil {
				t.Fatal(err)
			}
			ids = append(ids, "later")
			accessed := 0
			send := func(_ in.View, upper []string) error {
				accessed++
				if !slices.Equal(upper, []string{"allowed"}) {
					t.Error("widened")
				}
				return nil
			}
			if task.Checkpoint(ctx, in.UserSubject("another"), phase, send) == nil {
				t.Fatal("wrong caller")
			}
			if err = task.Checkpoint(ctx, a, phase, send); err != nil {
				t.Fatal(err)
			}
			if phase == "READ" {
				s.id = "regranted"
			} else if phase == "COMPLETE" {
				ids = ids[1:]
			} else {
				s.id = ""
			}
			if task.Checkpoint(ctx, a, phase, send) == nil {
				t.Fatal("revoked")
			}
			s.id = "original"
			if task.Checkpoint(ctx, a, phase, send) == nil || cleared != 1 || accessed != 1 {
				t.Fatal("result revived")
			}
		})
	}
}
