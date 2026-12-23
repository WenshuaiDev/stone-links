import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Image, ImageOff, Plus } from 'lucide-react'
import { api, useIdentityKey } from '@/app/session'
import { DataList, type ListField } from '@/components/list'
import { Button, Panel } from '@/components/ui'
import { deviceRoutes as routes } from '@/features/device/api'
import { firstPage, instant, Pager, refreshRecords, Result, time, useTask } from '@/features/device/shared'
import { MaterialCategory as C, type MaterialList, type MaterialRow } from '@/gen/device/v1/material_pb'
import { Delivery } from './Delivery'
import { categories, changeLabels, Editor } from './Editor'
import { bytes, materialCodes as codes, materialTarget, type Model, type Source } from './files'
import './material.css'

type Props = { modelId: string; actions: string[]; target?: Model; sourceDeviceId?: string }
type Edit = { row?: MaterialRow; remove?: boolean }
type Selection = { row: MaterialRow; preview: boolean }
const initial = { ...firstPage, category: C.UNSPECIFIED as C, title: '', version: '', from: '', until: '' }
const fields: ListField<MaterialRow>[] = [
  { key: 'title', label: '标题', kind: 'identity', width: 200, group: '资料', render: r => <>
    {r.cover && <span className="tag">封面</span>} {r.metadata!.title}
  </> },
  { key: 'category', label: '类别', kind: 'subtitle', group: '资料', render: r => categories[r.metadata!.category] },
  { key: 'version', label: '版次', group: '修订', render: r => <>
    修订 {r.revisionNo}{r.metadata?.versionLabel && ' · ' + r.metadata.versionLabel}
    {r.actor && r.current && <span className="tag">当前</span>}
  </> },
  { key: 'date', label: '更新（北京）', width: 150, group: '修订', render: r => time(r.updatedAt) },
  { key: 'source', label: '来源', width: 145, render: r => r.external ? '外部链接 · 不支持预览'
    : <>本地文件 · {r.mediaType.endsWith('.document') ? 'DOCX' : r.mediaType.endsWith('.sheet') ? 'XLSX'
      : r.mediaType.split('/').pop()?.toUpperCase()} · {bytes(r.size)}{!r.previewable && ' · 不支持预览'}</> },
  { key: 'note', label: '说明', kind: 'secondary', render: r => r.metadata?.note || '未填写' },
]
const historyFields: ListField<MaterialRow>[] = [
  ...fields,
  { key: 'by', label: '操作人', render: r => r.actor?.displayName || r.actor?.id },
  { key: 'changed', label: '变更字段', render: r => r.changedFields.map(key => changeLabels[key] || key).join('、') },
  { key: 'reason', label: '变更说明', render: r => r.changeNote || '首次发布' },
]

function ReadActions({ row, select }: { row: MaterialRow; select(value: Selection): void }) {
  return <>
    {row.previewable && row.allowedActions.includes(codes.preview) &&
      <Button variant="outline" size="sm" onClick={() => select({ row, preview: true })}>预览</Button>}
    {row.allowedActions.includes(codes.download) &&
      <Button variant="outline" size="sm" onClick={() => select({ row, preview: false })}>{row.external ? '访问外站' : '下载'}</Button>}
  </>
}

function History({ source, row, close }: { source: Source; row: MaterialRow; close(): void }) {
  const [selection, select] = useState<Selection>()
  const [page, set] = useState(firstPage)
  const query = useQuery({
    queryKey: ['materialVersions', ...useIdentityKey(), source, row.assetId, page], gcTime: 0, retry: false,
    queryFn: ({ signal }) => api(routes.listMaterialVersions, { source, assetId: row.assetId, ...page }, signal),
  })
  return <Panel drawer title="资料版本历史" description={row.metadata!.title + ' · 外链仅记录当时地址，外站内容可能改变。'} onClose={close}>
    <div className="device-sheet space-y-3">
      <Result query={query}>{({ list }) => list && <>
        {list.items.some(r => !r.current && !r.allowedActions.some(a => a === codes.preview || a === codes.download)) &&
          <p className="note">可看版本记录，不能读取旧版文件。</p>}
        <DataList label="资料修订记录" fields={historyFields} records={list.items} recordKey={r => r.revisionId}
          actions={r => <div className="device-tools"><ReadActions row={r} select={select} /></div>} />
        <Pager {...page} total={list.total} change={patch => set({ ...page, page: 1, ...patch })} />
        {selection && <Delivery source={source} {...selection} close={() => select(undefined)} />}
      </>}</Result>
    </div>
  </Panel>
}

function Directory({ source, actions, target }: { source: Source; actions: string[]; target?: Model }) {
  const [draft, change] = useState(initial)
  const [applied, apply] = useState(initial)
  const [invalid, warn] = useState(false)
  const [editing, edit] = useState<Edit>()
  const [selection, select] = useState<Selection>()
  const [history, inspect] = useState<MaterialRow>()
  const [message, announce] = useState('')
  const task = useTask()
  const manage = !!target && actions.includes(codes.manage)
  const remove = !!target && actions.includes(codes.remove)
  const { modelId } = source
  const { category, title, version, from, until, page, pageSize } = applied
  const filter = { category: category || undefined, title: title.trim() || undefined, versionLabel: version.trim() || undefined,
    updatedFrom: instant(from), updatedUntil: instant(until), page, pageSize }
  const query = useQuery({
    queryKey: ['materials', ...useIdentityKey(), source, actions, applied], gcTime: 0, retry: false,
    queryFn: async ({ signal }): Promise<MaterialList> => {
      const result = manage ? await api(routes.listManagedMaterials, { modelId, filter }, signal)
        : remove ? await api(routes.listDeletableMaterials, { modelId, filter }, signal)
        : actions.includes(codes.preview) ? await api(routes.listPreviewMaterials, { source, filter }, signal)
        : actions.includes(codes.download) ? await api(routes.listDownloadMaterials, { source, filter }, signal)
        : await api(routes.listVersionedMaterials, { source, filter }, signal)
      if (!result.list || result.list.items.some(r => r.modelId !== modelId || !r.current || !r.metadata)) throw new Error()
      return result.list
    },
  })
  function cover(row: MaterialRow, collectionVersion: bigint) {
    if (!manage || !target) return
    const operationId = crypto.randomUUID()
    announce('')
    void task.run(async signal => {
      const { receipt } = await api(routes.setModelCover, {
        model: target, operationId, collectionVersion,
        action: row.cover ? { case: 'clear', value: true } : { case: 'cover', value: materialTarget(row) },
      }, signal)
      if (receipt?.targetId !== modelId || receipt.outcome !== 'SUCCESS') throw new Error()
      announce(row.cover ? '封面已清除。' : '已设置封面。')
      refreshRecords()
    }, { type: 'material', id: operationId })
  }
  return <section className="materials space-y-3" aria-label="型号技术资料">
    <form autoComplete="off" className="material-filters" onSubmit={e => {
      e.preventDefault()
      const start = instant(draft.from), end = instant(draft.until)
      if (draft.from && !start || draft.until && !end || start && end && start.seconds >= end.seconds) { warn(true); return }
      warn(false); apply({ ...draft, page: 1, pageSize })
    }}>
      <label>资料类别<select value={draft.category} onChange={e => change({ ...draft, category: Number(e.target.value) as C })}>
        <option value={C.UNSPECIFIED}>全部类别</option>
        {Object.entries(categories).map(([id, label]) => <option key={id} value={id}>{label}</option>)}
      </select></label>
      <label>标题<input maxLength={150} value={draft.title} onChange={e => change({ ...draft, title: e.target.value })} /></label>
      <label>版本标签<input maxLength={64} value={draft.version} onChange={e => change({ ...draft, version: e.target.value })} /></label>
      {(['from', 'until'] as const).map(key => <label key={key}>{key === 'from' ? '更新开始（含）' : '更新截止（不含）'} · 北京时间
        <input type="datetime-local" step="1" aria-invalid={invalid} value={draft[key]} onChange={e => change({ ...draft, [key]: e.target.value })} />
      </label>)}
      {invalid && <p role="alert" className="note">请检查时间，截止须晚于开始。</p>}
      <div className="device-tools">
        <Button variant="outline" type="submit">筛选资料</Button>
        <Button variant="ghost" onClick={() => { change(initial); apply(initial); warn(false) }}>重置</Button>
      </div>
    </form>
    <Result query={query}>{list => <>
      <div className="toolbar">
        <span className="hint inline-flex items-center gap-2">
          {list.coverAssetId ? <><Image aria-hidden size={18} />已设置型号封面</>
            : <><ImageOff aria-hidden size={18} />暂无型号封面</>}
        </span>
        {manage && <Button onClick={() => edit({})}><Plus />新增技术资料</Button>}
      </div>
      {(manage || remove) && <p className="hint">变更影响所有关联此型号的设备。</p>}
      {task.feedback}
      {message && <p role="status" className="text-primary">{message}</p>}
      {!list.items.length && <p role="status" className="hint border-y py-8 text-center">没有符合条件的技术资料。</p>}
      {Object.entries(categories).map(([id, name]) => {
        const items = list.items.filter(r => String(r.metadata!.category) === id)
        return !!items.length && <details key={id} open>
          <summary>{name} · 本页 {items.length} 份</summary>
          <DataList label={name} records={items} recordKey={r => r.assetId} fields={fields} actions={row => <div className="device-tools">
            <ReadActions row={row} select={select} />
            {row.allowedActions.includes(codes.history) && <Button variant="ghost" size="sm" onClick={() => inspect(row)}>版本历史</Button>}
            {manage && <Button variant="ghost" size="sm" onClick={() => edit({ row })}>编辑与替换</Button>}
            {manage && row.metadata!.category === C.IMAGE && <Button variant="ghost" size="sm" disabled={task.pending || !!task.unknown}
              onClick={() => cover(row, list.collectionVersion)}>{row.cover ? '清除封面' : '设为封面'}</Button>}
            {remove && <Button variant="ghost" size="sm" onClick={() => edit({ row, remove: true })}>删除整份</Button>}
          </div>} />
        </details>
      })}
      <Pager page={page} pageSize={pageSize} total={list.total} change={patch => apply({ ...applied, page: 1, ...patch })} />
      {editing && target && <Editor model={target} {...editing} close={() => edit(undefined)} />}
      {history && <History row={history} source={source} close={() => inspect(undefined)} />}
      {selection && <Delivery source={source} {...selection} close={() => select(undefined)} />}
    </>}</Result>
  </section>
}

export function Materials({ modelId, sourceDeviceId, target, actions }: Props) {
  const identity = useIdentityKey()
  const model = sourceDeviceId ? undefined : target
  const visible = [codes.preview, codes.download, codes.history, ...(model ? [codes.manage, codes.remove] : [])]
    .filter(code => actions.includes(code))
  if (!visible.length) return null
  const source: Source = { source: sourceDeviceId ? 'L2' : 'L1', sourceDeviceId, modelId }
  return <Directory key={[...identity, modelId, sourceDeviceId, ...visible].join(':')} source={source} actions={visible} target={model} />
}
