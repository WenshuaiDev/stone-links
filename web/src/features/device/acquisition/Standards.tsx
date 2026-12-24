import { useState } from 'react'
import { create } from '@bufbuild/protobuf'
import { IconPlus } from '@tabler/icons-react'
import { api, useCan } from '@/app/session'
import { FormGrid, Refresh } from '@/components/layout'
import { DataList, Empty, FilterBar, RecordActions } from '@/components/list'
import { Button } from '@/components/ui'
import { StandardDraftSchema, StandardField as F, type MetricStandard } from '@/gen/device/v1/acquisition_pb'
import { idPattern } from '@/lib/client'
import { deviceRoutes as routes } from '../api'
import { grants } from '../model'
import { Details, firstPage, Pager, Result, Sheet, useRead, type DeviceHeader } from '../shared'
import { Enabled, Entry, Moment, Pick, Toggle } from './Controls'
import { contains, describe, instant, label, natures, numeric, valueTypes } from './helpers'
import { Events, ReferenceRows, Review } from './Review'

const pairs: Record<string, string> = {
  温度: '℃', 频率: 'Hz', 电压: 'V', 电流: 'mA', 电阻: 'Ω', 应变: 'με', 位移: 'mm', 相对湿度: '%RH', 无量纲: '1',
}
type Editor = { action: 'CREATE' | 'UPDATE' | 'ENABLE' | 'DISABLE' | 'DELETE'; row?: MetricStandard }
type Edit = (editor: Editor) => void

function Actions({ row, edit }: { row: MetricStandard; edit: Edit }) {
  const manage = row.allowedActions.includes(grants.standardManage)
  return <>
    {manage && <Button variant="link" onClick={() => edit({ row, action: 'UPDATE' })}>编辑</Button>}
    {manage && <Button variant="link" onClick={() => edit({ row, action: row.enabled ? 'DISABLE' : 'ENABLE' })}>{row.enabled ? '停用' : '启用'}</Button>}
    {row.allowedActions.includes(grants.standardDelete) && !row.enabled && !row.locked &&
      <Button variant="link" onClick={() => edit({ row, action: 'DELETE' })}>删除标准</Button>}
  </>
}

function StandardEditor({ row, action, close }: Editor & { close(): void }) {
  const [name, rename] = useState(row?.name ?? '')
  const [code, identify] = useState(row?.code ?? '')
  const [valueType, type] = useState(row?.valueType ?? 'DECIMAL')
  const [quantity, setQuantity] = useState(row?.quantity ?? '')
  const [unit, setUnit] = useState(row?.unit ?? '')
  const [description, explain] = useState(row?.description ?? '')
  const [selected, choose] = useState<string[]>(row?.natures ?? [])
  const [reason, why] = useState('')
  const target = row && { standardId: row.standardId, expectedVersion: row.version }
  const fields: F[] = []
  const editing = action === 'UPDATE' || action === 'CREATE'
  const draft = create(StandardDraftSchema)
  if (editing) {
    if (row?.code !== code) { fields.push(F.CODE); draft.code = code }
    if (row?.name !== name) { fields.push(F.NAME); draft.name = name }
    if (row?.valueType !== valueType) { fields.push(F.VALUE_TYPE); draft.valueType = valueType }
    if (row?.quantity !== quantity && (!!row || quantity)) { fields.push(F.QUANTITY); draft.quantity = quantity }
    if (row?.unit !== unit && (!!row || unit)) {
      fields.push(F.UNIT)
      if (unit) draft.unit = unit
      else draft.clearUnit = true
    }
    if (row?.description !== description && (!!row || description)) {
      fields.push(F.DESCRIPTION)
      if (description) draft.description = description
      else draft.clearDescription = true
    }
    if (selected.length !== row?.natures.length || selected.some(v => !row.natures.includes(v))) {
      fields.push(F.NATURES)
      draft.natures = selected
    }
  }
  const needReason = action === 'DELETE' || action === 'DISABLE'
  const invalid = editing && (!fields.length || !name.trim() || !code.trim() || !selected.length || (numeric(valueType) && (!unit.trim() || !quantity.trim())))
  return <Sheet title={label(action) + '标准采集指标'} onCancel={close}>
    <Review method={action === 'DELETE' ? 'deleteMetricStandard' : 'saveMetricStandard'} close={close}
      reason={reason} targetId={row?.standardId} disabled={!!invalid || needReason && !reason.trim()}
      preview={signal => action === 'DELETE'
        ? api(routes.previewStandardDeletion, { target, reason }, signal)
        : api(routes.previewStandardChange, { target, action, reason: reason.trim() || undefined, changedFields: row ? fields : [], draft: editing ? draft : undefined }, signal)}>
      {row && <p>{describe(row)} · 版本 {String(row.version)}</p>}
      {action === 'CREATE' && <p className="alert alert-info">新标准默认停用。核对定义并启用后才可新增引用。</p>}
      {editing && <>
        {row?.locked && <p className="alert alert-warning">该标准已有使用记录。只可改名称和说明，变更语义请新建标准。</p>}
        <FormGrid>
          <Entry label="名称" value={name} set={rename} max={80} required />
          <Entry label="编码" value={code} set={identify} max={64} required disabled={row?.locked} hint="以英文字母开头，可含数字和下划线。保存为小写。" />
          <Pick label="值类型" value={valueType} options={valueTypes} disabled={row?.locked}
            set={v => { type(v); if (!numeric(v)) { setUnit(''); setQuantity('') } }} />
          {numeric(valueType) && <>
            <Pick label="常用物理量与单位" value={pairs[quantity] === unit ? quantity : ''} empty="自定义" disabled={row?.locked}
              options={Object.fromEntries(Object.entries(pairs).map(([q, u]) => [q, q + ' · ' + u]))}
              set={q => { setQuantity(q); setUnit(pairs[q] ?? '') }} />
            <Entry label="物理量" value={quantity} set={setQuantity} max={64} disabled={row?.locked} required />
            <Entry label="单位符号" value={unit} set={setUnit} max={24} disabled={row?.locked} required hint="区分大小写，不自动换算。" />
          </>}
        </FormGrid>
        <fieldset className="form-fieldset" disabled={row?.locked}>
          <legend className="form-label">允许的性质（至少一种）</legend>
          <FormGrid>{Object.entries(natures).map(([v, text]) => <Toggle key={v} title={text}
            value={selected.includes(v)} set={() => choose(contains(selected, v))} />)}</FormGrid>
        </fieldset>
        <Entry label="说明" value={description} set={explain} max={500} />
      </>}
      {action === 'DISABLE' && <p>停用将阻止新增引用。既有指标仍可按原语义使用和恢复。</p>}
      {action === 'DELETE' && <p>仅停用、从未引用的标准可删除。删除后保留历史，重新使用编码会建立新 ID。</p>}
      <Entry label="事由" value={reason} set={why} max={256} required={needReason} />
    </Review>
  </Sheet>
}

function References({ id }: { id: string }) {
  const [paging, page] = useState(firstPage)
  const [dimension, choose] = useState('')
  const [ended, include] = useState(false)
  const model = useCan(grants.models), device = useCan(grants.acquisition), history = useCan(grants.timeline)
  const query = useRead(routes.listStandardReferences, { standardId: id, ...paging, dimension: dimension || undefined,
    includeEnded: device && dimension !== 'MODEL' && ended && history || undefined })
  return <>
    {model && device && <Pick label="引用对象" empty="所有可见引用" options={{ MODEL: '型号', METRIC: '实际指标' }}
      value={dimension} set={v => { choose(v); page(firstPage) }} />}
    {device && history && dimension !== 'MODEL' && <Toggle title="包含已结束指标" value={ended} set={v => { include(v); page(firstPage) }} />}
    <Result query={query}>{data => <>
      <ReferenceRows references={data.references!} />
      <Pager {...paging} total={(data.references?.modelCount ?? 0n) + (data.references?.metricCount ?? 0n)}
        change={p => page({ ...paging, ...p })} />
    </>}</Result>
  </>
}

function StandardHistory({ id }: { id: string }) {
  const [paging, page] = useState(firstPage)
  const [action, choose] = useState('')
  const [from, start] = useState(''), [until, end] = useState('')
  const query = useRead(routes.listStandardEvents, { standardId: id, ...paging, action: action || undefined, from: instant(from), until: instant(until) })
  return <>
    <FormGrid>
      <Pick label="操作" empty="全部操作" options={{ CREATE: '创建', UPDATE: '编辑', ENABLE: '启用', DISABLE: '停用', DELETE: '删除' }}
        value={action} set={v => { choose(v); page(firstPage) }} />
      <Moment label="登记开始" value={from} set={v => { start(v); page(firstPage) }} />
      <Moment label="登记截止" value={until} set={v => { end(v); page(firstPage) }} />
    </FormGrid>
    <Result query={query}>{data => <>
      <Events items={data.items} />
      <Pager {...paging} total={data.total} change={p => page({ ...paging, ...p })} />
    </>}</Result>
  </>
}

function Detail({ id, edit, close }: { id: string; edit: Edit; close(): void }) {
  const query = useRead(routes.getMetricStandard, { standardId: id })
  const [refs, show] = useState(false)
  const model = useCan(grants.models), device = useCan(grants.acquisition)
  return <Sheet title="标准采集指标详情" onCancel={close}>
    <Result query={query}>{data => {
      const row = data.standard!
      return <div className="acq acq-stack">
        <h3>{describe(row)} <Enabled enabled={row.enabled} /></h3>
        <Details rows={[
          ['标准 ID', id], ['版本', String(row.version)], ['使用状态', row.locked ? '语义已锁定' : '尚未引用'],
          ['性质', row.natures.map(v => natures[v]).join('、')], ['说明', row.description],
        ]} />
        <div className="btn-list"><Actions row={row} edit={edit} /></div>
        {(model || device) && <Button variant="outline" aria-expanded={refs} onClick={() => show(!refs)}>查看可见引用</Button>}
        {refs && (model || device) && <References id={id} />}
        <h3>标准变更记录</h3>
        <StandardHistory id={id} />
      </div>
    }}</Result>
  </Sheet>
}
const initial = { keyword: '', quantity: '', unit: '', valueType: '', enabled: '' }
export function Standards({ renderHeader }: DeviceHeader) {
  const [filters, set] = useState(initial), [draft, update] = useState(initial)
  const [paging, page] = useState(firstPage)
  const [id, view] = useState('')
  const [editor, edit] = useState<Editor>()
  const [lookup, toggle] = useState(false), [historyId, enter] = useState('')
  const query = useRead(routes.listMetricStandards, { ...paging, keyword: filters.keyword.trim() || undefined,
    quantity: filters.quantity.trim() || undefined, unit: filters.unit.trim() || undefined,
    valueType: filters.valueType || undefined, enabled: filters.enabled ? filters.enabled === 'yes' : undefined })
  function apply(next: typeof initial) { set(next); update(next); page(firstPage) }
  const create = query.data?.allowedActions.includes(grants.standardManage)
  const close = () => { edit(undefined); view('') }
  return <div className="acq acq-stack">
    {renderHeader(<><Refresh query={query} /><Button variant="outline" onClick={() => toggle(true)}>按 ID 查历史</Button>
      {create && <Button onClick={() => edit({ action: 'CREATE' })}><IconPlus className="icon" />新建标准</Button>}</>)}
    <section className="card device-list">
      <FilterBar search={<Entry label="标准关键词" value={draft.keyword} set={keyword => update({ ...draft, keyword })} placeholder="编码或名称" />}
        onApply={() => apply(draft)} onReset={() => apply(initial)} pending={JSON.stringify(draft) !== JSON.stringify(filters)}
        extra={<>
          <Entry label="物理量" value={draft.quantity} set={quantity => update({ ...draft, quantity })} />
          <Entry label="单位符号" value={draft.unit} set={unit => update({ ...draft, unit })} />
        </>}>
        <Pick label="值类型" value={draft.valueType} options={valueTypes} empty="全部" set={valueType => update({ ...draft, valueType })} />
        <Pick label="状态" value={draft.enabled} options={{ yes: '启用', no: '停用' }} empty="全部" set={enabled => update({ ...draft, enabled })} />
      </FilterBar>
      <Result query={query}>{data => <>
        <DataList label="标准采集指标列表" records={data.items} recordKey={r => r.standardId}
          empty={JSON.stringify(filters) === JSON.stringify(initial) ? <div role="status" className="empty">
            <h3>暂无标准采集指标</h3>{create ? '请新建标准并核对后启用。' : '请联系标准库维护员补建所需标准。'}
          </div> : <Empty total={data.total} noun="标准" filtered />}
          fields={[
            { key: 'name', label: '名称', kind: 'identity', render: s => <strong>{s.name}</strong> },
            { key: 'code', label: '编码', kind: 'subtitle', render: s => <code>{s.code}</code> },
            { key: 'status', label: '状态', kind: 'status', render: s => <Enabled enabled={s.enabled} /> },
            { key: 'quantity', label: '物理量与单位', render: s => [s.quantity, s.unit].filter(Boolean).join(' · ') || '无单位' },
            { key: 'valueType', label: '值类型', render: s => valueTypes[s.valueType] },
            { key: 'natures', label: '性质', render: s => s.natures.map(n => natures[n]).join('、') },
            { key: 'version', label: '版本', kind: 'secondary', render: s => String(s.version) },
          ]}
          actions={r => <RecordActions label={r.code} detail={<Button variant="link" onClick={() => view(r.standardId)}>详情</Button>}
            more={r.allowedActions.some(code => code === grants.standardManage || code === grants.standardDelete && !r.enabled && !r.locked) && <Actions row={r} edit={edit} />} />} />
        <Pager {...paging} total={data.total} change={p => page({ ...paging, ...p })} />
      </>}</Result>
    </section>
    {lookup && <Sheet title="按标准 ID 查历史" onCancel={() => toggle(false)}>
      <Entry label="标准 ID" hint="支持已删除标准" value={historyId} set={enter} />
      {idPattern.test(historyId.trim()) && <StandardHistory id={historyId.trim()} />}
    </Sheet>}
    {id && !editor && <Detail id={id} edit={edit} close={close} />}
    {editor && <StandardEditor {...editor} close={close} />}
  </div>
}
