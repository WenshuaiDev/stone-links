package cli

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
	"stone-links/server/internal/modules/identity/port/inbound"
)

type transferService struct {
	inbound.Service
	calls, failures   int
	requestID, secret string
	handover          inbound.Handover
}

func (s *transferService) TransferAdmin(_ context.Context, m inbound.Meta, q inbound.Handover, password string) error {
	s.calls++
	s.requestID, s.secret, s.handover = m.RequestID, password, q
	return nil
}

func (s *transferService) RecordFailure(_ context.Context, m inbound.Meta, action, target, reason string) {
	if m.RequestID != "" && action == inbound.TransferAdmin && reason != "" {
		s.failures++
	}
}

func TestTransferAdminInput(t *testing.T) {
	from, to, reason, secret := uuid.NewString(), uuid.NewString(), uuid.NewString(), " "+uuid.NewString()+" "
	input := strings.Join([]string{"verify", from, to, to, reason, secret}, "\r\n") + "\r\n"
	for _, test := range []struct {
		name, input string
		readyCalls  int32
		failures    int
	}{
		{"success", input, 2, 0},
		{"unready", input, 0, 0},
		{"second-check", input, 1, 1},
		{"environment", strings.Replace(input, "verify", "production", 1), 2, 1},
		{"different-confirmation", strings.Replace(input, to, uuid.NewString(), 1), 2, 1},
		{"same-account", strings.ReplaceAll(input, to, from), 2, 1},
		{"missing-reason", strings.Replace(input, reason, " ", 1), 2, 1},
		{"missing-current-password", strings.Replace(input, secret, "", 1), 2, 1},
		{"multiple-lines", input + secret + "\n", 2, 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			var probes atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.String() != "/" || r.ContentLength != 0 || probes.Add(1) > test.readyCalls {
					w.WriteHeader(http.StatusServiceUnavailable)
				}
				io.WriteString(w, "ready\n")
			}))
			defer server.Close()
			s := &transferService{}
			var output strings.Builder
			r := inputLine(t, test.input)
			err := transfer(t.Context(), s, "verify", server.URL, console{r, &output, &output})
			for _, value := range []string{strings.TrimSpace(secret), reason} {
				if strings.Contains(output.String(), value) || err != nil && strings.Contains(err.Error(), value) {
					t.Fatal("credential or reason echoed")
				}
			}
			if s.failures != test.failures {
				t.Fatal("failure audit missing")
			}
			if test.name != "success" {
				if err == nil || s.calls != 0 || output.Len() != 0 {
					t.Fatal("invalid handover accepted")
				}
				if test.readyCalls == 0 {
					remaining, readErr := io.ReadAll(r)
					if readErr != nil || string(remaining) != test.input {
						t.Fatal("unready server consumed credentials")
					}
				}
				return
			}
			want := inbound.Handover{Environment: "verify", FromID: from, ToID: to, ConfirmID: to, Reason: reason}
			if err != nil || s.calls != 1 || s.handover != want || s.secret != secret || probes.Load() != 2 ||
				s.requestID == "" || !strings.Contains(output.String(), "account_id="+to+" request_id="+s.requestID) {
				t.Fatal("unexpected input or result")
			}
		})
	}
	if err := Run(t.Context(), nil, "transfer-admin"); err == nil {
		t.Fatal("server command enabled handover")
	}
}

func TestHandoverErrorRedaction(t *testing.T) {
	for _, e := range []error{errors.New("do-not-echo"), &inbound.Error{Reason: "do-not-echo"}} {
		err := handoverError(e, "id")
		if strings.Contains(err.Error(), "do-not-echo") || !strings.Contains(err.Error(), "request_id=id") {
			t.Fatal("error disclosure")
		}
	}
}
