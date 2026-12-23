package api_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/encoding/protojson"
	common "stone-links/server/gen/common/v1"
	"stone-links/server/internal/middleware"
	api "stone-links/server/internal/modules/identity/adapter/inbound/http"
	"stone-links/server/internal/modules/identity/port/inbound"
)

type stub struct {
	inbound.Service
	calls int
}

func (s *stub) Authenticate(ctx context.Context, m inbound.Meta, action, id string) (inbound.Principal, error) {
	s.calls++
	if action == inbound.GetMe {
		panic("private failure")
	}
	if action == inbound.GetUser {
		return inbound.Principal{}, errors.New("sql failure details")
	}
	return inbound.Principal{}, &inbound.Error{Reason: "SESSION_INVALID"}
}
func (s *stub) RecordFailure(context.Context, inbound.Meta, string, string, string) {}
func (s *stub) Login(_ context.Context, m inbound.Meta, name, password string) (inbound.Session, error) {
	s.calls++
	if name == "limit" {
		return inbound.Session{}, &inbound.Error{Reason: "RATE_LIMITED", RetryAfter: 13}
	}
	return inbound.Session{}, &inbound.Error{Reason: "INVALID_CREDENTIALS"}
}

const media = "application/protojson"

func TestC02C03C04C09HTTP(t *testing.T) {
	st := &stub{}
	var logs bytes.Buffer
	h := api.Server(st, middleware.Guard{Budget: time.Second, Origin: "https://web", Metrics: &middleware.Metrics{}, Log: slog.New(slog.NewJSONHandler(&logs, nil))}, false)
	const valid = `{"username":"limit","password":"private_marker"}`
	const login = "/api/v1/auth/login"
	const target = "/api/v1/users/00000000-0000-0000-0000-000000000001"
	probe := func(method, path, body, accept, content string, status int, reason string) {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("X-Request-Id", "client-supplied")
		r.Header.Set("Origin", "https://web")
		r.Header.Set("X-Stone-Client", "web")
		if accept != "" {
			r.Header.Set("Accept", accept)
		}
		if content != "" {
			r.Header.Set("Content-Type", content)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		e := &common.ApiError{}
		if err := protojson.Unmarshal(w.Body.Bytes(), e); err != nil {
			t.Fatalf("decode status=%d err=%T", w.Code, err)
		}
		if w.Code != status || int(e.Code) != status || e.Reason.String() != "ERROR_REASON_"+reason ||
			e.RequestId != w.Header().Get("X-Request-Id") || e.RequestId == "" || e.RequestId == "client-supplied" {
			t.Fatalf("%s %s got %d %s want %d %s", method, path, w.Code, e.Reason, status, reason)
		}
		if status == 429 && w.Header().Get("Retry-After") != "13" {
			t.Fatal("invalid retry")
		}
		for _, mark := range []string{"private_marker", "private failure", "sql failure details", "client-supplied"} {
			if strings.Contains(w.Body.String()+logs.String(), mark) {
				t.Fatal("secret in output")
			}
		}
	}
	for _, a := range []string{"", "application/json", "*/*", media + ";q=0"} {
		probe("POST", login, valid, a, media, 406, "NOT_ACCEPTABLE")
	}
	for _, c := range []string{"", "application/json", media + "; charset=ascii"} {
		probe("POST", login, valid, media, c, 415, "UNSUPPORTED_MEDIA_TYPE")
	}
	for _, body := range []string{"", "[]", "{", "null", valid + valid, valid + "\xff",
		`{"username":"a","username":"b","password":"x"}`, `{"username":null,"password":"abc"}`,
		`{"username":"x","password":"\ud800"}`, `{"username":"x","password":"abc","admin":true}`} {
		probe("POST", login, body, media, media, 400, "INVALID_ARGUMENT")
	}
	padded := valid + strings.Repeat(" ", 16384-len(valid))
	probe("POST", login, padded+" ", media, media, 413, "PAYLOAD_TOO_LARGE")
	probe("POST", "/api/v1/auth/logout", "", media, media, 400, "INVALID_ARGUMENT")
	probe("GET", "/api/v1/auth/me", "{}", media, "", 400, "INVALID_ARGUMENT")
	probe("GET", "/api/v1/nothing", "", media, "", 404, "ROUTE_NOT_FOUND")
	probe("DELETE", target, "{}", media, media, 405, "METHOD_NOT_ALLOWED")
	for _, path := range []string{"/api/v1/users/no", "/api/v1/users/" + strings.Repeat("0", 32), target + "%2F", target + "%252F"} {
		probe("GET", path, "", media, "", 400, "INVALID_ARGUMENT")
	}
	if st.calls != 0 {
		t.Fatal("invalid input reached core")
	}
	probe("POST", login, padded, media, media+"; charset=UTF-8", 429, "RATE_LIMITED")
	probe("GET", "/api/v1/auth/me", "", media, "", 500, "INTERNAL")
	probe("GET", target, "", media, "", 500, "INTERNAL")
	if st.calls != 3 {
		t.Fatal("expected registered handlers")
	}
}
func TestNoAnonymousProxySpoof(t *testing.T) {
	// A malformed operation identifier must never be reflected in logs.
	h := api.Server(&stub{}, middleware.Guard{Budget: time.Second, Metrics: &middleware.Metrics{}, Log: slog.New(slog.NewJSONHandler(io.Discard, nil))}, false)
	r := httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	r.Header.Set("X-Client-Request-Id", "injected")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 400 || strings.Contains(w.Body.String(), "injected") {
		t.Fatal("unsafe id")
	}
}
func TestCT04V1BudgetsAndUnknownRoutes(t *testing.T) {
	h := api.Server(&stub{}, middleware.Guard{Budget: time.Second, Origin: "https://web", Metrics: &middleware.Metrics{}, Log: slog.New(slog.NewJSONHandler(io.Discard, nil))}, false)
	for _, test := range []struct {
		path, body string
		limit      int
	}{
		{"/api/v1/roles", `{"name":"read"}`, 16384},
		{"/api/v1/authorization/preview", `{"operation":"CHANGE_OPERATION_ENABLE_USER","enableUser":{"id":"00000000-0000-0000-0000-000000000001","change":{"expectedVersion":"1"}}}`, 262144},
	} {
		for _, delta := range []int{0, 1} {
			for _, chunked := range []bool{true, false} {
				r := httptest.NewRequest("POST", test.path, strings.NewReader(test.body+strings.Repeat(" ", test.limit+delta-len(test.body))))
				if chunked {
					r.ContentLength = -1
				}
				r.Header.Set("Accept", media)
				r.Header.Set("Origin", "https://web")
				r.Header.Set("Content-Type", media)
				w := httptest.NewRecorder()
				h.ServeHTTP(w, r)
				want := 401
				if delta == 1 {
					want = 413
				}
				if w.Code != want {
					t.Errorf("limit %d +%d chunked=%v got %d", test.limit, delta, chunked, w.Code)
				}
			}
		}
	}
	for _, path := range []string{"/api/v1/users/00000000-0000-0000-0000-000000000001/role", "/api/v2/users/00000000-0000-0000-0000-000000000001/platform-admin"} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("PUT", path, strings.NewReader("{}"))
		r.Header.Set("Accept", media)
		r.Header.Set("Content-Type", media)
		h.ServeHTTP(w, r)
		if w.Code != 404 {
			t.Errorf("obsolete write at %s returned %d", path, w.Code)
		}
	}
}
