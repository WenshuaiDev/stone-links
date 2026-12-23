import { useId, useRef, useState } from 'react'
import { create } from '@bufbuild/protobuf'
import { Search as SearchIcon, X } from 'lucide-react'
import { customEditor, issuers, type ScopeEditorProps } from '@/app/extensions'
import { useUser } from '@/app/session'
import { Button } from '@/components/ui'
import { FormGrid } from '@/components/layout'
import { Empty, Pagination, SelectionBar, usePageCorrection } from '@/components/list'
import { ParameterType as T, SubjectKind, type SubjectSummary } from '@/gen/identity/v1/permission_pb'
import { Intent, ParametersSchema, type ScopeOption } from '@/gen/identity/v1/scope_pb'
import { idPattern, routes } from '@/lib/client'
import { keywordSchema } from '@/lib/validation'
import { firstPage, Result, useRead } from './Shared'
import { choice, instant, localTime, selection, subjectKey, supported, validParameters } from './values'

export function Search({ label, query }: { label: string; query(value: string): void }) {
  const [value, enter] = useState('')
  const [problem, set] = useState('')
  const id = useId()
  const input = useRef<HTMLInputElement>(null)
  return <form className="space-y-2" role="search" aria-label={label} onSubmit={e => {
    e.preventDefault()
    const parsed = keywordSchema.safeParse(value)
    if (!parsed.success) { set(parsed.error.issues[0]!.message); input.current?.focus(); return }
    set('')
    query(parsed.data)
  }}>
    <div className="flex items-center gap-2"><input type="search" aria-label={label} placeholder={label}
      ref={input} aria-invalid={!!problem} aria-describedby={problem ? id : undefined}
      autoComplete="off" value={value} onChange={e => { set(''); enter(e.target.value) }} />
      <Button type="submit" variant="outline"><SearchIcon />搜索</Button></div>
    {problem && <p className="note" role="alert" id={id}>{problem}</p>}
  </form>
}

function Removable({ text, remove }: { text: string; remove(): void }) {
  return <span className="tag bg-primary/7 text-primary">{text}
    <button type="button" className="grid size-11 shrink-0 cursor-pointer place-items-center rounded-md hover:bg-primary/10" aria-label={'移除 ' + text} onClick={remove}><X size={16} /></button>
  </span>
}

export function SubjectPicker({ selected, change, intent = Intent.CREATE }: {
  selected: SubjectSummary[]; change(values: SubjectSummary[]): void; intent?: typeof Intent.CREATE | typeof Intent.INSPECT | typeof Intent.SIMULATE
}) {
  const actor = useUser()
  const inspect = intent === Intent.INSPECT || intent === Intent.SIMULATE
  const [kind, chooseKind] = useState<SubjectKind>(selected[0]?.kind ?? SubjectKind.USER)
  const [issuer, chooseIssuer] = useState(selected[0]?.issuer ?? 'identity')
  const [keyword, search] = useState('')
  const [paging, setPage] = useState(firstPage)
  const providers = issuers()
  const query = useRead(routes.listGrantSubjects, { ...paging, kind, issuer, keyword: keyword || undefined,
    intent })
  const changePage = (patch: Partial<typeof firstPage>) => setPage({ ...paging, ...patch })
  usePageCorrection(paging.page, paging.pageSize, !query.isFetching && query.isSuccess ? query.data.total : undefined, changePage)
  const selectedKeys = new Set(selected.map(subjectKey))
  const remove = (item: SubjectSummary) => change(selected.filter(s => subjectKey(s) !== subjectKey(item)))
  const reset = () => { change([]); setPage(firstPage); search('') }
  const chosen = <div className="flex max-h-52 flex-wrap gap-2 overflow-y-auto p-1">{selected.map(s =>
    <Removable key={subjectKey(s)} text={[s.label, s.issuer, s.id].filter(Boolean).join(' · ')} remove={() => remove(s)} />)}</div>
  return <div className="space-y-4">
    {providers.length > 0 && <FormGrid>
      <label>主体种类<select value={kind} onChange={e => {
        const application = e.target.value === String(SubjectKind.APPLICATION)
        chooseKind(application ? SubjectKind.APPLICATION : SubjectKind.USER)
        chooseIssuer(application ? providers[0]! : 'identity')
        reset()
      }}><option value={SubjectKind.USER}>用户</option><option value={SubjectKind.APPLICATION}>应用</option></select></label>
      {kind === SubjectKind.APPLICATION && <label>提供方<select value={issuer} onChange={e => { chooseIssuer(e.target.value); reset() }}>
        {providers.map(p => <option key={p}>{p}</option>)}
      </select></label>}
    </FormGrid>}
    <Search key={issuer} label="搜索主体" query={q => { search(q); changePage({ page: 1 }) }} />
    {inspect
      ? !!selected.length && chosen
      : <SelectionBar count={selected.length} limit={50} onClear={() => change([])} selected={chosen}
        pageCount={query.data?.subjects.filter(s => selectedKeys.has(subjectKey(s))).length ?? 0} />}
    {!inspect && <p className="hint">最多选择 50 个主体，翻页和搜索保留已选项。</p>}
    <Result query={query}>{data => <>
      {!data.subjects.length && <Empty total={data.total} filtered={!!keyword} noun="主体" />}
      <FormGrid className="max-h-96 overflow-y-auto p-1 empty:hidden">{data.subjects.map(s => {
        const picked = selectedKeys.has(subjectKey(s))
        const self = s.kind === SubjectKind.USER && s.id === actor.id
        const unavailable = !inspect && (!s.available || self)
        return <label key={subjectKey(s)} className="check">
          <input type={inspect ? 'radio' : 'checkbox'} checked={picked} aria-label={s.label || s.id}
            disabled={!picked && (unavailable || (!inspect && selected.length >= 50))}
            onChange={() => inspect ? change([s]) : picked ? remove(s) : change([...selected, s])} />
          <span className="min-w-0">{s.label || s.id}
            <small className="mt-1 block text-xs leading-5 font-normal text-muted-foreground">{s.issuer} · {s.id}</small>
            {unavailable && <span className="mt-1 block text-xs text-amber-800">{self ? '不能给自己授权' : '未设密、已停用或不可用'}</span>}
          </span>
        </label>
      })}</FormGrid>
      <Pagination {...paging} total={data.total} change={changePage} />
    </>}</Result>
  </div>
}

export type BindingIntent = { intent: typeof Intent.CREATE } | { intent: typeof Intent.UPDATE; grantId: string }

type EditorProps = ScopeEditorProps & {
  permissionCode: string
  purpose: BindingIntent | { intent: typeof Intent.SIMULATE }
  context?: boolean
  unavailable?: ReadonlySet<string>
}

function RestoredOption({ item, purpose, permissionCode, definition, remove }: {
  item: string; remove(): void
} & Pick<EditorProps, 'purpose' | 'permissionCode' | 'definition'>) {
  const query = useRead(routes.listScopeOptions, {
    code: definition.code, scopeVersion: definition.version, permissionCode, ...purpose,
    ...firstPage, keyword: item,
  })
  const match = query.data?.options.find(option => option.value === item)
  return <span className="space-y-1">
    <Removable text={match?.label || item} remove={remove} />
    {query.isPending && <small role="status">正在核对…</small>}
    {query.isSuccess && !match && <small role="alert" className="block text-destructive">候选已失效，请移除并重新选择。</small>}
    {query.isError && <Button variant="link" onClick={() => query.refetch()}>标签未核实，重试</Button>}
  </span>
}

function Options({ definition, value, change, permissionCode, purpose, unavailable }: EditorProps) {
  const { code, version, constraints, options, parameterType: type } = definition
  const [paging, setPage] = useState(firstPage)
  const [keyword, search] = useState('')
  const [labels, setLabels] = useState<Record<string, string>>({})
  const single = type === T.IDENTIFIER || type === T.ENUM
  const selected = selection(value)
  const limit = single ? 1 : Math.min(constraints?.maximumCount || 100, 100)
  const remote = !!constraints?.searchable || (!options.length && (type === T.IDENTIFIER || type === T.IDENTIFIER_LIST))
  const query = useRead(routes.listScopeOptions, { code, scopeVersion: version, permissionCode, ...purpose, ...paging, keyword: keyword || undefined }, remote)
  const changePage = (patch: Partial<typeof firstPage>) => setPage({ ...paging, ...patch })
  usePageCorrection(paging.page, paging.pageSize, !query.isFetching && query.isSuccess ? query.data.total : undefined, changePage)
  const remove = (item: string) => change(choice(type, selected.filter(v => v !== item)))
  const list = (items: ScopeOption[]) => <FormGrid className="max-h-60 gap-2 overflow-y-auto p-1">
    {items.map(item => <label className="choice rounded-lg px-2 py-1.5 break-all hover:bg-white has-checked:bg-primary/5" key={item.value}>
      <input type={single ? 'radio' : 'checkbox'} checked={selected.includes(item.value)}
        disabled={unavailable?.has(item.value) || (!single && selected.length >= limit && !selected.includes(item.value))} onChange={e => {
          if (e.target.checked) {
            setLabels({ ...labels, [item.value]: item.label })
            change(choice(type, single ? [item.value] : [...selected, item.value]))
          } else remove(item.value)
        }} />
      {item.label || item.value}{unavailable?.has(item.value) && '（受权人本人，不可选）'}
    </label>)}
  </FormGrid>
  return <div className="space-y-3">
    <p className="hint">已选 {selected.length} / {limit} 项{single ? '' : ' · 任一值匹配即可'}</p>
    <div className="flex flex-wrap gap-2">
      {selected.filter(Boolean).map(item =>
        remote && !labels[item] && idPattern.test(item)
          ? <RestoredOption key={item} item={item} definition={definition} purpose={purpose} permissionCode={permissionCode} remove={() => remove(item)} />
          : <Removable key={item} text={labels[item] || options.find(o => o.value === item)?.label || item} remove={() => remove(item)} />)}
    </div>
    {selected.some(id => unavailable?.has(id)) && <p className="note" role="alert">已选范围包含受权人本人，请先移除对应账号。</p>}
    {remote ? <>
      <Search label="搜索候选" query={q => { search(q); changePage({ page: 1 }) }} />
      <Result query={query}>{data => <>
        {data.options.length ? list(data.options) : <Empty total={data.total} filtered={!!keyword} noun="候选项" />}
        <Pagination {...paging} total={data.total} change={changePage} />
      </>}</Result>
    </> : list(options)}
  </div>
}

function FreeList({ definition, value, change }: EditorProps) {
  const [entry, set] = useState('')
  const items = selection(value)
  const update = (values: string[]) => change(choice(definition.parameterType, values))
  return <div className="space-y-2">
    <div className="flex gap-2"><input aria-label="选项值" value={entry} onChange={e => set(e.target.value)} />
      <Button disabled={!entry.trim() || items.length >= 100 || items.includes(entry)} onClick={() => { update([...items, entry]); set('') }}>添加值</Button></div>
    <div className="flex flex-wrap gap-2">{items.map(item => <Removable key={item} text={item}
      remove={() => update(items.filter(v => v !== item))} />)}</div>
  </div>
}

export function ParameterEditor(props: EditorProps) {
  const { definition, value, change, context } = props
  const type = definition.parameterType
  const p = value?.value
  const Component = customEditor(definition)
  if (!supported(definition)) return <p role="alert" className="note">此编辑器未安装或版本不兼容，请联系维护人员恢复后重新配置。</p>
  if (Component) return <Component definition={definition} value={value} change={change} />
  if (type === T.NONE) return <span className="tag">无需参数</span>
  if (type === T.BOOLEAN) return <label>布尔值<select value={p?.case === 'boolean' ? String(p.value) : ''}
    onChange={e => change(create(ParametersSchema, { value: { case: 'boolean', value: e.target.value === 'true' } }))}>
    <option value="" disabled>请选择</option><option value="true">是</option><option value="false">否</option>
  </select></label>
  if (type === T.TIME_RANGE) {
    const bounds = p?.case === 'timeRange' ? p.value : undefined
    return <FormGrid>
      {(['from', 'until'] as const).map(field => <label key={field}>
        {field === 'from' ? '数据开始（含）' : '数据截止（不含）'} · 上海时间
        <input type="datetime-local" step="1" value={localTime(bounds?.[field])}
          onChange={e => change(create(ParametersSchema, { value: { case: 'timeRange', value: {
            from: bounds?.from, until: bounds?.until, [field]: instant(e.target.value),
          } } }))} />
      </label>)}
    </FormGrid>
  }
  if (type === T.NUMBER_RANGE) {
    const bounds = p?.case === 'numberRange' ? p.value : undefined
    return <FormGrid>
      {(['from', 'until'] as const).map(field => <label key={field}>{field === 'from' ? '最小值（含）' : '上限（不含）'}
        <input inputMode="decimal" value={bounds?.[field] ?? ''} onChange={e =>
          change(create(ParametersSchema, { value: { case: 'numberRange', value: {
            from: bounds?.from, until: bounds?.until, [field]: e.target.value,
          } } }))} />
      </label>)}
    </FormGrid>
  }
  if ((type === T.STRING_LIST && !definition.constraints?.searchable) || (context && (type === T.IDENTIFIER_LIST || type === T.ENUM_LIST))) {
    return <FreeList {...props} />
  }
  if (type === T.STRING || type === T.NUMBER || (context && (type === T.IDENTIFIER || type === T.ENUM))) {
    const field = type === T.STRING ? 'stringValue' : type === T.IDENTIFIER ? 'identifier' : type === T.ENUM ? 'enumValue' : 'number'
    return <label>{definition.name}<input inputMode={type === T.NUMBER ? 'decimal' : 'text'}
      value={p?.case === field ? p.value : ''} aria-invalid={!!value && !validParameters(type, value, definition)}
      onChange={e => change(create(ParametersSchema, { value: { case: field, value: e.target.value } }))} /></label>
  }
  return <Options {...props} />
}
