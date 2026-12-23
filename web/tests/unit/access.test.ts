import { create } from '@bufbuild/protobuf'
import { timestampFromDate } from '@bufbuild/protobuf/wkt'
import { expect, it, vi } from 'vitest'
import { ParameterType as T, PermissionSchema, SubjectKind, SubjectSummarySchema } from '@/gen/identity/v1/permission_pb'
import { ConditionGroupSchema, ParametersSchema, ScopeDefinitionSchema, type Parameters } from '@/gen/identity/v1/scope_pb'
import { BindingCandidateSchema } from '@/gen/identity/v1/role_pb'
import { BindingMode } from '@/gen/identity/v1/grant_pb'
import { ChangeOperation } from '@/gen/identity/v1/authorization_pb'
import { buildBindings, draftScopes, validBindings } from '@/features/access/Bindings'
import { linkedSelection } from '@/features/access/Roles'
import { validReason } from '@/features/access/Review'
import { choice, decimal, instant, localTime, standardKey, subjectKey, supported, validParameters } from '@/features/access/values'
import { collect } from '@/features/access/Shared'
import { customEditor, extensions, register, type Extension } from '@/app/extensions'
import { landingPath, permitted, protectedPath } from '@/lib/navigation'
import { makeClient, routes } from '@/lib/client'

const zero = instant('2026-01-01T08:00:00')!
const values = new Map<T, Parameters>([
  [T.NONE, create(ParametersSchema, { value: { case: 'none', value: {} } })],
  [T.IDENTIFIER, choice(T.IDENTIFIER, ['标识'])],
  [T.IDENTIFIER_LIST, choice(T.IDENTIFIER_LIST, ['甲', '乙'])],
  [T.STRING, create(ParametersSchema, { value: { case: 'stringValue', value: '中文文本' } })],
  [T.STRING_LIST, choice(T.STRING_LIST, ['一', '二'])],
  [T.NUMBER, create(ParametersSchema, { value: { case: 'number', value: '0' } })],
  [T.NUMBER_RANGE, create(ParametersSchema, { value: { case: 'numberRange', value: { from: '-0.000001', until: '0' } } })],
  [T.BOOLEAN, create(ParametersSchema, { value: { case: 'boolean', value: false } })],
  [T.ENUM, choice(T.ENUM, ['A'])],
  [T.ENUM_LIST, choice(T.ENUM_LIST, ['A', 'B'])],
  [T.TIME_RANGE, create(ParametersSchema, { value: { case: 'timeRange', value: { from: zero, until: { ...zero, nanos: 1000 } } } })],
])
it('CT08 SC01 · 十一种标准参数逐项验证，不把空分支、false、0 和 NONE 混用', () => {
  expect(values.size).toBe(11)
  for (const [key, value] of values) {
    const definition = create(ScopeDefinitionSchema, { parameterType: key, editorKey: standardKey(key) })
    expect(supported(definition)).toBe(true)
    expect(validParameters(key)).toBe(false)
    for (const other of values.keys()) expect(validParameters(other, value)).toBe(key === other)
    expect(supported({ ...definition, editorKey: 'outside.missing' })).toBe(false)
  }
  const options = create(ScopeDefinitionSchema, { options: [{ value: 'A' }] })
  expect(validParameters(T.ENUM, choice(T.ENUM, ['B']), options)).toBe(false)
  expect(validParameters(T.ENUM_LIST, values.get(T.ENUM_LIST), options)).toBe(false)
  expect(validParameters(T.IDENTIFIER, choice(T.IDENTIFIER, ['界'.repeat(129)]))).toBe(false)
  const list = Array.from({ length: 101 }, (_, i) => String(i))
  expect(validParameters(T.IDENTIFIER_LIST, choice(T.IDENTIFIER_LIST, list.slice(0, 100)))).toBe(true)
  for (const items of [[], [''], ['a', 'a'], list]) expect(validParameters(T.IDENTIFIER_LIST, choice(T.IDENTIFIER_LIST, items))).toBe(false)
})

it('SC03 GR05 · 精确十进制、区间与 Unicode 事由', () => {
  for (const invalid of ['-0', '-0.000000', '+1', '1e9', '1.', '.1', '00', '1.0000000', '1000000000000']) expect(decimal(invalid)).toBeUndefined()
  expect(decimal('-999999999999.999999')).toBe(-999999999999999999n)
  expect(decimal('999999999999.999999')).toBe(999999999999999999n)
  expect(decimal('0.001', 2)).toBeUndefined()
  for (const until of ['1', '0']) {
    const range = create(ParametersSchema, { value: { case: 'numberRange', value: { from: '1', until } } })
    expect(validParameters(T.NUMBER_RANGE, range)).toBe(false)
  }
  expect(validReason('  ' + '🌕'.repeat(256) + '  ')).toBe(true)
  for (const invalid of [' ', '🌕'.repeat(257), '事由\n', 'a\u0000']) expect(validReason(invalid)).toBe(false)
})

it('CT06 GR07 · 上海时间、截止日次日零点和原始微秒精度', () => {
  const stored = { ...zero, nanos: 456789000 }
  expect(localTime(stored)).toBe('2026-01-01T08:00:00')
  expect(instant(localTime(stored), stored)).toBe(stored)
  expect(instant('2026-01-01T08:00', stored)).toBe(stored)
  expect(instant('2025-12-31', undefined, true)).toEqual(timestampFromDate(new Date('2025-12-31T16:00:00Z')))
  for (const bad of ['2026-02-29', '2026-01-01T24:00', '2026-01-01T12:61', '2026-01-01T12:00Z', '']) {
    expect(instant(bad)).toBeUndefined()
  }
})

it('UI03 RL07 · 101 项操作跨页载入，逐级增删依赖并阻止未登记操作', async () => {
  const items = Array.from({ length: 101 }, (_, i) => create(PermissionSchema, {
    code: 'test.' + i, dependencies: i ? ['test.' + (i - 1)] : [],
  }))
  const fetch = vi.fn(async (page: number) => ({ items: items.slice((page - 1) * 100, page * 100), total: 101n }))
  const permissions = await collect(fetch)
  expect(fetch).toHaveBeenCalledTimes(2)
  const added = linkedSelection([], 'test.100', permissions)
  expect(added.next).toHaveLength(101)
  expect(added.extra).toHaveLength(100)
  expect(linkedSelection(added.next, 'test.0', permissions).next).toHaveLength(0)
  expect(linkedSelection([], 'not.registered', permissions).next).toHaveLength(0)
  await expect(collect(async () => ({ items: [], total: 1n }))).rejects.toThrow()
})

it('UI04 UI05 GR04 · 复用条件必须全部匹配有效定义，缺失编辑器和超限不能提交', () => {
  const permission = create(BindingCandidateSchema, { rolePermissionId: crypto.randomUUID(), code: 'test.read', scopeRequired: true })
  const def = create(ScopeDefinitionSchema, { code: 'test.all', version: 1, editorKey: 'identity.none', parameterType: T.NONE })
  const definitions = new Map([[permission.code, [def]]])
  const blank = buildBindings([permission])[0]!
  expect(validBindings([permission], [blank], definitions)).toBe(false)
  const group = create(ConditionGroupSchema, { conditions: [{ scopeCode: def.code, scopeVersion: 1, parameters: values.get(T.NONE) }] })
  const valid = { ...blank, groups: [group] }
  expect(validBindings([permission], [valid], definitions)).toBe(true)
  expect(validBindings([permission], [{ ...valid, mode: BindingMode.GLOBAL }], definitions)).toBe(false)
  expect(validBindings([permission], [{ ...valid, groups: Array(11).fill(group) }], definitions)).toBe(false)
  expect(validBindings([permission], [{ ...valid, groups: [{ ...group, conditions: Array(9).fill(group.conditions[0]) }] }], definitions)).toBe(false)
  definitions.set(permission.code, [{ ...def, editorKey: 'unknown' }])
  expect(validBindings([permission], [valid], definitions)).toBe(false)
  definitions.set(permission.code, [{ ...def, version: 2 }])
  expect(validBindings([permission], [valid], definitions)).toBe(false)
  const global = { ...permission, scopeRequired: false }
  const fixed = buildBindings([global])[0]!
  expect(validBindings([global], [fixed], definitions)).toBe(true)
  expect(draftScopes([fixed, valid])).toEqual([{ rolePermissionId: permission.rolePermissionId, groups: [group] }])
  const next = { ...permission, rolePermissionId: crypto.randomUUID() }
  expect(validBindings([next], [valid], definitions)).toBe(false)
  expect(buildBindings([next], [valid])[0]?.groups).not.toEqual(valid.groups)
})

it('CT06 UI08 · 仅改期限不回传角色配置，大版本不丢失，自动复查为被动请求', async () => {
  const calls: RequestInit[] = []
  const beforeChange = vi.fn(async () => {})
  const request = makeClient({
    epoch: () => 0, csrf: () => 'unit', expired() {}, beforeChange,
    fetch: async (_, init) => { calls.push(init!); throw new Error('offline') },
  })
  const id = crypto.randomUUID()
  await expect(request(routes.previewChange, { operation: ChangeOperation.REPLACE_GRANT,
    input: { case: 'replaceGrant', value: { id, change: { expectedVersion: 9007199254740993n, replacement: { case: 'validity', value: { validFrom: zero } }, reason: '核验' } } },
  })).rejects.toMatchObject({ uncertain: false })
  expect(JSON.parse(String(calls[0]!.body)).replaceGrant.change).toEqual({
    validity: { validFrom: '2026-01-01T00:00:00Z' }, expectedVersion: '9007199254740993', reason: '核验',
  })
  expect(beforeChange).not.toHaveBeenCalled()
  await expect(request(routes.getMe, {}, undefined, true)).rejects.toThrow()
  expect(new Headers(calls[1]!.headers).get('X-Session-Refresh')).toBe('passive')
  await expect(request(routes.setRolePermissions, { id, change: { expectedVersion: 4n, permissionCodes: [], reason: '移除' } })).rejects.toMatchObject({ uncertain: true })
  expect(beforeChange).toHaveBeenCalledOnce()
  expect(JSON.parse(String(calls[2]!.body)).permissionCodes).toEqual([])
})

it('CT07 N06 · 空清单不打开模块，冻结后只接受匹配的命名空间、编辑器和主体', () => {
  const Page = () => null
  const module: Extension = { namespace: 'example', anyPermissions: ['example.read', 'example.create'], label: '独立页', Page,
    editors: { 'example.attr': { type: T.STRING, Component: Page } } }
  const definition = create(ScopeDefinitionSchema, { module: 'example', editorKey: 'example.attr', parameterType: T.STRING })
  expect(extensions()).toHaveLength(0)
  expect(permitted('/extensions/example', module.anyPermissions)).toBe(false)
  expect(() => register([module, module])).toThrow()
  expect(() => register([{ ...module, namespace: 'identity', anyPermissions: ['identity.self.read'] }])).toThrow()
  for (const anyPermissions of [[], ['other.read'], ['example.read', 'example.read']]) {
    expect(() => register([{ ...module, anyPermissions }])).toThrow()
  }
  expect(() => register([{ ...module, editors: { 'another.x': { type: T.STRING, Component: Page } } }])).toThrow()
  const list = { id: 'list', label: '列表', anyPermissions: ['example.read'] }
  const edit = { id: 'edit', label: '编辑', anyPermissions: ['example.create', 'example.read'] }
  for (const sections of [[], [list], [edit, edit], [{ ...edit, id: '../list' }], [{ ...edit, anyPermissions: ['other.read'] }]]) {
    expect(() => register([{ ...module, sections }])).toThrow()
  }
  register([{ ...module, sections: [list, edit] }])
  const root = '/extensions/example'
  expect(permitted(root + '/list', ['example.read'])).toBe(true)
  expect(permitted(root + '/list', ['example.create'])).toBe(false)
  expect(landingPath(root + '/list', ['example.create'])).toBe(root)
  expect(landingPath(root + '/edit', ['example.create'])).toBe(root + '/edit')
  expect(Object.isFrozen(extensions()[0]?.sections?.[0]?.anyPermissions)).toBe(true)
  for (const path of ['/list/extra', '/missing', '/list/', '/%2e%2e']) expect(protectedPath(root + path)).toBe(false)
  for (const code of module.anyPermissions) expect(permitted('/extensions/example', [code])).toBe(true)
  expect(permitted('/extensions/example', [])).toBe(false)
  expect(customEditor(definition)).toBe(Page)
  expect(customEditor({ ...definition, parameterType: T.ENUM })).toBeUndefined()
  expect(customEditor({ ...definition, module: 'other' })).toBeUndefined()
  expect(() => register([])).toThrow()
  const subject = create(SubjectSummarySchema, { kind: SubjectKind.APPLICATION, issuer: 'one', id: 'shared/alpha+%' })
  expect(subjectKey(subject)).not.toBe(subjectKey({ ...subject, issuer: 'two' }))
})
