package access

const (
	SelfRead           = "identity.self.read"
	SelfPermissions    = "identity.self.permissions"
	SelfChangePassword = "identity.self.change_password"
	SelfLogout         = "identity.self.logout"

	UserRead           = "identity.user.read"
	UserUpdate         = "identity.user.update"
	UserCreate         = "identity.user.create"
	UserEnable         = "identity.user.enable"
	UserDisable        = "identity.user.disable"
	UserRevokeSessions = "identity.user.revoke_sessions"
	UserResetPassword  = "identity.user.reset_password"
	UserManageAdmin    = "identity.user.manage_admin"

	RoleRead      = "identity.role.read"
	RoleCreate    = "identity.role.create"
	RoleUpdate    = "identity.role.update"
	RoleConfigure = "identity.role.configure"
	RoleEnable    = "identity.role.enable"
	RoleDisable   = "identity.role.disable"
	RoleDelete    = "identity.role.delete"

	GrantRead     = "identity.grant.read"
	GrantCreate   = "identity.grant.create"
	GrantUpdate   = "identity.grant.update"
	GrantSuspend  = "identity.grant.suspend"
	GrantResume   = "identity.grant.resume"
	GrantRevoke   = "identity.grant.revoke"
	GrantInspect  = "identity.grant.inspect"
	GrantSimulate = "identity.grant.simulate"

	AuditAuthorizationRead = "identity.audit.authorization.read"
	AuditSecurityRead      = "identity.audit.security.read"

	UserDomain    = "identity.user"
	AllUsers      = "identity.user.all"
	SelectedUsers = "identity.user.by_id"
	CreatedUsers  = "identity.user.created_by_me"
)

func identityModule() Module {
	permissions := []Permission{
		{Code: SelfRead, Name: "查看本人资料", RiskLevel: RiskNormal},
		{Code: SelfPermissions, Name: "查看本人权限", RiskLevel: RiskNormal},
		{Code: SelfChangePassword, Name: "修改本人密码", RiskLevel: RiskNormal},
		{Code: SelfLogout, Name: "退出当前会话", RiskLevel: RiskNormal},

		{Code: UserRead, Name: "查看用户", RiskLevel: RiskNormal, Assignable: true, ScopeDomain: UserDomain},
		{Code: UserUpdate, Name: "编辑用户资料", RiskLevel: RiskHigh, Assignable: true, ScopeDomain: UserDomain, Dependencies: []string{UserRead}},
		{Code: UserCreate, Name: "创建普通用户", RiskLevel: RiskHigh, Assignable: true, Dependencies: []string{UserRead}},
		{Code: UserEnable, Name: "启用用户", RiskLevel: RiskHigh, Assignable: true, ScopeDomain: UserDomain, Dependencies: []string{UserRead}},
		{Code: UserDisable, Name: "禁用用户", RiskLevel: RiskHigh, Assignable: true, ScopeDomain: UserDomain, Dependencies: []string{UserRead}},
		{Code: UserRevokeSessions, Name: "强制退出", RiskLevel: RiskHigh, Assignable: true, ScopeDomain: UserDomain, Dependencies: []string{UserRead}},
		{Code: UserResetPassword, Name: "重置密码", RiskLevel: RiskProtected, ScopeDomain: UserDomain},
		{Code: UserManageAdmin, Name: "管理平台管理员", RiskLevel: RiskProtected, ScopeDomain: UserDomain},

		{Code: RoleRead, Name: "查看角色与目录", RiskLevel: RiskProtected},
		{Code: RoleCreate, Name: "新增或复制角色", RiskLevel: RiskProtected},
		{Code: RoleUpdate, Name: "编辑角色", RiskLevel: RiskProtected},
		{Code: RoleConfigure, Name: "配置角色权限", RiskLevel: RiskProtected},
		{Code: RoleEnable, Name: "启用角色", RiskLevel: RiskProtected},
		{Code: RoleDisable, Name: "停用角色", RiskLevel: RiskProtected},
		{Code: RoleDelete, Name: "删除角色", RiskLevel: RiskProtected},

		{Code: GrantRead, Name: "查询授权", RiskLevel: RiskProtected},
		{Code: GrantCreate, Name: "新增授权", RiskLevel: RiskProtected},
		{Code: GrantUpdate, Name: "修改授权", RiskLevel: RiskProtected},
		{Code: GrantSuspend, Name: "暂停授权", RiskLevel: RiskProtected},
		{Code: GrantResume, Name: "恢复授权", RiskLevel: RiskProtected},
		{Code: GrantRevoke, Name: "撤销授权", RiskLevel: RiskProtected},
		{Code: GrantInspect, Name: "查看他人实际权限", RiskLevel: RiskProtected},
		{Code: GrantSimulate, Name: "模拟权限", RiskLevel: RiskProtected},

		{Code: AuditAuthorizationRead, Name: "查看授权审计", RiskLevel: RiskProtected},
		{Code: AuditSecurityRead, Name: "查看安全审计", RiskLevel: RiskProtected},
	}
	for i := range permissions {
		p := &permissions[i]
		p.Module = "identity"
		p.SubjectKinds = []string{UserKind}
		p.ScopeRequired = p.ScopeDomain != ""
		p.SortOrder = int32(i + 1)
		if p.Description == "" {
			p.Description = p.Name
		}
		if p.Version == 0 {
			p.Version = 1
		}
	}
	scopes := []ScopeDefinition{
		{Code: AllUsers, Name: "全部可管理用户", Description: "包含未来新增的普通用户，排除本人及管理员",
			ParameterType: "PARAMETER_TYPE_NONE", EditorKey: "identity.none", Capabilities: []string{"MATCH", "FILTER", "PREVIEW", "REVISION", "ALL"}},
		{Code: SelectedUsers, Name: "指定用户", Description: "仅限选定的其他普通用户，升为管理员后立即排除",
			ParameterType: "PARAMETER_TYPE_IDENTIFIER_LIST", EditorKey: "identity.identifier_list", Capabilities: []string{"MATCH", "FILTER", "PREVIEW", "REVISION"},
			Constraints: Constraints{MinimumCount: 1, MaximumCount: 100, Searchable: true}},
		{Code: CreatedUsers, Name: "本人创建", Description: "仅限由被授权人创建的其他普通用户，包含今后创建的用户",
			ParameterType: "PARAMETER_TYPE_NONE", EditorKey: "identity.none", Capabilities: []string{"MATCH", "FILTER", "PREVIEW", "REVISION"}},
	}
	for i := range scopes {
		s := &scopes[i]
		s.Module = "identity"
		s.Domain = UserDomain
		s.Dynamic = true
		if s.Version == 0 {
			s.Version = 1
		}
	}
	return Module{Module: "identity", Version: 1, Permissions: permissions, Scopes: scopes}
}
