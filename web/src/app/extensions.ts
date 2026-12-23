import type { ComponentType } from 'react'
import { ParameterType } from '@/gen/identity/v1/permission_pb'
import type { Parameters, ScopeDefinition } from '@/gen/identity/v1/scope_pb'

export interface ScopeEditorProps {
  definition: ScopeDefinition
  value?: Parameters
  change(value: Parameters): void
}

export type Extension = Readonly<{
  namespace: string
  label: string
  anyPermissions: readonly string[]
  Page: ComponentType
  issuers?: readonly string[]
  editors?: Readonly<Record<string, { type: ParameterType; Component: ComponentType<ScopeEditorProps> }>>
}>

// A deployment may replace the composition root. Nothing in the catalog is
// interpreted as a component path. Resolve all keys before creating routes.
let installed: readonly Extension[] = []
let started = false
export function register(modules: readonly Extension[]) {
  if (started) throw new Error('模块清单已冻结')
  const seen = new Set(['identity', 'common', 'system'])
  const keyPattern = /^[a-z][a-z0-9_]{0,31}(?:\.[a-z][a-z0-9_]{0,31})+$/
  for (const module of modules) {
    if (seen.has(module.namespace) || !/^[a-z][a-z0-9_]{0,31}$/.test(module.namespace)
      || !module.label.trim() || !module.Page || !module.anyPermissions?.length
      || new Set(module.anyPermissions).size !== module.anyPermissions.length
      || module.anyPermissions.some(code => !keyPattern.test(code) || code.length > 128 ||
        !code.startsWith(module.namespace + '.'))) throw new Error('模块或操作无效 ' + module.namespace)
    seen.add(module.namespace)
    for (const [key, editor] of Object.entries(module.editors ?? {})) {
      if (!key.startsWith(module.namespace + '.') || key.length > 128 || !keyPattern.test(key)
        || editor.type === ParameterType.UNSPECIFIED || !Object.values(ParameterType).some(v => v === editor.type) || !editor.Component) {
        throw new Error('编辑器登记无效 ' + key)
      }
    }
  }
  installed = Object.freeze(modules.map(m => Object.freeze({
    ...m, anyPermissions: Object.freeze([...m.anyPermissions]), issuers: Object.freeze([...(m.issuers ?? [])]),
    editors: Object.freeze(Object.fromEntries(Object.entries(m.editors ?? {}).map(([key, editor]) => [key, Object.freeze({ ...editor })]))),
  })))
  started = true
}

export const extensions = () => installed
export const issuers = () => Array.from(new Set(installed.flatMap(m => m.issuers ?? [])))
export function customEditor(definition: ScopeDefinition) {
  const editor = installed.find(m => m.namespace === definition.module)?.editors?.[definition.editorKey]
  return editor?.type === definition.parameterType ? editor.Component : undefined
}
