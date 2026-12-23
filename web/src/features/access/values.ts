import { create } from '@bufbuild/protobuf'
import { timestampFromDate, type Timestamp } from '@bufbuild/protobuf/wkt'
import { ParameterType, type SubjectSummary } from '@/gen/identity/v1/permission_pb'
import { ParametersSchema, type Condition, type Parameters, type ScopeDefinition } from '@/gen/identity/v1/scope_pb'
import { customEditor } from '@/app/extensions'
import { dateTime } from '@/lib/utils'

export const subjectRef = ({ kind, issuer, id }: SubjectSummary) => ({ kind, issuer, id })
export const subjectKey = (item: SubjectSummary) => JSON.stringify([item.kind, item.issuer, item.id])

export function localTime(value?: Timestamp) {
  return value ? dateTime(value).replace(' ', 'T') : ''
}

// Form values are explicitly in Asia/Shanghai. Keep the original microseconds
// when an existing timestamp is displayed unchanged in a seconds-only control.
export function instant(local: string, original?: Timestamp, inclusiveDate = false) {
  if (!local || !/^\d{4}-\d\d-\d\d(?:T\d\d:\d\d(?::\d\d)?)?$/.test(local)) return undefined
  const date = new Date(local.slice(0, 10))
  if (!Number.isFinite(date.getTime()) || date.toISOString().slice(0, 10) !== local.slice(0, 10)
      || local.startsWith('0000') || Number(local.slice(11, 13)) > 23) return undefined
  if (original && localTime(original).slice(0, 16) === local.slice(0, 16)
      && (localTime(original).slice(17) === (local.slice(17) || '00'))) return original
  const value = new Date(local + (local.length === 10 ? 'T00:00:00' : '') + '+08:00')
  if (!Number.isFinite(value.getTime())) return undefined
  if (inclusiveDate) value.setUTCDate(value.getUTCDate() + 1)
  return timestampFromDate(value)
}

export function standardKey(type: ParameterType): string | undefined {
  const name = Object.entries(ParameterType).find(([, v]) => v === type)?.[0]
  return name && type !== ParameterType.UNSPECIFIED ? 'identity.' + name.toLowerCase() : undefined
}

export const supported = (definition: ScopeDefinition) =>
  definition.editorKey === standardKey(definition.parameterType) || !!customEditor(definition)

export function textValue(parameters?: Parameters) {
  const branch = parameters?.value
  switch (branch?.case) {
    case 'none': return ''
    case 'identifierList':
    case 'stringList':
    case 'enumList': return branch.value.values.join('、')
    case 'numberRange': return `[${branch.value.from}, ${branch.value.until})`
    case 'timeRange': return `[${dateTime(branch.value.from)}, ${dateTime(branch.value.until)}) 上海时间`
    case 'boolean': return branch.value ? '是' : '否'
    default: return branch?.value ?? '未配置'
  }
}

export function describe(condition: Condition) {
  const text = textValue(condition.parameters)
  return condition.scopeCode + ' v' + condition.scopeVersion + (text ? ' ' + text : '')
}

export function decimal(value: string, precision = 6): bigint | undefined {
  if (!/^-?(?:0|[1-9]\d{0,11})(?:\.\d{1,6})?$/.test(value)) return
  const [integer, part = ''] = value.replace('-', '').split('.')
  if (part.length > precision) return
  const fixed = BigInt(integer! + part.padEnd(6, '0'))
  if (value.startsWith('-')) return fixed === 0n ? undefined : -fixed
  return fixed
}

export function selection(parameters?: Parameters) {
  const entry = parameters?.value
  switch (entry?.case) {
    case 'identifierList':
    case 'enumList':
    case 'stringList': return entry.value.values
    case 'identifier':
    case 'enumValue': return [entry.value]
    default: return []
  }
}

export function choice(type: ParameterType, values: string[]) {
  switch (type) {
    case ParameterType.IDENTIFIER: return create(ParametersSchema, { value: { case: 'identifier', value: values[0] ?? '' } })
    case ParameterType.IDENTIFIER_LIST: return create(ParametersSchema, { value: { case: 'identifierList', value: { values } } })
    case ParameterType.ENUM: return create(ParametersSchema, { value: { case: 'enumValue', value: values[0] ?? '' } })
    case ParameterType.ENUM_LIST: return create(ParametersSchema, { value: { case: 'enumList', value: { values } } })
    case ParameterType.STRING_LIST: return create(ParametersSchema, { value: { case: 'stringList', value: { values } } })
    default: throw new Error('该参数不是选项')
  }
}

export function validParameters(type: ParameterType, parameters?: Parameters, definition?: ScopeDefinition) {
  const value = parameters?.value
  if (!value?.case) return false
  const constraints = definition?.constraints
  const validText = (text: string, max: number) => !!text.trim() && [...text].length <= max && !/[\p{Cc}\p{Cs}\p{Zl}\p{Zp}]/u.test(text)
  const validEnum = (text: string) => validText(text, 128) &&
    (!definition?.options.length || !!constraints?.searchable || definition.options.some(option => option.value === text))
  const validNumber = (text: string) => {
    const fixed = decimal(text, constraints?.precision ?? 6)
    return fixed !== undefined && (!constraints?.minimum || fixed >= decimal(constraints.minimum)!)
      && (!constraints?.maximum || fixed <= decimal(constraints.maximum)!)
  }
  switch (type) {
    case ParameterType.NONE: return value.case === 'none'
    case ParameterType.BOOLEAN: return value.case === 'boolean'
    case ParameterType.STRING: return value.case === 'stringValue' && validText(value.value, 256)
    case ParameterType.IDENTIFIER: return value.case === 'identifier' && validText(value.value, 128)
    case ParameterType.ENUM: return value.case === 'enumValue' && validEnum(value.value)
    case ParameterType.NUMBER: return value.case === 'number' && validNumber(value.value)
    case ParameterType.NUMBER_RANGE: return value.case === 'numberRange' && validNumber(value.value.from)
      && validNumber(value.value.until) && decimal(value.value.from)! < decimal(value.value.until)!
    case ParameterType.TIME_RANGE: {
      if (value.case !== 'timeRange' || !value.value.from || !value.value.until) return false
      const { from, until } = value.value
      return from.seconds < until.seconds || (from.seconds === until.seconds && from.nanos < until.nanos)
    }
    case ParameterType.ENUM_LIST:
    case ParameterType.IDENTIFIER_LIST:
    case ParameterType.STRING_LIST: {
      const items = selection(parameters)
      if ((type === ParameterType.ENUM_LIST && value.case !== 'enumList') ||
          (type === ParameterType.IDENTIFIER_LIST && value.case !== 'identifierList') ||
          (type === ParameterType.STRING_LIST && value.case !== 'stringList')) return false
      return items.length >= (constraints?.minimumCount || 1) && items.length <= Math.min(100, constraints?.maximumCount || 100)
        && new Set(items).size === items.length && items.every(item => type === ParameterType.ENUM_LIST
          ? validEnum(item) : validText(item, type === ParameterType.STRING_LIST ? 256 : 128))
    }
    default: return false
  }
}
