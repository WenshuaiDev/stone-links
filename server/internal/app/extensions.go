package app

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	kh "github.com/go-kratos/kratos/v3/transport/http"
	"google.golang.org/genproto/googleapis/api/annotations"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"

	"stone-links/server/internal/middleware"
	web "stone-links/server/internal/modules/identity/adapter/inbound/http"
	in "stone-links/server/internal/modules/identity/port/inbound"
)

// Assembly is supplied by the chosen executable. No discovery or file loading
// occurs here. An empty assembly is the complete general-purpose service.
type Assembly struct {
	Modules   []Module
	Providers []in.PrincipalProvider
}
type Module struct {
	Manifest in.Extension
	Service  protoreflect.ServiceDescriptor
	Handlers map[string]Handler
	// AuditTarget returns only a stable, non-sensitive object identifier.
	AuditTarget func(proto.Message) string
}
type Handler func(context.Context, in.View, in.Plan, proto.Message) (proto.Message, error)
type endpoint struct {
	path, method, rpc string
	input             protoreflect.MessageType
	output            protoreflect.FullName
	handler           Handler
	target            func(proto.Message) string
}

func (a Assembly) resolve() ([]in.Extension, []endpoint, error) {
	var ext []in.Extension
	var routes []endpoint
	paths := map[string]bool{}
	for _, m := range a.Modules {
		def := m.Manifest.Definition
		if m.Service == nil || len(m.Handlers) != len(def.RPCs) || m.Service.Methods().Len() != len(m.Handlers) {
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
			paths[path] = true
			routes = append(routes, endpoint{path, verb, rpc, input, method.Output().FullName(), m.Handlers[rpc], m.AuditTarget})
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
			if err := web.DecodeModuleRequest(r, input); err != nil {
				return nil, err
			}
			ctx := r.Context()
			meta := middleware.Meta(ctx)
			started := time.Now()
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
				ctx = in.WithBrowserSession(ctx, p)
			}
			target := ""
			if e.target != nil {
				target = e.target(input)
			}
			ctx = in.WithAudit(ctx, meta.RequestID, meta.ClientRequestID, "", target)
			var reply proto.Message
			var revision string
			err := s.Execute(ctx, actor, version, e.rpc, e.method != "GET", func(view in.View, plan in.Plan) error {
				var err error
				revision = plan.AccessRevision
				reply, err = e.handler(ctx, view, plan, input)
				if err == nil && (reply == nil || reply.ProtoReflect().Descriptor().FullName() != e.output) {
					return errors.New("invalid module response")
				}
				return err
			})
			if err == nil && revision != "" {
				w.Header().Set("X-Access-Revision", revision)
			}
			return reply, err
		}
		output, err := handle()
		web.WriteModuleResponse(w, r, output, err)
	})
}
