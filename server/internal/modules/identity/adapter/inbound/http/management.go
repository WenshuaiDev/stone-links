package http

import (
	"context"
	"encoding/json"
	"strings"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	api "stone-links/server/gen/identity/v1"
	"stone-links/server/internal/middleware"
	in "stone-links/server/internal/modules/identity/port/inbound"
)

// Translate the transport envelope only. The application DTOs carry no
// protobuf dependencies and each operation has a fixed server-side name.
func command(req proto.Message) (in.Request, error) {
	var input in.Request
	var operation string
	if preview, ok := req.(*api.PreviewChangeRequest); ok {
		p := preview.ProtoReflect()
		field := p.WhichOneof(p.Descriptor().Oneofs().ByName("input"))
		if field == nil || preview.Operation.String() != "CHANGE_OPERATION_"+strings.ToUpper(string(field.Name())) {
			return input, invalid("operation")
		}
		operation = strings.TrimPrefix(string(field.Message().Name()), "Preview")
		req = p.Get(field).Message().Interface()
	}
	m := req.ProtoReflect()
	change := m.Descriptor().Fields().ByName("change")
	if change != nil {
		if !m.Has(change) {
			return input, invalid("change")
		}
		req = m.Get(change).Message().Interface()
	}
	data, err := wire.Marshal(req)
	if err != nil {
		return input, invalid("")
	}
	decoder := json.NewDecoder(strings.NewReader(string(data)))
	decoder.DisallowUnknownFields()
	if err = decoder.Decode(&input); err != nil {
		return input, invalid("")
	}
	if change != nil {
		if id := m.Descriptor().Fields().ByName("id"); id != nil {
			input.ID = m.Get(id).String()
		} else {
			input.Code = m.Get(m.Descriptor().Fields().ByName("code")).String()
		}
	}
	input.Operation = operation
	return input, nil
}
func manage[T proto.Message](a *adapter, ctx context.Context, action string, req proto.Message, reply T) (T, error) {
	input, err := command(req)
	if err != nil {
		return reply, err
	}
	result, err := a.service.Manage(ctx, middleware.Meta(ctx), action, input)
	if err != nil {
		return reply, err
	}
	b, err := json.Marshal(result)
	if err != nil || protojson.Unmarshal(b, reply) != nil {
		return reply, fail("INTERNAL")
	}
	return reply, nil
}

func (a *adapter) ListRoles(ctx context.Context, r *api.ListRolesRequest) (*api.ListRolesResponse, error) {
	return manage(a, ctx, "ListRoles", r, &api.ListRolesResponse{})
}
func (a *adapter) GetRole(ctx context.Context, r *api.GetRoleRequest) (*api.GetRoleResponse, error) {
	return manage(a, ctx, "GetRole", r, &api.GetRoleResponse{})
}
func (a *adapter) CreateRole(ctx context.Context, r *api.CreateRoleRequest) (*api.CreateRoleResponse, error) {
	return manage(a, ctx, "CreateRole", r, &api.CreateRoleResponse{})
}
func (a *adapter) UpdateRole(ctx context.Context, r *api.UpdateRoleRequest) (*api.UpdateRoleResponse, error) {
	return manage(a, ctx, "UpdateRole", r, &api.UpdateRoleResponse{})
}
func (a *adapter) GetRolePermissions(ctx context.Context, r *api.GetRolePermissionsRequest) (*api.GetRolePermissionsResponse, error) {
	return manage(a, ctx, "GetRolePermissions", r, &api.GetRolePermissionsResponse{})
}
func (a *adapter) SetRolePermissions(ctx context.Context, r *api.SetRolePermissionsRequest) (*api.SetRolePermissionsResponse, error) {
	return manage(a, ctx, "SetRolePermissions", r, &api.SetRolePermissionsResponse{})
}
func (a *adapter) CopyRole(ctx context.Context, r *api.CopyRoleRequest) (*api.CopyRoleResponse, error) {
	return manage(a, ctx, "CopyRole", r, &api.CopyRoleResponse{})
}
func (a *adapter) EnableRole(ctx context.Context, r *api.EnableRoleRequest) (*api.EnableRoleResponse, error) {
	return manage(a, ctx, "EnableRole", r, &api.EnableRoleResponse{})
}
func (a *adapter) DisableRole(ctx context.Context, r *api.DisableRoleRequest) (*api.DisableRoleResponse, error) {
	return manage(a, ctx, "DisableRole", r, &api.DisableRoleResponse{})
}
func (a *adapter) DeleteRole(ctx context.Context, r *api.DeleteRoleRequest) (*api.DeleteRoleResponse, error) {
	return manage(a, ctx, "DeleteRole", r, &api.DeleteRoleResponse{})
}
func (a *adapter) ListPermissions(ctx context.Context, r *api.ListPermissionsRequest) (*api.ListPermissionsResponse, error) {
	return manage(a, ctx, "ListPermissions", r, &api.ListPermissionsResponse{})
}
func (a *adapter) ListScopeDefinitions(ctx context.Context, r *api.ListScopeDefinitionsRequest) (*api.ListScopeDefinitionsResponse, error) {
	return manage(a, ctx, "ListScopeDefinitions", r, &api.ListScopeDefinitionsResponse{})
}
func (a *adapter) ListScopeOptions(ctx context.Context, r *api.ListScopeOptionsRequest) (*api.ListScopeOptionsResponse, error) {
	return manage(a, ctx, "ListScopeOptions", r, &api.ListScopeOptionsResponse{})
}
func (a *adapter) ValidateScope(ctx context.Context, r *api.ValidateScopeRequest) (*api.ValidateScopeResponse, error) {
	return manage(a, ctx, "ValidateScope", r, &api.ValidateScopeResponse{})
}
func (a *adapter) ListGrantSubjects(ctx context.Context, r *api.ListGrantSubjectsRequest) (*api.ListGrantSubjectsResponse, error) {
	return manage(a, ctx, "ListGrantSubjects", r, &api.ListGrantSubjectsResponse{})
}
func (a *adapter) ListGrants(ctx context.Context, r *api.ListGrantsRequest) (*api.ListGrantsResponse, error) {
	return manage(a, ctx, "ListGrants", r, &api.ListGrantsResponse{})
}
func (a *adapter) GetGrant(ctx context.Context, r *api.GetGrantRequest) (*api.GetGrantResponse, error) {
	return manage(a, ctx, "GetGrant", r, &api.GetGrantResponse{})
}
func (a *adapter) CreateGrant(ctx context.Context, r *api.CreateGrantRequest) (*api.CreateGrantResponse, error) {
	return manage(a, ctx, "CreateGrant", r, &api.CreateGrantResponse{})
}
func (a *adapter) BatchCreateGrants(ctx context.Context, r *api.BatchCreateGrantsRequest) (*api.BatchCreateGrantsResponse, error) {
	return manage(a, ctx, "BatchCreateGrants", r, &api.BatchCreateGrantsResponse{})
}
func (a *adapter) ReplaceGrant(ctx context.Context, r *api.ReplaceGrantRequest) (*api.ReplaceGrantResponse, error) {
	return manage(a, ctx, "ReplaceGrant", r, &api.ReplaceGrantResponse{})
}
func (a *adapter) SuspendGrant(ctx context.Context, r *api.SuspendGrantRequest) (*api.SuspendGrantResponse, error) {
	return manage(a, ctx, "SuspendGrant", r, &api.SuspendGrantResponse{})
}
func (a *adapter) ResumeGrant(ctx context.Context, r *api.ResumeGrantRequest) (*api.ResumeGrantResponse, error) {
	return manage(a, ctx, "ResumeGrant", r, &api.ResumeGrantResponse{})
}
func (a *adapter) RevokeGrant(ctx context.Context, r *api.RevokeGrantRequest) (*api.RevokeGrantResponse, error) {
	return manage(a, ctx, "RevokeGrant", r, &api.RevokeGrantResponse{})
}
func (a *adapter) BatchRevokeGrants(ctx context.Context, r *api.BatchRevokeGrantsRequest) (*api.BatchRevokeGrantsResponse, error) {
	return manage(a, ctx, "BatchRevokeGrants", r, &api.BatchRevokeGrantsResponse{})
}
func (a *adapter) PreviewChange(ctx context.Context, r *api.PreviewChangeRequest) (*api.PreviewChangeResponse, error) {
	return manage(a, ctx, "PreviewChange", r, &api.PreviewChangeResponse{})
}
func (a *adapter) GetMyPermissions(ctx context.Context, r *api.GetMyPermissionsRequest) (*api.GetMyPermissionsResponse, error) {
	return manage(a, ctx, "GetMyPermissions", r, &api.GetMyPermissionsResponse{})
}
func (a *adapter) GetEffectivePermissions(ctx context.Context, r *api.GetEffectivePermissionsRequest) (*api.GetEffectivePermissionsResponse, error) {
	return manage(a, ctx, "GetEffectivePermissions", r, &api.GetEffectivePermissionsResponse{})
}
func (a *adapter) InspectAccess(ctx context.Context, r *api.InspectAccessRequest) (*api.InspectAccessResponse, error) {
	return manage(a, ctx, "InspectAccess", r, &api.InspectAccessResponse{})
}
func (a *adapter) ListAuthorizationAudits(ctx context.Context, r *api.ListAuthorizationAuditsRequest) (*api.ListAuthorizationAuditsResponse, error) {
	return manage(a, ctx, "ListAuthorizationAudits", r, &api.ListAuthorizationAuditsResponse{})
}
func (a *adapter) GetAuthorizationAudit(ctx context.Context, r *api.GetAuthorizationAuditRequest) (*api.GetAuthorizationAuditResponse, error) {
	return manage(a, ctx, "GetAuthorizationAudit", r, &api.GetAuthorizationAuditResponse{})
}
