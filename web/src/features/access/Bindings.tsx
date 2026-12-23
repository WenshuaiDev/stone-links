import { useId, useState } from 'react'
import { create } from '@bufbuild/protobuf'
import { useQueries } from '@tanstack/react-query'
import { IconCopy, IconPlus } from '@tabler/icons-react'
import { api, useIdentityKey } from '@/app/session'
import { Problem } from '@/components/Feedback'
import { Button } from '@/components/ui'
import { BindingMode, BindingSchema, type Binding } from '@/gen/identity/v1/grant_pb'
import type { BindingCandidate } from '@/gen/identity/v1/role_pb'
import { ParameterType, SubjectKind, type SubjectSummary } from '@/gen/identity/v1/permission_pb'
import { ConditionGroupSchema, ConditionSchema, ParametersSchema, type Condition, type ScopeDefinition } from '@/gen/identity/v1/scope_pb'
import { routes } from '@/lib/client'
import { ParameterEditor, type BindingIntent } from './Editors'
import { collect } from './Shared'
import { describe, selection, subjectRef, supported, validParameters } from './values'

export function useDefinitions(permissions: BindingCandidate[], purpose: BindingIntent) {
  const identity = useIdentityKey()
  const scoped = permissions.filter(p => p.scopeRequired)
  const queries = useQueries({
    queries: scoped.map(({ code }) => ({
      queryKey: ['definitions', ...identity, code, purpose],
      queryFn: ({ signal }: { signal: AbortSignal }) => collect<ScopeDefinition>(async page => {
        const data = await api(routes.listScopeDefinitions, { page, pageSize: 100, ...purpose, permissionCode: code }, signal, true)
        return { items: data.definitions, total: data.total }
      }),
    })),
  })
  const available = new Set(permissions.map(p => p.code))
  const byCode = new Map(scoped.map((p, i) => [p.code,
    (queries[i]?.data ?? []).filter(d => !d.requiresPermission || available.has(d.requiresPermission)),
  ]))
  return { byCode, loading: queries.some(q => q.isPending), failure: queries.find(q => q.isError) }
}

function blank() {
  return create(ConditionGroupSchema, { conditions: [{}] })
}

function slots(defs: ScopeDefinition[]) {
  const names = [...new Set(defs.map(d => d.groupSlot).filter(Boolean))]
  // A fixed condition leads each row, followed by the selectable ranges.
  const choices = (name: string) => defs.filter(d => d.groupSlot === name).length
  return names.sort((a, b) => choices(a) - choices(b))
}
function limit(defs: ScopeDefinition[]) {
  return Math.min(10, ...defs.map(d => d.maxGroups || 10))
}

export function buildBindings(permissions: BindingCandidate[], initial: Binding[] = []) {
  return permissions.map(permission => {
    const old = initial.find(b => b.rolePermissionId === permission.rolePermissionId && b.permissionCode === permission.code)
    return old ?? create(BindingSchema, {
      rolePermissionId: permission.rolePermissionId, permissionCode: permission.code,
      mode: permission.scopeRequired ? BindingMode.SCOPED : BindingMode.GLOBAL,
      groups: permission.scopeRequired ? [blank()] : [],
    })
  })
}

// The draft carries only scoped association IDs and their restrictions.
// Action codes, global permissions and versions come from the chosen role.
export function draftScopes(bindings: Binding[]) {
  return bindings.filter(b => b.mode === BindingMode.SCOPED)
    .map(({ rolePermissionId, groups }) => ({ rolePermissionId, groups }))
}

// R27 cannot infer the receiver(s) of a new grant. Do not put them in
// the shared options cache or send them as additional request fields.
export function recipientRestrictions(subjects: SubjectSummary[]) {
  const users = new Set(subjects.filter(s => s.kind === SubjectKind.USER && s.issuer === 'identity').map(s => s.id))
  return (scopeCode: string) => scopeCode === 'identity.user.by_id' ? users : undefined
}

type Restrictions = ReturnType<typeof recipientRestrictions>

export function validBindings(permissions: BindingCandidate[], bindings: Binding[], definitions: Map<string, ScopeDefinition[]>,
  restricted?: Restrictions) {
  if (!bindings.length || bindings.length !== permissions.length) return false
  return bindings.every((b, i) => {
    const permission = permissions[i]
    if (!permission || !b.rolePermissionId || permission.rolePermissionId !== b.rolePermissionId || permission.code !== b.permissionCode) return false
    if (!permission.scopeRequired) return b.mode === BindingMode.GLOBAL && b.groups.length === 0
    const defs = definitions.get(permission.code) ?? []
    const required = slots(defs)
    return b.mode === BindingMode.SCOPED && b.groups.length > 0 && b.groups.length <= limit(defs) && b.groups.every(group =>
      group.conditions.length > 0 && group.conditions.length <= 8 &&
      (!required.length || (required.length === group.conditions.length && required.every(slot =>
        group.conditions.some(c => defs.some(d => d.code === c.scopeCode && d.groupSlot === slot))))) &&
      new Set(group.conditions.map(c => c.scopeCode)).size === group.conditions.length &&
      group.conditions.every(c => {
        const d = defs.find(d => d.code === c.scopeCode && d.version === c.scopeVersion)
        if (d?.standalone && group.conditions.length !== 1) return false
        if (d?.requiresPermission && !permissions.some(other => other.code === d.requiresPermission)) return false
        const unavailable = restricted?.(c.scopeCode)
        if (unavailable && selection(c.parameters).some(id => unavailable.has(id))) return false
        return !!d && supported(d) && validParameters(d.parameterType, c.parameters, d)
      }))
  })
}

export async function validateBindings(bindings: Binding[], purpose: BindingIntent, subjects: SubjectSummary[],
  failed: (location: string, error: unknown) => void, signal: AbortSignal) {
  // R28 gives field-level feedback. R39 validates the entire batch, including
  // every receiver and each dependency against a single consistent state.
  const subject = subjects.length === 1 ? subjectRef(subjects[0]!) : undefined
  const descriptions: string[] = []
  for (const binding of bindings) {
    for (const [groupIndex, group] of binding.groups.entries()) {
      for (const [index, leaf] of group.conditions.entries()) {
        const location = binding.permissionCode + ' · 第 ' + (groupIndex + 1) + ' 组 · 条件 ' + (index + 1)
        try {
          const response = await api(routes.validateScope, { code: leaf.scopeCode, change: {
            ...purpose, permissionCode: binding.permissionCode, scopeVersion: leaf.scopeVersion, parameters: leaf.parameters, subject,
          } }, signal)
          descriptions.push([location, response.description, ...response.warnings].join('　'))
        } catch (e) {
          if (!signal.aborted) failed(location, e)
          return
        }
      }
    }
  }
  return descriptions
}

export function BindingSummary({ bindings }: { bindings: Binding[] }) {
  return <div className="list-group list-group-sm text-break empty:hidden">
    {bindings.map(b => <div key={b.permissionCode} className="list-group-item">
      <strong>{b.permissionCode}</strong>
      {b.mode === BindingMode.GLOBAL ? <div>全局操作</div> : b.groups.map((group, i) =>
        <div key={i}>{i ? '或 ' : ''}（{group.conditions.map(describe).join(' 且 ')}）</div>)}
    </div>)}
  </div>
}

function ConditionEditor({ leaf, index, slot, definitions, taken, code, purpose, unavailable, change, remove }: {
  leaf: Condition; index: number; definitions: ScopeDefinition[]; taken: string[]
  code: string; slot?: string; purpose: BindingIntent; unavailable?: ReadonlySet<string>; change(v: Condition): void; remove?(): void
}) {
  const errorId = useId()
  const definition = definitions.find(d => d.code === leaf.scopeCode && d.version === leaf.scopeVersion)
  const invalid = !!(leaf.scopeCode && !definition)
  return <div className="grant-condition space-y-3" data-slot-name={slot}>
    <div className="d-flex flex-wrap align-items-end gap-2">
      <label className="min-w-0 flex-[1_1_13rem]">
        <span className="form-label">{index ? '且 · ' : ''}{slot || '条件 ' + (index + 1)}</span>
        <select className={invalid ? 'form-select is-invalid' : 'form-select'} aria-invalid={invalid} aria-describedby={invalid ? errorId : undefined} value={definition?.code ?? ''} onChange={e => {
          const d = definitions.find(v => v.code === e.target.value)!
          change(create(ConditionSchema, { scopeCode: d.code, scopeVersion: d.version,
            parameters: d.parameterType === ParameterType.NONE ? create(ParametersSchema, { value: { case: 'none', value: {} } }) : undefined,
          }))
        }}>
          <option value="" disabled>选择范围</option>
          {definitions.map(d => <option value={d.code} key={d.code} disabled={taken.includes(d.code) || (!!taken.length && d.standalone)}>
            {d.name}{d.dynamic ? ' · 动态' : ''}{supported(d) ? '' : ' · 缺少编辑器'}
          </option>)}
        </select>
      </label>
      {remove && <Button size="sm" variant="link" className="text-danger" onClick={remove}>移除条件</Button>}
    </div>
    {invalid && <p id={errorId} role="alert" className="alert alert-warning">原范围已失效，必须重新选择。</p>}
    {definition && <>
      {(definition.description || definition.dynamic) && <div className="form-hint">{definition.description}{definition.dynamic && ' 新增对象满足条件时自动纳入。'}</div>}
      <ParameterEditor key={definition.code} definition={definition} value={leaf.parameters}
        change={parameters => change({ ...leaf, parameters })} permissionCode={code} purpose={purpose} unavailable={unavailable} />
      {leaf.parameters && !validParameters(definition.parameterType, leaf.parameters, definition) &&
        <p className="alert alert-warning">参数不符合范围要求，请检查数量、格式和上下界。</p>}
    </>}
  </div>
}

export function BindingEditor({ permissions, bindings, purpose, definitions, restricted, change }: {
  permissions: BindingCandidate[]; bindings: Binding[]; purpose: BindingIntent
  definitions: ReturnType<typeof useDefinitions>; restricted?: Restrictions; change(values: Binding[]): void
}) {
  const [reuse, setReuse] = useState<Record<string, string>>({})
  const update = (index: number, binding: Binding) => change(bindings.map((b, i) => i === index ? binding : b))
  return <>
    {definitions.loading && <p role="status">正在加载范围定义…</p>}
    {definitions.failure && <Problem error={definitions.failure.error} onRetry={() => definitions.failure?.refetch()} />}
    {permissions.some(p => p.scopeRequired) && <div className="text-secondary">组内条件须同时满足，组间满足任一组即可。写入须在同一授权的读取范围内。</div>}
    {bindings.map((binding, i) => {
      const p = permissions[i]!
      const defs = definitions.byCode.get(p.code) ?? []
      const required = slots(defs)
      const updateGroup = (index: number, conditions: Condition[]) =>
        update(i, { ...binding, groups: binding.groups.map((g, j) => index === j ? { ...g, conditions } : g) })
      const sources = permissions.filter(op => op.code !== p.code && p.scopeDomain && op.scopeDomain === p.scopeDomain &&
        definitions.byCode.get(op.code)?.every(d => defs.some(x => x.code === d.code && x.groupSlot === d.groupSlot)))
      return <fieldset key={p.code} aria-label={p.code} className="form-fieldset grant-binding space-y-3 text-break">
        <legend className="form-label">{p.name} · {p.scopeDomain || '全局操作'}</legend>
        <div className="text-secondary">{p.code}</div>
        {p.scopeRequired && <>
          {!definitions.loading && !definitions.failure && !defs.length && <p role="alert" className="alert alert-warning">当前角色没有可用范围，请检查前置权限。</p>}
          {!!required.length && <div className="alert alert-info">每组须同时指定{required.join('和')}，不同组之间不交叉匹配。</div>}
          {limit(defs) === 1 && defs.length === 1 && !binding.groups[0]?.conditions[0]?.scopeCode && <div className="text-secondary">{defs[0]?.description}</div>}
          {!!sources.length && <div className="d-flex flex-wrap align-items-center gap-2">
            <select className="form-select w-auto mw-100" aria-label="复用范围来源" value={reuse[p.code] ?? ''}
              onChange={e => setReuse({ ...reuse, [p.code]: e.target.value })}>
              <option value="">选择同类操作</option>
              {sources.map(s => <option key={s.code} value={s.code}>{s.name}</option>)}
            </select>
            <Button disabled={!reuse[p.code]} variant="outline" className="mw-100 text-wrap" onClick={() => {
              const source = bindings.find(b => b.permissionCode === reuse[p.code])
              if (source) update(i, { ...binding, groups: source.groups })
            }}><IconCopy className="icon" />复制范围并覆盖本项</Button>
          </div>}
          {binding.groups.map((g, j) => <div className="space-y-2" key={j}>
            <div className="d-flex align-items-center flex-wrap justify-content-between gap-3"><h3 className="h4 mb-0">{j ? '或 · ' : ''}第 {j + 1} 组</h3>
              <Button size="sm" variant="link" className="text-danger" onClick={() => update(i, { ...binding, groups: binding.groups.filter((_, n) => n !== j) })}>删除组</Button></div>
            {required.length ? required.map((slot, k) => {
              const options = defs.filter(d => d.groupSlot === slot)
              const leaf = g.conditions.find(c => options.some(d => d.code === c.scopeCode))
              return <ConditionEditor key={slot} slot={slot} index={k} leaf={leaf ?? create(ConditionSchema)} definitions={options}
                code={p.code} purpose={purpose} taken={[]} change={v => updateGroup(j, [
                  ...g.conditions.filter(c => c.scopeCode && c !== leaf), v,
                ])} />
            }) : g.conditions.map((leaf, k) => <ConditionEditor leaf={leaf} index={k} definitions={defs} code={p.code} purpose={purpose} key={k}
              unavailable={restricted?.(leaf.scopeCode)}
              taken={g.conditions.filter((_, n) => n !== k).map(c => c.scopeCode)}
              change={v => updateGroup(j, g.conditions.map((c, n) => n === k ? v : c))}
              remove={() => updateGroup(j, g.conditions.filter((_, n) => n !== k))} />)}
            {!required.length && <Button size="sm" variant="outline" disabled={g.conditions.length >= Math.min(8, defs.length) ||
              g.conditions.some(c => defs.some(d => d.code === c.scopeCode && d.standalone))}
              onClick={() => updateGroup(j, [...g.conditions, create(ConditionSchema)])}><IconPlus className="icon" />添加条件（且）</Button>}
          </div>)}
          <Button size="sm" variant="outline" disabled={binding.groups.length >= limit(defs)}
            onClick={() => update(i, { ...binding, groups: [...binding.groups, blank()] })}><IconPlus className="icon" />添加条件组（或）</Button>
        </>}
      </fieldset>
    })}
  </>
}
