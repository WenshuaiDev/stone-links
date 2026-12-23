import { randomBytes } from 'node:crypto'
import { appendFileSync } from 'node:fs'
import { join } from 'node:path'
import { Pool } from 'pg'

// Production and development hosts are never eligible for verification fixtures.
export function isolated() {
  const { TEST_DATABASE_URL, ADMIN_PASSWORD } = process.env
  const BASE_URL = process.env.TEST_ORIGIN ?? process.env.BASE_URL
  const database = new URL(TEST_DATABASE_URL ?? 'about:blank')
  if (BASE_URL !== 'https://web' || database.hostname !== 'postgres' || database.pathname !== '/stone_test' || !ADMIN_PASSWORD) {
    throw new Error('仅可对独立 Docker 验收项目运行')
  }
  return { origin: BASE_URL, password: ADMIN_PASSWORD, get db() { return new Pool({ connectionString: TEST_DATABASE_URL }) } }
}

export const randomText = () => randomBytes(32).toString('base64url')

export function record(file: string, event: Record<string, string | number | boolean | null | undefined>) {
  if (process.env.EVIDENCE_DIR) {
    appendFileSync(join(process.env.EVIDENCE_DIR, file + '.ndjson'), JSON.stringify(event) + '\n')
  }
}

