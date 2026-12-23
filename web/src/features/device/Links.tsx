import { useState } from 'react'
import { api } from '@/app/session'
import { FormActions } from '@/components/layout'
import { Button } from '@/components/ui'
import type { CatalogOption } from '@/gen/device/v1/device_pb'
import type { BatchPreview, Preview, Receipt } from '@/gen/device/v1/shared_pb'
import { deviceRoutes as routes } from './api'
import { Choices, optionId, optionText } from './Choices'
import { grants, target, useWorkspace, validate, type Dialog } from './model'
import { Items, Progress, Results, useProgress } from './Results'
import { Changes, Codes, refreshRecords, Sheet, time, useExpiry, useTask } from './shared'

const titles = { bind: '补关联型号', unbind: '解除关联', replace: '更正型号', batch: '批量补关联' }
type Decision = { confirmDifference: boolean; confirmDuplicate: boolean }
const empty = { confirmDifference: false, confirmDuplicate: false }
function DecisionFields({ row, value, change }: { row: { duplicate: boolean; differenceRequired: boolean }; value: Decision; change(value: Decision): void }) {
  return <>
    {row.differenceRequired && <label className="form-check mb-0">
      <input className="form-check-input" type="checkbox" checked={value.confirmDifference}
        onChange={e => change({ ...value, confirmDifference: e.target.checked })} />
      <span className="form-check-label">已核对类型和厂商差异</span>
    </label>}
    {row.duplicate && <label className="form-check mb-0">
      <input className="form-check-input" type="checkbox" checked={value.confirmDuplicate}
        onChange={e => change({ ...value, confirmDuplicate: e.target.checked })} />
      <span className="form-check-label">已核实疑似重复，仍要关联</span>
    </label>}
  </>
}

export function Links({ mode, items, oldModelId }: Extract<Dialog, { kind: 'link' }>) {
  const { open, close } = useWorkspace()
  const task = useTask()
  const progress = useProgress()
  const [option, choose] = useState<CatalogOption>()
  const [reason, describe] = useState('')
  const [preview, show] = useState<Preview>()
  const [plan, display] = useState<BatchPreview>()
  const [receipt, finish] = useState<Receipt>()
  const [decision, decide] = useState(empty)
  const [decisions, set] = useState<Record<string, Decision>>({})
  const expires = preview?.expiresAt ?? plan?.expiresAt
  const expired = useExpiry(expires)
  const model = option?.modelTarget
  const needsReason = mode === 'replace' || mode === 'unbind'
  const problem = needsReason && validate(reason, 256, true)
  const busy = task.pending || progress.pending
  const current = items[0]!
  function check() {
    if (problem || (!model && mode !== 'unbind')) return
    const input = { target: target(current), oldModelId, reason: reason.trim() }
    set({}); decide(empty)
    void task.run(async signal => {
      switch (mode) {
        case 'bind': return show((await api(routes.previewModelBinding, { target: input.target, model }, signal)).preview)
        case 'replace': return show((await api(routes.previewModelReplacement, { ...input, model }, signal)).preview)
        case 'unbind': return show((await api(routes.previewModelDetachment, input, signal)).preview)
        case 'batch': return display((await api(routes.previewBatchModelBinding, { items: items.map(target), model }, signal)).preview)
      }
    })
  }
  const blocked = preview && ((preview.differenceRequired && !decision.confirmDifference) || (preview.duplicate && !decision.confirmDuplicate))
  function submit() {
    if (expired || blocked || busy) return
    const operationId = crypto.randomUUID()
    if (plan) {
      progress.execute(grants.batchBind, { operationId, batchId: plan.batchId, previewToken: plan.previewToken,
        confirmations: Object.entries(decisions).map(([itemId, values]) => ({ itemId, ...values })) })
    } else if (preview) {
      const input = { operationId, previewToken: preview.previewToken }
      void task.run(async signal => {
        const response = mode === 'unbind' ? await api(routes.unbindDeviceModel, input, signal)
          : mode === 'replace' ? await api(routes.replaceDeviceModel, { ...input, ...decision }, signal)
            : await api(routes.bindDeviceModel, { ...input, ...decision }, signal)
        finish(response.receipt)
        refreshRecords()
      }, { type: 'item', id: operationId })
    }
  }
  return <Sheet title={titles[mode]} busy={busy} dirty={!receipt && !progress.batch && !!(reason || option)}
    hint={mode === 'batch' ? '共 ' + items.length + ' 台，仅补充未关联的设备。' : current.deviceCode + ' · ' + current.name}>
    {task.feedback}{progress.feedback}
    {progress.pending ? <Progress task={progress} /> : progress.batch ? <Results initial={progress.batch} /> : receipt ? <>
      <Codes receipt={receipt} />
      <FormActions><Button variant="outline" onClick={close}>返回台账</Button>
        <Button onClick={() => open({ kind: 'view', id: current.deviceId })}>查看详情</Button></FormActions>
    </> : (task.unknown || progress.unknown) ? <p>请先核对办理结果。</p> : preview || plan ? <>
      <h2>核对变更</h2>
      <p>{preview?.summary ?? plan?.summary}</p>
      {option && <p>{optionText(option)}</p>}
      {(preview?.warnings ?? plan?.warnings ?? []).map(s => <p key={s} className="alert alert-warning">{s}</p>)}
      {preview && <>
        {mode === 'unbind' && <p className="alert alert-warning">保留类型　{preview.effectiveType?.pathNames.join(' / ')}<br />保留厂商　{preview.manufacturer || '未填写'}</p>}
        <Changes items={preview.changes} />
        {preview.matches.map(row => <p key={row.deviceId}>匹配档案　{row.deviceCode} · {row.name}</p>)}
        <DecisionFields row={preview} value={decision} change={decide} />
      </>}
      {plan && <>
        <p className="alert alert-warning">可办理 {plan.counts?.ready}，待确认 {plan.counts?.duplicate}，跳过 {plan.counts?.skipped}，失败 {plan.counts?.failed}。未确认的差异或疑似重复项将跳过。</p>
        <Items rows={plan.items} control={row => row.result === 'DUPLICATE' &&
          <DecisionFields row={row} value={decisions[row.itemId] ?? empty} change={v => set({ ...decisions, [row.itemId]: v })} />} />
      </>}
      <p className={expired ? 'alert alert-warning' : 'text-secondary'}>{expired ? '预览已过期，请重新核对' : '请于北京时间 ' + time(expires) + ' 前确认'}</p>
      <FormActions>
        <Button variant="outline" disabled={busy} onClick={() => { show(undefined); display(undefined) }}>返回修改</Button>
        <Button disabled={expired || busy || blocked || !!task.error || !!progress.error} onClick={submit}>确认{titles[mode]}</Button>
      </FormActions>
    </> : <>
      {mode === 'unbind' ? <p className="alert alert-warning">解除后保留当前类型与厂商，设备将不再跟随型号变化，也不再通过此关联提供资料。</p> :
        <Choices purpose={mode} model items={items} choose={choose}
          selected={option && { id: optionId(option), label: optionText(option) }} />}
      {needsReason && <label className="d-block">
        <span className="form-label">办理事由（必填）</span>
        <input className={reason && problem ? 'form-control is-invalid' : 'form-control'} aria-required="true" aria-invalid={!!reason && !!problem}
          value={reason} maxLength={256} onChange={e => describe(e.target.value)} />
      </label>}
      {reason && problem && <p role="alert" className="alert alert-danger">{problem}</p>}
      <FormActions><Button disabled={busy || !!problem || (mode !== 'unbind' && !model)} onClick={check}>预检关联</Button></FormActions>
    </>}
  </Sheet>
}
