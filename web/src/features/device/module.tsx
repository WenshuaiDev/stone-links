import { useRef, useState, type ReactNode } from 'react'
import { useNavigate } from '@tanstack/react-router'
import { IconClipboardCheck } from '@tabler/icons-react'
import type { Extension } from '@/app/extensions'
import { listMemory, usePrivateSession } from '@/app/session'
import { PageHeader } from '@/components/layout'
import { Button } from '@/components/ui'
import { captureFocus } from '@/components/list'
import { grants, Workspace, type Check, type Dialog } from './model'
import { Types } from '@/features/catalog/Types'
import { Models } from '@/features/catalog/Models'
import { Links } from './Links'
import { Ledger, catalogFilter } from './Ledger'
import { Profile, Editor } from './Profile'
import { Groups, GroupDetails, GroupForm, RemoveGroup } from './Groups'
import { Batch } from './Batch'
import { Export } from './Export'
import { Lookup } from './Lookup'
import { Acquisition } from './acquisition/Acquisition'
import { Standards } from './acquisition/Standards'
import './device.css'
import './acquisition/acquisition.css'

function Workflow({ dialog }: { dialog: Dialog }) {
  switch (dialog.kind) {
    case 'acquisition': return <Acquisition id={dialog.id} reverse={dialog.reverse} asOf={dialog.asOf} />
    case 'link': return <Links {...dialog} />
    case 'view': return <Profile id={dialog.id} />
    case 'edit': return <Editor id={dialog.id} />
    case 'group': return <GroupDetails id={dialog.id} />
    case 'groupForm': return <GroupForm row={dialog.row} />
    case 'removeGroup': return <RemoveGroup row={dialog.row} />
    case 'batch': return <Batch action={dialog.action} items={dialog.items} group={dialog.group} />
    case 'export': return <Export items={dialog.items} filter={dialog.filter} />
    case 'check': return <Lookup initial={dialog.check} />
  }
}

const sections = [
  { id: 'items', label: '设备台账', anyPermissions: [grants.read] },
  { id: 'groups', label: '设备分组', anyPermissions: [grants.groups, grants.addGroup] },
  { id: 'types', label: '设备类型', anyPermissions: [grants.types] },
  { id: 'standards', label: '标准采集指标', anyPermissions: [grants.standards] },
  { id: 'models', label: '设备型号', anyPermissions: [grants.models] },
]

function Page({ section }: { section?: string }) {
  const { permissions, epoch } = usePrivateSession()
  const navigate = useNavigate()
  const active = sections.find(s => (!section || section === s.id) && s.anyPermissions.some(code => permissions.includes(code)))
  const onDevices = (filter: Parameters<typeof catalogFilter>[0]) => {
    if (!permissions.includes(grants.read)) return
    listMemory.set('device.ledger.' + epoch, catalogFilter(filter))
    void navigate({ to: '/extensions/$module/$section', params: { module: 'device', section: 'items' } })
  }
  const [dialog, set] = useState<Dialog>()
  const [step, advance] = useState(0)
  const focus = useRef<() => void>(() => {})
  const memoryKey = 'device.operations.' + epoch
  const [recent, setRecent] = useState(() => listMemory.get(memoryKey) as Check[] | undefined ?? [])
  const record = (check: Check) => {
    const next = [check, ...recent.filter(v => v.id !== check.id)].slice(0, 20)
    listMemory.set(memoryKey, next)
    setRecent(next)
  }
  const open = (next: Dialog) => {
    if (!dialog) focus.current = captureFocus()
    advance(v => v + 1)
    set(next)
  }
  if (!active) return null
  const lookup: Check | undefined = active.id === 'items' ? { type: 'item', id: '' }
    : active.id === 'standards' ? { type: 'standard', id: '' } : undefined
  const renderHeader = (actions?: ReactNode) => <PageHeader title={active.label}>
    <Button variant="outline" className="operation-check" aria-label="操作核对" title="操作核对" onClick={() => open({ kind: 'check', check: lookup })}>
      <IconClipboardCheck className="icon" /><span className="d-none d-sm-inline">操作核对</span>
    </Button>
    {actions}
  </PageHeader>
  const configuring = dialog?.kind === 'acquisition'
  const close = () => {
    set(undefined)
    if (configuring) requestAnimationFrame(() => focus.current())
  }
  return <Workspace.Provider value={{ open, close, restore: () => {
    if (!document.querySelector('.device-sheet')) focus.current()
  }, record, recent }}>
    <div className="device-page d-flex flex-column gap-3" onClickCapture={e => {
      if (e.target instanceof Element) e.target.closest('button')?.focus({ preventScroll: true })
    }}>
      <div className={configuring ? 'd-none' : 'd-flex flex-column gap-3 min-w-0'} inert={configuring}>
      {active.id === 'standards' && <Standards renderHeader={renderHeader} />}
      {active.id === 'items' && <Ledger renderHeader={renderHeader} suspend={dialog?.kind === 'batch' || dialog?.kind === 'link' || dialog?.kind === 'check'} />}
      {active.id === 'groups' && <Groups renderHeader={renderHeader} />}
      {active.id === 'types' && <>{renderHeader()}<Types onDevices={onDevices} /></>}
      {active.id === 'models' && <Models renderHeader={renderHeader} onDevices={onDevices} />}
      </div>
      {dialog && <Workflow key={step} dialog={dialog} />}
    </div>
  </Workspace.Provider>
}

export const deviceModule: Extension = {
  namespace: 'device', label: '设备管理', Page,
  inspectionIntents: {
    [grants.wiring]: {
      CONNECT: '关联 · 通道与新设备', DISCONNECT: '解除 · 通道、原设备与连接', REPLACE: '更换 · 通道、新旧设备与连接',
    },
    [grants.timeline]: { HISTORY: '接线历史 · 填连接 ID' },
    [grants.channel]: {
      CREATE: '拟建通道', EDIT: '调整已有通道', LABEL: '只改显示内容', DELETE: '删除未用通道',
      WITH_METRICS: '通道与指标同办 · 填通道或选拟建',
    },
    [grants.metric]: {
      CREATE: '新建 · 选本机或填通道', EDIT: '修改已有指标', LABEL: '只改显示内容', END: '结束指标',
      REPLACE: '替换语义', WITH_CHANNEL: '与通道同办 · 填通道或选拟建',
    },
  },
  sections, anyPermissions: sections.flatMap(s => s.anyPermissions),
}
