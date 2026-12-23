package http

import (
	"strings"
	"testing"

	"google.golang.org/protobuf/encoding/protojson"
	api "stone-links/server/gen/identity/v1"
)

func TestCT02ExhaustivePolicies(t *testing.T) {
	routes := routesFor(registry)
	if len(routes) == 0 || len(routes) != len(registry) {
		t.Fatal("unregistered RPC")
	}
	for _, r := range routes {
		if !strings.HasPrefix(r.prefix, "/api/v1/") {
			t.Fatalf("unexpected identity API path %q", r.prefix)
		}
	}
	mustRefuse := func(change func()) {
		t.Helper()
		defer func() {
			if recover() == nil {
				t.Error("invalid routing policy accepted")
			}
		}()
		change()
	}
	for op, p := range registry {
		if !strings.HasPrefix(op, "/identity.v1.") {
			t.Fatalf("unexpected RPC namespace %q", op)
		}
		for _, field := range []string{"missing", "public", "method", "otherPackage", "target"} {
			altered := policies()
			v := p
			switch field {
			case "missing":
				delete(altered, op)
			case "public":
				v.Public = !p.Public
				altered[op] = v
			case "method":
				v.Verb = "TRACE"
				altered[op] = v
			case "otherPackage":
				delete(altered, op)
				altered["/untrusted.Other/"+p.Action] = v
			case "target":
				v.Target = "other"
				altered[op] = v
			}
			mustRefuse(func() { routesFor(altered) })
		}
	}
	t.Logf("CT02 %d RPCs, 5 invalid registries each", len(routes))
}
func TestCT05CT06NestedInput(t *testing.T) {
	const sample = `{"operation":"CHANGE_OPERATION_REPLACE_GRANT","replaceGrant":{"id":"00000000-0000-0000-0000-000000000001","change":{"expectedVersion":"9007199254740993","reason":"验证","draft":{"roleId":"00000000-0000-0000-0000-000000000002","expectedRoleVersion":"1","scopes":[{"rolePermissionId":"00000000-0000-4000-8000-000000000003","groups":[{"conditions":[{"scopeCode":"identity.user.all","scopeVersion":1,"parameters":{"none":{}}}]}]}],"validFrom":"2026-12-21T00:00:00.123456Z"}}}}`
	var req api.PreviewChangeRequest
	validate := func(s string) error { return validateObject([]byte(s), req.ProtoReflect().Descriptor()) }
	if err := validate(sample); err != nil {
		t.Fatal(err)
	}
	if err := protojson.Unmarshal([]byte(sample), &req); err != nil {
		t.Fatal(err)
	}
	got, err := command(&req)
	if err != nil || got.Operation != "ReplaceGrant" || got.ID == "" || got.ExpectedVersion != 9007199254740993 || got.Draft.ValidFrom.Nanosecond() != 123456000 {
		t.Fatalf("precision/operation mismatch %v", err)
	}
	req.Operation = api.ChangeOperation_CHANGE_OPERATION_ENABLE_ROLE
	if _, err := command(&req); err == nil {
		t.Fatal("operation mismatch")
	}
	for _, pair := range [][2]string{
		{`"none":{}`, `"none":{},"boolean":false`}, {`"none":{}`, `"none":{},"none":{}`}, {`"none":{}`, `"none":null`}, {`"none":{}`, ""}, {`"none":{}`, `"none":{"extra":1}`},
		{"scopeVersion", "scope_version"}, {`"scopeVersion":1`, `"scopeVersion":"1"`}, {`"scopeVersion":1`, `"scopeVersion":1.0`},
		{`"9007199254740993"`, "9007199254740993"}, {"9007199254740993", "01"}, {"9007199254740993", "9223372036854775808"},
		{"scopes", "bindings"}, {"rolePermissionId", "permissionCode"}, {"rolePermissionId", "permissions"}, {`"draft":`, `"validity":{},"draft":`}, {"123456Z", "1234567Z"}, {"123456Z", "123456+00:00"}, {"123456Z", "123456z"}, {"123456Z", "123456Z\xff"},
		{`"reason"`, `"reason":"x","reason"`}, {`"groups":[`, `"groups":[null,`},
	} {
		bad := strings.Replace(sample, pair[0], pair[1], 1)
		if bad == sample || validate(bad) == nil {
			t.Errorf("accepted mutation: %q", pair)
		}
	}
	if validate(sample+"{}") == nil {
		t.Fatal("trailing JSON")
	}
}
