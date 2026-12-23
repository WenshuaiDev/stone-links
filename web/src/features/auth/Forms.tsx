import { useState } from 'react'
import { useForm } from 'react-hook-form'
import { zodResolver } from '@hookform/resolvers/zod'
import { Link, useNavigate } from '@tanstack/react-router'
import { IconKey, IconLock, IconLogout, IconShieldCheck } from '@tabler/icons-react'
import { ErrorReason } from '@/gen/common/v1/error_pb'
import { api, logout, notify, recheck, signedIn, signedOut, useIdentity } from '@/app/session'
import { changePasswordSchema, loginSchema, setPasswordSchema } from '@/lib/validation'
import { landingPath } from '@/lib/navigation'
import { focusFailure } from '@/lib/issues'
import { ApiFailure, routes } from '@/lib/client'
import { Field } from '@/components/Field'
import { Problem } from '@/components/Feedback'
import { Button } from '@/components/ui'

export function PublicForm({ setup }: { setup: boolean }) {
  const { identity } = useIdentity()
  if (identity) {
    return <div className="text-center">
      <h1 className="card-title">已登录</h1>
      <p className="text-break">{identity.user!.username}</p>
      {setup && <p className="alert alert-info">请先退出登录，再使用凭证设密。</p>}
      <div className="btn-list btn-list-center">
        <Button asChild><Link to={landingPath(null, identity.permissions) ?? '/'}>进入工作台</Link></Button>
        {identity.permissions.includes('identity.self.logout') && <Button variant="outline" onClick={logout}><IconLogout className="icon" />退出登录</Button>}
      </div>
    </div>
  }
  return <>
    <h1 className="card-title text-center mb-4">{setup ? '设置登录密码' : '登录工作台'}</h1>
    {setup ? <PasswordForm setup /> : <LoginForm />}
  </>
}

export function PublicFormLink({ setup }: { setup: boolean }) {
  const { identity } = useIdentity()
  if (identity) return null
  return <p className="text-center text-secondary mb-0">
    {!setup && '首次登录或重置密码？'}
    {setup ? <Link className="link-primary" to="/login">返回登录</Link>
      : <Link className="link-primary" to="/set-password">凭证设密</Link>}
  </p>
}

function LoginForm() {
  const navigate = useNavigate()
  const [failure, setFailure] = useState<unknown>()
  const { register, handleSubmit, setError, formState: { errors, isSubmitting } } = useForm({
    resolver: zodResolver(loginSchema), mode: 'onBlur', reValidateMode: 'onChange',
  })
  const submit = handleSubmit(async values => {
    setFailure(undefined)
    try {
      const { session } = await api(routes.login, values)
      const target = landingPath(new URLSearchParams(window.location.search).get('returnTo'), session!.permissions)
      signedIn(session!)
      await navigate({ to: target ?? '/', replace: true })
    } catch (e) {
      if (e instanceof ApiFailure && (e.uncertain || e.reason === ErrorReason.ALREADY_SIGNED_IN)) {
        await recheck({ warning: e })
      } else {
        setFailure(e)
        focusFailure(e, setError, ['username', 'password'])
      }
    }
  })
  return <form noValidate onSubmit={submit}>
    <Field {...register('username')} autoComplete="username" label="用户名"
      autoCapitalize="off" spellCheck={false} error={errors.username?.message} />
    <Field {...register('password')} autoComplete="current-password" label="密码"
      type="password" error={errors.password?.message} />
    <Problem error={failure} />
    <div className="form-footer">
      <Button type="submit" className="w-100" disabled={isSubmitting}>
        {isSubmitting ? '登录中…' : '登录'}
      </Button>
    </div>
  </form>
}

export function PasswordForm({ setup = false }: { setup?: boolean }) {
  const navigate = useNavigate()
  const [failure, setFailure] = useState<unknown>()
  const { register, handleSubmit, setError, reset, formState: { errors, isSubmitting } } = useForm({
    resolver: zodResolver(setup ? setPasswordSchema : changePasswordSchema), mode: 'onBlur', reValidateMode: 'onChange',
  })
  const submit = handleSubmit(async values => {
    setFailure(undefined)
    try {
      if ('token' in values) {
        await api(routes.setPassword, { token: values.token, newPassword: values.newPassword })
        notify('密码设置成功，请使用新密码登录')
      } else {
        await api(routes.changePassword, { currentPassword: values.currentPassword, newPassword: values.newPassword })
        signedOut('密码已修改，所有设备均需重新登录')
      }
      reset()
      await navigate({ to: '/login', replace: true })
    } catch (e) {
      if (e instanceof ApiFailure && ((!setup && e.uncertain) || e.reason === ErrorReason.ALREADY_SIGNED_IN)) {
        await recheck({ warning: e })
      } else {
        setFailure(e)
        focusFailure(e, setError, ['token', 'currentPassword', 'newPassword'])
      }
    }
  })
  const unknown = failure instanceof ApiFailure && failure.uncertain
  return <form noValidate onSubmit={submit}>
    {setup ? <Field {...register('token')} startIcon={IconKey} label="设密凭证" type="password" autoComplete="off"
      placeholder="输入 43 位一次性凭证" spellCheck={false} autoCapitalize="off"
      error={'token' in errors ? errors.token?.message : undefined} />
      : <Field {...register('currentPassword')} startIcon={IconLock} label="当前密码" type="password" autoComplete="current-password"
        error={'currentPassword' in errors ? errors.currentPassword?.message : undefined} />}
    <Field {...register('newPassword')} startIcon={IconLock} label="新密码" type="password" autoComplete="new-password"
      hint="15–128 个字符，支持空格和中文。" error={errors.newPassword?.message} />
    <Field {...register('confirm')} startIcon={IconLock} label="确认新密码" type="password" autoComplete="new-password" error={errors.confirm?.message} />
    <Problem error={failure}>{unknown && '请先尝试使用新密码登录，必要时联系账号维护人员。'}</Problem>
    <div className="form-footer">
      <Button type="submit" className={setup ? 'w-100' : ''} disabled={isSubmitting || unknown}>
        <IconShieldCheck className="icon" />{isSubmitting ? '提交中…' : setup ? '设置密码' : '修改密码'}
      </Button>
    </div>
  </form>
}

