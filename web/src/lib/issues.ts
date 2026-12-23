import type { FieldValues, Path, UseFormSetError } from 'react-hook-form'
import { ErrorReason as R } from '@/gen/common/v1/error_pb'
import { ApiFailure } from './client'

const messages: Record<R, string> = {
  [R.UNSPECIFIED]: '暂时无法处理请求',
  [R.INVALID_ARGUMENT]: '请检查输入内容',
  [R.PASSWORD_POLICY]: '密码不符合要求，请更换为较长且不常见的密码',
  [R.INVALID_PASSWORD_TOKEN]: '凭证无效或已过期，请联系账号维护人员重发',
  [R.INVALID_CREDENTIALS]: '用户名或密码不正确',
  [R.SESSION_INVALID]: '登录已失效，请重新登录',
  [R.FORBIDDEN]: '没有执行此操作的权限',
  [R.SELF_OPERATION_FORBIDDEN]: '无法对自己的账号执行此操作',
  [R.CSRF_REJECTED]: '安全校验失败，请刷新页面后再试',
  [R.CURRENT_PASSWORD_INVALID]: '当前密码不正确',
  [R.TARGET_NOT_FOUND]: '目标不存在或已不可见',
  [R.PROTECTED_OPERATION]: '此操作受系统保护',
  [R.PREVIEW_STALE]: '预览已失效，请重新核对影响',
  [R.ROLE_NAME_TAKEN]: '此名称已被使用，请更换角色名',
  [R.ROLE_IN_USE]: '此角色仍有关联记录，无法删除',
  [R.INVALID_ROLE_STATE]: '角色状态已改变，请重新核对',
  [R.INVALID_GRANT_STATE]: '授权状态已改变，请重新核对',
  [R.DUPLICATE_GRANT]: '已有相同范围且有效期重叠的授权',
  [R.SCOPE_STALE]: '范围或候选已失效，请重新选择',
  [R.STATE_CONFLICT]: '当前状态无法执行该操作，请重新核对',
  [R.USER_NOT_FOUND]: '未找到该用户',
  [R.ROUTE_NOT_FOUND]: '未找到该接口',
  [R.METHOD_NOT_ALLOWED]: '不支持此请求方式',
  [R.NOT_ACCEPTABLE]: '响应类型不受支持',
  [R.PAYLOAD_TOO_LARGE]: '提交的内容过长',
  [R.UNSUPPORTED_MEDIA_TYPE]: '请求类型不受支持',
  [R.USERNAME_TAKEN]: '用户名已存在，请更换',
  [R.VERSION_CONFLICT]: '资料已被修改，请加载最新版本后重新确认',
  [R.INVALID_USER_STATE]: '账号状态已改变，请刷新后核对',
  [R.LAST_MAINTAINER]: '至少保留一名具有完整、长期维护权限的可用账号',
  [R.ALREADY_SIGNED_IN]: '请先退出当前账号再继续',
  [R.VERSION_EXHAUSTED]: '版本已达上限，请联系维护人员',
  [R.RATE_LIMITED]: '操作过于频繁，请稍后再试',
  [R.INTERNAL]: '服务出现异常，请联系维护人员',
  [R.DEPENDENCY_UNAVAILABLE]: '服务暂时不可用，请稍后重试',
  [R.OUTCOME_UNKNOWN]: '结果待核对，请勿重复提交',
}

export function issueText(error: unknown) {
  if (error instanceof ApiFailure) {
    if (error.uncertain) return messages[R.OUTCOME_UNKNOWN]
    if (error.detail) return error.detail
    if (error.reason === R.RATE_LIMITED && error.retryAfter) return `操作过于频繁，请 ${error.retryAfter} 秒后再试`
    if (error.reason) return messages[error.reason]
  }
  return '未收到有效响应，请检查网络后重试'
}

export function focusFailure<T extends FieldValues>(error: unknown, setError: UseFormSetError<T>, fields: Path<T>[]) {
  if (!(error instanceof ApiFailure)) return
  const fallbacks: Partial<Record<R, string>> = {
    [R.USERNAME_TAKEN]: 'username', [R.PASSWORD_POLICY]: 'newPassword',
    [R.CURRENT_PASSWORD_INVALID]: 'currentPassword', [R.INVALID_PASSWORD_TOKEN]: 'token',
  }
  let focus = true
  const suggested = error.reason && fallbacks[error.reason]
  for (const name of fields) {
    const violation = error.issue?.violations.find(item => item.field === name || item.field === 'change.' + name)
    if (name === suggested || violation) {
      setError(name, { message: name === suggested ? issueText(error) : violation?.message }, { shouldFocus: focus })
      focus = false
    }
  }
}

