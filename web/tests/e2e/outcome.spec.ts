import { readFileSync } from 'node:fs'
import { createServer, request } from 'node:https'
import { once } from 'node:events'
import { test, expect } from '@playwright/test'
import { isolated, randomText, record } from '../isolated'
import { asAdmin, assignRole, button, device, field, grantField, heading, login, operation, origin, row, search, setPassword } from './ui'

const { db } = isolated()
test.afterAll(() => db.end())
type Cut = { phase: 'headers' | 'body'; action: string }
type Event = Cut & { operation: string; requestId: string }

// The fixture only binds to this test container's loopback. The upstream is
// the isolated, TLS-verified Nginx endpoint. A 200 must be complete upstream
// before deliberately breaking the browser connection.
async function network() {
  let cut: Cut | undefined
  let local: string
  const events: Event[] = []
  const writes: string[] = []
  const server = createServer({ key: readFileSync('/tls/server.key'), cert: readFileSync('/tls/server.crt') }, (incoming, outgoing) => {
    if (incoming.headers.host !== new URL(local).host || incoming.headers.origin && incoming.headers.origin !== local) {
      outgoing.writeHead(403).end()
      return
    }
    const headers = { ...incoming.headers, host: 'web', 'accept-encoding': 'identity' }
    if (headers.origin) headers.origin = origin
    const method = incoming.method
    const target = incoming.url!
    const action = method === 'GET' ? undefined : cut
    if (action) cut = undefined
    if (method !== 'GET') writes.push(method + ' ' + target)
    const forward = request(origin + target, { method, headers }, upstream => {
      record('stream-upstream', { method, route: target.split('?')[0], phase: action?.phase, status: upstream.statusCode,
        operation: String(incoming.headers['x-client-request-id'] ?? ''), requestId: String(upstream.headers['x-request-id'] ?? '') })
      if (!action || upstream.statusCode !== 200) {
        outgoing.writeHead(upstream.statusCode!, { ...upstream.headers, connection: 'close' })
        upstream.pipe(outgoing)
        return
      }
      const chunks: Buffer[] = []
      upstream.on('data', part => chunks.push(part))
      upstream.on('end', () => {
        const operation = String(incoming.headers['x-client-request-id'])
        const requestId = String(upstream.headers['x-request-id'])
        events.push({ ...action, requestId, operation })
        const data = Buffer.concat(chunks)
        if (action.phase === 'headers') {
          outgoing.destroy()
          return
        }
        outgoing.writeHead(200, {
          'Content-Type': 'application/protojson', 'X-Request-Id': requestId, 'Content-Length': data.length,
          'Cache-Control': 'no-store', Connection: 'close',
        })
        outgoing.flushHeaders()
        outgoing.write(data.subarray(0, Math.max(1, Math.floor(data.length / 2))), () => outgoing.destroy())
      })
    })
    forward.on('error', () => outgoing.destroy())
    incoming.pipe(forward)
  })
  server.listen(0, '127.0.0.1')
  await once(server, 'listening')
  const address = server.address()
  if (!address || typeof address === 'string') throw new Error('无法建立隔离验收连接')
  local = 'https://127.0.0.1:' + address.port
  return {
    local, events, writes,
    arm: (plan: Cut) => { cut = plan },
    close() { server.closeAllConnections(); server.close() },
  }
}

test('X11 · 明确提交后断开浏览器连接，不盲目重试', async ({ browser }) => {
  const net = await network()
  const a = await browser.newPage({ baseURL: net.local, ignoreHTTPSErrors: true })
  a.on('requestfailed', req => record('stream-downstream', { method: req.method(), route: new URL(req.url()).pathname }))
  const b = await device(browser), u = await device(browser)
  try {
    await asAdmin(a, '/system/users')
    await button(a, '新增用户').click()
    await field(a, '用户名').fill('stream.admin')
    await field(a, '姓名').fill('核验管理员')
    await button(a, '创建用户').click()
    const next = randomText()
    await setPassword(b, await grantField(a).inputValue(), next)
    await button(a, '关闭凭证').click()
    await assignRole(a, 'stream.admin', '会话处置人员', ['identity.user.read', 'identity.user.revoke_sessions'])
    await a.goto('/system/users')
    await login(b, 'stream.admin', next)
    for (const phase of ['headers', 'body'] as const) {
      const username = 'stream.' + phase
      const disconnect = async (action: string, write: () => Promise<void>) => {
        const before = net.writes.length
        net.arm({ action, phase })
        await write()
        await expect(heading(a, '核对操作结果')).toBeVisible()
        await expect(a.getByRole('dialog')).toContainText('结果待核对')
        await expect(a.getByRole('dialog')).toContainText('账号 ' + username)
        const event = net.events.at(-1)!
        await expect(a.getByRole('dialog')).toContainText(event.operation)
        if (phase === 'headers') await expect(a.getByRole('dialog')).not.toContainText('请求编号')
        else await expect(a.getByRole('dialog')).toContainText(event.requestId)
        expect(event.action).toBe(action)
        await expect(grantField(a)).toHaveCount(0)
        const audit = await db.query(
          `SELECT a.action,a.result,u.version,u.auth_version FROM audit_logs a
           JOIN users u ON a.target_id=u.id WHERE u.username=$1 AND a.request_id=$2 AND a.client_request_id=$3`,
          [username, event.requestId, event.operation],
        )
        expect(audit.rowCount).toBe(1)
        expect(audit.rows[0].action).toBe(action)
        expect(audit.rows[0].result).toBe('SUCCESS')
        expect(net.writes.length - before).toBe(1)
        record('browser-stream', { engine: browser.browserType().name(), ...event, ...audit.rows[0] })
        await button(a, '返回').click()
        await expect(a.getByRole('dialog')).toHaveCount(0)
      }
      await test.step(phase + ' · R08、R09、R13 断流，按操作编号查证', async () => {
        if (phase === 'body') await a.getByRole('link', { name: '返回用户列表' }).click()
        await button(a, '重置').click()
        await button(a, '新增用户').click()
        await field(a, '用户名').fill(username)
        await field(a, '姓名').fill('断流测试')
        await disconnect('CreateUser', () => button(a, '创建用户').click())
        await search(a, username)
        await expect(button(a, '刷新')).toBeEnabled()
        await row(a, username).getByRole('link', { name: '详情' }).click()
        await button(a, '编辑资料').click()
        await field(a, '姓名').fill('更新后')
        await disconnect('UpdateUser', () => button(a, '保存修改').click())
        await expect(heading(a, '更新后')).toBeVisible()
        await button(a, '账号操作').click()
        await button(a, '重发设密凭证').click()
        await disconnect('ResetPassword', () => button(a, '确认重发设密凭证').click())
        await operation(a, '重发设密凭证', username, false)
        await setPassword(u, await grantField(a).inputValue(), randomText())
        await button(a, '关闭凭证').click()
      })
      await test.step(phase + ' · R14 后另一管理员再次强退，核验不同操作归属', async () => {
        await button(a, '刷新').click()
        await expect(a.getByText('已设密', { exact: true })).toBeVisible()
        await button(a, '账号操作').click()
        await button(a, '强退全部设备').click()
        await disconnect('RevokeUserSessions', () => button(a, '确认强退全部设备').click())
        await b.goto(new URL(a.url()).pathname)
        await operation(b, '强退全部设备', username, false)
        const events = await db.query(
          `SELECT a.actor_id, a.client_request_id FROM audit_logs a JOIN users u ON u.id=a.target_id
           WHERE u.username=$1 AND a.action='RevokeUserSessions' AND a.result='SUCCESS'`, [username],
        )
        expect(events.rowCount).toBe(2)
        expect(new Set(events.rows.map(r => r.actor_id)).size).toBe(2)
        expect(new Set(events.rows.map(r => r.client_request_id)).size).toBe(2)
      })
    }
    await test.step('R02 删除后断流，仅在 R03 证实失效后返回登录页', async () => {
      net.arm({ action: 'Logout', phase: 'headers' })
      const check = a.waitForResponse(r => r.url().endsWith('/auth/me') && r.status() === 401)
      await button(a, '退出登录').click()
      await check
      await expect(heading(a, '登录工作台')).toBeVisible()
      expect(net.writes.filter(item => item.endsWith('/auth/logout'))).toHaveLength(1)
      const event = net.events.at(-1)!
      const audit = await db.query("SELECT count(*) AS n FROM audit_logs WHERE client_request_id=$1 AND action='Logout' AND result='SUCCESS'", [event.operation])
      expect(audit.rows[0].n).toBe('1')
      record('browser-stream', { ...event, engine: browser.browserType().name() })
    })
  } finally {
    net.close()
    await Promise.all([a.close(), b.close(), u.close()])
  }
})

