// @vitest-environment jsdom
import '@testing-library/jest-dom/vitest'
import { create } from '@bufbuild/protobuf'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'
import { PrivateSession } from '@/app/session'
import { BindingEditor, buildBindings, recipientRestrictions, validBindings } from '@/features/access/Bindings'
import { choice } from '@/features/access/values'
import { SubjectKind, SubjectSummarySchema, ParameterType } from '@/gen/identity/v1/permission_pb'
import { BindingCandidateSchema } from '@/gen/identity/v1/role_pb'
import { ConditionGroupSchema, Intent, ScopeDefinitionSchema } from '@/gen/identity/v1/scope_pb'
import { UserSchema } from '@/gen/identity/v1/user_pb'

afterEach(cleanup)

it('指定账号不能勾选同一批受权人，复制或更换主体后的旧选择须移除', () => {
  const user = create(UserSchema, { id: crypto.randomUUID() })
  const recipients = ['甲', '乙'].map(label => create(SubjectSummarySchema, {
    id: crypto.randomUUID(), kind: SubjectKind.USER, issuer: 'identity', label,
  }))
  const [first, second] = recipients
  const restricted = recipientRestrictions(recipients)
  const permission = create(BindingCandidateSchema, {
    rolePermissionId: crypto.randomUUID(), code: 'identity.user.read', scopeRequired: true,
  })
  const def = create(ScopeDefinitionSchema, {
    code: 'identity.user.by_id', version: 2, editorKey: 'identity.identifier_list',
    parameterType: ParameterType.IDENTIFIER_LIST,
    options: [...recipients.map(s => ({ value: s.id, label: s.label })), { value: crypto.randomUUID(), label: '丙' }],
  })
  const byCode = new Map([[permission.code, [def]]])
  const selected = choice(def.parameterType, [second!.id])
  const bindings = buildBindings([permission])
  bindings[0]!.groups = [create(ConditionGroupSchema, { conditions: [
    { scopeCode: def.code, scopeVersion: def.version, parameters: selected },
  ] })]
  const change = vi.fn()
  render(<QueryClientProvider client={new QueryClient()}>
    <PrivateSession.Provider value={{ epoch: 1, permissions: [], user, revision: '1' }}>
      <BindingEditor permissions={[permission]} bindings={bindings} purpose={{ intent: Intent.CREATE }}
        definitions={{ byCode, loading: false, failure: undefined }} restricted={restricted} change={change} />
    </PrivateSession.Provider>
  </QueryClientProvider>)
  expect(screen.getByRole('checkbox', { name: /甲/ })).toBeDisabled()
  expect(screen.getByRole('checkbox', { name: /乙/ })).toBeDisabled()
  expect(screen.getByRole('checkbox', { name: '丙' })).toBeEnabled()
  expect(screen.getByRole('alert')).toHaveTextContent('已选范围包含受权人本人')
  expect(validBindings([permission], bindings, byCode, restricted)).toBe(false)
  fireEvent.click(screen.getByRole('button', { name: '移除 乙' }))
  expect(change).toHaveBeenCalledOnce()
  expect(validBindings([permission], bindings, byCode, recipientRestrictions([first!]))).toBe(true)
  expect(restricted('sample.record.by_id')).toBeUndefined()
  const app = { ...second!, kind: SubjectKind.APPLICATION, issuer: 'sample' }
  expect(validBindings([permission], bindings, byCode, recipientRestrictions([app]))).toBe(true)
})
