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
  if (result.preview) {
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
