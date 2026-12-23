package http

import (
	"net/http"
	"strings"

	"google.golang.org/genproto/googleapis/api/annotations"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	api "stone-links/server/gen/identity/v1"
	"stone-links/server/internal/middleware"
)

// The Kratos binding runs before RPC middleware. Use the same descriptor to
// identify rejected requests without logging a raw path or request body.
type route struct {
	verb, prefix, suffix, action string
	hasID                        bool
}

const defaultLimit int64 = 16 << 10
const draftLimit int64 = 256 << 10

// Keep this allow-list separate from the transport descriptor. Adding an RPC
// requires an explicit choice of authentication, method, target and budget.
func policies() map[string]middleware.RPCPolicy {
	return map[string]middleware.RPCPolicy{
		api.OperationAuthServiceLogin:                            {Action: "Login", Verb: "POST", Target: "", Public: true, Limit: defaultLimit},
		api.OperationAuthServiceLogout:                           {Action: "Logout", Verb: "POST", Target: "", Public: false, Limit: defaultLimit},
		api.OperationAuthServiceGetMe:                            {Action: "GetMe", Verb: "GET", Target: "", Public: false, Limit: defaultLimit},
		api.OperationAuthServiceChangePassword:                   {Action: "ChangePassword", Verb: "POST", Target: "", Public: false, Limit: defaultLimit},
		api.OperationAuthServiceSetPassword:                      {Action: "SetPassword", Verb: "POST", Target: "", Public: true, Limit: defaultLimit},
		api.OperationUserServiceListUsers:                        {Action: "ListUsers", Verb: "GET", Target: "", Public: false, Limit: defaultLimit},
		api.OperationUserServiceGetUser:                          {Action: "GetUser", Verb: "GET", Target: "id", Public: false, Limit: defaultLimit},
		api.OperationUserServiceCreateUser:                       {Action: "CreateUser", Verb: "POST", Target: "", Public: false, Limit: defaultLimit},
		api.OperationUserServiceUpdateUser:                       {Action: "UpdateUser", Verb: "PATCH", Target: "id", Public: false, Limit: defaultLimit},
		api.OperationUserServiceEnableUser:                       {Action: "EnableUser", Verb: "POST", Target: "id", Public: false, Limit: defaultLimit},
		api.OperationUserServiceDisableUser:                      {Action: "DisableUser", Verb: "POST", Target: "id", Public: false, Limit: defaultLimit},
		api.OperationUserServiceSetPlatformAdmin:                 {Action: "SetPlatformAdmin", Verb: "PUT", Target: "id", Public: false, Limit: defaultLimit},
		api.OperationUserServiceResetPassword:                    {Action: "ResetPassword", Verb: "POST", Target: "id", Public: false, Limit: defaultLimit},
		api.OperationUserServiceRevokeUserSessions:               {Action: "RevokeUserSessions", Verb: "POST", Target: "id", Public: false, Limit: defaultLimit},
		api.OperationRoleServiceListRoles:                        {Action: "ListRoles", Verb: "GET", Target: "", Public: false, Limit: defaultLimit},
		api.OperationRoleServiceGetRole:                          {Action: "GetRole", Verb: "GET", Target: "id", Public: false, Limit: defaultLimit},
		api.OperationRoleServiceCreateRole:                       {Action: "CreateRole", Verb: "POST", Target: "", Public: false, Limit: defaultLimit},
		api.OperationRoleServiceUpdateRole:                       {Action: "UpdateRole", Verb: "PATCH", Target: "id", Public: false, Limit: defaultLimit},
		api.OperationRoleServiceGetRolePermissions:               {Action: "GetRolePermissions", Verb: "GET", Target: "id", Public: false, Limit: defaultLimit},
		api.OperationRoleServiceSetRolePermissions:               {Action: "SetRolePermissions", Verb: "PUT", Target: "id", Public: false, Limit: draftLimit},
		api.OperationRoleServiceCopyRole:                         {Action: "CopyRole", Verb: "POST", Target: "id", Public: false, Limit: defaultLimit},
		api.OperationRoleServiceEnableRole:                       {Action: "EnableRole", Verb: "POST", Target: "id", Public: false, Limit: defaultLimit},
		api.OperationRoleServiceDisableRole:                      {Action: "DisableRole", Verb: "POST", Target: "id", Public: false, Limit: defaultLimit},
		api.OperationRoleServiceDeleteRole:                       {Action: "DeleteRole", Verb: "POST", Target: "id", Public: false, Limit: defaultLimit},
		api.OperationCatalogServiceListPermissions:               {Action: "ListPermissions", Verb: "GET", Target: "", Public: false, Limit: defaultLimit},
		api.OperationCatalogServiceListScopeDefinitions:          {Action: "ListScopeDefinitions", Verb: "GET", Target: "", Public: false, Limit: defaultLimit},
		api.OperationCatalogServiceListScopeOptions:              {Action: "ListScopeOptions", Verb: "GET", Target: "code", Public: false, Limit: defaultLimit},
		api.OperationCatalogServiceValidateScope:                 {Action: "ValidateScope", Verb: "POST", Target: "code", Public: false, Limit: draftLimit},
		api.OperationCatalogServiceListGrantSubjects:             {Action: "ListGrantSubjects", Verb: "GET", Target: "", Public: false, Limit: defaultLimit},
		api.OperationGrantServiceListGrants:                      {Action: "ListGrants", Verb: "GET", Target: "", Public: false, Limit: defaultLimit},
		api.OperationGrantServiceGetGrant:                        {Action: "GetGrant", Verb: "GET", Target: "id", Public: false, Limit: defaultLimit},
		api.OperationGrantServiceCreateGrant:                     {Action: "CreateGrant", Verb: "POST", Target: "", Public: false, Limit: draftLimit},
		api.OperationGrantServiceBatchCreateGrants:               {Action: "BatchCreateGrants", Verb: "POST", Target: "", Public: false, Limit: draftLimit},
		api.OperationGrantServiceReplaceGrant:                    {Action: "ReplaceGrant", Verb: "PUT", Target: "id", Public: false, Limit: draftLimit},
		api.OperationGrantServiceSuspendGrant:                    {Action: "SuspendGrant", Verb: "POST", Target: "id", Public: false, Limit: defaultLimit},
		api.OperationGrantServiceResumeGrant:                     {Action: "ResumeGrant", Verb: "POST", Target: "id", Public: false, Limit: defaultLimit},
		api.OperationGrantServiceRevokeGrant:                     {Action: "RevokeGrant", Verb: "POST", Target: "id", Public: false, Limit: defaultLimit},
		api.OperationGrantServiceBatchRevokeGrants:               {Action: "BatchRevokeGrants", Verb: "POST", Target: "", Public: false, Limit: draftLimit},
		api.OperationAuthorizationServicePreviewChange:           {Action: "PreviewChange", Verb: "POST", Target: "", Public: false, Limit: draftLimit},
		api.OperationAuthorizationServiceGetMyPermissions:        {Action: "GetMyPermissions", Verb: "GET", Target: "", Public: false, Limit: defaultLimit},
		api.OperationAuthorizationServiceGetEffectivePermissions: {Action: "GetEffectivePermissions", Verb: "GET", Target: "", Public: false, Limit: defaultLimit},
		api.OperationAuthorizationServiceInspectAccess:           {Action: "InspectAccess", Verb: "POST", Target: "", Public: false, Limit: draftLimit},
		api.OperationAuditServiceListAuthorizationAudits:         {Action: "ListAuthorizationAudits", Verb: "GET", Target: "", Public: false, Limit: defaultLimit},
		api.OperationAuditServiceGetAuthorizationAudit:           {Action: "GetAuthorizationAudit", Verb: "GET", Target: "id", Public: false, Limit: defaultLimit},
	}
}

var registry = policies()

func routing() (func(*http.Request) (string, string), map[string]middleware.RPCPolicy) {
	routes := routesFor(registry)
	return func(r *http.Request) (string, string) {
		known := false
		for _, rt := range routes {
			path := r.URL.Path
			if !strings.HasPrefix(path, rt.prefix) || !strings.HasSuffix(path, rt.suffix) {
				continue
			}
			id := strings.TrimSuffix(strings.TrimPrefix(path, rt.prefix), rt.suffix)
			if rt.hasID != (id != "") || strings.Contains(id, "/") {
				continue
			}
			if r.Method == rt.verb {
				return rt.action, id
			}
			known = true
		}
		if known {
			return "wrong-method", ""
		}
		return "unmatched", ""
	}, registry
}

func routesFor(policies map[string]middleware.RPCPolicy) []route {
	var routes []route
	for _, file := range []protoreflect.FileDescriptor{api.File_identity_v1_auth_proto, api.File_identity_v1_user_proto, api.File_identity_v1_role_proto, api.File_identity_v1_scope_proto, api.File_identity_v1_grant_proto, api.File_identity_v1_authorization_proto, api.File_identity_v1_audit_proto} {
		for i := 0; i < file.Services().Len(); i++ {
			service := file.Services().Get(i)
			methods := service.Methods()
			for j := 0; j < methods.Len(); j++ {
				method := methods.Get(j)
				rpc := "/" + string(service.FullName()) + "/" + string(method.Name())
				policy, ok := policies[rpc]
				public := rpc == api.OperationAuthServiceLogin || rpc == api.OperationAuthServiceSetPassword
				if !ok || public != policy.Public || policy.Action != string(method.Name()) {
					panic("missing or inconsistent policy " + rpc)
				}
				rule := proto.GetExtension(method.Options(), annotations.E_Http).(*annotations.HttpRule)
				path := map[string]string{"GET": rule.GetGet(), "POST": rule.GetPost(), "PATCH": rule.GetPatch(), "PUT": rule.GetPut()}[policy.Verb]
				prefix, suffix, found := strings.Cut(path, "{"+policy.Target+"}")
				if path == "" || found != (policy.Target != "") || strings.Contains(prefix, "{") {
					panic("invalid policy route " + rpc)
				}
				routes = append(routes, route{policy.Verb, prefix, suffix, policy.Action, found})
			}
		}
	}
	if len(routes) != len(policies) {
		panic("unbound identity HTTP policy")
	}
	return routes
}
