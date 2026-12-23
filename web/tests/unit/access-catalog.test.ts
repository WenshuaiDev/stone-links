import { create } from '@bufbuild/protobuf'
import { expect, it } from 'vitest'
import { ParameterType, PermissionSchema } from '@/gen/identity/v1/permission_pb'
import { BindingCandidateSchema } from '@/gen/identity/v1/role_pb'
import { ConditionGroupSchema, ScopeDefinitionSchema } from '@/gen/identity/v1/scope_pb'
import { buildBindings, draftScopes, validBindings } from '@/features/access/Bindings'
import { linkedSelection, missingEntrance } from '@/features/access/Roles'

const view = 'archive.view'
const entry = 'archive.entry'
const file = 'archive.file'
const dependencies = [view, entry].map(permissionCode => ({ permissionCode, scopeCode: permissionCode + '.source', sameGrant: true }))

it('K01 K02 · 条件入口保留显式选择，最后一个入口移除时同步撤掉下游', () => {
  const readFile = create(PermissionSchema, { code: file, conditionalDependencies: [
    ...dependencies, { permissionCode: 'archive.history', purpose: '读取旧版', sameGrant: true },
  ] })
  const all = [create(PermissionSchema, { code: view }), create(PermissionSchema, { code: entry }), readFile]
  const add = linkedSelection([], file, all)
  expect(add.next).toEqual([file])
  expect(missingEntrance(readFile, new Set(add.next))).toBe(true)
  expect(missingEntrance(readFile, new Set(['archive.history']))).toBe(true)
  for (const code of [view, entry]) expect(missingEntrance(readFile, new Set([code]))).toBe(false)
  const remove = linkedSelection([entry, view, file], view, all)
  expect(remove.next).toEqual([entry, file])
  expect(linkedSelection(remove.next, entry, all).extra).toEqual([file])
})

it('A04 A06 · 只提交受限动作的当前关联，拒绝错入口和多个资料来源', () => {
  const permissions = [view, file].map(code => create(BindingCandidateSchema, {
    rolePermissionId: crypto.randomUUID(), code, scopeRequired: code === file,
  }))
  const definitions = new Map([[file, dependencies.map(d => create(ScopeDefinitionSchema, {
    requiresPermission: d.permissionCode, code: d.scopeCode, standalone: true, maxGroups: 1,
    version: 1, editorKey: 'identity.none', parameterType: ParameterType.NONE,
  }))]])
  const groups = dependencies.map(d => create(ConditionGroupSchema, {
    conditions: [{ scopeCode: d.scopeCode, scopeVersion: 1, parameters: { value: { case: 'none', value: {} } } }],
  }))
  const bindings = buildBindings(permissions)
  const valid = (...items: typeof groups) => {
    bindings[1]!.groups = items
    return validBindings(permissions, bindings, definitions)
  }
  expect(valid(groups[1]!)).toBe(false)
  expect(valid(...groups)).toBe(false)
  expect(valid(create(ConditionGroupSchema, { conditions: groups.flatMap(g => g.conditions) }))).toBe(false)
  expect(valid(groups[0]!)).toBe(true)
  expect(draftScopes(bindings)).toEqual([{ rolePermissionId: permissions[1]!.rolePermissionId, groups: [groups[0]] }])
})
