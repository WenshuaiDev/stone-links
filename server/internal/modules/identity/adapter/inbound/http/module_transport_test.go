package http

import (
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	api "stone-links/server/gen/identity/v1"
	in "stone-links/server/internal/modules/identity/port/inbound"
)

// Reuse the base descriptors so these input checks also run without any
// optional API package. An opaque identifier stays legal unless opted in.
func TestModuleTransportLimitsAndIdentifiers(t *testing.T) {
	const query = "/?category=AUDIT_CATEGORY_SECURITY&subjectId=opaque"
	for _, requireUUID := range []bool{false, true} {
		err := DecodeModuleRequestLimit(httptest.NewRequest("GET", query, nil), &api.ListAuthorizationAuditsRequest{}, 2048, requireUUID)
		if (err != nil) != requireUUID {
			t.Fatalf("identifier policy %v got %v", requireUUID, err)
		}
	}
	const raw = `{"rolePermissionId":"opaque","groups":[]}`
	for _, test := range []struct {
		limit  int64
		strict bool
		reason string
	}{
		{int64(len(raw)), false, ""}, {int64(len(raw)) - 1, false, "PAYLOAD_TOO_LARGE"}, {2048, true, "INVALID_ARGUMENT"}, {0, false, "INTERNAL"},
	} {
		r := httptest.NewRequest("POST", "/", strings.NewReader(raw))
		err := DecodeModuleRequestLimit(r, &api.GrantScope{}, test.limit, test.strict)
		if test.reason == "" && err == nil {
			continue
		}
		var b *in.Error
		if !errors.As(err, &b) || b.Reason != test.reason {
			t.Fatalf("expected %q got %v", test.reason, err)
		}
	}
	m := &api.AccessAction{Sources: []*api.AccessSource{{GroupIds: []string{"00000000-0000-4000-8000-000000000001", "not-an-id"}}}}
	var business *in.Error
	if e := moduleIdentifiers(m.ProtoReflect(), ""); !errors.As(e, &business) || business.Field != "sources[0].groupIds[1]" {
		t.Fatalf("nested identifiers %v", e)
	}
}
