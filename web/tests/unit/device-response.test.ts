import { randomUUID } from 'node:crypto'
import { expect, it } from 'vitest'
import { makeClient } from '@/lib/client'
import { deviceRoutes as routes } from '@/features/device/api'

const id = randomUUID(), revisionId = randomUUID(), modelId = randomUUID(), other = randomUUID()
const operationId = randomUUID(), requestId = randomUUID()
const source = { source: 'L1', modelId }
const target = { assetId: id, revisionId, expectedVersion: 1n }
const receipt = { operationId, requestId, targetId: id, outcome: 'SUCCESS', version: '1' }
const expiresAt = '2030-01-01T00:00:00Z'
const material = {
  assetId: id, modelId, revisionId, revisionNo: 1, version: '1',
  metadata: { category: 'MATERIAL_CATEGORY_MANUAL', title: '资料' },
  current: true, external: false, cover: false, previewable: true, mediaType: 'application/pdf',
  size: '10', updatedAt: expiresAt, allowedActions: [], changedFields: [],
}
const delivery = { deliveryId: id, revisionId, ticket: 'a'.repeat(43), expiresAt, pages: 1, external: false }
const client = (reply: object) => makeClient({
  epoch: () => 1, csrf: () => 'a'.repeat(43), expired() {},
  fetch: async () => new Response(JSON.stringify(reply), {
    headers: { 'Content-Type': 'application/protojson', 'X-Request-ID': requestId },
  }),
})
it('N54 N57 · 资料归属和历史条目必须对应请求', async () => {
  const list = (patch = {}) => client({ list: { items: [{ ...material, ...patch }], total: '1', collectionVersion: '1' } })
  await list()(routes.listPreviewMaterials, { source })
  await list()(routes.listMaterialVersions, { source, assetId: id })
  await expect(list({ modelId: other })(routes.listPreviewMaterials, { source })).rejects.toMatchObject({ uncertain: false })
  await expect(list({ assetId: other })(routes.listMaterialVersions, { source, assetId: id })).rejects.toMatchObject({ uncertain: false })
})
it('N58 · 修订、交付与回执指向同一申请', async () => {
  const call = (reply: object) => client(reply)(routes.startMaterialPreview, { operationId, source, target, historical: false })
  await call({ receipt, delivery })
  await expect(call({ receipt, delivery: { ...delivery, revisionId: other } })).rejects.toMatchObject({ uncertain: true })
  await expect(call({ receipt: { ...receipt, targetId: other }, delivery })).rejects.toMatchObject({ uncertain: true })
})
it('N45 · 错型号不能进入确认页', async () => {
  const preview = {
    previewToken: randomUUID(), expiresAt, summary: '核对', items: [], changes: [], warnings: [], matches: [],
    duplicate: false, differenceRequired: false, affectedActions: [], manufacturer: '甲厂',
    effectiveType: { typeId: id, name: '测试', pathIds: [id], pathNames: ['测试'] },
  }
  const call = (returned: string) => client({ preview: { ...preview, modelSummary: {
    modelId: returned, name: '测试', code: 'T', manufacturer: '甲厂', vendorModel: 'T', hardwareVersion: '1',
  } } })(routes.previewModelBinding, {
    model: { modelId, expectedVersion: 1n, catalogStamp: 's' },
    target: { deviceId: other, expectedVersion: 1n, expectedMembershipVersion: 1n, catalogStamp: 't' },
  })
  await call(modelId)
  await expect(call(other)).rejects.toMatchObject({ uncertain: false })
})
it('N23 · 无法证实写入成功时保留原操作号', async () => {
  const call = (outcome: string) => client({ receipt: { ...receipt, outcome } })(routes.createDeviceModel,
    { operationId, previewToken: randomUUID(), confirmModelDuplicate: false })
  await call('SUCCESS')
  await expect(call('FAILED')).rejects.toMatchObject({ uncertain: true, operationId })
})
