package access

const (
	MemberRole = "identity.member"
	AdminRole  = "identity.admin"
)

// Membership is additive. Administrators receive member actions separately.
func builtinRoles() []Role {
	return []Role{
		{
			Code: MemberRole, Kind: MemberKind, Name: "普通用户",
			Permissions: []string{
				SelfRead, SelfPermissions, SelfChangePassword, SelfLogout,
			},
		},
		{
			Code: AdminRole, Kind: AdminKind, Name: "平台管理员",
			Permissions: []string{
				UserRead, UserUpdate, UserCreate, UserEnable, UserDisable,
				UserRevokeSessions, UserResetPassword, UserManageAdmin,
				RoleRead, RoleCreate, RoleUpdate, RoleConfigure,
				RoleEnable, RoleDisable, RoleDelete,
				GrantRead, GrantCreate, GrantUpdate, GrantSuspend,
				GrantResume, GrantRevoke, GrantInspect, GrantSimulate,
				AuditAuthorizationRead, AuditSecurityRead,
			},
		},
	}
}
