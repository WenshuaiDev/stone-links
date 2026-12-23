// @vitest-environment jsdom
import { afterEach, expect, it, vi } from 'vitest'
import { act, renderHook } from '@testing-library/react'
import { createElement, type ReactNode } from 'react'
import { create } from '@bufbuild/protobuf'
import { SessionInfoSchema } from '@/gen/identity/v1/auth_pb'
import { api, filtersKey, logout, PrivateSession, queryClient, recheck, signedIn, signedOut, useIdentity, useListDraft } from '@/app/session'
import { routes } from '@/lib/client'

const identity = () => create(SessionInfoSchema, { permissions: ['identity.self.read', 'identity.self.logout'], user: { id: crypto.randomUUID() } })
const reject = (code: number) => {
  const requestId = crypto.randomUUID()
  const reason = code === 401 ? 'ERROR_REASON_SESSION_INVALID' : 'ERROR_REASON_DEPENDENCY_UNAVAILABLE'
  return new Response(JSON.stringify({ code, reason, requestId, violations: [], message: 'error' }), {
    status: code, headers: { 'X-Request-Id': requestId, 'Content-Type': 'application/protojson' },
  })
}

afterEach(() => {
  vi.unstubAllGlobals()
  act(() => signedOut(''))
})

it('列表草稿仅限同一会话和用途，旧组件的迟到写入不能带入下一次登录', () => {
  const session = identity()
  signedIn(session)
  function wrapper({ children }: { children: ReactNode }) {
    const { epoch } = useIdentity()
    const value = { epoch, user: session.user!, revision: session.accessRevision, permissions: session.permissions }
    return createElement(PrivateSession.Provider, { value }, children)
  }
  const enter = (key: string) => renderHook(() => useListDraft(key, ''), { wrapper })
  const first = enter('test.related.user.1')
  const set = first.result.current[1]
  act(() => set('待查询'))
  first.unmount()
  const second = enter('test.related.user.2')
  expect(second.result.current[0]).toBe('')
  second.unmount()
  const back = enter('test.related.user.1')
  expect(back.result.current[0]).toBe('待查询')
  expect(sessionStorage.getItem(filtersKey)).toBeNull()
  back.unmount()
  act(() => { signedOut(''); signedIn(session); set('旧草稿') })
  const fresh = enter('test.related.user.1')
  expect(fresh.result.current[0]).toBe('')
  fresh.unmount()
})

it('W07 · 并发失效只切换一次身份，清理缓存与关键词', async () => {
  signedIn(identity())
  sessionStorage.setItem(filtersKey, 'unit')
  queryClient.setQueryData(['users'], [])
  const { result } = renderHook(useIdentity)
  const before = result.current.epoch
  vi.stubGlobal('fetch', async () => reject(401))
  await act(async () => {
    await Promise.allSettled([api(routes.getMe, {}), api(routes.getMe, {}), api(routes.listUsers, {})])
  })
  expect(result.current.epoch).toBe(before + 1)
  expect(result.current.identity).toBeUndefined()
  expect(sessionStorage.getItem(filtersKey)).toBeNull()
  expect(queryClient.getQueryData(['users'])).toBeUndefined()
})

it('W08 · 新用户不受旧账号迟到的成功或错误影响', async () => {
  signedIn(identity())
  const { result } = renderHook(useIdentity)
  const next = identity()
  vi.stubGlobal('fetch', async () => reject(401))
  await act(async () => {
    const old = api(routes.getMe, {})
    signedIn(next)
    await expect(old).rejects.toMatchObject({ name: 'AbortError' })
  })
  expect(result.current.identity?.user?.id).toBe(next.user?.id)
})

it('W09 · 依赖中断时保留主体，退出结果不明时保护隐私，恢复后核对本人', async () => {
  signedIn(identity())
  const { result } = renderHook(useIdentity)
  const failures = vi.fn(async () => reject(503))
  vi.stubGlobal('fetch', failures)
  await act(async () => recheck())
  expect(result.current.identity).toBeDefined()
  expect(result.current.warning).toBeDefined()
  await act(async () => logout())
  expect(failures).toHaveBeenCalledTimes(3)
  expect(result.current.logoutPending).toBe(true)
  expect(result.current.unavailable).toBeDefined()
  vi.stubGlobal('fetch', async () => reject(401))
  await act(async () => recheck({ protect: true }))
  expect(result.current.identity).toBeUndefined()
  expect(result.current.notice).toMatch(/确认当前会话失效/)
})

