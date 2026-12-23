import { Fragment, useId, useLayoutEffect, useRef, useState, type ReactNode } from 'react'
import { IconChevronDown } from '@tabler/icons-react'
import { Button } from '@/components/ui'
import { Empty } from './controls'
import { RecordMenu } from './RecordActions'
import { captureFocus, owningRecord } from './focus'

export type ListField<T> = {
  key: string
  label: string
  kind?: 'identity' | 'subtitle' | 'status' | 'secondary'
  render(record: T): ReactNode
  width?: number
  group?: string
  compactDetail?: boolean
  cardDetail?: boolean
  summary?(record: T): ReactNode
}

type Props<T> = {
  label: string
  records: readonly T[]
  recordKey(record: T): string
  fields: readonly ListField<T>[]
  actions?(record: T): ReactNode
  selection?(record: T): ReactNode
  cardExtra?(record: T): ReactNode
  empty?: ReactNode
  fullWidth?: number
  compactWidth?: number
}

type Mode = 'full' | 'compact' | 'cards'
function folded<T>(field: ListField<T>, mode: Mode) {
  return mode !== 'full' && (field.kind === 'secondary' || (mode === 'cards' ? field.cardDetail : field.compactDetail))
}

function foldTargets<T>(field: ListField<T>) {
  return {
    'data-fold-compact': folded(field, 'compact') || !!field.summary || undefined,
    'data-fold-cards': folded(field, 'cards') || !!field.summary || undefined,
  }
}

function useLayout(full: number, compact: number) {
  const ref = useRef<HTMLDivElement>(null)
  const [mode, setMode] = useState<Mode>()
  const [expanded, setExpanded] = useState<Set<string>>(() => new Set())
  const restore = useRef<(() => void) | undefined>(undefined)
  useLayoutEffect(() => {
    const root = ref.current!
    let current: Mode | undefined
    const measure = (width: number) => {
      if (width <= 0) return
      const next = width >= full ? 'full' : width >= compact ? 'compact' : 'cards'
      if (current === next) return
      current = next
      const active = document.activeElement
      if (active?.closest('[data-list-mode]') === root) {
        restore.current = captureFocus()
        const key = owningRecord(active)
        if (key && next !== 'full' && active.closest('[data-fold-' + next + ']')) {
          setExpanded(old => old.has(key) ? old : new Set(old).add(key))
        }
      }
      setMode(next)
    }
    measure(root.getBoundingClientRect().width)
    const observer = new ResizeObserver(([entry]) => { if (entry) measure(entry.contentRect.width) })
    observer.observe(root)
    return () => observer.disconnect()
  }, [compact, full])
  useLayoutEffect(() => {
    if (document.activeElement === document.body) restore.current?.()
    restore.current = undefined
  }, [mode])
  return { ref, mode, expanded, setExpanded }
}

function validate<T>(label: string, keys: string[], fields: readonly ListField<T>[]) {
  if (!label.trim() || !fields.some(f => f.kind === 'identity')) throw Error('列表须提供名称与标识字段')
  if (keys.some(k => !k) || new Set(keys).size !== keys.length) throw Error('记录键为空或重复')
  if (fields.some(f => !f.key.trim()) || new Set(fields.map(f => f.key)).size !== fields.length) throw Error('字段键为空或重复')
  if (fields.some(f => !f.label.trim() || (f.width !== undefined && (!Number.isFinite(f.width) || f.width <= 0)))) {
    throw Error('字段须提供名称与正数列宽')
  }
  if (fields.some(f => (f.kind === 'identity' || f.kind === 'status') && (f.cardDetail || f.compactDetail))) {
    throw Error('标识和状态必须直接展示')
  }
}

// Group the actual permitted fields, so there is no second set of field names
// to keep in sync. A moved field always has a corresponding detail entry.
function columns<T>(fields: readonly ListField<T>[], compact: boolean) {
  const result: { key: string; label: string; fields: ListField<T>[]; width: number }[] = []
  for (const field of fields) {
    const title = compact && field.group
    const key = title ? 'group:' + title : 'field:' + field.key
    const group = result.find(g => g.key === key)
    const width = field.width ?? 120
    if (group) {
      group.fields.push(field)
      group.width = Math.max(group.width, width)
    } else result.push({ key, label: title || field.label, fields: [field], width })
  }
  return result
}

export function DataList<T>({ label, records, recordKey, fields, actions, selection, cardExtra, empty,
  fullWidth = 896, compactWidth = 640 }: Props<T>) {
  const { mode, ref, expanded, setExpanded } = useLayout(fullWidth, compactWidth)
  const [menu, setMenu] = useState<string>()
  const id = useId()
  const keys = records.map(recordKey)
  if (import.meta.env.DEV) {
    validate(label, keys, fields)
    if (!(compactWidth > 0 && fullWidth > compactWidth && Number.isFinite(fullWidth))) throw Error('列表宽度设置无效')
  }
  const cards = mode === 'cards'
  const compact = mode === 'compact'
  const hidden = (f: ListField<T>) => mode && folded(f, mode)
  const visible = fields.filter(f => !hidden(f))
  const details = fields.filter(f => hidden(f) || (mode !== 'full' && f.summary))
  const title = visible.find(f => f.kind === 'identity')
  const subtitle = visible.filter(f => f.kind === 'subtitle')
  const status = visible.filter(f => f.kind === 'status')
  const body = visible.filter(f => f !== title && !status.includes(f) && !subtitle.includes(f))
  const groups = columns(visible, compact)
  const weight = groups.reduce((sum, group) => sum + group.width, 0)
  const rowActions = actions || details.length > 0
  const count = groups.length + Number(!!selection) + Number(!!rowActions)
  const render = (field: ListField<T>, record: T) => mode !== 'full' && field.summary ? field.summary(record) : field.render(record)
  const pairs = (list: readonly ListField<T>[], record: T, complete = false) => <dl className="record-values mb-0">
    {list.map(f => <div key={f.key} {...foldTargets(f)}><dt className="text-secondary">{f.label}</dt><dd className="mb-0">{complete ? f.render(record) : render(f, record)}</dd></div>)}
  </dl>

  function row(record: T, index: number) {
    const key = keys[index]!
    const open = expanded.has(key)
    const controls = actions && <RecordMenu.Provider value={{
      open: key === menu, toggle: () => setMenu(key === menu ? undefined : key),
    }}>{actions(record)}</RecordMenu.Provider>
    const detailId = id + '-' + encodeURIComponent(key)
    const titleId = 'identity-' + detailId
    const toggleId = 'toggle-' + detailId
    const toggle = details.length > 0 && <Button size="sm" variant="link" className="record-expand"
      id={toggleId} aria-labelledby={toggleId + ' ' + titleId}
      data-action="expand" aria-expanded={open} aria-controls={open ? detailId : undefined}
      onClick={() => setExpanded(old => {
        const next = new Set(old)
        if (open) next.delete(key)
        else next.add(key)
        return next
      })}><IconChevronDown className="icon" />{open ? '收起信息' : '更多信息'}</Button>
    const info = open && details.length > 0 && <div id={detailId}>{pairs(details, record, true)}</div>
    if (cards) return <li key={key} className="list-group-item" data-record-key={key}>
      <div className="record-heading">
        {selection && <div className="record-select">{selection(record)}</div>}
        <div className="record-title">
          {title && <h3 id={titleId}>{render(title, record)}</h3>}
          {subtitle.map(f => <div key={f.key}>{render(f, record)}</div>)}
        </div>
        {status.length > 0 && <div className="record-status">{status.map(f => <div key={f.key}>{render(f, record)}</div>)}</div>}
      </div>
      {body.length > 0 && pairs(body, record)}
      {cardExtra?.(record)}
      {toggle}
      {info}
      {controls}
    </li>
    return <Fragment key={key}>
      <tr data-record-key={key}>
        {selection && <td className="record-select">{selection(record)}</td>}
        {groups.map(g => <td key={g.key}>
          {g.fields.map(f => <div key={f.key} {...foldTargets(f)} id={f === title ? titleId : undefined} className="record-cell">
            {g.fields.length > 1 && !f.kind && <span className="text-secondary">{f.label} </span>}
            {render(f, record)}
          </div>)}
        </td>)}
        {rowActions && <td>{controls}{toggle}</td>}
      </tr>
      {info && <tr className="record-expanded" data-details-for={key}><td colSpan={count}>{info}</td></tr>}
    </Fragment>
  }

  // Leave room for a four-character action between two 44 px controls.
  const actionWidth = actions ? 184 : 112
  const fixed = (selection ? 62 : 0) + (rowActions ? actionWidth : 0)
  return <div className="data-list" data-list-mode={mode ?? 'measuring'} ref={ref} tabIndex={-1}>
    {!records.length ? empty ?? <Empty total={0n} /> : !mode ? <div className="min-h-32" aria-busy="true" />
      : cards ? <ul className="list-group list-group-flush" aria-label={label} role="list">{records.map(row)}</ul>
        : <table className="table table-vcenter table-hover card-table" aria-label={label}>
          <colgroup>
            {selection && <col style={{ width: 62 }} />}
            {groups.map(g => <col key={g.key} style={{ width: 'calc((100cqi - ' + fixed + 'px) * ' + g.width / weight + ')' }} />)}
            {rowActions && <col style={{ width: actionWidth }} />}
          </colgroup>
          <thead><tr>
            {selection && <th className="record-select" scope="col">选择</th>}
            {groups.map(g => <th key={g.key} scope="col">{g.label}</th>)}
            {rowActions && <th scope="col">{actions ? '操作' : '更多信息'}</th>}
          </tr></thead>
          <tbody>{records.map(row)}</tbody>
        </table>}
  </div>
}
