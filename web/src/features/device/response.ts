import type { JsonValue } from '@bufbuild/protobuf'

type Fields = Record<string, JsonValue>
function record(value: JsonValue | undefined): Fields {
  if (!value || typeof value !== 'object' || Array.isArray(value)) throw new Error()
  return value
}
function expectId(actual: JsonValue | undefined, expected: JsonValue | undefined) {
  if (!expected || actual !== expected) throw new Error()
}

const batchActions: Record<string, string> = {
  enableDeviceModels: 'device.model.enable', disableDeviceModels: 'device.model.disable',
  classifyDeviceModels: 'device.model.classify', batchBindDeviceModel: 'device.item.batch_bind_model',
  getBindingResult: 'device.item.batch_bind_model',
}

// Shape and UUID validation cannot distinguish a valid reply for another
// target. Reject it before React Query, a form or a download sees the data.
export function verifyAssociations(method: string, input: Fields, result: Fields) {
  verifyAcquisition(method, input, result)
  const receipt = result.receipt && record(result.receipt)
  if (receipt) {
    if (receipt.outcome !== 'SUCCESS' || !receipt.requestId) throw new Error()
    if (result.model) expectId(record(result.model).modelId, receipt.targetId)
    if (result.type) expectId(record(result.type).typeId, receipt.targetId)
    if (result.group) expectId(record(result.group).groupId, receipt.targetId)
    if (result.draftId) expectId(result.draftId, receipt.targetId)
    for (const key of ['deliveryId', 'draftId', 'uploadId', 'groupId']) {
      if (input[key]) expectId(receipt.targetId, input[key])
    }
  }
  if (batchActions[method]) {
    const batch = record(result.batch)
    if (batch.action !== batchActions[method]) throw new Error()
  }
  if (result.preview && !acquisitionPreviews.has(method)) {
    const preview = record(result.preview)
    if (!preview.previewToken || !preview.expiresAt) throw new Error()
    const targets = input.targets ?? input.items
    if (Array.isArray(targets) && preview.batchId) {
      if (!Array.isArray(preview.items) || preview.items.length !== targets.length) throw new Error()
      for (const [i, row] of preview.items.entries()) {
        const entry = record(row), target = record(targets[i])
        if (entry.position !== i + 1) throw new Error()
        if (target.modelId) expectId(entry.modelId, target.modelId)
        // A denied target may be redacted. A disclosed target must match.
        if (entry.deviceId) expectId(entry.deviceId, target.deviceId)
        if (method === 'previewBatchModelBinding' && ['READY', 'DUPLICATE'].includes(String(entry.result))) {
          expectId(record(entry.modelSummary).modelId, record(input.model).modelId)
        }
      }
    }
  }
  switch (method) {
    case 'getLinkedModel':
      expectId(result.deviceId, input.deviceId)
      if (!result.effectiveType || !result.modelSummary) throw new Error()
      break
    case 'previewRegistration': {
      const request = record(input.input), preview = record(result.preview)
      if (request.modelId) expectId(record(preview.modelSummary).modelId, request.modelId)
      if (request.direct) {
        if (preview.modelSummary) throw new Error()
        expectId(record(preview.effectiveType).typeId, record(request.direct).typeId)
      }
      break
    }
    case 'previewModelBinding':
    case 'previewModelReplacement':
      expectId(record(record(result.preview).modelSummary).modelId, record(input.model).modelId)
      break
    case 'previewModelDetachment':
      if (record(result.preview).modelSummary || !record(result.preview).effectiveType) throw new Error()
      break
    case 'bindDeviceModel':
    case 'replaceDeviceModel':
    case 'unbindDeviceModel':
      if (result.device && !!record(result.device).modelSummary !== (method !== 'unbindDeviceModel')) throw new Error()
      break
    case 'listRegistrationOptions':
    case 'listVisibleCatalogFilters':
    case 'listModelBindingOptions':
    case 'listModelReplacementOptions':
    case 'listBatchBindingOptions':
    case 'listDirectTypeOptions': {
      if (!Array.isArray(result.items)) throw new Error()
      const models = !input.browseChildren && (input.kind === 'CHOICE_KIND_MODEL' ||
        ['listModelBindingOptions', 'listModelReplacementOptions', 'listBatchBindingOptions'].includes(method))
      for (const raw of result.items) {
        const option = record(raw), type = record(option.effectiveType)
        if (models !== !!option.modelSummary) throw new Error()
        if (option.modelTarget) expectId(record(option.modelTarget).modelId, record(option.modelSummary).modelId)
        if (option.typeTarget) expectId(record(option.typeTarget).typeId, type.typeId)
        if (!Array.isArray(type.pathIds) || !Array.isArray(type.pathNames) || type.pathIds.length !== type.pathNames.length ||
          type.pathIds.at(-1) !== type.typeId || type.pathNames.at(-1) !== type.name) throw new Error()
        if (input.parentId && (models ? !type.pathIds.includes(input.parentId) : type.pathIds.at(-2) !== input.parentId)) throw new Error()
      }
      break
    }
    case 'listPreviewMaterials':
    case 'listDownloadMaterials':
    case 'listVersionedMaterials':
    case 'listMaterialVersions':
    case 'listManagedMaterials':
    case 'listDeletableMaterials': {
      const model = input.source ? record(input.source).modelId : input.modelId
      const { items } = record(result.list)
      if (!Array.isArray(items)) throw new Error()
      for (const raw of items) {
        const row = record(raw)
        expectId(row.modelId, model)
        if (method === 'listMaterialVersions') expectId(row.assetId, input.assetId)
        else if (!row.current) throw new Error()
      }
      break
    }
    case 'startMaterialPreview':
    case 'startMaterialDownload': {
      const delivery = record(result.delivery)
      expectId(delivery.revisionId, record(input.target).revisionId)
      expectId(record(receipt).targetId, delivery.deliveryId)
      if (!delivery.ticket || !delivery.expiresAt || (method === 'startMaterialPreview' && (delivery.external || !(Number(delivery.pages) > 0)))) throw new Error()
      break
    }
    case 'readMaterialPreview':
    case 'readMaterialPart':
      if (input.cancel) {
        if (!result.cancelled || result.chunk || result.externalUrl) throw new Error()
      } else if (input.openExternal) {
        if (result.cancelled || result.chunk || !result.externalUrl) throw new Error()
      } else {
        const chunk = record(result.chunk)
        if (result.cancelled || result.externalUrl || Number(chunk.parts) < Number(chunk.part) ||
          !chunk.revisionId || !chunk.contentBase64 || !chunk.objectSha256 || !chunk.sha256) throw new Error()
      }
      break
    case 'beginMaterialUpload': {
      const upload = record(result.upload)
      expectId(upload.modelId, record(input.model).modelId)
      expectId(upload.uploadId, record(receipt).targetId)
      if (upload.size !== input.size || upload.sha256 !== input.sha256 || upload.fileName !== input.fileName) throw new Error()
      if (!!upload.replacement !== !!input.replacement) throw new Error()
      if (input.replacement) {
        const requested = record(input.replacement), actual = record(upload.replacement)
        for (const key of ['assetId', 'revisionId']) expectId(actual[key], requested[key])
        if (actual.expectedVersion !== requested.expectedVersion) throw new Error()
      }
      break
    }
    case 'putMaterialPart':
      if (Number(result.nextPart) <= Number(input.part)) throw new Error()
      break
    case 'setModelCover':
      expectId(record(receipt).targetId, record(input.model).modelId)
      break
  }
}

const acquisitionPreviews = new Set([
  'previewStandardChange', 'previewStandardDeletion', 'previewCapabilityChange', 'previewChannelChange',
  'previewMetricChange', 'previewChannelGeneration', 'previewConnectionChange',
])
const acquisitionWrites = new Set([
  'saveMetricStandard', 'deleteMetricStandard', 'saveModelCapability', 'saveChannelChange',
  'saveMetricChange', 'generateChannels', 'saveConnectionChange',
])
function verifyRows(value: JsonValue | undefined, preview: boolean, deviceId?: JsonValue) {
  if (!Array.isArray(value)) throw new Error()
  const numbers = new Set<number>()
  for (const item of value) {
    const row = record(item), n = Number(row.rowNumber)
    if (!Number.isInteger(n) || n < 1 || numbers.has(n) || !['SKIPPED', ...(preview ? ['READY', 'BLOCKED'] : ['SUCCESS'])].includes(String(row.result))) throw new Error()
    numbers.add(n)
    if (deviceId) {
      for (const key of ['channel', 'previousChannel', 'connection', 'previousConnection']) {
        if (row[key]) expectId(record(row[key]).deviceId, deviceId)
      }
      for (const key of ['metrics', 'previousMetrics']) {
        const metrics = row[key]
        if (!Array.isArray(metrics)) throw new Error()
        for (const m of metrics) expectId(record(m).deviceId, deviceId)
      }
    }
  }
  return value.map(record)
}

// New previews can be intentionally non-submittable. A blocked line always
// invalidates the whole ticket, including other lines marked ready.
function verifyAcquisition(method: string, input: Fields, result: Fields) {
  if (acquisitionPreviews.has(method)) {
    const p = record(result.preview), target = input.target ? record(input.target) : {}
    const rows = verifyRows(p.rows, true, target.device && record(target.device).deviceId)
    const canSubmit = rows.some(r => r.result === 'READY') && rows.every(r => r.result !== 'BLOCKED')
    if (!rows.length || !!p.previewToken !== canSubmit || !!p.expiresAt !== canSubmit) throw new Error()
    if (Array.isArray(input.rows)) {
      for (const [index, entry] of input.rows.entries()) {
        const expected = record(entry), row = rows[index]
        if (!row || row.rowNumber !== expected.rowNumber) throw new Error()
        const id = expected.channel && record(expected.channel).channelId
        if (id && row.channel) expectId(record(row.channel).channelId, id)
        if (expected.action && row.result !== 'BLOCKED') expectId(row.action, expected.action)
        if (expected.metric && row.result !== 'BLOCKED' && Array.isArray(row.previousMetrics)) {
          expectId(record(row.previousMetrics[0]).metricId, record(expected.metric).metricId)
        }
        if (expected.peer && row.peer) expectId(record(row.peer).deviceId, record(expected.peer).deviceId)
        if (expected.connectionId && row.previousConnection) expectId(record(row.previousConnection).connectionId, expected.connectionId)
        const requestedCode = expected.channelCode ?? (expected.channel && record(expected.channel).code)
        if (requestedCode && row.channelCode) expectId(row.channelCode, String(requestedCode).trim().toUpperCase())
        if (expected.peerCode && row.peer) expectId(record(row.peer).deviceCode, String(expected.peerCode).trim().toUpperCase())
      }
    }
    for (const r of rows) {
      if (input.action && r.result !== 'BLOCKED') expectId(r.action, input.action)
      if (input.channel && r.previousChannel) expectId(record(r.previousChannel).channelId, record(input.channel).channelId)
      for (const key of ['standard', 'previousStandard']) {
        if (target.standardId && r[key]) expectId(record(r[key]).standardId, target.standardId)
      }
      if (target.modelId && r.capability) expectId(record(r.capability).modelId, target.modelId)
    }
    return
  }
  if (acquisitionWrites.has(method)) {
    const receipt = record(result.receipt)
    const rows = verifyRows(result.rows, false, ['saveMetricChange', 'saveChannelChange', 'generateChannels', 'saveConnectionChange'].includes(method) ? receipt.targetId : undefined)
    if (Number(result.total) < rows.length) throw new Error()
    if (rows.length && (!receipt.version || !receipt.targetId || !receipt.clientRequestId)) throw new Error()
    for (const r of rows) {
      if (r.standard) expectId(record(r.standard).standardId, receipt.targetId)
      if (r.capability) expectId(record(r.capability).modelId, receipt.targetId)
    }
    return
  }
  switch (method) {
    case 'listStandardEvents':
      if (!Array.isArray(result.items) || result.items.some(e => record(e).targetId !== input.standardId)) throw new Error()
      break
    case 'getMetricStandard':
      expectId(record(result.standard).standardId, input.standardId)
      break
    case 'getModelCapability':
      expectId(record(result.capability).modelId, input.modelId)
      break
    case 'getAcquisitionSummary': {
      const summary = record(result.summary)
      expectId(record(record(summary.target).device).deviceId, input.deviceId)
      if (Number(summary.totalMetrics) !== Number(summary.channelMetrics) + Number(summary.localMetrics)) throw new Error()
      break
    }
    case 'getAcquisitionCapability':
    case 'listMetricChoices':
    case 'listAcquisitionHistory':
    case 'checkAcquisition':
    case 'listConnectionChoices':
      expectId(result.deviceId, input.deviceId)
      break
    case 'listAcquisitionChannels':
    case 'listDeviceMetrics':
    case 'listDeviceConnections':
      expectId(result.deviceId, input.deviceId)
      if (!Array.isArray(result.items) || Number(result.total) < result.items.length) throw new Error()
      for (const raw of result.items) {
        const row = record(raw)
        const reverse = method === 'listDeviceConnections' && input.direction === 'IN'
        expectId(reverse ? row.peerId : row.deviceId, input.deviceId)
        if (input.channelId) expectId(row.channelId, input.channelId)
        if (input.metricId) expectId(row.metricId, input.metricId)
        if (input.standardId) expectId(record(row.standard).standardId, input.standardId)
        if (input.peerId) {
          const peer = method === 'listAcquisitionChannels' ? record(row.connection).peerId : reverse ? row.deviceId : row.peerId
          expectId(peer, input.peerId)
        }
        if (input.local === true && row.channelId) throw new Error()
        if (method === 'listAcquisitionChannels') {
          if (!Array.isArray(row.metrics)) throw new Error()
          for (const metric of row.metrics) {
            expectId(record(metric).deviceId, input.deviceId)
            expectId(record(metric).channelId, row.channelId)
          }
          if (row.connection) {
            expectId(record(row.connection).deviceId, input.deviceId)
            expectId(record(row.connection).channelId, row.channelId)
          }
        }
      }
      break
    case 'resolveCurrentMetric':
    case 'resolveHistoricalMetric': {
      const resolution = record(result.resolution)
      expectId(resolution.deviceId, input.deviceId)
      if (input.at) expectId(resolution.at, input.at)
      for (const part of [resolution.channel, resolution.connection]) {
        if (!part) continue
        expectId(record(part).channelId, input.channelId)
        expectId(record(part).deviceId, input.deviceId)
      }
      if (resolution.metric) {
        const metric = record(resolution.metric)
        expectId(metric.deviceId, input.deviceId)
        if (metric.channelId !== input.channelId || record(metric.definition).metricKey !== String(input.metricKey).trim().toLowerCase()) throw new Error()
      }
      break
    }
  }
}
