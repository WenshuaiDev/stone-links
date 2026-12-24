// Mounted in the isolated web tools image. Reuse the fixture workflow: no
// operation is replayed merely to obtain a second transport observation.
import { fromJsonString } from '@bufbuild/protobuf'
import { it, expect } from 'vitest'
import { deviceRoutes } from '@/features/device/api'
import { makeClient } from '@/lib/client'
import { isolated, record } from './tests/isolated'

it('V04 · 148 个设备方法在真实业务场景中通过生成的 TS 客户端取得并解码成功响应', async () => {
  const { origin } = isolated()
  // Vite sets BASE_URL to its asset prefix. The fixture driver uses TLS.
  process.env.BASE_URL = origin
  const { useClient, useWireInput } = await import('file:///checks/contract/device/client.mjs')
  const completed = new Set()
  useClient(async (session, method, input) => {
    const endpoint = Object.values(deviceRoutes).find(e => e.rpc.name === method.name)
    if (!endpoint || endpoint.method !== method.method || endpoint.path !== method.path) throw Error('unexpected binding ' + method.name)
    let response, id
    const request = makeClient({
      epoch: () => 1, csrf: () => session.csrf, expired() {},
      async fetch(path, init) {
        const headers = new Headers(init.headers)
        headers.set('Origin', origin)
        headers.set('Cookie', session.cookie)
        id = headers.get('X-Client-Request-Id')
        const raw = await fetch(new URL(path, origin), { ...init, headers })
        response = raw.clone()
        return raw
      },
    })
    let decoded
    try { decoded = await request(endpoint, fromJsonString(endpoint.rpc.input, JSON.stringify(input))) }
    catch (error) {
      const meta = response && await response.clone().json().catch(() => ({}))
      throw Error([method.name, response?.status, meta?.reason, meta?.detailCode, meta?.violations?.[0]?.field, response?.headers.get('x-request-id'), error.name].filter(Boolean).join(' '))
    }
    if (response.status !== 200 || !decoded || decoded.$typeName !== endpoint.rpc.output.typeName) throw Error('typed response ' + method.name)
    record('success-client', { method: method.name, request: response.headers.get('x-request-id'), result: decoded.$typeName, status: response.status })
    completed.add(method.name)
    return { response, id }
  })
  if (process.env.ACQUISITION_CASE) {
    const { parseWires, wireErrors } = await import('@/features/device/acquisition/helpers')
    useWireInput(text => {
      const rows = parseWires(text)
      return { rows, errors: [...wireErrors(rows)] }
    })
    await import('file:///checks/contract/device/acquisition-cases.mjs')
    expect(process.exitCode ?? 0).toBe(0)
    expect(completed.size).toBeGreaterThan(0)
    return
  }
  await import('file:///checks/contract/device/cases.mjs')
  expect(process.exitCode ?? 0).toBe(0)
  expect(completed.size).toBe(148)
  console.log('V04 successful typed RPCs', completed.size)
}, 240000)
