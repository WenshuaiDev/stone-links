import { createHash } from 'node:crypto'
import { expect, type Browser } from '@playwright/test'
import { button, device as newPage, heading, nav } from '../e2e/ui'
import { record } from '../isolated'
import { enter, prefix, row, rows } from './controls'

export async function downloadHistory(browser: Browser) {
  const page = await newPage(browser)
  try {
    const deviceRequests: string[] = []
    page.on('request', request => {
      const path = new URL(request.url()).pathname
      if (path.startsWith(prefix + 'items/')) deviceRequests.push(path)
    })
    const response = (path: string) => page.waitForResponse(r => new URL(r.url()).pathname === prefix + path)
    const listing = response('models/list')
    await enter(page, 'fieldli')
    const catalog = await (await listing).json()
    expect(Number(catalog.total)).toBe(3)
    await expect(rows(page)).toHaveCount(3)
    for (const code of ['VW-800', 'RS-20', 'MC-3200']) await expect(row(page, code)).toBeVisible()
    await expect(nav(page, '设备台账')).toHaveCount(0)
    await expect(heading(page, '设备列表')).toHaveCount(0)
    expect(JSON.stringify(catalog)).not.toMatch(/"devices"|"deviceCount"|"deviceId"/)

    const detail = response('models/detail')
    await row(page, 'VW-800').getByRole('button', { name: '详情', exact: true }).click()
    const model = await (await detail).json()
    expect(model.model.vendorModel).toBe('VW-800')
    expect(model).not.toHaveProperty('devices')
    await expect(heading(page, '型号详情')).toBeVisible()
    await expect(page.getByText('关联设备', { exact: true })).toHaveCount(0)
    await button(page, '公共技术资料').click()
    const manual = page.locator('.materials [data-record-key]').filter({ hasText: '现场手册' })
    const versions = response('materials/versions')
    await manual.getByRole('button', { name: '版本历史', exact: true }).click()
    const { list } = await (await versions).json()
    const [current, previous] = list.items
    expect(current.revisionNo).toBe(2)
    expect(previous.revisionNo).toBe(1)
    expect(previous.assetId).toBe(current.assetId)
    expect(previous.revisionId).not.toBe(current.revisionId)
    const historical = page.locator('[data-record-key="' + previous.revisionId + '"]')
    await expect(historical).toContainText('操作手册')
    await historical.getByRole('button', { name: '下载', exact: true }).click()
    const started = response('materials/download-start')
    const saved = page.waitForEvent('download')
    await button(page, '确认下载').click()
    const start = await started
    const input = start.request().postDataJSON()
    expect(input.source).toEqual({ source: 'L1', modelId: model.model.modelId })
    expect(input.historical).toBe(true)
    expect(input.target.revisionId).toBe(previous.revisionId)
    const { delivery } = await start.json()
    expect(delivery.revisionId).toBe(previous.revisionId)
    const download = await saved
    record('walkthrough-file', { suggested: download.suggestedFilename(), served: delivery.fileName })
    expect(delivery.fileName).toBe('验收.pdf')
    expect(download.suggestedFilename()).toBe(delivery.fileName)
    expect(await download.failure()).toBeNull()
    const chunks: Buffer[] = []
    for await (const chunk of await download.createReadStream()) chunks.push(chunk)
    await download.delete()
    const file = Buffer.concat(chunks)
    const sha256 = createHash('sha256').update(file).digest('hex')
    // The two revisions from seedMaterial share the same original PDF.
    // Check both the selected revision above and the bytes saved by the browser.
    expect(file.length).toBe(150003)
    expect(sha256).toBe('8ff2550d41ed30c2ce75fcfd8d9cadb5c404e1f13d3120d8861b2540ec489ce1')
    expect(sha256).toBe(delivery.sha256)
    expect(deviceRequests).toEqual([])
    record('walkthrough-manual', {
      browser: browser.browserType().name(), actor: 'fieldli', models: Number(catalog.total),
      deviceRequests: deviceRequests.length, deviceTotals: Object.hasOwn(model, 'devices'),
      modelId: model.model.modelId, assetId: previous.assetId, revisionId: previous.revisionId,
      revision: previous.revisionNo, source: input.source.source, historical: input.historical,
      bytes: file.length, sha256,
    })
  } finally {
    await page.close()
  }
}
