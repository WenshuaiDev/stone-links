import { UserStatus, type User } from '@/gen/identity/v1/user_pb'
import { api } from '@/app/session'
import { routes } from '@/lib/client'

export type Action = 'enable' | 'disable' | 'role' | 'reset' | 'revoke'
export const allowed = (user: User, operation: string) => user.allowedActions.includes('identity.user.' + operation)
export const hasOperations = (user: User) => ['enable', 'disable', 'manage_admin', 'reset_password', 'revoke_sessions'].some(code => allowed(user, code))

export function actions(user: User, self: boolean, admin = false) {
  const enabled = user.status === UserStatus.ENABLED
  const active = enabled && user.passwordSet
  const denySelf = self ? '不能操作本人' : ''
  const inactive = !enabled ? '须先启用' : !user.passwordSet ? '须先设密' : ''
  return {
    enable: { name: '启用账号', consequence: user.passwordSet ? '可使用原密码重新登录，旧会话不会恢复。' : '启用后还需重发凭证，完成设密才能登录。', reason: denySelf, visible: !enabled && allowed(user, 'enable') },
    disable: { name: '禁用账号', consequence: '所有设备将立即下线，未用的设密凭证同时失效。', reason: denySelf, visible: enabled && (!!denySelf || allowed(user, 'disable')) },
    role: { name: user.platformAdmin ? '降为普通用户' : '设为管理员',
      consequence: user.platformAdmin ? '撤销管理权限，所有设备均需重新登录。' : '将获得管理全部账号的权限，所有设备均需重新登录。',
      reason: denySelf || inactive, visible: admin && (!!denySelf || !!inactive || allowed(user, 'manage_admin')) },
    reset: { name: user.passwordSet ? '重置密码' : '重发设密凭证',
      consequence: '原密码、旧凭证和全部会话将立即失效。用户必须用新凭证重新设密。', reason: denySelf || (enabled ? '' : '须先启用'), visible: admin && (!!denySelf || !enabled || allowed(user, 'reset_password')) },
    revoke: { name: '强退全部设备', consequence: '所有设备立即下线，原密码仍可使用。' + (self ? '你也将退出当前页面。' : ''), reason: active ? '' : inactive, visible: allowed(user, 'revoke_sessions') || (admin && !active) },
  } satisfies Record<Action, { name: string; consequence: string; reason: string; visible: boolean }>
}

export async function execute(action: Action, user: User, reason = '', previewToken = '') {
  const data = { id: user.id, change: { expectedVersion: user.version } }
  switch (action) {
    case 'enable': return api(routes.enableUser, { ...data, change: { ...data.change, previewToken } })
    case 'disable': return api(routes.disableUser, data)
    case 'reset': return api(routes.resetPassword, data)
    case 'revoke': return api(routes.revokeUserSessions, data)
    case 'role': return api(routes.setPlatformAdmin, { id: user.id, change: { ...data.change, enabled: !user.platformAdmin, reason, previewToken } })
  }
}

