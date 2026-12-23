// Package middleware owns request tracing and authentication dispatch.
// Its only business dependency is the injected identity port.
package middleware

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"time"

	km "github.com/go-kratos/kratos/v3/middleware"
	"github.com/go-kratos/kratos/v3/transport"
	"github.com/google/uuid"
	"stone-links/server/internal/modules/identity/port/inbound"
)

type key struct{}
type trace struct {
	moduleLimit    int64
	cookie         string
	meta           inbound.Meta
	action, reason string
	request        *http.Request
	entered        bool
}

func Action(ctx context.Context) string     { return ctx.Value(key{}).(*trace).action }
func Meta(ctx context.Context) inbound.Meta { return ctx.Value(key{}).(*trace).meta }

type Authenticator interface {
	Authenticate(context.Context, inbound.Meta, string, string) (inbound.Principal, error)
	RecordFailure(context.Context, inbound.Meta, string, string, string)
}

// RPCPolicy is keyed by the complete operation from the HTTP descriptor.
// The signed-in principal is resolved only after verifying that the route,
// RPC and method agree. Public is an allow-list, never a method-name test.
type RPCPolicy struct {
	Action, Verb, Target string
	Public               bool
	Limit                int64
}
type Guard struct {
	ModuleLimits   map[string]int64
	Policies       map[string]RPCPolicy
	Identity       Authenticator
	Route          func(*http.Request) (string, string)
	Origin, Cookie string
	Proxy          *net.IPNet
	Budget         time.Duration
	Log            *slog.Logger
	Metrics        *Metrics
}
type ResponseError func(http.ResponseWriter, *http.Request, error)
type response struct {
	http.ResponseWriter
	status int
}

func (w *response) WriteHeader(code int) {
	if w.status != 0 {
		return
	}
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}
func (w *response) Write(data []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(200)
	}
	return w.ResponseWriter.Write(data)
}
func (w *response) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (g Guard) source(r *http.Request) string {
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	ip := net.ParseIP(host)
	if g.Proxy != nil && g.Proxy.Contains(ip) {
		if client := net.ParseIP(r.Header.Get("X-Real-IP")); client != nil {
			return client.String()
		}
	}
	return ip.String()
}
func (g Guard) Filter(validate func(*http.Request) error, encode ResponseError) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(out http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/healthz" || r.URL.Path == "/readyz" || r.URL.Path == "/metrics" {
				next.ServeHTTP(out, r)
				return
			}
			start := time.Now()
			w := &response{ResponseWriter: out}
			ctx, cancel := context.WithTimeout(r.Context(), g.Budget)
			defer cancel()
			action, target := g.Route(r)
			t := &trace{moduleLimit: g.ModuleLimits[r.URL.Path], cookie: g.Cookie, request: r, action: action, meta: inbound.Meta{Passive: r.Header.Get("X-Session-Refresh") == "passive", RequestID: uuid.NewString(), IP: g.source(r)}}
			r = r.WithContext(context.WithValue(ctx, key{}, t))
			w.Header().Set("X-Request-Id", t.meta.RequestID)
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			defer func() {
				if recover() != nil {
					t.reason = "INTERNAL"
					if w.status == 0 {
						encode(w, r, &inbound.Error{Reason: t.reason})
					}
				}
				if !t.entered && r.Method != "GET" && action != "unmatched" && action != "wrong-method" && t.reason != "" {
					g.Identity.RecordFailure(ctx, t.meta, action, target, t.reason)
				}
				elapsed := time.Since(start)
				g.Log.Info("http", "request_id", t.meta.RequestID, "client_request_id", t.meta.ClientRequestID,
					"action", t.action, "status", w.status, "reason", t.reason, "duration_ms", elapsed.Milliseconds())
				g.Metrics.request(t.action, w.status, elapsed, t.reason)
			}()
			if ids := r.Header.Values("X-Client-Request-Id"); len(ids) > 0 {
				id, err := uuid.Parse(ids[0])
				if err != nil || len(ids) != 1 || id == uuid.Nil || id.String() != ids[0] {
					encode(w, r, &inbound.Error{Reason: "INVALID_ARGUMENT"})
					return
				}
				t.meta.ClientRequestID = ids[0]
			}
			if action == "wrong-method" && r.Method != "OPTIONS" {
				encode(w, r, &inbound.Error{Reason: "METHOD_NOT_ALLOWED"})
				return
			}
			if err := validate(r); err != nil {
				encode(w, r, err)
				return
			}
			if cookies := r.CookiesNamed(g.Cookie); len(cookies) > 1 {
				encode(w, r, &inbound.Error{Reason: "INVALID_ARGUMENT"})
				return
			} else if len(cookies) == 1 {
				t.meta.SID = cookies[0].Value
			}
			if len(r.Header.Values("X-CSRF-Token")) == 1 {
				t.meta.CSRF = r.Header.Get("X-CSRF-Token")
			}
			next.ServeHTTP(w, r)
		})
	}
}

func (g Guard) Authorize(next km.Handler) km.Handler {
	return func(ctx context.Context, req any) (any, error) {
		t := ctx.Value(key{}).(*trace)
		t.entered = true
		tr, ok := transport.FromServerContext(ctx)
		if !ok {
			return nil, &inbound.Error{Reason: "FORBIDDEN"}
		}
		op := tr.Operation()
		policy, ok := g.Policies[op]
		if !ok || policy.Action != t.action || policy.Verb != t.request.Method {
			return nil, &inbound.Error{Reason: "FORBIDDEN"}
		}
		target := ""
		if v, ok := req.(interface{ GetId() string }); ok {
			target = v.GetId()
		}
		r := t.request
		public := policy.Public
		if r.Method != "GET" && (len(r.Header.Values("Origin")) != 1 || r.Header.Get("Origin") != g.Origin ||
			public && (len(r.Header.Values("X-Stone-Client")) != 1 || r.Header.Get("X-Stone-Client") != "web")) {
			t.reason = "CSRF_REJECTED"
			g.Identity.RecordFailure(ctx, t.meta, t.action, target, t.reason)
			return nil, &inbound.Error{Reason: t.reason}
		}
		if !public {
			start := time.Now()
			p, err := g.Identity.Authenticate(ctx, t.meta, t.action, target)
			g.Metrics.Authentication(err == nil, time.Since(start))
			if err != nil {
				return nil, err
			}
			t.meta.Principal = p
			if p.AccessRevision != "" {
				tr.ReplyHeader().Set("X-Access-Revision", p.AccessRevision)
			}
		}
		return next(ctx, req)
	}
}

func SetReason(ctx context.Context, err error) {
	var e *inbound.Error
	if t, ok := ctx.Value(key{}).(*trace); ok && errors.As(err, &e) {
		t.reason = e.Reason
	}
}

// SetModuleOperation labels only a fully registered RPC. Never copy the raw URL.
func SetModuleOperation(ctx context.Context, rpc string) {
	if t, ok := ctx.Value(key{}).(*trace); ok {
		t.action = rpc
		t.entered = true
	}
}

func SessionCookie(ctx context.Context) string {
	if t, ok := ctx.Value(key{}).(*trace); ok {
		return t.cookie
	}
	return ""
}

// ModuleLimit is set only for an explicitly mounted endpoint.
func ModuleLimit(r *http.Request) int64 {
	t, _ := r.Context().Value(key{}).(*trace)
	if t == nil {
		return 0
	}
	return t.moduleLimit
}
