import { useEffect, useRef, useState, type ReactNode } from 'react'
import { timestampDate, type Timestamp } from '@bufbuild/protobuf/wkt'
import type { Difference, Receipt } from '@/gen/device/v1/shared_pb'
import { DeviceStatus as S } from '@/gen/device/v1/shared_pb'
import { Problem } from '@/components/Feedback'
import { Button, Panel, StateTag } from '@/components/ui'
import { FormActions } from '@/components/layout'
import { Pagination, usePageCorrection } from '@/components/list'
import { queryClient } from '@/app/session'
import { ApiFailure } from '@/lib/client'
import { dateTime } from '@/lib/utils'
import { labels, stateNames, useWorkspace, type Check, type Field } from './model'
import { reasons } from './api'

export { firstPage, Result, useRead, type Page } from '@/features/access/Shared'
export { instant } from '@/features/access/values'
export type DeviceHeader = { renderHeader(actions?: ReactNode): ReactNode }

export function Pager({ page, pageSize, total, change }: {
  page: number; pageSize: number; total: bigint; change(patch: { page?: number; pageSize?: number }): void
}) {
  usePageCorrection(page, pageSize, total, change)
  return <Pagination page={page} pageSize={pageSize} total={total} change={change} sizes={[20, 50, 100]} />
}

export function Status({ value }: { value: S }) {
  const tone = value === S.PENDING ? 'amber' : value === S.ENABLED ? 'green' : value === S.DISABLED ? 'red' : 'gray'
  return <StateTag tone={tone}>{stateNames[value]}</StateTag>
}

type Distribution = { pending: bigint; enabled: bigint; disabled: bigint; retired: bigint }
export function StatusCounts({ counts, devices = true }: { counts: Distribution; devices?: boolean }) {
  return <>
    <StateTag tone="amber">待启用 {String(counts.pending)}</StateTag>
    <StateTag tone="green">已启用 {String(counts.enabled)}</StateTag>
    <StateTag tone="red">已停用 {String(counts.disabled)}</StateTag>
    {devices && <StateTag tone="gray">已退役 {String(counts.retired)}</StateTag>}
  </>
}
export const time = (value?: Timestamp) => value ? dateTime(value) : '未记录'
export const fallback = (value?: string) => value || '未填写'
export function Details({ rows }: { rows: [string, ReactNode][] }) {
  return <dl className="datagrid datagrid-horizontal device-facts mb-0">{rows.map(([title, value]) =>
    <div className="datagrid-item" key={title}>
      <dt className="datagrid-title">{title}</dt>
      <dd className="datagrid-content">{value || '未填写'}</dd>
    </div>)}</dl>
}

const changeLabels: Record<string, string> = {
  status: '管理状态', typeName: '设备类型', typePath: '类型路径', directTypeId: '直接类型', model: '关联型号',
  modelName: '型号名称', code: '型号编码', path: '类型路径', manufacturer: '厂商',
  modelCode: '型号编码', directManufacturer: '直接厂商', vendorModel: '厂商型号', hardwareVersion: '硬件版本',
}
export function Changes({ items }: { items: Difference[] }) {
  if (!items.length) return null
  return <ul className="list-group">{items.map((item, i) => <li key={i} className="list-group-item">
    <strong>{labels[item.field as Field] || changeLabels[item.field] || item.field}</strong>
    <p className="mb-0">{fallback(item.before)} → {fallback(item.after)}</p>
  </li>)}</ul>
}

export function Codes({ receipt }: { receipt: Receipt }) {
  return <Details rows={[
    ['办理结果', receipt.outcome === 'SUCCESS' || receipt.outcome === 'COMPLETED' ? '已完成' : receipt.outcome],
    ['业务操作编号', receipt.operationId], ['请求编号', receipt.requestId],
    ...([['客户端请求编号', receipt.clientRequestId], ['目标编号', receipt.targetId], ['批次编号', receipt.batchId],
      ['版本', receipt.version?.toString()], ['说明', reasons[receipt.reasonCode ?? ''] ?? receipt.reasonCode]]
      .filter(([, v]) => !!v) as [string, string][]),
  ]} />
}

export function useExpiry(expires?: Timestamp) {
  const [expired, set] = useState(false)
  const deadline = expires ? timestampDate(expires).getTime() : 0
  useEffect(() => {
    set(false)
    if (!deadline) return
    const timer = setTimeout(() => set(true), Math.max(0, deadline - Date.now()))
    return () => clearTimeout(timer)
  }, [deadline])
  return expired || (!!expires && deadline <= Date.now())
}

export function refreshRecords() {
  void queryClient.invalidateQueries({ predicate: q => !['getMe', 'GetMe'].includes(String(q.queryKey[0])) })
}

// Keep only one operation in flight per panel, including file chunks. An
// interrupted mutation can be checked by its business ID, never auto-replayed.
export function useTask() {
  const active = useRef<AbortController | undefined>(undefined)
  const [pending, setPending] = useState(false)
  const [error, setError] = useState<unknown>()
  const [check, setCheck] = useState<Check>()
  const { record, open } = useWorkspace()
  useEffect(() => () => active.current?.abort(), [])
  const unknown = check && error instanceof ApiFailure && error.uncertain
  async function run(work: (signal: AbortSignal) => Promise<void>, attempt?: Check) {
    if (active.current || unknown) return
    const controller = new AbortController()
    active.current = controller
    setPending(true)
    setError(undefined)
    setCheck(attempt)
    if (attempt) record(attempt)
    try {
      await work(controller.signal)
    } catch (err) {
      if (!controller.signal.aborted) setError(err)
    } finally {
      active.current = undefined
      setPending(false)
    }
  }
  const feedback = !!error && <Problem error={error}>
    {error instanceof ApiFailure && error.issue?.violations.map((v, i) => <p key={i}>{v.field} {v.message}</p>)}
    {check && <><p>{check.batchId && '批次编号 ' + check.batchId}</p>
      <Button variant="link" onClick={() => open({ kind: 'check', check })}>核对本次操作</Button></>}
  </Problem>
  return { run, error, pending, unknown, feedback }
}

export function Sheet({ title, hint, children, busy, dirty = false, onCancel }: {
  title: string; hint?: ReactNode; children: ReactNode; busy?: boolean; dirty?: boolean; onCancel?(): void
}) {
  const { close, restore } = useWorkspace()
  const [confirm, set] = useState(false)
  const exit = onCancel ?? close
  return <Panel title={title} description={hint} drawer busy={busy} onClose={() => dirty ? set(true) : exit()} onRestore={restore}>
    <div className="device-sheet d-flex flex-column gap-3">{children}</div>
    {confirm && <Panel title="放弃未保存的修改？" onClose={() => set(false)}>
      <FormActions><Button variant="outline" onClick={() => set(false)}>继续编辑</Button>
        <Button variant="destructive" onClick={exit}>放弃修改</Button></FormActions>
    </Panel>}
  </Panel>
}
