import type { User } from '@/gen/identity/v1/user_pb'
import { api } from '@/app/session'
import { routes } from '@/lib/client'

export type Action = 'enable' | 'disable' | 'reset' | 'revoke'
export const allowed = (user: User, operation: string) => user.allowedActions.includes('identity.user.' + operation)
export const hasOperations = (user: User) => ['enable', 'disable', 'reset_password', 'revoke_sessions'].some(code => allowed(user, code))

export function actions(user: User, self: boolean) {
  return {
    enable: { name: '启用账号', consequence: user.passwordSet ? '可使用原密码重新登录，旧会话不会恢复。' : '启用后还需重发凭证，完成设密才能登录。', visible: allowed(user, 'enable') },
    disable: { name: '禁用账号', consequence: '所有设备将立即下线，未用的设密凭证同时失效。', visible: allowed(user, 'disable') },
    reset: { name: user.passwordSet ? '重置密码' : '重发设密凭证',
      consequence: '原密码、旧凭证和全部会话将立即失效。用户必须用新凭证重新设密。', visible: allowed(user, 'reset_password') },
    revoke: { name: '强退全部设备', consequence: '所有设备立即下线，原密码仍可使用。' + (self ? '你也将退出当前页面。' : ''), visible: allowed(user, 'revoke_sessions') },
  } satisfies Record<Action, { name: string; consequence: string; visible: boolean }>
}

export async function execute(action: Action, user: User, previewToken = '') {
  const data = { id: user.id, change: { expectedVersion: user.version } }
  switch (action) {
    case 'enable': return api(routes.enableUser, { ...data, change: { ...data.change, previewToken } })
    case 'disable': return api(routes.disableUser, data)
    case 'reset': return api(routes.resetPassword, data)
    case 'revoke': return api(routes.revokeUserSessions, data)
  }
}

