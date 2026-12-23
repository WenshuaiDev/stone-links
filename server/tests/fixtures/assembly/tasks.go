package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"

	"stone-links/server/internal/app"
	"stone-links/server/internal/modules/identity"
	in "stone-links/server/internal/modules/identity/port/inbound"
	"stone-links/server/internal/modules/identity/port/inbound/delivery"
	"stone-links/server/internal/platform/cache"
	"stone-links/server/internal/platform/config"
	"stone-links/server/internal/platform/database"
	"stone-links/server/internal/platform/logging"
)

// This separate worker synchronizes with an HTTP driver through test-only
// checkpoints. It has its own login, pool and Redis connection.
func testDelivery(ctx context.Context, assembly app.Assembly) error {
	ctx, cancel := context.WithTimeout(ctx, 70*time.Second)
	defer cancel()
	cfg, err := config.Load()
	if err != nil || cfg.Env != "verify" || len(assembly.Modules) == 0 {
		return errors.New("delivery environment")
	}
	db, pool, err := database.Open(cfg.DSN, cfg.DBPool)
	if err != nil {
		return err
	}
	defer pool.Close()
	client := cache.Open(cfg.Redis, cfg.RedisPool, cfg.Cache)
	defer client.Close()
	// The worker uses the server's complete catalog. Only the sample modules
	// participate in this task, regardless of the product registration order.
	var samples []app.Module
	var extensions []in.Extension
	for _, module := range assembly.Modules {
		extensions = append(extensions, module.Manifest)
		switch module.Manifest.Definition.Module {
		case "sample_a", "sample_b":
			samples = append(samples, module)
		}
	}
	if len(samples) == 0 {
		return errors.New("missing delivery fixtures")
	}
	options := identity.Config{
		Extensions: extensions, Providers: assembly.Providers, Site: cfg.Site, Env: cfg.Env, DigestKey: cfg.Digest, DenyList: cfg.Deny,
		IdleTTL: cfg.Idle, AbsoluteTTL: cfg.Absolute, TokenTTL: cfg.Token, IPWindow: cfg.IPWindow, FailureWindow: cfg.FailureWindow,
		IPLimit: cfg.IPLimit, FailureLimit: cfg.FailureLimit, HashConcurrency: cfg.HashConcurrency, HashTimeout: cfg.Hash, RedisTimeout: cfg.Cache, LockTimeout: cfg.Lock,
	}
	switching := len(samples) == 2
	username := "viewer003"
	if switching {
		username = "viewer001"
	}
	s, err := identity.New(db, client, options, logging.New(cfg.LogLevel))
	if err != nil {
		return err
	}
	signal := func(step string) error {
		_, err := pool.ExecContext(ctx, "INSERT INTO fixture_apps.steps (name) VALUES ($1)", step)
		return err
	}
	wait := func(step string) error {
		for {
			var done bool
			err := pool.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM fixture_apps.steps WHERE name=$1)", step).Scan(&done)
			if err != nil || done {
				return err
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(35 * time.Millisecond):
			}
		}
	}
	pass, err := io.ReadAll(io.LimitReader(os.Stdin, 256))
	if err != nil {
		return err
	}
	meta := in.Meta{IP: "127.0.0.1", RequestID: uuid.NewString(), ClientRequestID: uuid.NewString()}
	session, err := s.Login(ctx, meta, username, strings.TrimSpace(string(pass)))
	if err != nil {
		return err
	}
	meta.SID = session.SID
	principal, err := s.Authenticate(ctx, meta, in.GetMe, "")
	if err != nil {
		return err
	}
	actor := in.UserSubject(principal.User.ID)
	if switching {
		next := func() (in.Service, error) {
			options.Extensions = slices.DeleteFunc(slices.Clone(extensions), func(ext in.Extension) bool {
				return ext.Definition.Module == "sample_a"
			})
			return identity.New(db, client, options, logging.New(cfg.LogLevel))
		}
		return checkUpgrade(ctx, samples, s, next, principal, signal, wait)
	}
	m := samples[0]
	name := "List"
	if m.Manifest.Definition.Module == "sample_a" {
		name = "Export"
	}
	rpc := "/" + string(m.Service.FullName()) + "/" + name
	method := m.Service.Methods().ByName(protoreflect.Name(name))
	input, err := protoregistry.GlobalTypes.FindMessageByName(method.Input().FullName())
	if err != nil {
		return err
	}
	query := func(ctx context.Context, v in.View, p in.Plan) ([]string, error) {
		output, err := m.Handlers[rpc](ctx, v, p, input.New().Interface())
		if err != nil {
			return nil, err
		}
		values := output.ProtoReflect().Get(method.Output().Fields().ByNumber(1)).List()
		var ids []string
		for i := 0; i < values.Len(); i++ {
			row := values.Get(i).Message()
			ids = append(ids, row.Get(row.Descriptor().Fields().ByName("id")).String())
		}
		return ids, nil
	}
	record := func(ctx context.Context, subject in.Subject, rpc, action string) error {
		_, err := pool.ExecContext(ctx, "INSERT INTO fixture_apps.events(actor,rpc,action) VALUES($1,$2,$3)", subject.ID, rpc, action)
		return err
	}
	var destroyed atomic.Int32
	start := func() (*delivery.Task, error) {
		return delivery.Start(in.WithAudit(ctx, uuid.NewString(), uuid.NewString(), rpc, ""), s, actor, principal.AuthVersion, rpc, query, func() { destroyed.Add(1) }, record)
	}
	var upper []string
	use := func(_ in.View, ids []string) error {
		if len(ids) == 0 {
			return errors.New("empty task")
		}
		if upper == nil {
			upper = slices.Clone(ids)
		}
		if !slices.Equal(upper, ids) {
			return errors.New("task exceeded captured scope")
		}
		return nil
	}
	for _, scenario := range []string{"queued", "reading", "generated", "download", "send", "idle", "expired", "facts", "disabled"} {
		if err = wait("begin-" + scenario); err != nil {
			return err
		}
		if scenario == "queued" {
			valid, e := start()
			if e != nil {
				return e
			}
			for _, phase := range []string{"READ", "COMPLETE", "DOWNLOAD"} {
				if e = valid.Checkpoint(ctx, actor, phase, use); e != nil {
					return e
				}
			}
			valid.Close(ctx)
		}
		n := destroyed.Load()
		task, err := start()
		if err != nil {
			return fmt.Errorf("start %s: %w", scenario, err)
		}
		if err = task.Checkpoint(ctx, in.UserSubject(uuid.NewString()), "DOWNLOAD", use); err == nil {
			return errors.New("other owner")
		}
		if scenario != "queued" {
			if err = task.Checkpoint(ctx, actor, "READ", use); err != nil {
				return err
			}
		}
		if scenario == "download" || scenario == "send" || scenario == "idle" {
			if err = task.Checkpoint(ctx, actor, "COMPLETE", use); err != nil {
				return err
			}
		}
		if scenario == "send" {
			if err = task.Checkpoint(ctx, actor, "SUBSCRIBE", use); err != nil {
				return err
			}
			if err = signal("expand"); err != nil {
				return err
			}
			if err = wait("expanded"); err != nil {
				return err
			}
			if err = task.Checkpoint(ctx, actor, "SEND", use); err != nil {
				return err
			}
		}
		done := make(chan error, 1)
		since := time.Now()
		if scenario == "idle" {
			go func() { done <- task.Monitor(ctx) }()
		}
		if err = signal("armed-" + scenario); err != nil {
			return err
		}
		if err = wait("changed-" + scenario); err != nil {
			return err
		}
		if scenario == "idle" {
			select {
			case e := <-done:
				if e == nil || time.Since(since) > 5*time.Second {
					return errors.New("idle deadline")
				}
			case <-time.After(5 * time.Second):
				return errors.New("idle still active")
			}
		} else {
			phase := map[string]string{"queued": "READ", "reading": "READ", "generated": "COMPLETE", "download": "DOWNLOAD"}[scenario]
			if phase == "" {
				phase = "SEND"
			}
			sent := false
			if err = task.Checkpoint(ctx, actor, phase, func(in.View, []string) error { sent = true; return nil }); err == nil || sent {
				return fmt.Errorf("%s delivered", scenario)
			}
		}
		if err = signal("cancelled-" + scenario); err != nil {
			return err
		}
		if err = wait("restored-" + scenario); err != nil {
			return err
		}
		if task.Checkpoint(ctx, actor, "DOWNLOAD", use) == nil || destroyed.Load() != n+1 {
			return errors.New("result resurrected")
		}
		fmt.Printf("%s %s discarded within %v, subsequent download refused\n", m.Manifest.Definition.Module, scenario, time.Since(since))
		if err = signal("done-" + scenario); err != nil {
			return err
		}
	}
	return nil
}

// Tasks stay alive while the composition root replaces the current catalog.
// Each resumes through the new authorizer, with its original identity and cap.
type activeCatalog struct{ in.Authorizer }

func checkUpgrade(ctx context.Context, samples []app.Module, prior in.Service, load func() (in.Service, error), principal in.Principal, signal, wait func(string) error) error {
	auth := &activeCatalog{prior}
	owner := in.UserSubject(principal.User.ID)
	tasks := map[string]*delivery.Task{}
	for _, unit := range samples {
		method := unit.Service.Methods().ByName("List")
		input, e := protoregistry.GlobalTypes.FindMessageByName(method.Input().FullName())
		if e != nil {
			return e
		}
		rpc := "/" + string(unit.Service.FullName()) + "/List"
		query := func(ctx context.Context, view in.View, plan in.Plan) ([]string, error) {
			out, e := unit.Handlers[rpc](ctx, view, plan, input.New().Interface())
			if e != nil {
				return nil, e
			}
			items := out.ProtoReflect().Get(method.Output().Fields().ByNumber(1)).List()
			var ids []string
			for i := 0; i < items.Len(); i++ {
				v := items.Get(i).Message()
				ids = append(ids, v.Get(v.Descriptor().Fields().ByName("id")).String())
			}
			return ids, nil
		}
		task, e := delivery.Start(ctx, auth, owner, principal.AuthVersion, rpc, query, func() { fmt.Println("discard", rpc) }, func(_ context.Context, _ in.Subject, rpc, action string) error { fmt.Println(rpc, action); return nil })
		if e != nil {
			return e
		}
		if task.Revision() == "" {
			return errors.New("snapshot missing")
		}
		tasks[unit.Manifest.Definition.Module] = task
	}
	if e := signal("retirement-armed"); e != nil {
		return e
	}
	if e := wait("retirement-installed"); e != nil {
		return e
	}
	if prior.CatalogReady(ctx) {
		return errors.New("mixed catalog ready")
	}
	next, e := load()
	if e != nil || !next.CatalogReady(ctx) {
		return errors.New("replacement catalog unavailable")
	}
	auth.Authorizer = next
	if tasks["sample_a"].Checkpoint(ctx, owner, "SEND", nil) == nil {
		return errors.New("retired result accessible")
	}
	seen := false
	err := tasks["sample_b"].Checkpoint(ctx, owner, "SEND", func(_ in.View, ids []string) error {
		seen = slices.Equal(ids, []string{"B2", "B3", "B6"})
		return nil
	})
	if err != nil || !seen {
		return errors.New("remaining module lost authorized scope")
	}
	tasks["sample_b"].Close(ctx)
	fmt.Println("old deployment not ready, A denied, B2 B3 B6 delivered")
	return nil
}
