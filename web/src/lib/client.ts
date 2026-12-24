import {
  create, fromJson, toJson, getOption, ScalarType, type DescMessage, type DescMethodUnary,
  type JsonValue, type MessageInitShape, type MessageShape,
} from '@bufbuild/protobuf'
import { AuthService } from '@/gen/identity/v1/auth_pb'
import { UserService } from '@/gen/identity/v1/user_pb'
import { ApiErrorSchema, ErrorReason, type ApiError } from '@/gen/common/v1/error_pb'

import { http } from '@/gen/google/api/annotations_pb'
import { RoleService } from '@/gen/identity/v1/role_pb'
import { CatalogService } from '@/gen/identity/v1/scope_pb'
import { GrantService } from '@/gen/identity/v1/grant_pb'
import { AuthorizationService } from '@/gen/identity/v1/authorization_pb'
import { AuditService } from '@/gen/identity/v1/audit_pb'

type WireObject = Record<string, JsonValue>
export type RequestPolicy = {
  read: boolean
  passive?: boolean
  maxBytes: number
  details: Readonly<Record<string, string>>
  verify(input: WireObject, reply: WireObject, method: string): void
}

export function route<I extends DescMessage, O extends DescMessage>(rpc: DescMethodUnary<I, O>, policy?: RequestPolicy) {
  const { pattern, body } = getOption(rpc, http)
  const method = pattern.case?.toUpperCase()
  const path = pattern.value
  if (!method || !['GET', 'POST', 'PUT', 'PATCH'].includes(method) ||
      typeof path !== 'string' || !path.startsWith('/api/') ||
      !['', '*', 'change'].includes(body) || (method === 'GET') !== !body) {
    throw new Error('不支持的接口绑定 ' + rpc.parent.typeName + '.' + rpc.name)
  }
  if (policy && ((!body && !policy.read) || !Number.isSafeInteger(policy.maxBytes) || policy.maxBytes < 1)) throw new Error('请求策略无效')
  const read = policy?.read ?? (!body || Object.is(rpc, CatalogService.method.validateScope) ||
    Object.is(rpc, AuthorizationService.method.previewChange) || Object.is(rpc, AuthorizationService.method.inspectAccess))
  return { rpc, method, path, body, read, policy }
}

export type Endpoint<I extends DescMessage, O extends DescMessage> = ReturnType<typeof route<I, O>>

const services = {
  ...AuthService.method, ...UserService.method, ...RoleService.method, ...CatalogService.method,
  ...GrantService.method, ...AuthorizationService.method, ...AuditService.method,
}

export const routes = {
  login: route(services.login),
  logout: route(services.logout),
  getMe: route(services.getMe),
  changePassword: route(services.changePassword),
  setPassword: route(services.setPassword),
  listUsers: route(services.listUsers),
  getUser: route(services.getUser),
  createUser: route(services.createUser),
  updateUser: route(services.updateUser),
  enableUser: route(services.enableUser),
  disableUser: route(services.disableUser),
  resetPassword: route(services.resetPassword),
  revokeUserSessions: route(services.revokeUserSessions),
  listRoles: route(services.listRoles),
  getRole: route(services.getRole),
  createRole: route(services.createRole),
  updateRole: route(services.updateRole),
  getRolePermissions: route(services.getRolePermissions),
  setRolePermissions: route(services.setRolePermissions),
  copyRole: route(services.copyRole),
  enableRole: route(services.enableRole),
  disableRole: route(services.disableRole),
  deleteRole: route(services.deleteRole),
  listPermissions: route(services.listPermissions),
  listScopeDefinitions: route(services.listScopeDefinitions),
  listScopeOptions: route(services.listScopeOptions),
  validateScope: route(services.validateScope),
  listGrantSubjects: route(services.listGrantSubjects),
  listGrants: route(services.listGrants),
  getGrant: route(services.getGrant),
  createGrant: route(services.createGrant),
  batchCreateGrants: route(services.batchCreateGrants),
  replaceGrant: route(services.replaceGrant),
  suspendGrant: route(services.suspendGrant),
  resumeGrant: route(services.resumeGrant),
  revokeGrant: route(services.revokeGrant),
  batchRevokeGrants: route(services.batchRevokeGrants),
  previewChange: route(services.previewChange),
  getMyPermissions: route(services.getMyPermissions),
  getEffectivePermissions: route(services.getEffectivePermissions),
  inspectAccess: route(services.inspectAccess),
  listAuthorizationAudits: route(services.listAuthorizationAudits),
  getAuthorizationAudit: route(services.getAuthorizationAudit),
} satisfies Record<keyof typeof services, ReturnType<typeof route>>

export const idPattern = /^(?!00000000-0000-0000-0000-000000000000$)[\da-f]{8}(?:-[\da-f]{4}){3}-[\da-f]{12}$/
export const tokenPattern = /^[a-zA-Z0-9_-]{43}$/
const mediaType = 'application/protojson'

const errorStatuses = new Map<ErrorReason, number>()
for (const [status, reasons] of [
  [400, [ErrorReason.INVALID_ARGUMENT, ErrorReason.PASSWORD_POLICY, ErrorReason.INVALID_PASSWORD_TOKEN]],
  [401, [ErrorReason.INVALID_CREDENTIALS, ErrorReason.SESSION_INVALID]],
  [403, [ErrorReason.FORBIDDEN, ErrorReason.PROTECTED_OPERATION, ErrorReason.SELF_OPERATION_FORBIDDEN, ErrorReason.CSRF_REJECTED, ErrorReason.CURRENT_PASSWORD_INVALID]],
  [404, [ErrorReason.USER_NOT_FOUND, ErrorReason.TARGET_NOT_FOUND, ErrorReason.ROUTE_NOT_FOUND]],
  [405, [ErrorReason.METHOD_NOT_ALLOWED]],
  [406, [ErrorReason.NOT_ACCEPTABLE]],
  [409, [ErrorReason.USERNAME_TAKEN, ErrorReason.VERSION_CONFLICT, ErrorReason.INVALID_USER_STATE,
    ErrorReason.PREVIEW_STALE, ErrorReason.ROLE_NAME_TAKEN, ErrorReason.ROLE_IN_USE, ErrorReason.INVALID_ROLE_STATE,
    ErrorReason.INVALID_GRANT_STATE, ErrorReason.DUPLICATE_GRANT, ErrorReason.SCOPE_STALE, ErrorReason.STATE_CONFLICT,
    ErrorReason.LAST_MAINTAINER, ErrorReason.ALREADY_SIGNED_IN, ErrorReason.VERSION_EXHAUSTED]],
  [413, [ErrorReason.PAYLOAD_TOO_LARGE]],
  [415, [ErrorReason.UNSUPPORTED_MEDIA_TYPE]],
  [429, [ErrorReason.RATE_LIMITED]],
  [500, [ErrorReason.INTERNAL]],
  [503, [ErrorReason.DEPENDENCY_UNAVAILABLE, ErrorReason.OUTCOME_UNKNOWN]],
] as const) for (const reason of reasons) errorStatuses.set(reason, status)

function object(value: unknown): value is Record<string, JsonValue> {
  return !!value && typeof value === 'object' && !Array.isArray(value)
}

// ProtoJSON accepts default values and aliases. Verify presence and canonical
// wire types before treating a decoded message as proof of a successful write.
function verifyShape(schema: DescMessage, value: JsonValue) {
  if (schema.typeName === 'google.protobuf.Timestamp') {
    if (typeof value !== 'string' || !value.endsWith('Z')) throw new Error()
    return
  }
  if (!object(value)) throw new Error()
  const names = new Set(schema.fields.map(f => f.jsonName))
  if (Object.keys(value).some(name => !names.has(name))) throw new Error()
  for (const one of schema.oneofs) {
    if (one.fields.filter(f => Object.hasOwn(value, f.jsonName)).length !== 1) throw new Error()
  }
  for (const f of schema.fields) {
    const raw = value[f.jsonName]
    if (raw === undefined && (f.oneof || f.proto.proto3Optional || ['lastLoginAt', 'nextChangeAt'].includes(f.jsonName))) continue
    if (raw == null) throw new Error()
    if (f.fieldKind === 'message') verifyShape(f.message, raw)
    if (f.fieldKind === 'list') {
      if (!Array.isArray(raw)) throw new Error()
      for (const item of raw) {
        if (f.listKind === 'message') verifyShape(f.message, item)
        else if (f.listKind === 'enum' && !f.enum.values.some(v => v.number && v.name === item)) throw new Error()
        else if (f.listKind === 'scalar' && (f.scalar === ScalarType.INT32
          ? !Number.isSafeInteger(item) : typeof item !== 'string')) throw new Error()
      }
    }
    if (f.fieldKind === 'enum' && (typeof raw !== 'string' || !f.enum.values.some(v => v.number && v.name === raw))) {
      throw new Error()
    }
    if (f.fieldKind === 'scalar') {
      const kind = f.jsonName
      const numeric = f.scalar === ScalarType.INT32
      if (typeof raw !== (numeric ? 'number' : f.scalar === ScalarType.BOOL ? 'boolean' : 'string')) throw new Error()
      const text = String(raw)
      if (['batchId', 'deletedId'].includes(kind) && !idPattern.test(text)) throw new Error()
      if (kind === 'id' && ['User', 'Role', 'RoleCandidate', 'RoleRef', 'Grant', 'GrantSummary', 'AuditEvent'].includes(schema.name)
        && !idPattern.test(text)) throw new Error()
      if (['token', 'csrfToken'].includes(kind) && !tokenPattern.test(text)) throw new Error()
      if (f.scalar === ScalarType.INT64 && (!/^(0|[1-9]\d*)$/.test(text) || BigInt(text) > 9223372036854775807n)) throw new Error()
      if (['version', 'acceptedRoleVersion', 'currentRoleVersion', 'authorizationVersion', 'scopeVersion', 'page', 'pageSize'].includes(kind) && text === '0') throw new Error()
      if (['id', 'username', 'displayName', 'previewToken', 'accessRevision', 'requestId', 'code'].includes(kind) && !text) throw new Error()
      if (numeric && !Number.isSafeInteger(raw)) throw new Error()
    }
  }
}

export class ApiFailure extends Error {
  readonly issue?: ApiError
  readonly requestId?: string
  readonly operationId?: string
  readonly retryAfter?: number
  readonly clientRequestId?: string
  readonly detail?: string
  constructor(details: { issue?: ApiError; requestId?: string; operationId?: string; clientRequestId?: string; detail?: string; retryAfter?: number; read?: boolean }) {
    super('请求未完成')
    this.name = 'ApiFailure'
    Object.assign(this, details)
  }
  get reason() { return this.issue?.reason }
  readonly read?: boolean
  get uncertain() {
    return !this.read && !!this.operationId && (!this.issue || this.reason === ErrorReason.OUTCOME_UNKNOWN)
  }
}

interface SessionBridge {
  epoch(): number
  csrf(): string | undefined
  expired(): void
  beforeChange?(requireCurrent?: boolean): Promise<void>
  afterChange?(): Promise<void>
  passive?(): boolean
  observe?(info: { revision?: string; forbidden: boolean; changed: boolean }): boolean | void
  fetch?: typeof fetch
}

export function makeClient(bridge: SessionBridge) {
  return async function request<I extends DescMessage, O extends DescMessage>(
    endpoint: Endpoint<I, O>, data: MessageInitShape<I>, signal?: AbortSignal, passive = false,
    verifyReply?: (reply: MessageShape<O>, exchange: { requestId: string; clientRequestId?: string }) => void,
  ): Promise<MessageShape<O>> {
    const { rpc, method, path, body, read, policy } = endpoint
    const fields = toJson(rpc.input, create(rpc.input, data), { alwaysEmitImplicit: true })
    if (!object(fields)) throw new ApiFailure({})
    let url = path
    if (path.includes('{id}')) {
      const { id } = fields
      if (typeof id !== 'string' || !idPattern.test(id)) throw new ApiFailure({})
      url = path.replace('{id}', id)
    }
    if (path.includes('{code}')) {
      const { code } = fields
      if (typeof code !== 'string' || code.length > 128 || !/^[a-z][a-z0-9_]{0,31}(?:\.[a-z][a-z0-9_]{0,31})+$/.test(code)) throw new ApiFailure({})
      url = path.replace('{code}', code)
    }
    if (method === 'GET') {
      const query = new URLSearchParams()
      for (const [name, value] of Object.entries(fields)) if (!path.includes('{' + name + '}')) query.set(name, String(value))
      if (query.size) url += '?' + query
    }
    const payload = body ? JSON.stringify(body === 'change' ? fields.change : fields) : undefined
    if (policy && payload && new TextEncoder().encode(payload).length > policy.maxBytes) {
      throw new ApiFailure({ detail: '提交内容超过本次请求允许的大小，请减少内容。' })
    }
    const businessId = policy && !read ? fields.operationId : undefined
    if (policy && !read && (typeof businessId !== 'string' || !idPattern.test(businessId))) throw new ApiFailure({})
    let started = bridge.epoch()
    const anonymous = Object.is(rpc, AuthService.method.login) || Object.is(rpc, AuthService.method.setPassword)
    if (!read && !policy?.passive && !anonymous && !Object.is(rpc, AuthService.method.logout) && bridge.beforeChange) {
      const csrf = bridge.csrf()
      await bridge.beforeChange(!!policy)
      if (csrf !== bridge.csrf()) throw new DOMException('已取消', 'AbortError')
      started = bridge.epoch()
    }
    const headers = new Headers({ Accept: mediaType })
    if (policy?.passive || passive || (read && bridge.passive?.())) headers.set('X-Session-Refresh', 'passive')
    const clientRequestId = body ? crypto.randomUUID() : undefined
    const operationId = typeof businessId === 'string' ? businessId : policy ? undefined : clientRequestId
    if (clientRequestId) {
      headers.set('Content-Type', mediaType)
      headers.set('X-Client-Request-Id', clientRequestId)
      if (anonymous) headers.set('X-Stone-Client', 'web')
      else headers.set('X-CSRF-Token', bridge.csrf() ?? '')
    }

    const controller = new AbortController()
    const abort = () => controller.abort()
    if (signal?.aborted) abort()
    else signal?.addEventListener('abort', abort, { once: true })
    const timeout = setTimeout(abort, 10_000)
    let requestId: string | undefined
    let revision: string | undefined
    let result: MessageShape<O> | undefined
    let issue: ApiError | undefined
    let retryAfter: number | undefined
    try {
      const response = await (bridge.fetch ?? fetch)(url, {
        method, headers, body: payload,
        // WebKit sends Origin: null on same-origin POST when it inherits
        // no-referrer. Send the origin alone, never the route or query string.
        credentials: 'same-origin', mode: 'same-origin', referrerPolicy: 'strict-origin',
        cache: 'no-store', redirect: 'error', signal: controller.signal,
      })
      revision = response.headers.get('x-access-revision') ?? undefined
      const id = response.headers.get('x-request-id')
      if (id && /^[a-zA-Z0-9_-]{1,128}$/.test(id)) requestId = id
      if (!requestId || response.headers.get('content-type')?.split(';')[0]?.trim() !== mediaType) throw new Error()
      const raw: JsonValue = policy ? strictJson(await response.text()) : await response.json()
      if (response.status === 200) {
        verifyShape(rpc.output, raw)
        if (policy) {
          if (!object(raw) || !idPattern.test(requestId)) throw new Error()
          policy.verify(fields, raw, rpc.localName)
        }
        if (path.includes('{id}') && object(raw)) {
          const target = raw.user ?? raw.role ?? raw.candidate ?? raw.grant ?? raw.event
          if (Object.is(rpc, RoleService.method.getRolePermissions) &&
            (fields.intent ? !raw.candidate || raw.role : !raw.role || raw.candidate)) throw new Error()
          const returned = object(target) ? target.id : raw.deletedId
          if (Object.is(rpc, RoleService.method.copyRole) ? returned === fields.id : returned !== fields.id) throw new Error()
        }
        const decoded = fromJson(rpc.output, raw)
        verifyReply?.(decoded, { requestId, clientRequestId })
        result = decoded
      } else {
        verifyShape(ApiErrorSchema, raw)
        const failure = fromJson(ApiErrorSchema, raw)
        if (failure.requestId !== requestId || failure.code !== response.status || errorStatuses.get(failure.reason) !== response.status) throw new Error()
        if (failure.detailCode !== undefined && (failure.reason !== ErrorReason.STATE_CONFLICT ||
          !policy || !Object.hasOwn(policy.details, failure.detailCode))) throw new Error()
        issue = failure
        const seconds = Number(response.headers.get('Retry-After'))
        if (Number.isSafeInteger(seconds) && seconds > 0) retryAfter = seconds
      }
    } catch {
      // Never surface raw network errors, response bodies, or decoding details.
    } finally {
      signal?.removeEventListener('abort', abort)
      clearTimeout(timeout)
    }
    if (started !== bridge.epoch() || signal?.aborted) throw new DOMException('已取消', 'AbortError')
    if (!anonymous && !Object.is(rpc, AuthService.method.getMe) && !Object.is(rpc, AuthService.method.logout)) {
      const fresh = bridge.observe?.({ revision, forbidden: issue?.code === 403, changed: !read && !policy?.passive && (!issue || issue.reason === ErrorReason.OUTCOME_UNKNOWN) })
      if (read && result && fresh === false) throw new DOMException('已取消', 'AbortError')
      if (policy && !read && !policy.passive && result) await bridge.afterChange?.()
    }
    if (result) return result
    if (issue?.code === 401 && issue.reason === ErrorReason.SESSION_INVALID) bridge.expired()
    throw new ApiFailure({ issue, operationId, requestId, retryAfter, read,
      clientRequestId: policy ? clientRequestId : undefined,
      detail: issue?.detailCode && policy?.details[issue.detailCode] })
  }
}

export type Client = ReturnType<typeof makeClient>

// JSON.parse would silently accept the last of two identical fields. Check
// each object's property names before trusting an acknowledgement.
function strictJson(text: string): JsonValue {
  const parsed = JSON.parse(text)
  const objects: Set<string>[] = []
  // The input is syntactically valid now. Walk quoted values once, without
  // constructing another copy or backtracking through long file chunks.
  for (let i = 0; i < text.length; i++) {
    const token = text[i]
    if (token === '{') objects.push(new Set())
    else if (token === '}') objects.pop()
    else if (token === '"') {
      const start = i
      while (++i < text.length && text[i] !== '"') if (text[i] === '\\') i++
      let next = i + 1
      while (next < text.length && /\s/.test(text[next]!)) next++
      if (text[next] !== ':') continue
      const key = JSON.parse(text.slice(start, i + 1))
      if (objects.at(-1)?.has(key)) throw new Error()
      objects.at(-1)?.add(key)
    }
  }
  return parsed
}
