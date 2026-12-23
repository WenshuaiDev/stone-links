import { useRef, useState } from 'react'
import { ClipboardCheck, FolderOpen, RadioTower } from 'lucide-react'
import type { Extension } from '@/app/extensions'
import { listMemory, usePrivateSession } from '@/app/session'
import { PageHeader } from '@/components/layout'
import { Button } from '@/components/ui'
import { captureFocus } from '@/components/list'
import { grants, Workspace, type Check, type Dialog } from './model'
import { Ledger } from './Ledger'
import { Profile, Editor } from './Profile'
import { Groups, GroupDetails, GroupForm, RemoveGroup } from './Groups'
import { Batch } from './Batch'
import { Export } from './Export'
import { Lookup } from './Lookup'
import './device.css'

function Workflow({ dialog }: { dialog: Dialog }) {
  switch (dialog.kind) {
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

function Page() {
  const { permissions, epoch } = usePrivateSession()
  const ledger = permissions.includes(grants.read)
  const groups = permissions.includes(grants.groups) || permissions.includes(grants.addGroup)
  const [tab, setTab] = useState(ledger ? 'items' : 'groups')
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
  return <Workspace.Provider value={{ open, close: () => set(undefined), restore: () => {
    if (!document.querySelector('.device-sheet')) focus.current()
  }, record, recent }}>
    <PageHeader title="设备管理" description="设备资料与分组 · 时间均为北京时间">
      <Button variant="outline" onClick={() => open({ kind: 'check' })}><ClipboardCheck />操作核对</Button>
    </PageHeader>
    <div className="device-page space-y-4" onClickCapture={e => {
      if (e.target instanceof Element) e.target.closest('button')?.focus({ preventScroll: true })
    }}>
      {groups && ledger && <nav className="device-pills" aria-label="设备页面">
        <Button variant="ghost" aria-pressed={tab === 'items'} onClick={() => setTab('items')}><RadioTower />设备台账</Button>
        <Button variant="ghost" aria-pressed={tab === 'groups'} onClick={() => setTab('groups')}><FolderOpen />设备分组</Button>
      </nav>}
      {ledger && tab === 'items' ? <Ledger /> : groups && <Groups />}
      {dialog && <Workflow key={step} dialog={dialog} />}
    </div>
  </Workspace.Provider>
}

export const deviceModule: Extension = {
  namespace: 'device', label: '设备管理', Page,
  anyPermissions: [grants.read, grants.groups, grants.addGroup],
}
