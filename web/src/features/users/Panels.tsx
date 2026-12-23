import { useEffect, useRef, useState } from 'react'
import { Link } from '@tanstack/react-router'
import { useForm } from 'react-hook-form'
import { zodResolver } from '@hookform/resolvers/zod'
import {
  IconAlertTriangle, IconArrowRight, IconChevronRight, IconClock, IconCopy, IconKey,
  IconLock, IconLogout, IconUserCheck, IconUserX,
} from '@tabler/icons-react'
import { UserStatus, type User, type PasswordGrant } from '@/gen/identity/v1/user_pb'
import { ErrorReason } from '@/gen/common/v1/error_pb'
import { api, notify, queryClient, recheck, signedOut, usePrivateSession, useUser } from '@/app/session'
import { ApiFailure, routes } from '@/lib/client'
import { focusFailure } from '@/lib/issues'
import { userSchema, type UserForm } from '@/lib/validation'
import { dateTime } from '@/lib/utils'
import { Notice, Problem } from '@/components/Feedback'
import { Field } from '@/components/Field'
import { Avatar } from '@/components/Profile'
import { Panel, Button } from '@/components/ui'
import { FormActions } from '@/components/layout'
import { captureFocus } from '@/components/list'
import { ChangeOperation } from '@/gen/identity/v1/authorization_pb'
import { Review } from '../access/Review'
import { DraftGuard } from '../access/Shared'
import { actions, execute, type Action } from './actions'
import { loadFilters, matches, probe } from './queries'

type View = { type: 'edit'; user?: User }
  | { type: 'menu'; user: User }
  | { type: 'confirm'; user: User; action: Action }
  | { type: 'grant'; user: User; grant: PasswordGrant; message: string }
  | { type: 'unknown'; username: string; user?: User; error: ApiFailure }

type Saved = (user: User, message: string, grant?: PasswordGrant) => void
type Dispatch = { onClose(): void; open(view: View): void; saved: Saved }

export function usePanels() {
  const actor = useUser()
  const [view, set] = useState<View>()
  const restore = useRef<(() => void) | undefined>(undefined)
  function show(view: View) {
    restore.current = captureFocus()
    set(view)
  }
  const close = () => {
    set(undefined)
    const focus = restore.current
    requestAnimationFrame(() => {
      // Only restore an abandoned focus. A user may already have moved to a
      // different control while the closing dialog was being unmounted.
      if (document.activeElement === document.body && !document.querySelector('[role="dialog"]')) {
        focus?.()
      }
    })
  }
  const saved: Saved = (user, result, grant) => {
    const message = result + (matches(user, loadFilters()) ? '' : '。该用户不在当前筛选范围内')
    if (grant) set({ type: 'grant', user, message, grant })
    else { close(); notify(message) }
    void queryClient.invalidateQueries({ queryKey: ['users'] })
    if (user.id === actor.id) void recheck()
  }
  const controls = { onClose: close, open: set, saved }
  return {
    show,
    panel: view && renderPanel(view, controls),
  }
}

function renderPanel(view: View, dispatch: Dispatch) {
  switch (view.type) {
    case 'edit': return <Editor initial={view.user} {...dispatch} />
    case 'menu': return <Operations user={view.user} {...dispatch} />
    case 'confirm': return <Confirm {...view} {...dispatch} />
    case 'grant': return <Grant {...view} onClose={dispatch.onClose} />
    case 'unknown': return <Unknown {...view} onClose={dispatch.onClose} />
  }
}

function defaults(user?: User): UserForm {
  return {
    username: user?.username ?? '', displayName: user?.displayName ?? '',
    email: user?.email ?? '', phone: user?.phone ?? '',
  }
}

function Editor({ initial, open, saved, onClose }: Dispatch & { initial?: User }) {
  const [user, setUser] = useState(initial)
  const [discard, setDiscard] = useState(false)
  const [failure, setFailure] = useState<unknown>()
  const [conflict, setConflict] = useState(false)
  const [loading, setLoading] = useState(false)
  const [loaded, setLoaded] = useState(false)
  const [unchanged, setUnchanged] = useState(false)
  const submitting = useRef(false)
  const { register, handleSubmit, setError, formState: { errors, isSubmitting, isDirty } } = useForm({
    defaultValues: defaults(initial), resolver: zodResolver(userSchema), mode: 'onBlur',
  })
  const busy = loading || isSubmitting
  const close = () => isDirty ? setDiscard(true) : onClose()
  const latest = async () => {
    if (!user || loading) return
    setLoading(true)
    try {
      const response = await api(routes.getUser, { id: user.id })
      setUser(response.user!)
      setLoaded(true)
      setConflict(false)
      setFailure(undefined)
    } catch (error) { setFailure(error) } finally { setLoading(false) }
  }
  const submit = handleSubmit(async values => {
    if (submitting.current || conflict || loading) return
    submitting.current = true
    setFailure(undefined)
    setUnchanged(false)
    try {
      if (!user) {
        const created = await api(routes.createUser, {
          username: values.username, displayName: values.displayName, email: values.email, phone: values.phone,
        })
        saved(created.user!, '已创建账号 ' + created.user!.username, created.grant)
      } else {
        const changes: Partial<Pick<UserForm, 'email' | 'phone' | 'displayName'>> = {}
        for (const field of ['displayName', 'phone', 'email'] as const) {
          if (values[field] !== initial![field] && values[field] !== user[field]) changes[field] = values[field]
        }
        if (!Object.keys(changes).length) { setUnchanged(true); return }
        const updated = await api(routes.updateUser, { id: user.id, change: { ...changes, expectedVersion: user.version } })
        saved(updated.user!, '用户资料已保存')
      }
    } catch (error) {
      if (error instanceof ApiFailure && error.uncertain) {
        open({ type: 'unknown', username: values.username, user, error })
        return
      }
      if (error instanceof ApiFailure && error.reason === ErrorReason.VERSION_CONFLICT) setConflict(true)
      focusFailure(error, setError, ['username', 'displayName', 'email', 'phone'])
      setFailure(error)
    } finally {
      submitting.current = false
    }
  })
  return <Panel title={user ? '编辑用户' : '新增用户'} drawer busy={busy} onClose={close}
    description={user ? '留空将清除邮箱或手机号。' : undefined}>
    <DraftGuard dirty={isDirty} />
    <form noValidate onSubmit={submit}>
      <Field label="用户名" readOnly={!!user} {...register('username')} placeholder="字母开头，3–32 位" error={errors.username?.message} autoComplete="off" />
      <Field label="姓名" {...register('displayName')} error={errors.displayName?.message} autoComplete="off" />
      <Field label="邮箱" type="email" placeholder="选填" {...register('email')} error={errors.email?.message} autoComplete="off" />
      <Field label="手机号" type="tel" placeholder="选填" {...register('phone')} error={errors.phone?.message} autoComplete="off" />
      <div className="mt-3 shrink-0 space-y-3 empty:hidden">
        {unchanged && <p role="alert" className="alert alert-warning">请先修改资料再保存</p>}
        <Problem error={failure} />
        {conflict && <Button variant="outline" disabled={busy} onClick={latest}>加载最新版本</Button>}
        {loaded && user && <div className="alert alert-info text-break">
          <h3 className="alert-heading">最新资料（版本 {String(user.version)}）</h3>
          <p>{user.displayName} · {user.email || '无邮箱'} · {user.phone || '无手机号'}</p>
          <p>草稿已保留，仅保存你改过的字段。</p>
        </div>}
      </div>
      <FormActions>
        <Button variant="outline" disabled={busy} onClick={close}>取消</Button>
        <Button disabled={busy || conflict} type="submit">{isSubmitting ? '提交中…' : !user ? '创建用户' : loaded ? '确认保存草稿' : '保存修改'}</Button>
      </FormActions>
    </form>
    {discard && <Panel title="放弃未保存的修改？" onClose={() => setDiscard(false)}>
      <FormActions><Button variant="outline" onClick={() => setDiscard(false)}>继续编辑</Button><Button variant="destructive" onClick={onClose}>放弃修改</Button></FormActions>
    </Panel>}
  </Panel>
}

const operationIcons = { enable: IconUserCheck, disable: IconUserX, reset: IconKey, revoke: IconLogout }

function AccountLabel({ user }: { user: User }) {
  return <div className="d-flex align-items-center gap-2">
    <Avatar user={user} />
    <span className="text-break">{user.displayName} · @{user.username}</span>
  </div>
}

function Operations({ user, open, onClose }: Dispatch & { user: User }) {
  const actor = useUser()
  const options = actions(user, user.id === actor.id)
  return <Panel title="账号操作" description={<AccountLabel user={user} />} onClose={onClose}>
    <div className="list-group list-group-flush">
      {(Object.keys(options) as Action[]).map(key => {
        const action = options[key]
        const Icon = operationIcons[key]
        return action.visible && <button type="button" className="list-group-item list-group-item-action d-flex align-items-center gap-3" key={key}
          onClick={() => open({ type: 'confirm', action: key, user })}>
          <Icon className="icon text-primary" />{action.name}<IconChevronRight className="icon ms-auto text-secondary" />
        </button>
      })}
    </div>
  </Panel>
}

function Confirm({ user, action, saved, open, onClose }: Dispatch & { user: User; action: Action }) {
  const actor = useUser()
  const self = user.id === actor.id
  const option = actions(user, self)[action]
  const [reviewing, setReviewing] = useState(false)
  const [error, setError] = useState<unknown>()
  const [busy, setBusy] = useState(false)
  const conflict = error instanceof ApiFailure && error.reason === ErrorReason.VERSION_CONFLICT
  const confirm = async (previewToken = '') => {
    if (!option.visible || busy || conflict) return
    setBusy(true)
    try {
      const result = await execute(action, user, previewToken)
      if (action === 'revoke' && self) { signedOut('所有设备已下线'); return }
      saved(result.user!, option.name + '成功', 'grant' in result ? result.grant : undefined)
    } catch (e) {
      if (e instanceof ApiFailure && e.uncertain) {
        if (self) { await recheck({ warning: e }); onClose() }
        else open({ type: 'unknown', user, username: user.username, error: e })
      } else {
        setError(e)
        if (e instanceof ApiFailure && e.reason === ErrorReason.VERSION_CONFLICT) {
          void queryClient.invalidateQueries({ queryKey: ['users'] })
        }
      }
    } finally { setBusy(false) }
  }
  return <Panel title={option.name} busy={busy || reviewing} onClose={onClose} description={<AccountLabel user={user} />}>
    <div className="alert alert-warning"><IconAlertTriangle className="icon alert-icon" />{option.consequence}</div>
    <Problem error={error} />
    <FormActions>
      <Button variant="outline" disabled={busy || reviewing} onClick={onClose}>取消</Button>
      {action === 'enable'
        ? <Review disabled={busy || conflict} onPending={setReviewing} commit={confirm}
          draft={{ operation: ChangeOperation.ENABLE_USER, input: { case: 'enableUser',
            value: { id: user.id, change: { expectedVersion: user.version } } } }}>
          {user.displayName}（{user.username}）· {option.name}。{option.consequence}
        </Review>
        : <Button variant="destructive" disabled={busy || conflict} onClick={() => confirm()}>确认{option.name}</Button>}
    </FormActions>
  </Panel>
}

function Grant({ user, grant, message, onClose }: { user: User; grant: PasswordGrant; message: string; onClose(): void }) {
  const ref = useRef<HTMLInputElement>(null)
  const [feedback, setFeedback] = useState('')
  const copy = async () => {
    try { await navigator.clipboard.writeText(grant.token); setFeedback('凭证已复制，请妥善保管') }
    catch { ref.current?.select(); setFeedback('无法自动复制，请手动复制已选内容') }
  }
  return <Panel title="一次性设密凭证" description={message} onClose={onClose}>
    <div className="d-flex flex-column gap-3">
      <div className="text-break">账号 <strong>{user.username}</strong></div>
      <div><IconClock className="icon me-2" />{dateTime(grant.expiresAt)}（北京时间）到期</div>
      <div className="input-group">
        <input aria-label="一次性设密凭证" readOnly spellCheck={false} autoComplete="off"
          className="form-control font-monospace" value={grant.token} ref={ref} onFocus={e => e.target.select()} />
        <Button variant="outline" onClick={copy}><IconCopy className="icon" />复制</Button>
      </div>
      {feedback && <Notice text={feedback} />}
      <div className="alert alert-warning mb-0">
        <IconLock className="icon alert-icon" />
        <strong>关闭后无法再次查看。</strong>请通过单位认可的私密渠道交给本人，切勿公开。遗失后只能重发。
      </div>
    </div>
    <FormActions>
      <Button variant="outline" onClick={onClose}>关闭凭证</Button>
      <Button asChild><Link to="/system/users/$id" params={{ id: user.id }} onClick={onClose}>查看用户详情<IconArrowRight className="icon icon-end" /></Link></Button>
    </FormActions>
  </Panel>
}

function Unknown({ username, user, error, onClose }: { username: string; user?: User; error: ApiFailure; onClose(): void }) {
  const { revision } = usePrivateSession()
  const [summary, setSummary] = useState('正在查询当前账号状态…')
  useEffect(() => {
    const controller = new AbortController()
    void queryClient.invalidateQueries({ queryKey: ['users'] })
    probe(username, controller.signal, user?.id).then(found => {
      if (!found) { setSummary('未查到完全匹配的账号。'); return }
      setSummary(`账号 ${found.username} · ${found.status === UserStatus.ENABLED ? '已启用' : '已禁用'} · ${found.passwordSet ? '已设密' : '待设密'} · 版本 ${found.version}`)
    }).catch(() => { if (!controller.signal.aborted) setSummary('暂时无法查询账号状态。') })
    return () => controller.abort()
  }, [username, user, revision])
  return <Panel title="核对操作结果" description="请保存编号，联系维护人员核对审计记录。" onClose={onClose}>
    <Problem error={error} />
    <div className="alert alert-warning">
      <p role="status" className="text-break">{summary}</p>
      <p>当前状态不能证明本次操作已成功。若确认丢失凭证，请在账号操作中手动重发。</p>
    </div>
    <FormActions><Button onClick={onClose}>返回</Button></FormActions>
  </Panel>
}

