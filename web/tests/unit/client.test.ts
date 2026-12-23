import { randomUUID } from 'node:crypto'
import { expect, it, vi } from 'vitest'
import { ErrorReason, ErrorReasonSchema } from '@/gen/common/v1/error_pb'
import { ApiFailure, makeClient, routes } from '@/lib/client'
import { issueText } from '@/lib/issues'

const id = randomUUID()
function response(raw: string, status = 200, type = 'application/protojson') {
  return new Response(raw, { status, headers: { 'content-type': type, 'x-request-id': id, 'retry-after': '7' } })
}
const base = { epoch: () => 0, expired: () => {}, csrf: () => undefined }
it('C10 · 回放每类业务错误，只展示可信描述和请求编号', async () => {
  const mapping = [0, 400, 400, 400, 401, 401, 403, 403, 403, 403, 404, 404, 405, 406, 413, 415, 409, 409, 409, 409, 409, 409, 429, 500, 503, 503, 404, 403, 409, 409, 409, 409, 409, 409, 409, 409]
  expect(ErrorReasonSchema.values.length).toBe(mapping.length)
  for (const item of ErrorReasonSchema.values.slice(1)) {
    const code = mapping[item.number]!
    const raw = JSON.stringify({ code, reason: item.name, message: 'untrusted', requestId: id, violations: [] })
    const expired = vi.fn()
    const call = makeClient({ ...base, expired, fetch: async () => response(raw, code) })
    const result = await call(routes.logout, {}).catch((e: unknown) => e)
    expect(result).toBeInstanceOf(ApiFailure)
    if (!(result instanceof ApiFailure)) throw new Error()
    expect(result.reason).toBe(item.number)
    expect(issueText(result)).not.toContain('untrusted')
    expect(result.uncertain).toBe(item.number === ErrorReason.OUTCOME_UNKNOWN)
    expect(result.requestId).toBe(id)
    expect(expired).toHaveBeenCalledTimes(item.number === ErrorReason.SESSION_INVALID ? 1 : 0)
    if (item.number === ErrorReason.RATE_LIMITED) expect(issueText(result)).toMatch(/7 秒/)
  }
})

it('C10 W09 · 网关、空体、未知值和无效成功不触发重放', async () => {
  for (const reply of [
    response('<html/>', 502, 'text/html'), response(''), response('{}'), response('null'), response('{"session":{}}'),
    response(JSON.stringify({ code: 403, reason: 'ERROR_REASON_FUTURE', message: 'x', violations: [], requestId: id }), 403),
    response(JSON.stringify({ code: 401, reason: 'ERROR_REASON_SESSION_INVALID', message: 'x', violations: [], requestId: 'other' }), 401),
  ]) {
    const send = vi.fn(async () => reply)
    const expired = vi.fn()
    const request = makeClient({ ...base, expired, fetch: send })
    await expect(request(routes.login, {})).rejects.toMatchObject({ uncertain: true, requestId: id })
    expect(send).toHaveBeenCalledOnce()
    expect(expired).not.toHaveBeenCalled()
  }
})

it('C05 C06 C08 · 子消息、bigint、缺省与清空', async () => {
  let input: RequestInit | undefined
  const request = makeClient({ ...base, csrf: () => 'unit', fetch: async (_target, init) => {
    input = init
    throw new Error('offline')
  } })
  await expect(request(routes.updateUser, { id, change: { expectedVersion: 9007199254740993n, email: '' } })).rejects.toMatchObject({ uncertain: true })
  expect(JSON.parse(String(input?.body))).toEqual({ expectedVersion: '9007199254740993', email: '' })
  expect(new Headers(input?.headers).get('x-csrf-token')).toBe('unit')
  expect(input?.method).toBe('PATCH')
  expect(input?.credentials).toBe('same-origin')
  expect(input?.referrerPolicy).toBe('strict-origin')
})

it('W07 W09 · 多个迟到的旧身份错误或成功均丢弃', async () => {
  let epoch = 0
  const expired = vi.fn()
  const call = makeClient({
    ...base, epoch: () => epoch, expired,
    fetch: async path => path === routes.logout.path ? response('{}') : response(JSON.stringify({
      code: 401, reason: 'ERROR_REASON_SESSION_INVALID', message: 'x', requestId: id, violations: [],
    }), 401),
  })
  const requests = [call(routes.getMe, {}), call(routes.getMe, {}), call(routes.logout, {})]
  epoch++
  const settled = await Promise.allSettled(requests)
  for (const item of settled) expect(item).toMatchObject({ status: 'rejected', reason: { name: 'AbortError' } })
  expect(expired).not.toHaveBeenCalled()
})


it('UI09 · 迟到的授权列表、403、401 和修订过期结果不会刷新或退出新身份', async () => {
  let epoch = 1
  const expired = vi.fn()
  const observe = vi.fn(() => false)
  const send = vi.fn()
    .mockResolvedValueOnce(response('{"roles":[],"candidates":[],"page":1,"pageSize":20,"total":"0"}'))
    .mockResolvedValueOnce(response(JSON.stringify({ code: 403, reason: 'ERROR_REASON_FORBIDDEN', message: 'x', requestId: id, violations: [] }), 403))
    .mockResolvedValueOnce(response(JSON.stringify({ code: 401, reason: 'ERROR_REASON_SESSION_INVALID', message: 'x', requestId: id, violations: [] }), 401))
    .mockResolvedValueOnce(response('{"roles":[],"candidates":[],"page":1,"pageSize":20,"total":"0"}'))
  const call = makeClient({ ...base, epoch: () => epoch, fetch: send, expired, observe })
  const pending = [call(routes.listRoles, {}), call(routes.listRoles, {}), call(routes.listRoles, {})]
  epoch++
  for (const event of await Promise.allSettled(pending)) {
    expect(event).toMatchObject({ status: 'rejected', reason: { name: 'AbortError' } })
  }
  expect(expired).not.toHaveBeenCalled()
  expect(observe).not.toHaveBeenCalled()
  await expect(call(routes.listRoles, {})).rejects.toMatchObject({ name: 'AbortError' })
  expect(observe).toHaveBeenCalledOnce()
})
