import { readFileSync } from 'node:fs'
import { join } from 'node:path'
import { fromJson, type JsonValue, type DescMessage } from '@bufbuild/protobuf'
import { expect, it } from 'vitest'
import { deviceRoutes } from '@/features/device/api'
import { ErrorReason } from '@/gen/common/v1/error_pb'
import { DeviceService } from '@/gen/device/v1/device_pb'
import { ApiFailure, idPattern, makeClient, routes, type Endpoint } from '@/lib/client'
import { isolated, record } from '../isolated'

const { origin, password } = isolated()
type Sample = { name: string; path: string; method: string; input: Record<string, JsonValue> }
const samples: Sample[] = JSON.parse(readFileSync(join(process.env.EVIDENCE_DIR ?? '/evidence', 'requests.json'), 'utf8'))

it('V04 V06 · 148 个方法按实际生成协议通过 TLS 代理调用，无设备权限全部拒绝', async () => {
  let cookie = '', csrf = ''
  const sent = new Set<string>()
  const request = makeClient({
    epoch: () => 1, csrf: () => csrf, expired() {},
    async fetch(path, init) {
      const headers = new Headers(init?.headers)
      const url = new URL(String(path), origin)
      headers.set('Origin', origin)
      if (cookie) headers.set('Cookie', cookie)
      const client = headers.get('X-Client-Request-Id')
      const binding = Object.values(deviceRoutes).find(b => b.path === url.pathname)
      if (binding && binding.method === 'POST') {
        if (!client || !idPattern.test(client) || sent.has(client) || headers.get('X-CSRF-Token') !== csrf) throw Error('客户端请求校验失败')
        sent.add(client)
      }
      const response = await fetch(url, { ...init, headers })
      if (binding) record('device-client', { name: binding.rpc.name, method: init?.method, path: url.pathname, status: response.status,
        requestId: response.headers.get('x-request-id'), clientRequestId: client })
      const issued = response.headers.get('set-cookie')
      if (issued) cookie = issued.split(';')[0]!
      return response
    },
  })
  const login = await request(routes.login, { username: 'devnone', password })
  csrf = login.session!.csrfToken
  const methods = Object.values(deviceRoutes)
  expect(methods).toHaveLength(148)
  expect(samples).toHaveLength(148)
  expect(new Set(samples.map(s => s.path)).size).toBe(148)
  for (const [index, rpc] of DeviceService.methods.entries()) {
    const number = index + 1
    const sample = samples.find(s => s.name === rpc.name)!
    const method: Endpoint<DescMessage, DescMessage> = methods.find(m => m.rpc === rpc)!
    expect(method.path).toBe(sample.path)
    expect(method.method).toBe(sample.method)
    const read = method.method === 'GET' || [1, 4, 6, 8, 10, 12, 14, 20, 23, 27, 32, 41, 45, 47, 49, 51, 53, 57, 60, 62, 64, 66, 68, 70, 72, 74, 79, 80, 81, 82, 83, 84, 85, 87, 89, 91, 94, 95, 96, 97, 102, 108, 111, 112, 115, 117, 118, 119, 121, 125, 126, 130, 131, 133, 134, 136, 138, 140, 141, 142, 144, 145, 146, 147].includes(number)
    expect(method.read).toBe(read)
    const limit = number === 27 ? 3072 : [1, 8, 10, 12, 14, 23, 29, 32, 33, 55, 56, 62, 64, 68, 70, 74, 84, 91, 92, 104, 108, 126, 134, 136, 138, 142].includes(number) ? 256 : 16
    expect(method.policy?.maxBytes).toBe(limit * 1024)
    expect(method.rpc.input.typeName).toBe('device.v1.' + rpc.name + 'Request')
    expect(method.rpc.output.typeName).toBe('device.v1.' + rpc.name + 'Response')
    const result = await request(method, fromJson(method.rpc.input, sample.input)).catch((e: unknown) => e)
    if (!(result instanceof ApiFailure)) throw Error('拒绝用例未返回标准错误 ' + rpc.name)
    expect(result.issue?.code, rpc.name).toBe(403)
    expect(result.reason, rpc.name).toBe(ErrorReason.FORBIDDEN)
    expect(result.requestId).toMatch(idPattern)
  }
}, 45000)
