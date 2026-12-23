package app

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	kh "github.com/go-kratos/kratos/v3/transport/http"
	"github.com/redis/go-redis/v9"
	"google.golang.org/genproto/googleapis/api/annotations"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"

	"stone-links/server/internal/middleware"
	web "stone-links/server/internal/modules/identity/adapter/inbound/http"
	in "stone-links/server/internal/modules/identity/port/inbound"
)

// Assembly holds the modules and providers supplied by the composition root.
// The application never discovers modules from the environment or filesystem.
type Assembly struct {
	Modules   []Module
	Providers []in.PrincipalProvider
}
type Execution uint8

const (
	Read Execution = iota + 1
	Write
	Segmented
	Task
)

type Operation struct {
	// Detached reads perform expensive decoding after an authority check,
	// outside the transaction. The handler obtains a fresh read-only view.
	Passive      bool
	Detached     bool
	Method, Path string
	Limit        int64
	Mode         Execution
}
type Lifecycle struct {
	Migrate func(context.Context, *sql.DB) error
	Ready   func(context.Context, *sql.DB) bool
	Start   func(context.Context, *sql.DB, *redis.Client) error
	Cleanup func(context.Context, *sql.DB) error
	Close   func()
}
type Module struct {
	Lifecycle
	Operations map[string]Operation
	Details    map[string]string
	Manifest   in.Extension
	Service    protoreflect.ServiceDescriptor
	Handlers   map[string]Handler
	// AuditTarget returns only a stable, non-sensitive object identifier.
	AuditTarget func(proto.Message) string
}
type Handler func(context.Context, in.View, in.Plan, proto.Message) (proto.Message, error)
type endpoint struct {
	uuidIdentifiers   bool
	policy            Operation
	details           map[string]string
	path, method, rpc string
	input             protoreflect.MessageType
	output            protoreflect.FullName
	handler           Handler
	target            func(proto.Message) string
}

// ValidateRoutes checks the complete declared service without opening any databases.
func (a Assembly) ValidateRoutes() error {
	_, _, err := a.resolve()
	return err
}

func (a Assembly) resolve() ([]in.Extension, []endpoint, error) {
	var ext []in.Extension
	var routes []endpoint
	paths := map[string]bool{}
	for _, m := range a.Modules {
		def := m.Manifest.Definition
		if m.Operations == nil && (m.Start != nil || m.Details != nil) || m.Operations != nil && (len(m.Operations) != len(m.Handlers) || m.AuditTarget == nil) || m.Service == nil || len(m.Handlers) != len(def.RPCs) || m.Service.Methods().Len() != len(m.Handlers) {
			return nil, nil, fmt.Errorf("incomplete HTTP contract for %s", def.Module)
		}
		for i := 0; i < m.Service.Methods().Len(); i++ {
			method := m.Service.Methods().Get(i)
			rpc := "/" + string(m.Service.FullName()) + "/" + string(method.Name())
			annotation, _ := proto.GetExtension(method.Options(), annotations.E_Http).(*annotations.HttpRule)
			input, err := protoregistry.GlobalTypes.FindMessageByName(method.Input().FullName())
			if err != nil || annotation == nil || def.RPCs[rpc] == "" || m.Handlers[rpc] == nil || len(annotation.AdditionalBindings) > 0 {
				return nil, nil, fmt.Errorf("missing handler or policy for %s", rpc)
			}
			path, verb := annotation.GetGet(), "GET"
			if annotation.GetPost() != "" && annotation.Body == "*" {
				path, verb = annotation.GetPost(), "POST"
			}
			if !strings.HasPrefix(path, "/api/"+def.Module+"/") || strings.ContainsAny(path, "{}?#%") || strings.Contains(path, "..") || paths[path] {
				return nil, nil, fmt.Errorf("unsupported route for %s", rpc)
			}
			op := Operation{Method: verb, Path: path, Limit: 16 << 10, Mode: Read}
			if verb == "POST" {
				op.Mode = Write
			}
			if m.Operations != nil {
				op = m.Operations[rpc]
				if op.Detached && op.Mode != Read || op.Method != verb || op.Path != path || op.Limit <= 0 || op.Mode < Read || op.Mode > Task || verb == "GET" && op.Mode != Read {
					return nil, nil, fmt.Errorf("invalid execution policy for %s", rpc)
				}
			}
			paths[path] = true
			routes = append(routes, endpoint{m.Manifest.UUIDIdentifiers, op, m.Details, path, verb, rpc, input, method.Output().FullName(), m.Handlers[rpc], m.AuditTarget})
		}
		ext = append(ext, m.Manifest)
	}
	return ext, routes, nil
}
func (e endpoint) mount(server *kh.Server, s in.Service, origin string, metrics *middleware.Metrics) {
	server.HandleFunc(e.path, func(w http.ResponseWriter, r *http.Request) {
		middleware.SetModuleOperation(r.Context(), e.rpc)
		handle := func() (proto.Message, error) {
			if r.Method != e.method {
				return nil, &in.Error{Reason: "METHOD_NOT_ALLOWED"}
			}
			input := e.input.New().Interface()
			if err := web.DecodeModuleRequestLimit(r, input, e.policy.Limit, e.uuidIdentifiers); err != nil {
				return nil, err
			}
			ctx := r.Context()
			meta := middleware.Meta(ctx)
			if e.policy.Passive {
				meta.Passive = true
			}
			started := time.Now()
			if e.details != nil && r.Method == "POST" && meta.ClientRequestID == "" {
				return nil, &in.Error{Reason: "INVALID_ARGUMENT", Field: "X-Client-Request-Id"}
			}
			var actor in.Subject
			var version int64
			if values := r.Header.Values("Authorization"); len(values) > 0 {
				if len(values) != 1 || meta.SID != "" || !strings.HasPrefix(values[0], "Bearer ") {
					return nil, &in.Error{Reason: "SESSION_INVALID"}
				}
				issuer, credential, ok := strings.Cut(strings.TrimPrefix(values[0], "Bearer "), ":")
				if !ok || credential == "" {
					return nil, &in.Error{Reason: "SESSION_INVALID"}
				}
				var err error
				actor, version, err = s.VerifyApplication(ctx, issuer, credential)
				metrics.Authentication(err == nil, time.Since(started))
				if err != nil {
					return nil, err
				}
			} else {
				p, err := s.AuthenticateSession(ctx, meta, r.Method != "GET")
				metrics.Authentication(err == nil, time.Since(started))
				if err != nil {
					return nil, err
				}
				if r.Method != "GET" && (len(r.Header.Values("Origin")) != 1 || r.Header.Get("Origin") != origin || meta.CSRF == "" || subtle.ConstantTimeCompare([]byte(p.CSRF), []byte(meta.CSRF)) != 1) {
					return nil, &in.Error{Reason: "CSRF_REJECTED"}
				}
				actor, version = in.UserSubject(p.User.ID), p.AuthVersion
				p.SID, p.CSRF = "", ""
				ctx = in.WithBrowserSession(ctx, p)
			}
			target := ""
			if e.target != nil {
				target = e.target(input)
			}
			ctx = in.WithAudit(ctx, meta.RequestID, meta.ClientRequestID, "", target)
			ctx = in.WithModuleResult(ctx, &in.ModuleResult{})
			var reply proto.Message
			var revision string
			invoke := func(v in.View, p in.Plan) error {
				var err error
				reply, err = e.handler(ctx, v, p, input)
				if err == nil && (reply == nil || reply.ProtoReflect().Descriptor().FullName() != e.output) {
					return errors.New("invalid module response")
				}
				return err
			}
			var err error
			if e.policy.Detached || e.policy.Mode == Segmented || e.policy.Mode == Task {
				if meta.SID == "" {
					return nil, &in.Error{Reason: "FORBIDDEN"}
				}
				if recorder, ok := s.(in.TaskRecorder); ok {
					ctx = in.WithFailureSink(ctx, func(c context.Context, r in.ModuleResult) { recorder.RecordTask(c, actor, e.rpc, r) })
				}
				sid := meta.SID
				passive := func(c context.Context, write bool, fn func(in.View, in.Plan) error) error {
					if write && e.policy.Detached && e.method != "GET" {
						return &in.Error{Reason: "FORBIDDEN"}
					}
					// Revalidate the original session before every item and delivery checkpoint.
					p, err := s.AuthenticateSession(c, in.Meta{SID: sid, Passive: true, RequestID: in.AuditFrom(c).RequestID}, false)
					if err != nil {
						return err
					}
					if p.User.ID != actor.ID || p.AuthVersion != version {
						return &in.Error{Reason: "SESSION_INVALID"}
					}
					p.SID, p.CSRF = "", ""
					*in.Result(c) = in.ModuleResult{}
					if write && e.method == "GET" {
						// Delivery can record an audit, but a GET handler must never
						// receive a writable business view.
						audit := fn
						fn = func(_ in.View, plan in.Plan) error { return audit(nil, plan) }
					}
					return s.Execute(in.WithBrowserSession(c, p), actor, version, e.rpc, write, fn)
				}
				ctx = in.WithModuleRunner(ctx, fmt.Sprintf("%x", sha256.Sum256([]byte(sid))), passive)
				// Check the route before the handler sees even an invalid batch or job ID.
				err = s.Execute(ctx, actor, version, e.rpc, false, func(_ in.View, p in.Plan) error { revision = p.SessionRevision; return nil })
				if err == nil {
					err = invoke(nil, in.Plan{Subject: actor})
				}
			} else {
				if meta.SID != "" {
					ctx = in.WithModuleRunner(ctx, fmt.Sprintf("%x", sha256.Sum256([]byte(meta.SID))), nil)
				}
				err = s.Execute(ctx, actor, version, e.rpc, e.policy.Mode == Write, func(v in.View, p in.Plan) error {
					revision = p.SessionRevision
					if revision == "" {
						revision = p.AccessRevision
					}
					return invoke(v, p)
				})
			}
			if err == nil && revision != "" {
				w.Header().Set("X-Access-Revision", revision)
			}
			var issue *in.Error
			if errors.As(err, &issue) && (issue.DetailCode != "" || issue.Reason == "STATE_CONFLICT") && (issue.Reason != "STATE_CONFLICT" || e.details[issue.DetailCode] == "") {
				return nil, &in.Error{Reason: "INTERNAL"}
			}
			return reply, err
		}
		output, err := handle()
		web.WriteModuleResponse(w, r, output, err)
	})
}
