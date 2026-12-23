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
import './device.css'

function Workflow({ dialog }: { dialog: Dialog }) {
  switch (dialog.kind) {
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
  const renderHeader = (actions?: ReactNode) => <PageHeader title={active.label}>
    <Button variant="outline" className="operation-check" aria-label="操作核对" title="操作核对" onClick={() => open({ kind: 'check' })}>
      <IconClipboardCheck className="icon" /><span className="d-none d-sm-inline">操作核对</span>
    </Button>
    {actions}
  </PageHeader>
  return <Workspace.Provider value={{ open, close: () => set(undefined), restore: () => {
    if (!document.querySelector('.device-sheet')) focus.current()
  }, record, recent }}>
    <div className="device-page d-flex flex-column gap-3" onClickCapture={e => {
      if (e.target instanceof Element) e.target.closest('button')?.focus({ preventScroll: true })
    }}>
      {active.id === 'items' && <Ledger renderHeader={renderHeader} suspend={dialog?.kind === 'batch' || dialog?.kind === 'link' || dialog?.kind === 'check'} />}
      {active.id === 'groups' && <Groups renderHeader={renderHeader} />}
      {active.id === 'types' && <>{renderHeader()}<Types onDevices={onDevices} /></>}
      {active.id === 'models' && <Models renderHeader={renderHeader} onDevices={onDevices} />}
      {dialog && <Workflow key={step} dialog={dialog} />}
    </div>
  </Workspace.Provider>
}

export const deviceModule: Extension = {
  namespace: 'device', label: '设备管理', Page,
  sections, anyPermissions: sections.flatMap(s => s.anyPermissions),
}
