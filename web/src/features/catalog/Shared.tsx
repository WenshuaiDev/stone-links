import { useState, type ReactNode } from 'react'
import { Button, Panel } from '@/components/ui'
import { FormActions } from '@/components/layout'
import { DraftGuard } from '@/features/access/Shared'
import { deviceRoutes as routes } from '@/features/device/api'
import { Codes, Details, firstPage, instant, Pager, Result, StatusCounts, time, useExpiry, useRead } from '@/features/device/shared'
import type { Difference, Event, Receipt } from '@/gen/device/v1/shared_pb'
import { ModelStatus, type CatalogPreview, type CatalogTotals, type DeviceModel, type DeviceType } from '@/gen/device/v1/catalog_pb'
import './catalog.css'

export type Navigate = { onDevices(filter: { typeIds?: string[]; modelIds?: string[]; includeDescendants?: boolean; manufacturers?: string[] }): void }

export const path = (names: string[]) => names.join(' / ')
export const typeRef = (row: DeviceType) => ({ typeId: row.typeId, expectedVersion: row.version, treeStamp: row.treeStamp })
export const modelRef = (row: DeviceModel) => ({ modelId: row.modelId, expectedVersion: row.version, catalogStamp: row.catalogStamp })
export const statuses: Record<ModelStatus, string> = {
  [ModelStatus.UNSPECIFIED]: '未指定', [ModelStatus.PENDING]: '待启用', [ModelStatus.ENABLED]: '已启用', [ModelStatus.DISABLED]: '已停用',
}
export const names: Record<string, string> = {
  code: '型号编码', name: '名称', vendorModel: '厂商型号', manufacturer: '厂商', hardwareVersion: '硬件版本', description: '说明',
  path: '类型路径', type: '可用末级类型', available: '实际可用', enabled: '自身启用', sortOrder: '排序号', child: '细分路径',
  status: '状态', codeLocked: '编码已锁定', specification: '技术规格', IMAGE: '型号图片', MANUAL: '产品说明书',
  SPECIFICATION: '技术规格书', INSTALLATION: '安装手册', WIRING: '接线说明', PROTOCOL: '通信协议', SOFTWARE: '配套软件', OTHER: '其他资料',
}
const actions: Record<string, string> = {
  CREATE: '创建', UPDATE: '编辑', ENABLE: '启用', DISABLE: '停用', DELETE: '删除', SPLIT: '细分', MOVE: '移动',
  FIRST_USE: '首次使用', CORRECT: '身份纠错', CLASSIFY: '分类调整',
}

export function CatalogSheet({ title, close, children, dirty = false, busy }: {
  title: string; close(): void; children: ReactNode; dirty?: boolean; busy?: boolean
}) {
  const [ask, setAsk] = useState(false)
  return <Panel title={title} drawer description="时间均为北京时间。仅显示你有权查看的数据。"
    busy={busy} onClose={() => dirty ? setAsk(true) : close()}>
    <DraftGuard dirty={dirty} />
    <div className="device-sheet catalog-sheet space-y-4" onInputCapture={event => {
      const el = event.target
      if ((el instanceof HTMLInputElement || el instanceof HTMLTextAreaElement) && el.dataset.limit) {
        // Native maxlength counts UTF-16 units. The directory counts trimmed code points.
        const value = el.value.trim()
        const raw = el instanceof HTMLTextAreaElement ? el.value.replaceAll('\n', '') : el.value
        const error = el.required && !value ? '此项不能为空'
          : /[\p{Cc}\p{Cs}\p{Zl}\p{Zp}]/u.test(raw) ? '请删除控制字符'
            : [...value].length > Number(el.dataset.limit) ? '最多填写 ' + el.dataset.limit + ' 个字符'
              : el.dataset.code && value && !/^[A-Za-z0-9][A-Za-z0-9._-]*$/.test(value) ? '请按提示填写型号编码' : ''
        el.setCustomValidity(error)
        el.setAttribute('aria-invalid', String(!!error))
      }
    }}>{children}</div>
    {ask && <Panel title="放弃未保存的修改？" description="关闭后不会保留当前草稿。" onClose={() => setAsk(false)}>
      <FormActions><Button variant="outline" onClick={() => setAsk(false)}>继续编辑</Button>
        <Button variant="destructive" onClick={close}>放弃修改</Button></FormActions>
    </Panel>}
  </Panel>
}

function text(key: string, value: string) {
  if (['enabled', 'available', 'codeLocked'].includes(key)) return value === 'true' ? '是' : '否'
  if (key === 'status') return ({ PENDING: '待启用', ENABLED: '已启用', DISABLED: '已停用' } as Record<string, string>)[value] || value
  return value || '未填写'
}

export function Changes({ items }: { items: Difference[] }) {
  return <ul className="catalog-changes space-y-2">{items.map((item, i) =>
    <li key={i} className="rounded-lg bg-muted/60 p-3">
      <strong>{names[item.field] ?? item.field}</strong>
      <p>{text(item.field, item.before)} → {text(item.field, item.after)}</p>
    </li>)}</ul>
}

function AssignedModels({ rows }: { rows: CatalogPreview['assignments'] }) {
  const [paging, page] = useState(firstPage)
  const [destination, select] = useState('')
  const filtered = destination ? rows.filter(x => x.childKey === destination) : rows
  const offset = (paging.page - 1) * paging.pageSize
  return <>
    <label>按新路径查看型号<select value={destination} onChange={e => { select(e.target.value); page(firstPage) }}>
      <option value="">全部路径</option>
      {[...new Map(rows.map(x => [x.childKey, x.after]))].map(([key, name]) => <option key={key} value={key}>{name}</option>)}
    </select></label>
    <ul className="device-rows catalog-scroll">{filtered.slice(offset, offset + paging.pageSize).map(row =>
      <li key={row.modelId}><strong>{row.code} · {row.name} · {statuses[row.status]}</strong>
        <p>{row.before} → {row.after}</p>
        {row.affectedDevices !== undefined && <span>影响 {String(row.affectedDevices)} 台可见设备</span>}
      </li>)}</ul>
    <Pager {...paging} total={BigInt(filtered.length)} change={patch => page({ ...paging, ...patch })} />
  </>
}

export function Review({ value: p, submit, back, blocked, destructive, existing }: {
  value: CatalogPreview; submit(): void; back(): void; blocked: boolean; destructive?: boolean; existing?(id: string): void
}) {
  const expired = useExpiry(p.expiresAt)
  const [model, setModel] = useState(false)
  const [device, setDevice] = useState(false)
  const [restore, setRestore] = useState(false)
  const stats: [string, ReactNode][] = []
  if (p.maxDepth) stats.push(['最大层深', p.maxDepth])
  if (p.affectedTypes !== undefined) stats.push(['涉及类型', String(p.affectedTypes)])
  if (p.affectedModels !== undefined) stats.push(['涉及型号', String(p.affectedModels)])
  if (p.affectedDevices !== undefined) stats.push(['受影响的可见设备', String(p.affectedDevices)])
  if (p.retainedDevices !== undefined) stats.push(['保留原路径的可见设备', String(p.retainedDevices)])
  if (p.unassigned !== undefined) stats.push(['未分配型号', String(p.unassigned)])
  return <>
    <h3>{p.summary}</h3>
    {p.warnings.map(w => <p key={w} className="note">{w}</p>)}
    <Changes items={p.changes} />
    {!!stats.length && <Details rows={stats} />}
    {!!p.assignments.length && <AssignedModels rows={p.assignments} />}
    {p.duplicateModel && <>
      <h3>型号疑似重复</h3>
      <ul className="device-rows catalog-scroll">{p.matchingModels.map(x => <li key={x.modelId}>
        <strong>{x.code} · {x.name} · {statuses[x.status]}</strong><p>{x.manufacturer} · {x.vendorModel} · {x.hardwareVersion || '未填版本'}</p>
        <p>{path(x.effectiveType!.pathNames)}</p>
        {existing && <Button variant="link" onClick={() => existing(x.modelId)}>查看已有型号</Button>}
      </li>)}</ul>
      <label className="choice"><input type="checkbox" checked={model} onChange={e => setModel(e.target.checked)} />已核对同厂同款，仍需继续</label>
    </>}
    {p.duplicateDevice && <>
      <h3>设备疑似重复</h3>
      <ul>{p.matchingDevices.map(row => <li key={row.deviceId}>{row.deviceCode} · {row.name}</li>)}</ul>
      <label className="choice"><input type="checkbox" checked={device} onChange={e => setDevice(e.target.checked)} />已核对实物重复风险</label>
    </>}
    {p.confirmRestore && <label className="choice"><input type="checkbox" checked={restore} onChange={e => setRestore(e.target.checked)} />确认恢复可用</label>}
    <p className="hint" role="status">{expired ? '预览已过期，请返回重新预览。' : '确认有效至 ' + time(p.expiresAt)}</p>
    <FormActions>
      <Button disabled={blocked} variant="outline" onClick={back}>返回修改</Button>
      <Button variant={destructive ? 'destructive' : 'default'} disabled={blocked || expired || (p.duplicateModel && !model) ||
        (p.duplicateDevice && !device) || (p.confirmRestore && !restore)} onClick={submit}>确认提交</Button>
    </FormActions>
  </>
}

export function Done({ receipt, close, children }: { receipt: Receipt; close(): void; children?: ReactNode }) {
  return <><p role="status">操作已完成</p><Codes receipt={receipt} />{children}
    <FormActions><Button onClick={close}>完成</Button></FormActions></>
}

export function Totals({ title, counts, show }: { title: string; counts: CatalogTotals; show(): void }) {
  const devices = title.includes('设备')
  return <section className="rounded-lg border px-4 pt-1 pb-4">
    <div className="toolbar">
      <h3>{title} · {String(counts.total)}</h3>
      <Button variant="link" size="sm" onClick={show}>查看{title}</Button>
    </div>
    <p className="device-counts">
      <StatusCounts counts={counts} devices={devices} />
      {devices && <span>未关联型号 {String(counts.unlinked)}</span>}
    </p>
  </section>
}

export function TypeSelect({ value, change, leaf = true, exclude, title = '末级类型', all = false, selectedId }: {
  value?: DeviceType; change(next?: DeviceType): void; leaf?: boolean; exclude?: string; title?: string; all?: boolean; selectedId?: string
}) {
  const [input, set] = useState('')
  const [paging, page] = useState(firstPage)
  const q = useRead(routes.listDeviceTypes, { ...paging, selectableOnly: !all, leafOnly: leaf, pathQuery: input.trim() || undefined })
  return <fieldset className="space-y-2">
    <legend>{title}</legend>
    <label>搜索类型路径<input type="search" value={input} placeholder="使用 / 分隔层级" onChange={e => { set(e.target.value); page(firstPage) }} /></label>
    {value && <p className="note">已选 {path(value.pathNames)} <Button variant="link" onClick={() => change()}>清除</Button></p>}
    <Result query={q}>{data => <>
      <div className="catalog-choice">{data.items.map(row =>
        <label className="choice" key={row.typeId}><input type="radio" name="catalog-type" checked={(value?.typeId ?? selectedId) === row.typeId}
          disabled={!!exclude && (row.pathIds.includes(exclude) || !row.allowedActions.includes('device.type.create') && row.leaf && row.allowedActions.includes('device.type.split'))}
          onChange={() => change(row)} /><span>{path(row.pathNames)}</span></label>)}</div>
      {!data.items.length && <p className="hint">没有可选类型，请调整搜索条件或联系分类管理员。</p>}
      <Pager {...paging} total={data.total} change={patch => page({ ...paging, ...patch })} />
    </>}</Result>
  </fieldset>
}

export function History({ id, model = false }: { id: string; model?: boolean }) {
  const [range, set] = useState({ ...firstPage, action: '', from: '', until: '' })
  const [draft, edit] = useState(range)
  const [invalid, flag] = useState(false)
  const fields = { action: range.action || undefined, from: instant(range.from), until: instant(range.until), page: range.page, pageSize: range.pageSize }
  const types = useRead(routes.listTypeEvents, { ...fields, typeId: id }, !model)
  const models = useRead(routes.listModelEvents, { ...fields, modelId: id }, model)
  const list = (data: { items: Event[]; total: bigint }) => <>
    {!data.items.length && <p className="hint">暂无匹配历史。</p>}
    <ul className="device-rows">{data.items.map(e => <li key={e.eventId}>
      <strong>{actions[e.eventType] || e.eventType} · {time(e.occurredAt)}</strong>
      <p>{e.actor?.displayName || '操作人已隐藏'} · 版本 {String(e.version)}</p>
      {e.reason && <p>事由　{e.reason}</p>}
      <Changes items={e.changes} />
      <details><summary>核对编号</summary><p>请求编号 {e.requestId}</p><p>操作编号 {e.operationId}</p>
        {e.batchId && <p>批次 {e.batchId}　项号 {e.itemId}</p>}</details>
    </li>)}</ul>
    <Pager {...range} total={data.total} change={patch => set({ ...range, ...patch })} />
  </>
  return <section className="space-y-3 border-t pt-4">
    <h3>变更记录</h3>
    <form className="catalog-pair" onSubmit={e => {
      e.preventDefault()
      const from = instant(draft.from), until = instant(draft.until)
      if (from && until && from.seconds >= until.seconds) { flag(true); return }
      flag(false); set({ ...draft, page: 1, pageSize: range.pageSize })
    }}>
      <label>动作<select value={draft.action} onChange={e => edit({ ...draft, action: e.target.value })}>
        <option value="">全部动作</option>{Object.entries(actions).filter(([k]) => model ? !['MOVE', 'SPLIT'].includes(k) : !['FIRST_USE', 'CORRECT', 'CLASSIFY'].includes(k))
          .map(([key, label]) => <option key={key} value={key}>{label}</option>)}</select></label>
      {(['from', 'until'] as const).map(k => <label key={k}>{k === 'from' ? '开始（含）' : '截止（不含）'}
        <input type="datetime-local" value={draft[k]} aria-invalid={invalid} onChange={e => edit({ ...draft, [k]: e.target.value })} /></label>)}
      <Button type="submit" variant="outline">筛选历史</Button>
    </form>
    {invalid && <p role="alert">截止时间须晚于开始时间。</p>}
    {model ? <Result query={models}>{list}</Result> : <Result query={types}>{list}</Result>}
  </section>
}
