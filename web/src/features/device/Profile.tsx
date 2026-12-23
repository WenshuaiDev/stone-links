import { useId, useRef, useState } from 'react'
import { api, usePrivateSession } from '@/app/session'
import { AccordionItem, Button } from '@/components/ui'
import { FormActions } from '@/components/layout'
import { DraftGuard } from '@/features/access/Shared'
import { ErrorReason } from '@/gen/common/v1/error_pb'
import type { MessageInitShape } from '@bufbuild/protobuf'
import type { CatalogOption } from '@/gen/device/v1/device_pb'
import { Materials } from '@/features/material/Materials'
import { materialCodes } from '@/features/material/files'
import { Choices, modelText, optionId, optionText } from './Choices'
import { DeviceField as F, type DevicePatchSchema, DeviceStatus as S, type Actor, type DeviceDetail, type DeviceRow, type Preview, type Receipt } from '@/gen/device/v1/shared_pb'
import { ApiFailure } from '@/lib/client'
import { issueText } from '@/lib/issues'
import { deviceRoutes as routes } from './api'
import { fields, labels, limits, grants, target, useWorkspace, validateInput, type Field } from './model'
import { RowActions } from './Ledger'
import { Changes, Codes, Details, fallback, firstPage, instant, Pager, refreshRecords, Result, Sheet, Status, time, useExpiry, useRead, useTask } from './shared'

const actorName = (actor?: Pick<Actor, 'displayName' | 'id'>) => actor?.displayName || actor?.id || '未记录'
const events: Record<string, string> = {
  REGISTER: '手动登记', IMPORT: '导入登记', UPDATE: '编辑资料', FIRST_ENABLE: '首次启用', DISABLE: '停用',
  TYPE_CHANGED: '随类型路径变化', MODEL_CHANGED: '随型号调整',
  BIND_MODEL: '补关联型号', REPLACE_MODEL: '更正型号', UNBIND_MODEL: '解除关联', BATCH_BIND_MODEL: '批量补关联',
  RE_ENABLE: '重新启用', RETIRE: '退役', JOIN: '加入分组', LEAVE: '移出分组',
}

function History({ id }: { id: string }) {
  const [params, set] = useState({ ...firstPage, eventType: '', from: '', until: '' })
  const [draft, change] = useState(params)
  const [error, show] = useState(false)
  const query = useRead(routes.listDeviceHistory, {
    deviceId: id, page: params.page, pageSize: params.pageSize, eventType: params.eventType || undefined,
    from: instant(params.from), until: instant(params.until),
  })
  return <div className="d-flex flex-column gap-3 border-top pt-3">
    <form className="d-flex flex-column gap-3" onSubmit={e => {
      e.preventDefault()
      const from = instant(draft.from), until = instant(draft.until)
      if ((draft.from && !from) || (draft.until && !until) || (from && until && from.seconds >= until.seconds)) { show(true); return }
      show(false); set({ ...draft, page: 1, pageSize: params.pageSize })
    }}>
      <label className="d-block">
        <span className="form-label">事件类型</span>
        <select className="form-select" value={draft.eventType} onChange={e => change({ ...draft, eventType: e.target.value })}>
          <option value="">全部</option>{Object.entries(events).map(([value, name]) => <option value={value} key={value}>{name}</option>)}
        </select>
      </label>
      {(['from', 'until'] as const).map(key => <label key={key} className="d-block">
        <span className="form-label">{key === 'from' ? '开始（含）' : '截止（不含）'} · 北京时间</span>
        <input className={error ? 'form-control is-invalid' : 'form-control'} type="datetime-local" step="1" value={draft[key]} aria-invalid={error} onChange={e => change({ ...draft, [key]: e.target.value })} />
      </label>)}
      {error && <p role="alert" className="alert alert-danger">请检查时间，截止必须晚于开始。</p>}
      <Button type="submit" variant="outline">筛选历史</Button>
    </form>
    <Result query={query}>{data => <>
      {!data.items.length && <p className="text-secondary">没有符合条件的历史事件</p>}
      <ul className="list-group list-group-flush device-rows">{data.items.map(e => <li className="list-group-item" key={e.eventId}>
        <strong>{events[e.eventType] ?? e.eventType} · {time(e.occurredAt)}</strong>
        <p>{e.actor ? actorName(e.actor) : '操作者受限'} · {({ MODEL: '型号', TYPE: '类型', MANUAL: '手动办理', EXCEL: '导入', BATCH: '批量办理' } as Record<string, string>)[e.source] ?? e.source} · 版本 {String(e.version)}</p>
        {['JOIN', 'LEAVE'].includes(e.eventType) && <p>{e.group?.name || '受限分组'}</p>}
        {e.reason && <p>原因　{e.reason}</p>}
        <Changes items={e.changes} />
        <AccordionItem title="核对编号">
          <p>请求编号　{e.requestId}</p><p>业务操作编号　{e.operationId}</p>
          {e.batchId && <p>批次编号　{e.batchId}</p>}{e.itemId && <p>批次项编号　{e.itemId}</p>}
        </AccordionItem>
      </li>)}</ul>
      <Pager {...params} total={data.total} change={v => set({ ...params, ...v })} />
    </>}</Result>
  </div>
}

const readMaterials = [materialCodes.preview, materialCodes.download, materialCodes.history]

function LinkedMaterials({ deviceId, modelId, actions }: { deviceId: string; modelId: string; actions: string[] }) {
  const { permissions } = usePrivateSession()
  const [library, selectLibrary] = useState(false)
  const canOpen = permissions.includes(grants.models) && readMaterials.some(code => permissions.includes(code))
  const fromLibrary = canOpen && library
  const query = useRead(routes.getDeviceModel, { modelId }, fromLibrary)
  return <>
    {canOpen && <Button variant="outline" aria-expanded={fromLibrary} onClick={() => selectLibrary(!library)}>
      {fromLibrary ? '收起型号库资料' : '从型号库查看资料'}
    </Button>}
    {fromLibrary ? <Result query={query}>{data => {
      const allowed = data.model!.allowedActions
      return readMaterials.some(code => allowed.includes(code))
        ? <Materials modelId={modelId} actions={allowed} />
        : <p className="text-secondary">无型号资料查看权限。</p>
    }}</Result> : <Materials modelId={modelId} sourceDeviceId={deviceId} actions={actions} />}
  </>
}

function Linked({ row }: { row: DeviceRow }) {
  const query = useRead(routes.getLinkedModel, { deviceId: row.deviceId })
  return <Result query={query}>{data => data.modelSummary && data.modelSummary.modelId === row.modelSummary?.modelId ?
    <LinkedMaterials key={data.modelSummary.modelId} modelId={data.modelSummary.modelId} deviceId={row.deviceId} actions={data.allowedActions} /> :
    <p className="alert alert-warning">型号关联已变化，请刷新设备详情。</p>}</Result>
}

function Facts({ info }: { info: DeviceDetail }) {
  const d = info.device!
  const [history, toggle] = useState(false)
  return <>
    <div className="d-flex align-items-center gap-2 flex-wrap">
      <h2 className="mb-0">{d.name}</h2><Status value={d.status} />
      <span className="font-monospace text-secondary">{d.deviceCode}</span>
    </div>
    <RowActions row={d} detail />
    {d.status === S.ENABLED && <p className="alert alert-info">退役前需先停用设备。</p>}
    {d.status === S.RETIRED && <p className="alert alert-warning">退役不可恢复。只能查阅资料或由分组侧移出，不能再次入组。</p>}
    <h3>基本资料</h3>
    <Details rows={[
      ['设备 ID', d.deviceId], ['分类来源', d.modelSummary ? '随型号确定' : '直接分类'], ['设备类型', d.effectiveType?.pathNames.join(' / ')], ['设备厂商', d.manufacturer],
      ['设备型号', modelText(d.modelSummary)], ['目录更新时间', time(d.catalogUpdatedAt)],
      ['出厂序列号', d.serialNumber], ['备注', info.remark], ['登记人', actorName(info.createdBy)], ['登记时间', time(d.createdAt)],
      ['最后修改人', actorName(info.updatedBy)], ['修改时间', time(d.updatedAt)], ['资料版本', String(d.version)],
      ['首次启用', info.firstEnabledAt ? time(info.firstEnabledAt) : '尚未启用'],
    ]} />
    {d.modelSummary && <><h3>{d.status === S.RETIRED ? '退役时型号 · 当前公共资料' : '型号公共资料'}</h3><Linked row={d} /></>}
    <h3>所属组</h3>
    <p>{d.ungrouped ? '未分组' : d.groups.map(g => g.name).join('、') || '暂无可见分组'}</p>
    {info.retiredAt && <Details rows={[['退役时间', time(info.retiredAt)], ['退役人', actorName(info.retiredBy)],
      ['退役原因', info.retireReason], ['退役时可见组', info.retiredGroups.map(g => g.name).join('、') || '暂无可见分组']]} />}
    {d.allowedActions.includes(grants.history) && <>
      <Button variant="outline" aria-expanded={history} onClick={() => toggle(!history)}>操作历史</Button>
      {history && <History id={d.deviceId} />}
    </>}
  </>
}

export function Profile({ id }: { id: string }) {
  const query = useRead(routes.getDevice, { deviceId: id })
  return <Sheet title="设备详情">
    <Result query={query}>{data => <Facts info={data.detail!} />}</Result>
  </Sheet>
}

export function Editor({ id }: { id?: string }) {
  const query = useRead(routes.getDevice, { deviceId: id }, !!id)
  if (!id) return <EditForm />
  if (query.isSuccess && query.data.detail!.device!.allowedActions.includes(grants.edit)) {
    return <EditForm original={query.data.detail!} />
  }
  return <Sheet title="编辑设备">
    <Result query={query}>{() => <p>设备状态或权限已变化，无法编辑。</p>}</Result>
  </Sheet>
}

function read(detail?: DeviceDetail) {
  const row = detail?.device
  return {
    name: row?.name ?? '', deviceCode: row?.deviceCode ?? '',
    manufacturer: row?.manufacturer ?? '', serialNumber: row?.serialNumber ?? '', remark: detail?.remark ?? '',
  }
}
function cleaned(input: Record<Field, string>) {
  const next = { ...input }
  for (const field of fields) next[field] = next[field].trim()
  next.deviceCode = next.deviceCode.replace(/[a-z]/g, c => c.toUpperCase())
  return next
}

function EditForm({ original }: { original?: DeviceDetail }) {
  const { open, close } = useWorkspace()
  const { user } = usePrivateSession()
  const task = useTask()
  const [base, update] = useState(original)
  const [draft, set] = useState(read(base))
  const [usingModel, mode] = useState(false)
  const [choice, choose] = useState<CatalogOption>()
  const [typeError, warn] = useState(false)
  const linked = base?.device?.modelSummary || choice?.modelSummary
  const typeId = choice?.effectiveType?.typeId ?? base?.device?.effectiveType?.typeId
  const [latest, compare] = useState<DeviceDetail>()
  const [preview, show] = useState<Preview>()
  const [receipt, finish] = useState<{ receipt: Receipt; device?: DeviceRow }>()
  const [confirmed, confirm] = useState(false)
  const [errors, report] = useState<Partial<Record<Field, string>>>({})
  const form = useRef<HTMLFormElement>(null)
  const prefix = useId()
  const expired = useExpiry(preview?.expiresAt)
  const codeEditable = !base || (base.device?.status === S.PENDING && !base.firstEnabledAt)
  const normalized = cleaned(draft)
  const previous = read(base)
  const dirty = !!choice?.modelSummary || typeId !== base?.device?.effectiveType?.typeId || fields.some(field => previous[field] !== normalized[field])
  const startOver = () => {
    finish(undefined); show(undefined); set(read()); confirm(false); report({}); mode(false); choose(undefined); warn(false)
  }
  const check = () => {
    const issues = validateInput(draft, codeEditable, !base)
    report(issues)
    const first = fields.find(f => issues[f])
    if (first) { form.current?.querySelector<HTMLInputElement>('[name="' + first + '"]')?.focus(); return }
    if (!typeId) { warn(true); return }
    const patch: MessageInitShape<typeof DevicePatchSchema> = { changedFields: [] }
    const { manufacturer, deviceCode, ...ordinary } = normalized
    if (codeEditable && previous.deviceCode !== deviceCode) { patch.changedFields!.push(F.DEVICE_CODE); patch.deviceCode = deviceCode }
    const fieldTypes = { name: F.NAME, serialNumber: F.SERIAL_NUMBER, remark: F.REMARK }
    for (const key of Object.keys(fieldTypes) as (keyof typeof fieldTypes)[]) {
      if (ordinary[key] !== previous[key]) { patch.changedFields!.push(fieldTypes[key]); patch[key] = ordinary[key] }
    }
    if (!linked && typeId !== base?.device?.effectiveType?.typeId) { patch.changedFields!.push(F.DIRECT_TYPE_ID); patch.directTypeId = typeId }
    if (!linked && previous.manufacturer !== manufacturer) { patch.changedFields!.push(F.DIRECT_MANUFACTURER); patch.directManufacturer = manufacturer }
    void task.run(async signal => {
      try {
        const result = base
          ? await api(routes.previewDeviceUpdate, { target: target(base.device!), input: patch }, signal)
          : await api(routes.previewRegistration, { input: {
            ...ordinary, deviceCode: deviceCode || undefined, profile: linked ? { case: 'modelId', value: linked.modelId }
              : { case: 'direct', value: { typeId, manufacturer: manufacturer || undefined } },
          } }, signal)
        show(result.preview)
        confirm(false)
      } catch (e) {
        if (e instanceof ApiFailure) {
          const field = fields.find(f => e.issue?.violations.some(v => v.field.split('.').at(-1) === f))
          if (field || e.issue?.detailCode === 'CODE_TAKEN') report({ [field || 'deviceCode']: issueText(e) })
        }
        throw e
      }
    })
  }
  const submit = () => {
    if (!preview || expired || (preview.duplicate && !confirmed)) return
    const operationId = crypto.randomUUID()
    const data = { operationId, previewToken: preview.previewToken, confirmDuplicate: preview.duplicate && confirmed }
    void task.run(async signal => {
      try {
        const result = base ? await api(routes.updateDevice, data, signal) : await api(routes.registerDevice, data, signal)
        finish({ receipt: result.receipt!, device: result.device })
        show(undefined)
        refreshRecords()
      } catch (err) {
        if (!(err instanceof ApiFailure && err.uncertain)) show(undefined)
        if (err instanceof ApiFailure && err.issue?.detailCode === 'CODE_TAKEN') report({ deviceCode: issueText(err) })
        throw err
      }
    }, { type: 'item', id: operationId })
  }
  const title = base ? '编辑设备' : '登记设备'
  if (receipt) return <Sheet title={base ? '资料已更新' : '登记成功'} hint={'登记人 · ' + actorName(base?.createdBy ?? user)}>
    {receipt.device && <div className="d-flex flex-column gap-2"><h2>{receipt.device.name}</h2><code>{receipt.device.deviceCode}</code> <Status value={receipt.device.status} /></div>}
    <Codes receipt={receipt.receipt} />
    <FormActions>
      <Button variant="outline" onClick={close}>返回台账</Button>
      {receipt.device && <Button variant="outline" onClick={() => open({ kind: 'view', id: receipt.device!.deviceId })}>查看详情</Button>}
      {!base && <Button onClick={startOver}>继续登记</Button>}
    </FormActions>
  </Sheet>
  if (task.error instanceof ApiFailure && [403, 404].includes(task.error.issue?.code ?? 0)) {
    return <Sheet title={title}>{task.feedback}</Sheet>
  }
  const conflict = task.error instanceof ApiFailure && task.error.reason === ErrorReason.VERSION_CONFLICT
  return <Sheet title={title} hint={base ? '资料版本 ' + base.device?.version + ' · 留空将清除选填项。' : undefined}
    busy={task.pending} dirty={dirty && !task.unknown}>
    <DraftGuard dirty={dirty && !task.unknown} />
    {task.feedback}
    {task.unknown ? <p className="alert alert-warning">请核对操作编号及请求编号，未确认结果前请勿重新保存。</p> :
      preview ? <>
        <h2>核对资料</h2>
        <p>{preview.summary}</p>
        {base ? <Changes items={preview.changes} /> : <Details rows={fields.map(field =>
          [labels[field], (field === 'manufacturer' ? preview.manufacturer : preview.input?.[field]) || (field === 'deviceCode' ? '保存时自动分配' : '未填写')])} />}
        <Details rows={[['设备类型', preview.effectiveType?.pathNames.join(' / ')], ['关联型号', modelText(preview.modelSummary)]]} />
        {preview.duplicate && <div className="alert alert-warning">
          {preview.warnings.map(s => <p key={s}>{s}</p>)}
          {preview.matches.map(item => <p key={item.deviceId}>{item.deviceCode} · {item.name}</p>)}
          <label className="form-check mb-0">
            <input className="form-check-input" type="checkbox" checked={confirmed} onChange={e => confirm(e.target.checked)} />
            <span className="form-check-label">已核实，仍要保存</span>
          </label>
        </div>}
        <p className={expired ? 'alert alert-warning' : 'text-secondary'}>{expired ? '预览已过期，请返回重新核对' : '请于北京时间 ' + time(preview.expiresAt) + ' 前确认'}</p>
        <FormActions>
          <Button variant="outline" disabled={task.pending} onClick={() => show(undefined)}>返回修改</Button>
          <Button disabled={task.pending || expired || (preview.duplicate && !confirmed)} onClick={submit}>{task.pending ? '提交中…' : '确认保存'}</Button>
        </FormActions>
      </> : <form ref={form} className="d-flex flex-column gap-3" noValidate autoComplete="off" onSubmit={e => { e.preventDefault(); if (dirty) check() }}>
        <fieldset disabled={task.pending} className="d-flex flex-column gap-3">
          {!base && <div className="d-flex gap-3 flex-wrap">{[false, true].map(value => <label key={String(value)} className="form-check mb-0">
            <input className="form-check-input" type="radio" name="registration" checked={usingModel === value} onChange={() => { mode(value); choose(undefined); warn(false) }} />
            <span className="form-check-label">{value ? '按型号登记' : '直接选择类型'}</span>
          </label>)}</div>}
          {base?.device?.modelSummary ? <p className="alert alert-info">类型和厂商随型号维护。{modelText(linked)}</p> :
            <Choices key={String(usingModel)} purpose={base ? 'edit' : 'register'} model={usingModel} items={base ? [base.device!] : []}
              selected={choice ? { id: optionId(choice), label: optionText(choice) } : base ?
                { id: base.device!.effectiveType!.typeId, label: base.device!.effectiveType!.pathNames.join(' / ') } : undefined}
              choose={value => { choose(value); warn(false) }} />}
          {typeError && <p role="alert" className="invalid-feedback d-block">{usingModel ? '请选择设备型号' : '请选择设备类型'}</p>}
          {fields.map(key => {
            const code = key === 'deviceCode'
            const locked = (code && !codeEditable) || (key === 'manufacturer' && !!linked)
            const required = key === 'name' || (code && !!base && !locked)
            return <div key={key}>
              <label className="d-block">
                <span className={required ? 'form-label required' : 'form-label'}>{labels[key]}</span>
                <input className={errors[key] ? 'form-control is-invalid' : 'form-control'} name={key} aria-label={labels[key]} value={key === 'manufacturer' && linked ? linked.manufacturer : draft[key]} required={required} readOnly={locked}
                  placeholder={code && !base ? '留空自动分配' : '最多 ' + limits[key] + ' 个字符'}
                  onChange={e => { set({ ...draft, [key]: e.target.value }); report({ ...errors, [key]: undefined }) }}
                  aria-invalid={!!errors[key]} aria-describedby={errors[key] ? prefix + key : undefined} />
              </label>
              {code && <p className="form-hint">{locked ? '首次启用后永久锁定编码' :
                '英文字母统一转大写' + (normalized.deviceCode ? ' · ' + normalized.deviceCode : '')}</p>}
              {errors[key] && <p role="alert" className="invalid-feedback d-block" id={prefix + key}>{errors[key]}</p>}
            </div>
          })}
        </fieldset>
        {base && conflict && <Button variant="outline" onClick={() => task.run(async signal => {
          const { detail } = await api(routes.getDevice, { deviceId: base.device!.deviceId }, signal)
          if (!detail?.device?.allowedActions.includes(grants.edit)) return close()
          compare(detail)
        })}>对照最新版本</Button>}
        {latest && <div className="d-flex flex-column gap-2"><p className="alert alert-warning">最新资料版本 {String(latest.device!.version)}。下列字段与当前草稿不同，请逐项核对。</p>
          <Details rows={fields.filter(key => read(latest)[key] !== normalized[key]).map(key => [labels[key], fallback(read(latest)[key])])} />
          <Button onClick={() => { update(latest); compare(undefined); if (latest.device?.modelSummary) choose(undefined); if (latest.firstEnabledAt) set({ ...draft, deviceCode: latest.device!.deviceCode }) }}>
            保留草稿并使用最新版本
          </Button></div>}
        <FormActions><Button type="submit" disabled={!dirty || task.pending || !!latest || conflict}>{task.pending ? '核对中…' : '预检资料'}</Button></FormActions>
      </form>}
  </Sheet>
}
