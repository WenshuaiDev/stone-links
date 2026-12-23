package cli

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
	"stone-links/server/internal/modules/identity/port/inbound"
)

type adminService struct {
	inbound.Service
	users, maintainers int64
	failures, calls    int
	requestID, secret  string
}

func (s *adminService) Status(context.Context) (int64, int64, error) {
	return s.users, s.maintainers, nil
}
func (s *adminService) RecordFailure(_ context.Context, m inbound.Meta, action, target, reason string) {
	if m.RequestID != "" && action == inbound.BootstrapAdmin && target == "" && reason == "INVALID_USER_STATE" {
		s.failures++
	}
}
func (s *adminService) BootstrapAdmin(_ context.Context, m inbound.Meta, username, name, password string) (inbound.User, error) {
	s.calls++
	s.requestID = m.RequestID
	s.secret = password
	return inbound.User{ID: "created", Username: username, DisplayName: name}, nil
}

func inputLine(t *testing.T, value string) *os.File {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	if _, err := w.WriteString(value); err != nil {
		t.Fatal(err)
	}
	w.Close()
	return r
}

func TestAdminPreflightDoesNotReadPassword(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			io.WriteString(w, "ready\n")
			return
		}
		http.Redirect(w, r, "/elsewhere", http.StatusFound)
	}))
	defer server.Close()
	for _, test := range []struct {
		users, maintainers int64
		failures           int
		message            string
	}{
		{0, 0, 0, notReady},
		{1, 1, 1, initialized},
		{1, 0, 1, "没有可用维护账号"},
	} {
		s := &adminService{users: test.users, maintainers: test.maintainers}
		input := inputLine(t, "untouched")
		err := (CreateAdmin{}).run(t.Context(), s, "verify", server.URL, console{input, io.Discard, io.Discard})
		remaining, readErr := io.ReadAll(input)
		if err == nil || !strings.Contains(err.Error(), test.message) || readErr != nil || string(remaining) != "untouched" ||
			s.calls != 0 || s.failures != test.failures {
			t.Fatalf("unexpected preflight result: %v", err)
		}
	}
	if err := Run(t.Context(), nil, "bootstrap-admin"); err == nil {
		t.Fatal("legacy command bypassed the new CLI")
	}
}

func TestCreateAdminViaStdin(t *testing.T) {
	secret := " " + uuid.NewString() + " "
	for _, test := range []struct {
		label, input string
		readyCalls   int32
	}{
		{"success", secret + "\r\n", 2},
		{"not-ready-after-input", secret, 1},
		{"multiple-lines", secret + "\n" + secret, 2},
		{"empty", "", 2},
	} {
		t.Run(test.label, func(t *testing.T) {
			var probes atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if probes.Add(1) > test.readyCalls {
					w.WriteHeader(http.StatusServiceUnavailable)
				}
				io.WriteString(w, "ready\n")
			}))
			defer server.Close()
			s := &adminService{}
			var output strings.Builder
			a := CreateAdmin{Username: "ops.first", DisplayName: "值班管理员"}
			err := a.run(t.Context(), s, "verify", server.URL, console{inputLine(t, test.input), &output, &output})
			if strings.Contains(output.String(), strings.TrimSpace(secret)) || err != nil && strings.Contains(err.Error(), strings.TrimSpace(secret)) {
				t.Fatal("input echoed")
			}
			if test.label != "success" {
				if err == nil || s.calls != 0 || output.Len() != 0 {
					t.Fatal("creation was not blocked")
				}
				return
			}
			if err != nil || s.calls != 1 || probes.Load() != 2 || s.secret != secret || s.requestID == "" ||
				!strings.Contains(output.String(), "ops.first（值班管理员）") || !strings.Contains(output.String(), "account_id=created request_id="+s.requestID) {
				t.Fatal("missing protected input, second readiness check or result identifier")
			}
		})
	}
}

func TestCreateErrorDoesNotEchoUnknownCause(t *testing.T) {
	err := createError(errors.New("do-not-echo"), "id")
	if strings.Contains(err.Error(), "do-not-echo") || !strings.Contains(err.Error(), "request_id=id") {
		t.Fatal("unexpected error disclosure")
	}
}
