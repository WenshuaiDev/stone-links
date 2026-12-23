import { randomUUID } from 'node:crypto'
import { request } from 'node:https'
import { fromJson, getOption, type MessageInitShape } from '@bufbuild/protobuf'
import { afterAll, describe, expect, it } from 'vitest'
import { ApiErrorSchema, ErrorReason as R } from '@/gen/common/v1/error_pb'
import { http } from '@/gen/google/api/annotations_pb'
import { AuthService } from '@/gen/identity/v1/auth_pb'
import { RoleService, RoleStatus } from '@/gen/identity/v1/role_pb'
import { GrantService, GrantStatus } from '@/gen/identity/v1/grant_pb'
import { CatalogService, Intent, ParametersSchema } from '@/gen/identity/v1/scope_pb'
import { SubjectKind } from '@/gen/identity/v1/permission_pb'
import { AuditService, AuditCategory } from '@/gen/identity/v1/audit_pb'
import { AuthorizationService, ChangeOperation as Op, InspectionDecision, PreviewChangeRequestSchema } from '@/gen/identity/v1/authorization_pb'
import { UserService, UserStatus } from '@/gen/identity/v1/user_pb'
import { ApiFailure, idPattern, makeClient, routes } from '@/lib/client'
import { dateTime } from '@/lib/utils'
import { isolated, randomText, record } from '../isolated'

const { origin, db, password } = isolated()
afterAll(async () => { await db.end() })
const media = 'application/protojson'
const calls = new Set<string>()
const tested = new Set<string>()
let anotherToken = ''

function client() {
  let cookie = ''
  let csrf = ''
  const call = makeClient({
    epoch: () => 0, expired() {}, csrf: () => csrf,
    fetch: async (path, init) => {
      const headers = new Headers(init?.headers)
      if (cookie) headers.set('Cookie', cookie)
      headers.set('Origin', origin)
      const target = new URL(String(path), origin)
      const binding = Object.values(routes).find(r => {
        const pattern = r.path.replace('{id}', '[a-f0-9-]{36}').replace('{code}', '[a-z0-9_.]+')
        return r.method === init?.method && new RegExp('^' + pattern + '$').test(target.pathname)
      })
      if (!binding) throw new Error('Unmapped route')
      const rpc = binding.rpc.name
      if (cookie && rpc !== 'Login' && rpc !== 'SetPassword' && !tested.has(rpc)) {
        const modes = binding.body ? ['anonymous', 'origin', 'foreign', 'csrf', 'another'] : ['anonymous']
        for (const mode of modes) {
          const testHeaders = new Headers(headers)
          if (binding.body) testHeaders.set('x-client-request-id', randomUUID())
          if (mode === 'anonymous') testHeaders.delete('Cookie')
          if (mode === 'origin') testHeaders.delete('Origin')
          if (mode === 'foreign') testHeaders.set('Origin', 'https://elsewhere.invalid')
          if (mode === 'csrf') testHeaders.delete('X-CSRF-Token')
          if (mode === 'another') testHeaders.set('X-CSRF-Token', anotherToken)
          const denied = await fetch(target, { ...init, headers: testHeaders })
          const error = fromJson(ApiErrorSchema, await denied.json())
          record('contract', { rpc, mode, status: denied.status, reason: error.reason,
            operationId: testHeaders.get('x-client-request-id'), requestId: error.requestId })
          if (denied.status !== (mode === 'anonymous' ? 401 : 403)
            || error.reason !== (mode === 'anonymous' ? R.SESSION_INVALID : R.CSRF_REJECTED)) throw new Error('unexpected denial ' + rpc)
          calls.add(rpc + ':error')
        }
        tested.add(rpc)
      }
      const res = await fetch(target, { ...init, headers })
      const value = res.headers.get('set-cookie')
      if (value) cookie = value.split(';')[0]!
      const operationId = headers.get('x-client-request-id')
      const requestId = res.headers.get('x-request-id')
      calls.add(rpc + (res.ok ? ':ok' : ':error'))
      record('contract', { rpc, status: res.status, operationId, requestId })
      if (binding.body && (!operationId || !idPattern.test(operationId))) throw new Error('Missing operation ID')
      if (!binding.read && res.status === 200) {
        const audit = await db.query(
          "SELECT action FROM audit_logs WHERE result='SUCCESS' AND request_id=$1 AND client_request_id=$2",
          [requestId, operationId],
        )
        const count = rpc.startsWith('Batch') ? (await res.clone().json()).grants.length : 1
        if (audit.rowCount !== count || audit.rows.some(r => r.action !== rpc)) throw new Error('Missing write audit')
      }
      return res
    },
  })
  return {
    call, get cookie() { return cookie }, get csrf() { return csrf },
    login: async (username: string, password: string) => {
      const session = (await call(routes.login, { username, password })).session!
      csrf = session.csrfToken
      return session.user!
    },
  }
}

async function rejection(result: Promise<unknown>, code: number, reason: R) {
  const error = await result.catch((err: unknown) => err)
  expect(error instanceof ApiFailure).toBe(true)
  if (!(error instanceof ApiFailure)) throw new Error()
  expect(error.issue?.code).toBe(code)
  expect(error.reason).toBe(reason)
  expect(!!error.requestId).toBe(true)
}

const methods = [...AuthService.methods, ...UserService.methods, ...RoleService.methods, ...CatalogService.methods,
  ...GrantService.methods, ...AuthorizationService.methods, ...AuditService.methods]
function checkBindings(catalog = methods) {
  const bindings = Object.values(routes)
  if (catalog.length !== bindings.length || !catalog.length || new Set(catalog.map(m => m.name)).size !== catalog.length) throw new Error('RPC 清单不一致')
  for (const method of catalog) {
    const annotation = getOption(method, http)
    const route = bindings.find(r => r.rpc === method)
    expect(route?.path).toBe(annotation.pattern.value)
    expect(route?.path).toMatch(/^\/api\/v1\//)
    expect(route?.body).toBe(annotation.body)
    expect(route?.method).toBe(annotation.pattern.case?.toUpperCase())
    expect(method.parent.typeName).toBe(`identity.v1.${method.parent.name}`)
    expect(method.input.typeName).toBe(`identity.v1.${method.name}Request`)
    expect(method.output.typeName).toBe(`identity.v1.${method.name}Response`)
  }
}

describe('C01 C07 C08 · 真实 TLS + Fetch + Kratos + PostgreSQL', () => {
  it('HTTP 注解和生成服务枚举与全部绑定一致', () => checkBindings())
  it('未绑定的新增 RPC 必须阻断交付', () => {
    expect(() => checkBindings(methods.slice(1))).toThrow('RPC 清单不一致')
    expect(() => checkBindings([...methods, { ...methods[0]!, name: 'AdditionalRPC' }])).toThrow('RPC 清单不一致')
  })
  it('CT01 CT11 · 所有已登记 RPC 成功、拒绝、真实审计与逐项 CSRF 校验', async () => {
    const another = client()
    await another.login('admin', password)
    anotherToken = another.csrf
    const a = client(), u = client()
    const username = 'web.' + randomUUID().slice(0, 8)
    const first = randomText(), changed = randomText()
    const data = { username, displayName: '契约校验' }
    await rejection(a.call(routes.getMe, {}), 401, R.SESSION_INVALID)
    await rejection(a.call(routes.listUsers, {}), 401, R.SESSION_INVALID)
    await rejection(a.login(username, first), 401, R.INVALID_CREDENTIALS)
    const admin = await a.login('admin', password)
    expect(admin.roles.length).toBeGreaterThan(0)
    expect((await a.call(routes.getMe, {})).session?.user?.id).toBe(admin.id)
    const created = await a.call(routes.createUser, data)
    const { id } = created.user!
    expect(created.user?.version).toBe(1n)
    expect(created.user?.passwordSet).toBe(false)
    expect(created.user?.lastLoginAt).toBeUndefined()
    expect(created.user?.email).toBe('')
    expect(created.user?.phone).toBe('')
    expect(created.user?.createdAt).toBeDefined()
    await rejection(a.call(routes.createUser, data), 409, R.USERNAME_TAKEN)
    const set = { token: created.grant!.token, newPassword: first }
    await u.call(routes.setPassword, set)
    await rejection(u.call(routes.setPassword, set), 400, R.INVALID_PASSWORD_TOKEN)
    const member = await u.login(username, first)
    expect(member.version).toBe(2n)
    expect(member.lastLoginAt).toBeDefined()
    await rejection(u.call(routes.getUser, { id }), 403, R.FORBIDDEN)
    await rejection(u.call(routes.changePassword, { currentPassword: randomText(), newPassword: changed }), 403, R.CURRENT_PASSWORD_INVALID)
    await u.call(routes.changePassword, { currentPassword: first, newPassword: changed })
    const list = await a.call(routes.listUsers, { keyword: username, roleId: member.roles[0]!.id, status: UserStatus.ENABLED })
    expect(list.total).toBe(1n)
    expect(list.users.map(item => item.id)).toEqual([id])
    const empty = await a.call(routes.listUsers, { keyword: randomUUID() })
    expect(empty.users).toHaveLength(0)
    expect(empty.total).toBe(0n)
    const detail = (await a.call(routes.getUser, { id })).user!
    expect(detail.version).toBe(3n)
    const edit = { id, change: { expectedVersion: 3n, email: username + '@example.test', phone: '0000001' } }
    await a.call(routes.updateUser, edit)
    await rejection(a.call(routes.updateUser, edit), 409, R.VERSION_CONFLICT)
    const clear = await a.call(routes.updateUser, { id, change: { expectedVersion: 4n, email: '' } })
    expect(clear.user?.email).toBe('')
    expect(clear.user?.phone === edit.change.phone).toBe(true)
    const row = await db.query("SELECT email='' AS cleared, phone=$1 AS kept FROM users WHERE id=$2", [edit.change.phone, id])
    expect(row.rows).toEqual([{ cleared: true, kept: true }])
    const at = (expectedVersion: bigint) => ({ id, change: { expectedVersion } })
    const preview = async (request: MessageInitShape<typeof PreviewChangeRequestSchema>) =>
      (await a.call(routes.previewChange, request)).preview!.previewToken
    await rejection(preview({ operation: Op.ENABLE_USER, input: { case: 'enableUser', value: at(5n) } }), 409, R.INVALID_USER_STATE)
    const disabled = await a.call(routes.disableUser, at(5n))
    expect(disabled.user?.status).toBe(UserStatus.DISABLED)
    await rejection(a.call(routes.disableUser, at(6n)), 409, R.INVALID_USER_STATE)
    await rejection(a.call(routes.revokeUserSessions, at(6n)), 409, R.INVALID_USER_STATE)
    await rejection(a.call(routes.resetPassword, at(6n)), 409, R.INVALID_USER_STATE)
    const enableToken = await preview({ operation: Op.ENABLE_USER, input: { case: 'enableUser', value: at(6n) } })
    await a.call(routes.enableUser, { id, change: { expectedVersion: 6n, previewToken: enableToken } })
    await a.call(routes.revokeUserSessions, at(7n))
    const reset = await a.call(routes.resetPassword, at(8n))
    expect(reset.user?.passwordSet).toBe(false)
    const end = await db.query('SELECT version,auth_version FROM users WHERE id=$1', [id])
    expect(end.rows).toEqual([{ version: '9', auth_version: '6' }])
    await verifyManagement(a, preview)
    await a.call(routes.logout, {})
    await rejection(a.call(routes.logout, {}), 401, R.SESSION_INVALID)
    for (const r of Object.values(routes)) {
      expect(calls.has(r.rpc.name + ':ok'), r.rpc.name).toBe(true)
      expect(calls.has(r.rpc.name + ':error'), r.rpc.name).toBe(true)
    }
    const credentialMethods = new Set(['Login', 'SetPassword'])
    expect(tested).toEqual(new Set(methods.filter(m => !credentialMethods.has(m.name)).map(m => m.name)))
    record('contract', { total: methods.length, protected: tested.size, outcomes: calls.size })
  }, 120_000)
})

async function send(
  method: string, path: string, raw: string | Buffer, expected: number, reason?: R,
  headers: Record<string, string | undefined> = {},
) {
  const body = Buffer.from(raw)
  const values: Record<string, string | undefined> = {
    accept: media, 'content-type': media, 'content-length': String(body.byteLength),
    origin, 'x-stone-client': 'web', ...headers,
  }
  for (const k of Object.keys(values)) if (values[k] === undefined) delete values[k]
  const response = await new Promise<{ status?: number; id?: string | string[]; text: string }>((resolve, reject) => {
    const req = request(origin + '/api/v1' + path, { method, headers: values }, res => {
      const chunks: Buffer[] = []
      res.on('data', chunk => chunks.push(chunk))
      res.on('end', () => resolve({ status: res.statusCode, id: res.headers['x-request-id'], text: Buffer.concat(chunks).toString() }))
    })
    req.on('error', () => reject(new Error('协议检查连接失败')))
    req.end(body)
  })
  expect(response.status).toBe(expected)
  expect(!!response.id).toBe(true)
  if (reason) {
    const error = fromJson(ApiErrorSchema, JSON.parse(response.text))
    expect(error.reason).toBe(reason)
    expect(error.code).toBe(expected)
    expect(error.requestId).toBe(response.id)
  }
  record('contract', { method, status: response.status, reason, requestId: String(response.id) })
}

describe('C02–C06 C09 · 原始传输边界及真实版本', () => {
  it('不允许媒体降级、无效操作编号及错误路径', async () => {
    for (const accept of [undefined, 'application/json']) {
      await send('GET', '/auth/me', '', 406, R.NOT_ACCEPTABLE, { accept })
    }
    for (const type of [undefined, 'application/json']) {
      await send('POST', '/auth/login', '{}', 415, R.UNSUPPORTED_MEDIA_TYPE, { 'content-type': type })
    }
    await send('POST', '/auth/logout', '{}', 400, R.INVALID_ARGUMENT, { 'x-client-request-id': 'invalid' })
    await send('GET', '/auth/me', '{}', 400, R.INVALID_ARGUMENT)
    await send('POST', '/auth/logout', '', 400, R.INVALID_ARGUMENT)
    await send('GET', '/no-such-route', '', 404, R.ROUTE_NOT_FOUND)
    await send('GET', '/auth/login', '', 405, R.METHOD_NOT_ALLOWED)
    await send('GET', '/users/not-a-uuid', '', 400, R.INVALID_ARGUMENT)
  })
  it('拒绝畸形输入和额外来源，实测 16 KiB 截止值与 int64 边界', async () => {
    const a = client()
    await a.login('admin', password)
    const headers = { cookie: a.cookie, 'x-csrf-token': a.csrf }
    const data = { username: 'wire.' + randomUUID().slice(0, 8), displayName: 'Wire' }
    const { user } = await a.call(routes.createUser, data)
    const id = user!.id
    const path = '/users/' + id
    await send('GET', '/users/' + randomUUID(), '', 404, R.TARGET_NOT_FOUND, headers)
    const normal = '{"displayName":"updated","expectedVersion":"1"}'
    for (const body of [
      '', '{', '[]', normal + '{}', '{"expectedVersion":"1","displayName":"A","displayName":"B"}',
      Buffer.from([123, 34, 0xff, 34, 58, 49, 125]), '{"expectedVersion":"1","displayName":123}',
      '{"expectedVersion":"1","displayName":null}', '{"expected_version":"1","email":""}',
      '{"expectedVersion":"1","display_name":"A"}', '{"expectedVersion":"1","other":""}',
      JSON.stringify({ change: JSON.parse(normal) }), JSON.stringify({ ...JSON.parse(normal), id }),
      ...['0', '-1', '01', '9223372036854775808', 1].map(expectedVersion => JSON.stringify({ expectedVersion, displayName: 'A' })),
    ]) await send('PATCH', path, body, 400, R.INVALID_ARGUMENT, headers)
    for (const param of ['role=USER_ROLE_ADMIN', 'expectedVersion=1', 'displayName=X']) {
      await send('PATCH', path + '?' + param, normal, 400, R.INVALID_ARGUMENT, headers)
    }
    for (const extra of [{ initialIdentity: 'INITIAL_IDENTITY_ADMIN' }, { reason: 'legacy' }, { permissions: [] }, { roles: [] }]) {
      await send('POST', '/users', JSON.stringify({ ...data, ...extra }), 400, R.INVALID_ARGUMENT, headers)
    }
    await send('PUT', path + '/platform-admin', '{}', 404, R.ROUTE_NOT_FOUND, headers)
    await send('PATCH', path, normal.padEnd(16_385), 413, R.PAYLOAD_TOO_LARGE, headers)
    expect((await a.call(routes.getUser, { id })).user?.version).toBe(1n)
    await send('PATCH', path, normal.padEnd(16_384), 200, undefined, { ...headers, 'content-type': media + '; charset=utf-8' })
    await db.query("UPDATE users SET version=9007199254740993,created_at='2026-01-01T17:15:12.567891Z' WHERE id=$1 AND version=2", [id])
    const read = (await a.call(routes.getUser, { id })).user!
    expect(read.version).toBe(9_007_199_254_740_993n)
    expect(read.createdAt?.nanos).toBe(567891000)
    expect(dateTime(read.createdAt)).toBe('2026-01-02 01:15:12')
    const changed = await a.call(routes.updateUser, { id, change: { expectedVersion: read.version, displayName: '大版本' } })
    expect(changed.user?.version).toBe(9_007_199_254_740_994n)
    const limit = 9_223_372_036_854_775_807n
    for (const [version, auth] of [[limit, 1n], [10n, limit]] as const) {
      await db.query('UPDATE users SET version=$1, auth_version=$2 WHERE id=$3', [version, auth, id])
      await rejection(a.call(routes.disableUser, { id, change: { expectedVersion: version } }), 409, R.VERSION_EXHAUSTED)
      const stored = await db.query('SELECT version,auth_version,status FROM users WHERE id=$1', [id])
      expect(stored.rows).toEqual([{ version: String(version), auth_version: String(auth), status: 'USER_STATUS_ENABLED' }])
    }
    await a.call(routes.logout, {})
  }, 30_000)
})


async function verifyManagement(
  a: ReturnType<typeof client>,
  preview: (data: MessageInitShape<typeof PreviewChangeRequestSchema>) => Promise<string>,
) {
  const { call } = a
  const reason = '隔离环境核对范围'
  const subject = async (name: string) => {
    const account = await call(routes.createUser, { username: name, displayName: name })
    const key = randomText()
    await client().call(routes.setPassword, { token: account.grant!.token, newPassword: key })
    return { kind: SubjectKind.USER, issuer: 'identity', id: account.user!.id }
  }
  const lin = await subject('contract.lin')
  const bai = await subject('contract.bai')
  const target = await subject('contract.target')
  const { roles } = await call(routes.listRoles, {})
  expect(roles.length).toBeGreaterThan(0)
  const projected = await call(routes.listRoles, { intent: Intent.CREATE, kind: SubjectKind.USER })
  expect(projected.roles).toEqual([])
  expect(projected.candidates.length).toBeGreaterThan(0)
  const { role } = await call(routes.createRole, { name: '契约读取员', description: '测试' })
  const id = role!.id
  const { role: updated } = await call(routes.updateRole, { id, change: { expectedVersion: 1n, description: '' } })
  expect(updated?.description).toBe('')
  const code = 'identity.user.read'
  const value = { id, change: { expectedVersion: 2n, reason, permissionCodes: [code] } }
  const previewToken = await preview({ operation: Op.SET_ROLE_PERMISSIONS, input: { case: 'setRolePermissions', value } })
  const configured = await call(routes.setRolePermissions, { id, change: { ...value.change, previewToken } })
  expect(configured.permissions.map(p => p.code)).toEqual([code])
  expect((await call(routes.getRole, { id })).role?.version).toBe(3n)
  expect((await call(routes.getRolePermissions, { id })).permissions.map(p => p.code)).toEqual([code])
  const clone = (await call(routes.copyRole, { id, change: { expectedVersion: 3n, name: '契约读取员副本' } })).role!
  expect(clone.status).toBe(RoleStatus.DISABLED)
  expect(clone.grantCount).toBe(0n)
  const at = (expectedVersion: bigint) => ({ id: clone.id, change: { expectedVersion, reason } })
  const withToken = (n: bigint, previewToken: string) => ({ id: clone.id, change: { ...at(n).change, previewToken } })
  await call(routes.enableRole, withToken(1n, await preview({ operation: Op.ENABLE_ROLE, input: { case: 'enableRole', value: at(1n) } })))
  await call(routes.disableRole, withToken(2n, await preview({ operation: Op.DISABLE_ROLE, input: { case: 'disableRole', value: at(2n) } })))
  await call(routes.deleteRole, withToken(3n, await preview({ operation: Op.DELETE_ROLE, input: { case: 'deleteRole', value: at(3n) } })))
  await rejection(call(routes.getRole, { id: clone.id }), 404, R.TARGET_NOT_FOUND)
  const list = await call(routes.listPermissions, { pageSize: 100 })
  const simulations = await call(routes.listPermissions, { intent: Intent.SIMULATE, kind: SubjectKind.USER, pageSize: 100 })
  expect(simulations.permissions).toEqual([])
  expect(simulations.candidates.map(p => p.code)).toContain(code)
  expect(list.permissions.map(p => p.code)).toContain(code)
  const intent = Intent.CREATE
  const request = { permissionCode: code, intent }
  const definitions = await call(routes.listScopeDefinitions, request)
  const ref = definitions.definitions.find(d => d.code === 'identity.user.by_id')!
  expect(definitions.definitions.map(d => d.code)).toContain('identity.user.all_accounts')
  const opt = await call(routes.listScopeOptions, { ...request, code: ref.code, scopeVersion: ref.version, keyword: 'contract.target' })
  expect(opt.options.map(o => o.value)).toEqual([target.id])
  const parameters: MessageInitShape<typeof ParametersSchema> = { value: { case: 'identifierList', value: { values: [target.id] } } }
  const { normalized } = await call(routes.validateScope, {
    code: ref.code, change: { ...request, parameters, scopeVersion: ref.version, subject: lin },
  })
  const candidates = await call(routes.listGrantSubjects, { kind: SubjectKind.USER, issuer: 'identity', intent, keyword: 'contract.lin' })
  expect(candidates.subjects.map(s => s.id)).toEqual([lin.id])
  const candidate = await call(routes.getRolePermissions, { id, intent, kind: SubjectKind.USER })
  expect(candidate.permissions).toEqual([])
  expect(candidate.role).toBeUndefined()
  expect(candidate.candidate?.id).toEqual(id)
  const rolePermissionId = candidate.candidates.find(p => p.code === code)!.rolePermissionId
  expect(rolePermissionId).toMatch(idPattern)
  const draft = { roleId: id, expectedRoleVersion: 3n, scopes: [
    { rolePermissionId, groups: [{ conditions: [normalized!] }] },
  ] }
  const newGrant = { subject: lin, draft, reason }
  const grant = (await call(routes.createGrant, {
    ...newGrant, previewToken: await preview({ operation: Op.CREATE_GRANT, input: { case: 'createGrant', value: newGrant } }),
  })).grant!
  expect((await call(routes.getGrant, { id: grant.id })).grant?.id).toBe(grant.id)
  const who = { kind: lin.kind, issuer: lin.issuer, subjectId: lin.id }
  expect((await call(routes.listGrants, { roleId: id, ...who })).total).toBe(1n)
  const access = await call(routes.getEffectivePermissions, who)
  expect(access.access?.actions.find(op => op.code === code)?.sources[0]?.grantId).toBe(grant.id)
  expect((await call(routes.getMyPermissions, {})).access?.actions.length).toBeGreaterThan(0)
  const inspect = async (id: string) => (await call(routes.inspectAccess, {
    subject: lin, permissionCode: code, targetRef: { domain: 'identity.user', id }, context: [],
  })).inspection!.decision
  expect(await inspect(target.id)).toBe(InspectionDecision.ALLOW)
  expect(await inspect(bai.id)).toBe(InspectionDecision.DENY)
  const edit = { intent: Intent.UPDATE, grantId: grant.id }
  const current = await call(routes.getRolePermissions, { id, ...edit })
  expect(current.candidate?.version).toBe(grant.currentRoleVersion)
  expect(grant.acceptedRoleVersion).toBe(3n)
  const locked = await call(routes.listGrantSubjects, { ...edit, kind: lin.kind, issuer: lin.issuer })
  expect(locked.subjects.map(s => s.id)).toEqual([lin.id])
  expect(locked.total).toBe(1n)
  const mismatch = await call(routes.listGrantSubjects, { ...edit, kind: lin.kind, issuer: lin.issuer, keyword: 'contract.bai' })
  expect(mismatch.total).toBe(0n)
  const editScope = { ...edit, permissionCode: code }
  const scopeDefs = await call(routes.listScopeDefinitions, editScope)
  const editOptions = await call(routes.listScopeOptions, {
    ...editScope, code: ref.code, scopeVersion: ref.version, keyword: 'contract.target',
  })
  expect(editOptions.options.map(o => o.value)).toEqual([target.id])
  const checked = await call(routes.validateScope, {
    code: ref.code, change: { ...editScope, parameters, scopeVersion: ref.version, subject: lin },
  })
  expect(checked.normalized).toEqual(normalized)
  const all = scopeDefs.definitions.find(d => d.code === 'identity.user.all')!
  const replacement = { case: 'draft' as const, value: { ...draft, validFrom: grant.validFrom,
    scopes: [{ rolePermissionId, groups: [{ conditions: [
      { scopeCode: all.code, scopeVersion: all.version, parameters: { value: { case: 'none' as const, value: {} } } },
    ] }] }] } }
  const replace = { id: grant.id, change: { expectedVersion: 1n, reason, replacement } }
  const replaceToken = await preview({ operation: Op.REPLACE_GRANT, input: { case: 'replaceGrant', value: replace } })
  await call(routes.replaceGrant, { id: grant.id, change: { ...replace.change, previewToken: replaceToken } })
  expect(await inspect(bai.id)).toBe(InspectionDecision.ALLOW)
  const change = (expectedVersion: bigint) => ({ id: grant.id, change: { expectedVersion, reason } })
  const requestWith = (expectedVersion: bigint, previewToken: string) => ({ id: grant.id, change: { expectedVersion, reason, previewToken } })
  await call(routes.suspendGrant, requestWith(2n, await preview({ operation: Op.SUSPEND_GRANT, input: { case: 'suspendGrant', value: change(2n) } })))
  expect(await inspect(bai.id)).toBe(InspectionDecision.DENY)
  await call(routes.resumeGrant, requestWith(3n, await preview({ operation: Op.RESUME_GRANT, input: { case: 'resumeGrant', value: change(3n) } })))
  const revoked = await call(routes.revokeGrant, requestWith(4n, await preview({ operation: Op.REVOKE_GRANT, input: { case: 'revokeGrant', value: change(4n) } })))
  expect(revoked.grant?.status).toBe(GrantStatus.REVOKED)
  const batch = { subjects: [lin, bai], draft, reason }
  const issued = await call(routes.batchCreateGrants, { ...batch,
    previewToken: await preview({ operation: Op.BATCH_CREATE_GRANTS, input: { case: 'batchCreateGrants', value: batch } }) })
  expect(issued.grants.map(g => g.subject?.id)).toEqual([lin.id, bai.id])
  const removal = { items: issued.grants.map(g => ({ id: g.id, expectedVersion: g.version })), reason }
  const removed = await call(routes.batchRevokeGrants, { ...removal,
    previewToken: await preview({ operation: Op.BATCH_REVOKE_GRANTS, input: { case: 'batchRevokeGrants', value: removal } }) })
  expect(removed.grants.map(g => g.status)).toEqual([GrantStatus.REVOKED, GrantStatus.REVOKED])
  const events = await call(routes.listAuthorizationAudits, { category: AuditCategory.AUTHORIZATION, batchId: removed.batchId })
  expect(events.total).toBe(2n)
  const detail = await call(routes.getAuthorizationAudit, { id: events.events[0]!.id })
  expect(detail.event?.batchId).toBe(removed.batchId)
}
