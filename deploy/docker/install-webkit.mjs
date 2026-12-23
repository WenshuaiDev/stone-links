// Playwright 1.56.1, Debian 12 ARM64. The upstream CDN sometimes closes
// long downloads. Retry bounded ranges, verify the assembled archive, then
// let the official installer extract it and manage the browser directory.
import { createHash } from 'node:crypto'
import { createServer } from 'node:http'
import { once } from 'node:events'
import { spawn } from 'node:child_process'

const path = '/builds/webkit/2215/webkit-debian-12-arm64.zip'
const length = 92260475
const checksum = 'cdb7161dc00fa71426d292f0a9777c45e6a915d60f992849f346988dc31ed039'
const bytes = Buffer.alloc(length)
const block = 2 ** 21
let offset = 0

async function download() {
  while (offset < length) {
    const start = offset
    offset += block
    const end = Math.min(length, offset) - 1
    for (let attempt = 0; ; attempt++) {
      try {
        const host = attempt % 2 ? 'https://cdn.playwright.dev' : process.env.PLAYWRIGHT_DOWNLOAD_HOST
        const r = await fetch(host + path, { headers: { Range: `bytes=${start}-${end}` }, signal: AbortSignal.timeout(45000) })
        if (r.status !== 206 || r.headers.get('content-range') !== `bytes ${start}-${end}/${length}`) {
          await r.body?.cancel()
          throw Error('Unexpected WebKit byte range')
        }
        const chunk = Buffer.from(await r.arrayBuffer())
        if (chunk.length !== end-start+1) throw Error('Short WebKit download')
        chunk.copy(bytes, start)
        break
      } catch (error) {
        if (attempt === 4) throw error
      }
    }
  }
}
await Promise.all(Array.from({ length: 8 }, download))
if (createHash('sha256').update(bytes).digest('hex') !== checksum) throw Error('WebKit checksum mismatch')
const server = createServer((req, res) => {
  if (req.url !== path) return res.writeHead(404).end()
  res.writeHead(200, { 'Content-Length': bytes.length }).end(bytes)
})
server.listen(0, '127.0.0.1')
await once(server, 'listening')
try {
  const child = spawn('pnpm', ['exec', 'playwright', 'install', 'webkit'], {
    stdio: 'inherit',
    env: { ...process.env, PLAYWRIGHT_WEBKIT_DOWNLOAD_HOST: 'http://127.0.0.1:' + server.address().port },
  })
  const [code] = await once(child, 'exit')
  if (code !== 0) throw Error('WebKit installation failed')
} finally { server.close() }
