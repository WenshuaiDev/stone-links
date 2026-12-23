import { useEffect, useRef, useState } from 'react'
import { Link } from '@tanstack/react-router'
import { useForm } from 'react-hook-form'
import { zodResolver } from '@hookform/resolvers/zod'
import {
  AlertTriangle, ArrowRight, ChevronRight, Clock3, Copy, KeyRound,
  LockKeyhole, LogOut, ShieldCheck, UserCheck, UserX,
} from 'lucide-react'
import { InitialIdentity, UserStatus, type User, type PasswordGrant } from '@/gen/identity/v1/user_pb'
import { ErrorReason } from '@/gen/common/v1/error_pb'
import { api, notify, queryClient, recheck, signedOut, useUser } from '@/app/session'
import { ApiFailure, routes } from '@/lib/client'
import { focusFailure } from '@/lib/issues'
import { userSchema, type UserForm } from '@/lib/validation'
import { dateTime, roleName } from '@/lib/utils'
import { Notice, Problem } from '@/components/Feedback'
import { Field } from '@/components/Field'
import { Avatar } from '@/components/Profile'
import { Panel, Button } from '@/components/ui'
import { FormActions, FormGrid } from '@/components/layout'
import { captureFocus } from '@/components/list'
import { ChangeOperation } from '@/gen/identity/v1/authorization_pb'
import { Reason, Review, validReason } from '../access/Review'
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
    role: user?.platformAdmin ? 'admin' : 'member',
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
  const actor = useUser()
  const [reason, setReason] = useState('')
  const { register, handleSubmit, watch, trigger, setError, formState: { errors, isSubmitting, isDirty } } = useForm({
    defaultValues: defaults(initial), resolver: zodResolver(userSchema), mode: 'onBlur',
  })
  const creatingAdmin = !user && actor.platformAdmin && watch('role') === 'admin'
  const values = watch()
  const validated = userSchema.safeParse(values).data
  const adminInput = {
    username: validated?.username, displayName: validated?.displayName,
    email: validated?.email, phone: validated?.phone, reason: reason.trim(), initialIdentity: InitialIdentity.ADMIN,
  }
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
    if (submitting.current || conflict || creatingAdmin || loading) return
    submitting.current = true
    setFailure(undefined)
    setUnchanged(false)
    try {
      if (!user) {
        const created = await api(routes.createUser, {
          username: values.username, displayName: values.displayName, email: values.email, phone: values.phone, initialIdentity: InitialIdentity.MEMBER,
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
      focusFailure(error, setError, ['username', 'displayName', 'email', 'phone', 'role'])
      setFailure(error)
    } finally {
      submitting.current = false
    }
  })
  return <Panel title={user ? '编辑用户' : '新增用户'} drawer busy={busy} onClose={close}
    description={user ? '用户名不可修改。留空邮箱或手机号可清除该项。' : '创建后将签发一次性设密凭证，用户完成设密后才能登录。'}>
    <DraftGuard dirty={isDirty || !!reason} />
    <form noValidate onSubmit={submit}>
      <FormGrid>
        <Field label="用户名" readOnly={!!user} {...register('username')} placeholder="字母开头，3–32 位" error={errors.username?.message} autoComplete="off" />
        <Field label="姓名" {...register('displayName')} placeholder="请输入姓名" error={errors.displayName?.message} autoComplete="off" />
        {!user && actor.platformAdmin && <label>初始身份<select {...register('role')}>
          <option value="member">普通用户</option><option value="admin">管理员</option>
        </select></label>}
        {creatingAdmin && <Reason value={reason} change={setReason} />}
        <div className="col-span-full space-y-4 border-t pt-4">
          <Field label="邮箱" type="email" placeholder="选填" {...register('email')} error={errors.email?.message} autoComplete="off" />
          <Field label="手机号" type="tel" placeholder="选填" {...register('phone')} error={errors.phone?.message} autoComplete="off" />
        </div>
      </FormGrid>
      <div className="mt-3 shrink-0 space-y-3 empty:hidden">
        {unchanged && <p role="alert" className="text-sm text-destructive">请先修改资料再保存</p>}
        <Problem error={failure} />
        {conflict && <Button variant="outline" disabled={busy} onClick={latest}>加载最新版本</Button>}
        {loaded && user && <div className="space-y-1 rounded-xl bg-muted p-4 text-sm leading-6 break-all">
          <p className="font-semibold">最新资料（版本 {String(user.version)}）</p>
          <p>{user.displayName} · {user.email || '无邮箱'} · {user.phone || '无手机号'}</p>
          <p className="text-muted-foreground">草稿已保留。请核对后重新确认，仅保存你改过的字段。</p>
        </div>}
      </div>
      <FormActions>
        <Button variant="outline" disabled={busy} onClick={close}>取消</Button>
        {creatingAdmin ? <Review
          draft={{ operation: ChangeOperation.CREATE_USER, input: { case: 'createUser', value: adminInput } }}
          onPending={setLoading}
          disabled={!validReason(reason)}
          before={() => trigger(undefined, { shouldFocus: true })}
          onError={error => {
            if (error instanceof ApiFailure && error.uncertain) open({ type: 'unknown', username: adminInput.username ?? '', error })
            else focusFailure(error, setError, ['username', 'displayName', 'email', 'phone'])
          }}
          commit={async previewToken => {
            const created = await api(routes.createUser, { ...adminInput, previewToken })
            saved(created.user!, '已创建管理员 ' + created.user!.username, created.grant)
          }}>
          {adminInput.displayName}（{adminInput.username}）完成设密后将取得平台管理员资格。
        </Review> : <Button disabled={busy || conflict} type="submit">{isSubmitting ? '提交中…' : !user ? '创建用户' : loaded ? '确认保存草稿' : '保存修改'}</Button>}
      </FormActions>
    </form>
    {discard && <Panel title="放弃未保存的修改？" description="关闭后，这些修改将丢失。" onClose={() => setDiscard(false)}>
      <FormActions><Button variant="outline" onClick={() => setDiscard(false)}>继续编辑</Button><Button variant="destructive" onClick={onClose}>放弃修改</Button></FormActions>
    </Panel>}
  </Panel>
}

const operationIcons = { enable: UserCheck, disable: UserX, role: ShieldCheck, reset: KeyRound, revoke: LogOut }

function AccountLabel({ user }: { user: User }) {
  return <div className="flex items-center gap-2.5">
    <Avatar user={user} />
    <span className="min-w-0 break-all">{user.displayName} · @{user.username}</span>
  </div>
}

function Operations({ user, open, onClose }: Dispatch & { user: User }) {
  const actor = useUser()
  const options = actions(user, user.id === actor.id, actor.platformAdmin)
  return <Panel title="账号操作" description={<AccountLabel user={user} />} onClose={onClose}>
    <div className="space-y-1.5">
      {(Object.keys(options) as Action[]).map(key => {
        const action = options[key]
        const Icon = operationIcons[key]
        return action.visible && <Button className="h-auto min-h-12 w-full justify-start gap-3 px-3 py-2 disabled:text-muted-foreground disabled:opacity-100" variant="ghost" key={key}
          disabled={!!action.reason} onClick={() => open({ type: 'confirm', action: key, user })}>
          <Icon className={action.reason ? undefined : 'text-primary'} />{action.name}
          {action.reason ? <span className="ml-auto rounded-lg bg-muted px-2 py-1 text-xs whitespace-normal">{action.reason}</span>
            : <ChevronRight className="ml-auto text-muted-foreground" />}
        </Button>
      })}
    </div>
  </Panel>
}

function Confirm({ user, action, saved, open, onClose }: Dispatch & { user: User; action: Action }) {
  const actor = useUser()
  const self = user.id === actor.id
  const option = actions(user, self, actor.platformAdmin)[action]
  const [reason, setReason] = useState('')
  const [reviewing, setReviewing] = useState(false)
  const [error, setError] = useState<unknown>()
  const [busy, setBusy] = useState(false)
  const conflict = error instanceof ApiFailure && error.reason === ErrorReason.VERSION_CONFLICT
  const confirm = async (previewToken = '') => {
    if (option.reason || !option.visible || busy || conflict) return
    setBusy(true)
    try {
      const result = await execute(action, user, reason.trim(), previewToken)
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
    <div className="note mb-4 flex gap-3"><AlertTriangle className="mt-0.5 size-5 shrink-0" />{option.consequence}</div>
    {action === 'role' && <div className="mt-3"><Reason value={reason} change={setReason} /></div>}
    <Problem error={error} />
    <FormActions>
      <Button variant="outline" disabled={busy || reviewing} onClick={onClose}>取消</Button>
      {action === 'role' || action === 'enable'
        ? <Review disabled={busy || conflict || (action === 'role' && !validReason(reason))}
          onPending={setReviewing} commit={confirm} draft={action === 'role' ? {
            operation: ChangeOperation.SET_PLATFORM_ADMIN, input: { case: 'setPlatformAdmin',
              value: { id: user.id, change: { expectedVersion: user.version, enabled: !user.platformAdmin, reason: reason.trim() } } },
          } : { operation: ChangeOperation.ENABLE_USER, input: { case: 'enableUser',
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
    <div className="space-y-4 text-sm leading-6">
      <div className="space-y-2">
        <p>账号 <strong className="break-all">{user.username}</strong></p>
        <p className="flex items-start gap-2 text-muted-foreground"><Clock3 className="mt-1 size-4 shrink-0" />凭证于 {dateTime(grant.expiresAt)}（北京时间）到期。</p>
      </div>
      <div className="flex items-center gap-2">
        <input aria-label="一次性设密凭证" readOnly spellCheck={false} autoComplete="off"
          className="min-w-0 font-mono" value={grant.token} ref={ref} onFocus={e => e.target.select()} />
        <Button variant="outline" onClick={copy}><Copy />复制</Button>
      </div>
      {feedback && <Notice text={feedback} />}
      <div className="note flex gap-3">
        <LockKeyhole className="mt-1 size-4 shrink-0" />
        <p><strong>关闭后无法再次查看。</strong>请通过单位认可的私密渠道交给本人，切勿发到群聊或公开页面。遗失后只能重发。</p>
      </div>
    </div>
    <FormActions>
      <Button variant="outline" onClick={onClose}>关闭凭证</Button>
      <Button asChild><Link to="/system/users/$id" params={{ id: user.id }} onClick={onClose}>查看用户详情<ArrowRight /></Link></Button>
    </FormActions>
  </Panel>
}

function Unknown({ username, user, error, onClose }: { username: string; user?: User; error: ApiFailure; onClose(): void }) {
  const actor = useUser()
  const [summary, setSummary] = useState('正在查询当前账号状态…')
  useEffect(() => {
    const controller = new AbortController()
    void queryClient.invalidateQueries({ queryKey: ['users'] })
    probe(username, controller.signal, user?.id).then(found => {
      if (!found) { setSummary('未查到完全匹配的账号。'); return }
      setSummary(`账号 ${found.username} · ${actor.platformAdmin ? roleName(found.platformAdmin) + ' · ' : ''}${found.status === UserStatus.ENABLED ? '已启用' : '已禁用'} · ${found.passwordSet ? '已设密' : '待设密'} · 版本 ${found.version}`)
    }).catch(() => setSummary('暂时无法查询账号状态。'))
    return () => controller.abort()
  }, [username, user, actor.platformAdmin])
  return <Panel title="核对操作结果" description="请保存编号，联系维护人员核对审计记录。" onClose={onClose}>
    <Problem error={error} />
    <div className="mt-4 space-y-2 text-sm leading-6">
      <p role="status" className="rounded-xl bg-muted p-3 break-all">{summary}</p>
      <p className="hint">当前状态不能证明本次操作已成功。若确认丢失凭证，请在账号操作中手动重发。</p>
    </div>
    <FormActions><Button onClick={onClose}>返回</Button></FormActions>
  </Panel>
}

