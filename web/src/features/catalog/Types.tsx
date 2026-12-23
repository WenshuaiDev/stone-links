import { useRef, useState, type KeyboardEvent } from 'react'
import { ChevronDown, ChevronRight, FolderTree, Plus } from 'lucide-react'
import { api, useCan, useListDraft } from '@/app/session'
import { Button, StateTag } from '@/components/ui'
import { FormActions, PageHeader } from '@/components/layout'
import { deviceRoutes as routes } from '@/features/device/api'
import { Details, firstPage, Pager, refreshRecords, Result, time, useRead, useTask } from '@/features/device/shared'
import { TypeField, type CatalogPreview, type DeviceType, type GetDeviceTypeResponse } from '@/gen/device/v1/catalog_pb'
import type { Receipt } from '@/gen/device/v1/shared_pb'
import { CatalogSheet, Done, History, path, Review, statuses, Totals, typeRef, TypeSelect, type Navigate } from './Shared'
import { Split } from './Split'

const actions = { create: '新建下级', update: '编辑类型', move: '移动子树', enable: '启用类型', disable: '停用类型', delete: '删除类型', split: '细分类型' }
type Action = keyof typeof actions
type Edit = { action: Action; row?: DeviceType }
type Saved = (id?: string) => void
type BranchProps = {
  parent?: string
  selected?: string
  open: string[]
  select(id: string): void
  expand(id: string): void
  depth: number
}

function Branch(props: BranchProps) {
  const { parent, selected, open, select, expand, depth } = props
  const [paging, page] = useState(firstPage)
  const query = useRead(routes.listDeviceTypes, { parentId: parent, ...paging })
  const canCreate = useCan('device.type.create')
  return <Result query={query}>{data => <>
    {!data.total && <p className="hint">{canCreate ? '暂无类型，请新建根类型。' : '暂无类型，请联系分类管理员。'}</p>}
    {data.items.map(x => {
      const expanded = open.includes(x.typeId)
      return <div key={x.typeId} role="none">
        <button type="button" role="treeitem" aria-level={depth} aria-expanded={x.leaf ? undefined : expanded}
          aria-selected={x.typeId === selected} data-node={x.typeId} data-parent={x.parentId}
          style={{ paddingLeft: Math.min(6 + (depth - 1) * 12, 104) }}
          onClick={() => { select(x.typeId); if (!x.leaf) expand(x.typeId) }}>
          {x.leaf ? <FolderTree /> : expanded ? <ChevronDown /> : <ChevronRight />}
          <span>{x.name}{!x.available && <small> · {x.enabled ? '上级已停用' : '已停用'}</small>}</span>
        </button>
        {expanded && !x.leaf && <div role="group"><Branch {...props} parent={x.typeId} depth={depth + 1} /></div>}
      </div>
    })}
    {(data.total > 20n || paging.page > 1) && <Pager {...paging} total={data.total} change={v => page({ ...paging, ...v })} />}
  </>}</Result>
}

function Search({ query, selected, select }: { query: string; selected?: string; select(id: string): void }) {
  const [paging, page] = useState(firstPage)
  const [located, locate] = useState<DeviceType>()
  const hits = useRead(routes.listDeviceTypes, { ...paging, pathQuery: query })
  return <Result query={hits}>{data => <>
    {!data.items.length && <p className="hint">没有匹配的路径，请调整关键词。</p>}
    {located && <div className="catalog-tree" role="tree" aria-label="已定位的类型路径" onKeyDown={e => {
      if (!(e.target instanceof HTMLButtonElement)) return
      const nodes = Array.from(e.currentTarget.querySelectorAll<HTMLButtonElement>('[role="treeitem"]'))
      const i = nodes.indexOf(e.target)
      switch (e.key) {
        case 'ArrowLeft': case 'ArrowUp': nodes[i - 1]?.focus(); break
        case 'ArrowRight': case 'ArrowDown': nodes[i + 1]?.focus(); break
        case 'Home': nodes[0]?.focus(); break
        case 'End': nodes.at(-1)?.focus(); break
        default: return
      }
      e.preventDefault()
    }}>{located.pathIds.map((id, index) => <button type="button" key={id} role="treeitem" aria-level={index + 1}
      aria-expanded={id === located.typeId ? undefined : true} aria-selected={selected === id}
      style={{ paddingLeft: Math.min(6 + index * 12, 104) }} onClick={() => select(id)}>
      {id === located.typeId ? <FolderTree /> : <ChevronDown />}<span>{located.pathNames[index]}</span>
    </button>)}</div>}
    <ul className="device-rows">{data.items.map(row => <li key={row.typeId}>
      <Button variant="link" onClick={() => { locate(row); select(row.typeId) }}>{path(row.pathNames)}</Button>
    </li>)}</ul>
    <Pager {...paging} total={data.total} change={v => page({ ...paging, ...v })} />
  </>}</Result>
}

function MatchingModels({ typeId, includeDescendants, manufacturer }: { typeId: string; includeDescendants: boolean; manufacturer?: string }) {
  const [paging, page] = useState(firstPage)
  const q = useRead(routes.listDeviceModels, { ...paging, typeId, includeDescendants, manufacturer })
  return <Result query={q}>{data => <>
    <ul className="device-rows">{data.items.map(m => <li key={m.modelId}>
      <strong>{m.code} · {m.name} · {statuses[m.status]}</strong>
      <p>{path(m.effectiveType!.pathNames)}</p>
      <span>{[m.manufacturer, m.vendorModel, m.hardwareVersion].filter(Boolean).join(' · ') || '身份资料待补充'}</span>
    </li>)}</ul>
    <Pager {...paging} total={data.total} change={v => page({ ...paging, ...v })} />
  </>}</Result>
}

function TypeInfo({ info, edit, onDevices, locate, descendants, toggle, maker, filter }: Navigate & {
  info: GetDeviceTypeResponse; edit(next: Edit): void; locate(id: string): void; descendants: boolean
  toggle(v: boolean): void; maker: string; filter(v: string): void
}) {
  const x = info.type!
  const [history, showHistory] = useState(false)
  const [models, showModels] = useState(false)
  const makers = [...new Set([...(info.devices?.manufacturers ?? []), ...(info.models?.manufacturers ?? []), maker].filter(Boolean))]
  return <>
    <nav className="device-tools catalog-path" aria-label="当前类型路径">{x.pathIds.map((id, i) =>
      id === x.typeId ? <strong key={id}>{x.name}</strong> : <span key={id}><Button variant="link" size="sm"
        onClick={() => locate(id)}>{x.pathNames[i]}</Button> / </span>)}</nav>
    <div className="device-tools">{(Object.keys(actions) as Action[]).map(key =>
      x.allowedActions.includes('device.type.' + key) && <Button key={key} size="sm"
        variant={key === 'delete' ? 'destructive' : 'outline'} onClick={() => edit({ action: key, row: x })}>{actions[key]}</Button>)}</div>
    <Details rows={[
      ['设备类型', x.name], ['自身状态', <StateTag tone={x.enabled ? 'green' : 'red'}>{x.enabled ? '已启用' : '已停用'}</StateTag>],
      ['实际可用', x.available ? '可用' : x.enabled ? '受上级停用影响 · ' + x.pathNames[x.pathIds.indexOf(x.blockedBy!)] : '不可新增使用'],
      ['所在层级', '第 ' + x.pathIds.length + ' 级' + (x.leaf ? ' · 末级' : '')],
      ['排序号', String(x.sortOrder)], ['说明', x.description], ['最后更新', time(x.updatedAt)],
    ]} />
    {x.allowedActions.includes('device.type.split') && <p className="note">此节点已有型号。请通过细分类型分配全部型号，再创建下级。</p>}
    {(info.devices || info.models) && <>
      <div className="device-tools">
        <label className="choice"><input type="checkbox" checked={descendants} onChange={e => toggle(e.target.checked)} />包含下级</label>
        {!descendants && <span>仅本级</span>}
        <label>筛选厂商<select value={maker} onChange={e => filter(e.target.value)}>
          <option value="">全部厂商</option>{makers.map(m => <option key={m}>{m}</option>)}
        </select></label>
      </div>
      {info.models && <Totals title="当前型号" counts={info.models} show={() => showModels(!models)} />}
      {models && info.models && <MatchingModels key={maker + descendants} typeId={x.typeId} includeDescendants={descendants} manufacturer={maker || undefined} />}
      {info.devices && <Totals title="可见设备" counts={info.devices} show={() => onDevices({
        typeIds: [x.typeId], includeDescendants: descendants, manufacturers: maker ? [maker] : undefined,
      })} />}
      <p className="hint">型号按当前类型统计。退役设备按退役时的分类路径统计。</p>
    </>}
    <Button variant="outline" aria-expanded={history} onClick={() => showHistory(!history)}>类型历史</Button>
    {history && <History id={x.typeId} />}
  </>
}

function Detail({ typeId, edit, locate, onDevices }: Navigate & { typeId: string; edit(next: Edit): void; locate(id: string): void }) {
  const [descendants, toggle] = useState(true)
  const [maker, filter] = useState('')
  const q = useRead(routes.getDeviceType, { typeId, includeDescendants: descendants, manufacturer: maker || undefined })
  return <Result query={q}>{info => <TypeInfo info={info} edit={edit} locate={locate} onDevices={onDevices}
    descendants={descendants} toggle={toggle} maker={maker} filter={filter} />}</Result>
}

export function Types({ onDevices }: Navigate) {
  const [selected, select] = useListDraft<string | undefined>('catalog.type', undefined)
  const [open, setOpen] = useListDraft<string[]>('catalog.expanded', [])
  const [keyword, setKeyword] = useState('')
  const [hit, setHit] = useState<string>()
  const [dialog, edit] = useState<Edit>()
  const create = useCan('device.type.create')
  const tree = useRef<HTMLDivElement>(null)
  const expand = (id: string) => setOpen(open.includes(id) ? open.filter(x => x !== id) : [...open, id])
  const query = keyword.trim()
  const current = query ? hit : selected
  const locate = (id: string) => { if (query) setHit(id); else select(id) }
  const keyboard = (e: KeyboardEvent<HTMLDivElement>) => {
    if (!(e.target instanceof HTMLButtonElement) || !e.target.dataset.node) return
    const nodes = Array.from(tree.current!.querySelectorAll<HTMLButtonElement>('[role="treeitem"]'))
    const i = nodes.indexOf(e.target)
    const { node, parent } = e.target.dataset
    const expanded = e.target.getAttribute('aria-expanded')
    switch (e.key) {
      case 'ArrowDown': nodes[i + 1]?.focus(); break
      case 'ArrowUp': nodes[i - 1]?.focus(); break
      case 'ArrowRight':
        if (expanded === 'false') expand(node)
        else if (expanded === 'true') nodes[i + 1]?.focus()
        break
      case 'ArrowLeft':
        if (expanded === 'true') expand(node)
        else nodes.find(n => n.dataset.node === parent)?.focus()
        break
      case 'Home': nodes[0]?.focus(); break
      case 'End': nodes.at(-1)?.focus(); break
      default: return
    }
    e.preventDefault()
  }
  const saved: Saved = id => {
    if (dialog?.action === 'create' && dialog.row && !open.includes(dialog.row.typeId)) expand(dialog.row.typeId)
    select(id)
    setHit(undefined)
    setKeyword('')
    edit(undefined)
  }
  return <div className="catalog-wrap space-y-4">
    <PageHeader title="设备类型" embedded>
      {create && <Button onClick={() => edit({ action: 'create' })}><Plus />新建根类型</Button>}
    </PageHeader>
    <div className="catalog-layout">
      <section className="surface catalog-card space-y-3">
        <label>搜索类型或路径<input type="search" value={keyword} placeholder="例如 传感器 / 温度"
          onChange={e => { setKeyword(e.target.value); setHit(undefined) }} /></label>
        <div hidden={!!query} className="catalog-tree" ref={tree} role="tree" aria-label="设备类型树" onKeyDown={keyboard}>
          <Branch open={open} depth={1} selected={selected} select={select} expand={expand} />
        </div>
        {query && <><Button variant="link" onClick={() => setKeyword('')}>清空搜索并返回类型树</Button>
          <Search key={query} query={query} selected={hit} select={setHit} /></>}
      </section>
      <section className="surface catalog-card space-y-4">
        {current ? <Detail key={current} typeId={current} onDevices={onDevices} edit={edit} locate={locate} /> :
          <div className="hint flex min-h-48 flex-col items-center justify-center gap-3 text-center">
            <FolderTree aria-hidden="true" size={32} strokeWidth={1.5} />
            <p>请选择类型，查看完整路径、启停状态与变更记录。</p>
          </div>}
      </section>
    </div>
    {dialog && (dialog.action === 'split' ? <Split row={dialog.row!} close={() => edit(undefined)} saved={saved} />
      : <TypeEditor {...dialog} close={() => edit(undefined)} saved={saved} />)}
  </div>
}

function TypeEditor({ action, row, close, saved }: Edit & { close(): void; saved: Saved }) {
  const task = useTask()
  const editing = action === 'update'
  const creating = action === 'create'
  const moving = action === 'move'
  const [name, setName] = useState(editing ? row!.name : '')
  const [description, describe] = useState(editing ? row!.description : '')
  const [order, sort] = useState(String(editing || moving ? row!.sortOrder : 1000))
  const [reason, explain] = useState('')
  const [parent, setParent] = useState<DeviceType>()
  const [root, setRoot] = useState(false)
  const [preview, show] = useState<CatalogPreview>()
  const [receipt, finish] = useState<Receipt>()
  const [dirty, mark] = useState(false)
  const [warning, warn] = useState('')
  const title = creating && !row ? '新建根类型' : actions[action]
  const blocked = task.pending || !!task.unknown
  const byRoot = creating && !row || moving && root
  const roots = useRead(routes.listDeviceTypes, firstPage, byRoot)
  const destination = (item?: DeviceType) => item
    ? { case: 'parent' as const, value: typeRef(item) }
    : { case: 'rootRevision' as const, value: roots.data!.rootRevision }
  const submit = () => {
    const operationId = crypto.randomUUID()
    const input = { operationId, previewToken: preview?.previewToken }
    void task.run(async signal => {
      const result = creating ? await api(routes.createDeviceType, { operationId, location: destination(row),
        input: { name: name.trim(), description: description.trim() || undefined, sortOrder: Number(order) } }, signal)
        : editing ? await api(routes.updateDeviceType, input, signal)
          : moving ? await api(routes.moveDeviceType, { ...input, confirmRestore: preview!.confirmRestore }, signal)
            : action === 'disable' ? await api(routes.disableDeviceType, input, signal)
              : action === 'enable' ? await api(routes.enableDeviceType, input, signal)
                : await api(routes.deleteDeviceType, input, signal)
      finish(result.receipt)
      refreshRecords()
    }, { type: 'type', id: operationId })
  }
  const check = () => {
    warn('')
    if (creating) { submit(); return }
    if (moving && !root && !parent) { warn('请选择目标父类型。'); return }
    const target = typeRef(row!)
    const changedFields: TypeField[] = []
    if (name.trim() !== row!.name) changedFields.push(TypeField.NAME)
    if (description.trim() !== row!.description) changedFields.push(TypeField.DESCRIPTION)
    if (Number(order) !== row!.sortOrder) changedFields.push(TypeField.SORT_ORDER)
    if (editing && !changedFields.length) { warn('请修改名称、说明或排序号后预览。'); return }
    const sortOrder = changedFields.includes(TypeField.SORT_ORDER) ? Number(order) : undefined
    void task.run(async signal => {
      const response = moving ? await api(routes.previewTypeMove, { target, location: destination(root ? undefined : parent), sortOrder }, signal)
        : editing ? await api(routes.previewTypeUpdate, { target, changedFields, sortOrder,
          name: changedFields.includes(TypeField.NAME) ? name.trim() : undefined,
          description: changedFields.includes(TypeField.DESCRIPTION) ? description.trim() : undefined }, signal)
          : action === 'disable' ? await api(routes.previewTypeDisable, { target, reason }, signal)
            : action === 'delete' ? await api(routes.previewTypeDeletion, { target, reason }, signal)
              : await api(routes.previewTypeEnable, { target }, signal)
      show(response.preview)
    })
  }
  const done = () => saved(action === 'delete' ? row?.parentId : receipt?.targetId)
  return <CatalogSheet title={title} close={receipt ? done : close} dirty={!receipt && dirty} busy={task.pending}>
    {row && <p>{path(row.pathNames)}</p>}
    {task.feedback}
    {receipt ? <Done receipt={receipt} close={done} /> : preview ?
      <Review value={preview} blocked={blocked} back={() => show(undefined)} submit={submit} destructive={action === 'delete'} /> :
      <form className="space-y-3" onChange={() => mark(true)} onSubmit={e => { e.preventDefault(); check() }}>
        {(creating || editing) && <>
          <label>类型名称<input required pattern="[^/]+" data-limit={64} value={name} onChange={e => setName(e.target.value)} /></label>
          <label>类型说明<input data-limit={500} value={description} onChange={e => describe(e.target.value)} /></label>
        </>}
        {moving && <>
          {row?.parentId && <label className="choice"><input type="checkbox" checked={root} onChange={e => setRoot(e.target.checked)} />移到根</label>}
          {!root && <TypeSelect title="目标父类型" leaf={false} value={parent} change={setParent} exclude={row?.typeId} />}
        </>}
        {(creating || editing || moving) && <label>排序号<input required type="number" min={1} max={999999} value={order} onChange={e => sort(e.target.value)} /></label>}
        {['delete', 'disable'].includes(action) && <label>事由<input required data-limit={256} value={reason} onChange={e => explain(e.target.value)} /></label>}
        {byRoot && <Result query={roots}>{() => <p className="hint">新位置　根目录</p>}</Result>}
        {warning && <p role="alert">{warning}</p>}
        <FormActions><Button variant="outline" disabled={task.pending} onClick={close}>取消</Button>
          <Button type="submit" disabled={blocked || byRoot && !roots.data}>{creating ? '确认创建' : '预览变更'}</Button></FormActions>
      </form>}
  </CatalogSheet>
}
