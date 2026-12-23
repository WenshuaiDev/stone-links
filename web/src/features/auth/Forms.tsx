import { useState } from 'react'
import { useForm } from 'react-hook-form'
import { zodResolver } from '@hookform/resolvers/zod'
import { Link, useNavigate } from '@tanstack/react-router'
import { ArrowRight, KeyRound, LockKeyhole, LogOut, ShieldCheck, UserRound } from 'lucide-react'
import { ErrorReason } from '@/gen/common/v1/error_pb'
import { api, logout, notify, recheck, signedIn, signedOut, useIdentity } from '@/app/session'
import { changePasswordSchema, loginSchema, setPasswordSchema } from '@/lib/validation'
import { landingPath } from '@/lib/navigation'
import { focusFailure } from '@/lib/issues'
import { ApiFailure, routes } from '@/lib/client'
import { Field } from '@/components/Field'
import { Problem } from '@/components/Feedback'
import { Button } from '@/components/ui'
import { FormGrid } from '@/components/layout'

export function PublicForm({ setup }: { setup: boolean }) {
  const { identity } = useIdentity()
  if (identity) {
    return <div className="space-y-5">
      <h1>已登录</h1>
      <p className="break-all text-muted-foreground">当前账号为 {identity.user!.username}，请先退出再切换账号或设置密码。</p>
      <div className="flex flex-wrap gap-3">
        <Button asChild><Link to={landingPath(null, identity.permissions) ?? '/'}>进入工作台</Link></Button>
        {identity.permissions.includes('identity.self.logout') && <Button variant="outline" onClick={logout}><LogOut />退出登录</Button>}
      </div>
    </div>
  }
  return <>
    <div className="access-label">{setup ? '凭证设密' : '账号登录'}</div>
    <h1>{setup ? '设置登录密码' : '登录工作台'}</h1>
    <p className="mt-2 mb-7 text-sm leading-6 text-muted-foreground">
      {setup ? '请输入账号维护人员私下交付的一次性凭证。' : '使用已开通的账号访问管理后台。'}
    </p>
    {setup ? <PasswordForm setup /> : <LoginForm />}
    <div className="mt-6 flex flex-wrap items-center justify-center border-t pt-5 text-sm text-muted-foreground">
      {setup ? '已完成设密？' : '首次登录或密码已重置？'}
      <Button variant="link" size="sm" asChild>
        {setup ? <Link to="/login">返回登录</Link> : <Link to="/set-password"><KeyRound />凭证设密</Link>}
      </Button>
    </div>
  </>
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
    <FormGrid>
      <Field {...register('username')} startIcon={UserRound} autoComplete="username" label="用户名" placeholder="请输入用户名"
        autoCapitalize="off" spellCheck={false} error={errors.username?.message} />
      <Field {...register('password')} startIcon={LockKeyhole} autoComplete="current-password" label="密码" placeholder="请输入密码"
        type="password" error={errors.password?.message} />
      <Problem error={failure} />
      <Button type="submit" size="lg" className="w-full" disabled={isSubmitting}>
        {isSubmitting ? '登录中…' : '登录'} <ArrowRight />
      </Button>
    </FormGrid>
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
  return <form className="space-y-4" noValidate onSubmit={submit}>
    {setup ? <Field {...register('token')} startIcon={KeyRound} label="设密凭证" type="password" autoComplete="off"
      placeholder="输入 43 位凭证" spellCheck={false} autoCapitalize="off"
      error={'token' in errors ? errors.token?.message : undefined} />
      : <Field {...register('currentPassword')} startIcon={LockKeyhole} label="当前密码" type="password" autoComplete="current-password"
        error={'currentPassword' in errors ? errors.currentPassword?.message : undefined} />}
    <Field {...register('newPassword')} startIcon={LockKeyhole} label="新密码" type="password" autoComplete="new-password"
      hint="15–128 个字符，支持空格和中文。" error={errors.newPassword?.message} />
    <Field {...register('confirm')} startIcon={LockKeyhole} label="确认新密码" type="password" autoComplete="new-password" error={errors.confirm?.message} />
    <Problem error={failure}>{unknown && '请先尝试使用新密码登录，必要时联系账号维护人员。'}</Problem>
    <Button type="submit" size="lg" className={setup ? 'w-full' : ''} disabled={isSubmitting || unknown}>
      <ShieldCheck />{isSubmitting ? '提交中…' : setup ? '设置密码' : '修改密码'}
    </Button>
  </form>
}

