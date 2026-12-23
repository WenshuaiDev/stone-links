// @vitest-environment jsdom
import '@testing-library/jest-dom/vitest'
import { create } from '@bufbuild/protobuf'
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'
import { PrivateSession } from '@/app/session'
import { ChangeOperation } from '@/gen/identity/v1/authorization_pb'
import { UserSchema } from '@/gen/identity/v1/user_pb'
import { Review } from '@/features/access/Review'

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
  vi.useRealTimers()
})

function setup() {
  vi.useFakeTimers()
  const id = crypto.randomUUID()
  const commit = vi.fn(async () => {})
  const user = create(UserSchema, { id })
  const fetch = vi.fn(async () => new Response(JSON.stringify({ preview: {
    previewToken: crypto.randomUUID(), expiresAt: new Date(Date.now() + 10000).toISOString(),
    authorizationVersion: '9007199254740993', added: [], removed: [], effectiveAdded: [], effectiveRemoved: [], affectedSubjects: '1',
    affectedGrants: '1', affectedObjects: '0', warnings: [], requiresRebind: [], uncertainActions: [],
  } }), { status: 200, headers: { 'X-Request-Id': crypto.randomUUID(), 'Content-Type': 'application/protojson' } }))
  vi.stubGlobal('fetch', fetch)
  const build = (reason = '审核', revision = '1') => <PrivateSession.Provider value={{ epoch: 1, permissions: [], user, revision }}>
    <Review commit={commit} draft={{ operation: ChangeOperation.SUSPEND_GRANT, input: {
      case: 'suspendGrant', value: { id, change: { expectedVersion: 1n, reason } },
    } }}>暂停</Review>
  </PrivateSession.Provider>
  const rendered = render(build())
  const preview = async () => {
    await act(async () => { fireEvent.click(screen.getByText('预览影响')) })
    expect(screen.getByText('确认提交')).toBeDisabled()
    fireEvent.click(screen.getByLabelText('已核对变更范围和影响'))
    expect(screen.getByText('确认提交')).toBeEnabled()
  }
  return { commit, fetch, build, preview, ...rendered }
}

it('UI06 · 预览过期及后台计时器暂停时均禁止旧提交', async () => {
  const { commit, preview } = setup()
  await preview()
  await act(async () => { await vi.advanceTimersByTimeAsync(10000) })
  expect(screen.getByText('确认提交')).toBeDisabled()
  fireEvent.click(screen.getByText('取消预览'))
  await preview()
  vi.setSystemTime(Date.now() + 10000)
  await act(async () => { fireEvent.click(screen.getByText('确认提交')) })
  expect(commit).not.toHaveBeenCalled()
  expect(screen.getByText('确认提交')).toBeDisabled()
})

it('UI04 UI06 · 内容或授权修订变化后撤下确认框，连按只写一次', async () => {
  const { commit, preview, build, rerender, fetch } = setup()
  await preview()
  rerender(build('事由已变更'))
  expect(screen.queryByText('确认提交')).toBeNull()
  await preview()
  rerender(build('事由已变更', '2'))
  expect(screen.queryByText('确认提交')).toBeNull()
  await preview()
  const submit = screen.getByText('确认提交')
  await act(async () => { fireEvent.click(submit); fireEvent.click(submit) })
  expect(commit).toHaveBeenCalledOnce()
  expect(fetch).toHaveBeenCalledTimes(3)
})
