// Package support bridges the fixture adapters to the public authorization
// port. Only column expressions chosen by each module appear in SQL.
package support

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	"stone-links/server/internal/access"
	in "stone-links/server/internal/modules/identity/port/inbound"
)

type Endpoint func(context.Context, in.View, in.Plan, proto.Message) (proto.Message, error)
type Module struct {
	Definition in.Extension
	Service    protoreflect.ServiceDescriptor
	Methods    map[string]Endpoint
	AuditField protoreflect.Name
}
type Args []any

func (a *Args) Bind(value any) string {
	*a = append(*a, value)
	return fmt.Sprintf("$%d", len(*a))
}
func join(op string) func([]string) string {
	return func(clauses []string) string { return "(" + strings.Join(clauses, op) + ")" }
}
func Where(plan in.Plan, leaf func(in.Condition) (string, error)) (string, error) {
	return in.Filter(plan, leaf, join(" AND "), join(" OR "))
}
func Tx(v in.View) *sql.Tx { return v.Native().(*sql.Tx) }
func Stale() error         { return &in.Error{Reason: "SCOPE_STALE"} }
func Missing() error       { return &in.Error{Reason: "TARGET_NOT_FOUND"} }
func Invalid() error       { return &in.Error{Reason: "INVALID_ARGUMENT"} }
func Dependency() error    { return &in.Error{Reason: "DEPENDENCY_UNAVAILABLE"} }
func Changed(r sql.Result, err error) error {
	if err != nil {
		return Dependency()
	}
	n, e := r.RowsAffected()
	if e != nil {
		return Dependency()
	}
	if n != 1 {
		return Missing()
	}
	return nil
}
func Scope(module, domain, name, typ string) access.ScopeDefinition {
	s := access.ScopeDefinition{Code: domain + "." + name, Domain: domain, Name: name, Description: name, Module: module, Version: 1, ParameterType: "PARAMETER_TYPE_" + typ, EditorKey: "identity." + strings.ToLower(typ), Dynamic: true, Capabilities: []string{"MATCH", "FILTER", "PREVIEW", "REVISION"}}
	if strings.HasSuffix(typ, "_LIST") {
		s.Constraints = access.Constraints{MinimumCount: 1, MaximumCount: 100, Searchable: true}
	}
	return s
}
func Permission(module, domain, name string) access.Permission {
	p := access.Permission{FullScope: []string{domain + ".all"}, Code: domain + "." + name, Name: name, Module: module, Description: name, ScopeRequired: true, ScopeDomain: domain, SubjectKinds: []string{in.UserKind}, Version: 1, InspectionMode: "INSPECTION_MODE_TARGET", RiskLevel: "RISK_LEVEL_NORMAL", Status: "PERMISSION_STATUS_ACTIVE"}
	if name == "read" {
		p.SubjectKinds = append(p.SubjectKinds, in.ApplicationKind)
	}
	return p
}

// Reject arbitrary text as an audit reference. Target existence and
// permissions are checked separately inside the transaction.
func (m Module) AuditTarget(input proto.Message) string {
	value := input.ProtoReflect()
	field := value.Descriptor().Fields().ByName(m.AuditField)
	if field == nil || field.Kind() != protoreflect.StringKind {
		return ""
	}
	id := value.Get(field).String()
	if len(id) > 64 || strings.Trim(id, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_") != "" {
		return ""
	}
	return id
}
