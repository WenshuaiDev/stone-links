package access

const (
	SuperRole       = "identity.super_admin"
	personalRole    = "identity.member"
	maintenanceRole = "identity.admin"
)

// The initial grant lists below are independent of the role inventory.
func builtinRoles() []Role {
	return []Role{
		{
			Code: personalRole, Name: "个人基础服务",
			Permissions: []string{
				SelfRead, SelfPermissions, SelfChangePassword, SelfLogout,
			},
		},
		{
			Code: maintenanceRole, Name: "平台管理员",
			Permissions: []string{
				UserRead, UserUpdate, UserCreate, UserEnable, UserDisable,
				UserRevokeSessions, UserResetPassword,
				RoleRead, RoleCreate, RoleUpdate, RoleConfigure,
				RoleEnable, RoleDisable, RoleDelete,
				GrantRead, GrantCreate, GrantUpdate, GrantSuspend,
				GrantResume, GrantRevoke, GrantInspect, GrantSimulate, GrantManageProtected,
				AuditAuthorizationRead, AuditSecurityRead,
			},
		},
	}
}

func initialGrants() (ordinary, first []InitialGrant) {
	ordinary = []InitialGrant{{RoleCode: personalRole}}
	first = []InitialGrant{{RoleCode: personalRole}, {RoleCode: SuperRole}}
	return ordinary, first
}

// MaintenancePermissions is a continuity requirement, never an RPC policy.
func MaintenancePermissions() []string {
	return []string{SelfRead, SelfPermissions, SelfChangePassword, SelfLogout,
		UserCreate, UserRead, RoleRead, GrantRead, GrantCreate, GrantUpdate, GrantRevoke, GrantManageProtected}
}
