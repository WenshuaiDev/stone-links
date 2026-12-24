import type { JsonValue } from '@bufbuild/protobuf'
import { verifyAssociations } from './response'
import { DeviceService } from '@/gen/device/v1/device_pb'
import { idPattern, route, type RequestPolicy } from '@/lib/client'

export const reasons: Record<string, string> = {
  STANDARD_DISABLED: '标准已停用，请联系标准维护员或选择可用标准。',
  ACQUISITION_LIMIT: '已超过采集容量或变更清单上限，请核对分批。',
  CONNECTION_OCCUPIED: '该位置已有接线。请核对连接后办理更换。',
  INTERVAL_CONFLICT: '生效时间与已登记的记录冲突，请核对起止时刻。',
  SEMANTICS_LOCKED: '已使用的定义不能改变含义。请另建标准或显式替换。',
  MODE_MISMATCH: '模式与已登记的能力不符，请核对输出、接法和参数。',
  ACQUISITION_IN_USE: '存在需有权人员处理的业务引用。',
  TYPE_NAME_TAKEN: '同级已存在该名称。',
  TYPE_IN_USE: '类型仍有引用，不能删除。',
  SPLIT_REQUIRED: '请通过细分安置现有型号。',
  TYPE_UNAVAILABLE: '类型不存在、停用或不可选。',
  MODEL_CODE_TAKEN: '型号编码已占用。',
  MODEL_CODE_LOCKED: '型号已使用，编码不可改。',
  MODEL_IN_USE: '型号已有使用记录或被引用。',
  MODEL_INCOMPLETE: '启用前请补全型号身份。',
  MODEL_NOT_SELECTABLE: '型号当前不可选。',
  MODEL_AMBIGUOUS: '请用型号编码指定唯一型号。',
  MODEL_MISMATCH: '工作表内容与型号资料不符。',
  MODEL_DUPLICATE_CONFIRM_REQUIRED: '请单独确认疑似重复型号。',
  LINK_CHANGED: '设备的型号关系已变化。',
  DIFFERENCE_CONFIRM_REQUIRED: '请确认类型或厂商差异。',
  ASSET_VERSION_CHANGED: '资料已更新，请重新核对。',
  UPLOAD_INCOMPLETE: '上传不完整，请核对已收到的分片。',
  CONTENT_REJECTED: '文件或链接校验未通过。',
  DELIVERY_EXPIRED: '交付已失效，请重新申请。',
  CODE_TAKEN: '设备编码已占用，请更换编码。',
  CODE_LOCKED: '设备编码已锁定，请保留原编码。',
  GROUP_NAME_TAKEN: '分组名称已使用，请更换名称。',
  DUPLICATE_CONFIRM_REQUIRED: '厂商和出厂序列号相同，疑似重复。请重新核对。',
  FILE_CODE_DUPLICATE: '文件中有相同编码，请检查所有重复行。',
  INVALID_STATE: '当前状态无法执行该操作，请核对后重试。',
  DEVICE_IN_USE: '仍有业务关联，请先解除关联。',
  GROUP_NOT_EMPTY: '组内仍有成员，请先移出全部成员。',
  MEMBERSHIP_UNCHANGED: '成员关系未变，已跳过。',
  DUPLICATE_NOT_CONFIRMED: '疑似重复未确认，已跳过。',
  OPERATION_MISMATCH: '操作编号与原请求不一致。请先核对已有结果。',
  TASK_EXPIRED: '任务已过期，请重新发起。',
  EXPORT_SCOPE_CHANGED: '导出范围或内容已变更，请重新发起。',
  FILE_TOO_LARGE: '文件超过 16 MiB，请缩小筛选范围。',
}

const object = (v?: JsonValue): v is Record<string, JsonValue> => !!v && typeof v === 'object' && !Array.isArray(v)
function checkIds(value: JsonValue) {
  if (Array.isArray(value)) value.forEach(checkIds)
  else if (object(value)) {
    for (const [key, item] of Object.entries(value)) {
      if ((key.endsWith('Id') || key === 'id') && (typeof item !== 'string' || !idPattern.test(item))) throw new Error()
      if (['version', 'membershipVersion', 'memberRevision'].includes(key) && item === '0') throw new Error()
      checkIds(item)
    }
  }
}

function verifyBatch(batch: Record<string, JsonValue>, preview: boolean) {
  const { counts, items } = batch
  if (!object(counts) || !Array.isArray(items)) throw new Error()
  const total = counts.total
  const fields = preview ? ['ready', 'duplicate', 'failed', 'skipped']
    : ['pending', 'processing', 'success', 'failed', 'skipped', 'unknown']
  if (typeof total !== 'number' || total < 1 || total > 1000 ||
    fields.some(key => Number(counts[key]) < 0) || fields.reduce((sum, key) => sum + Number(counts[key]), 0) !== total) throw new Error()
  if (!preview && !['PROCESSING', 'STOPPED', 'COMPLETED'].includes(String(batch.status))) throw new Error()
  const seen = new Set<string>()
  for (const item of items) {
    if (!object(item) || typeof item.itemId !== 'string' || seen.has(item.itemId) ||
      typeof item.position !== 'number' || item.position < 1 || item.position > total ||
      !fields.some(key => key.toUpperCase() === item.result)) throw new Error()
    if (item.current && (!object(item.current) || item.result !== 'SUCCESS' || item.current.deviceId !== item.deviceId)) throw new Error()
    seen.add(item.itemId)
  }
}
const verify: RequestPolicy['verify'] = (input, result, method) => {
  verifyAssociations(method, input, result)
  checkIds(result)
  if (object(result.batch)) verifyBatch(result.batch, false)
  if (object(result.preview) && result.preview.counts) verifyBatch(result.preview, true)
  if (object(result.job) && (!['QUEUED', 'GENERATING', 'CANCELLED', 'FAILED', 'EXPIRED', 'READY'].includes(String(result.job.status)) ||
    Number(result.job.rowCount) < 1 || Number(result.job.rowCount) > 10000 || Number(result.job.progress) < 0 || Number(result.job.progress) > 100)) throw new Error()
  const proof = result.receipt ?? result.batch ?? result.job
  if (method === 'listAcquisitionHistory' && input.operationId) {
    if (!Array.isArray(result.items) || result.items.some(v => !object(v) || v.operationId !== input.operationId)) throw new Error()
  } else if (input.operationId && (!object(proof) || proof.operationId !== input.operationId)) throw new Error()
  if (input.batchId && object(result.batch) && result.batch.batchId !== input.batchId) throw new Error()
  if (input.exportId && (object(result.job) ? result.job.exportId
    : object(result.receipt) ? result.receipt.targetId : result.exportId) !== input.exportId) throw new Error()
  if (input.part && !input.ticket && !input.uploadId && input.part !== result.part) throw new Error()
  if (input.ticket && (input.part || input.read)) {
    const page = object(input.read) ? input.read.page : undefined
    const part = object(input.read) ? input.read.part : input.part
    if (!object(result.chunk) || result.chunk.part !== part || result.chunk.page !== page ||
      result.chunk.deliveryId !== input.deliveryId) throw new Error()
  }
  if (input.uploadId && object(result.upload) && (result.upload.uploadId !== input.uploadId ||
    (input.part && Number(result.upload.nextPart) <= Number(input.part)))) throw new Error()
  if (input.typeId && object(result.type) && result.type.typeId !== input.typeId) throw new Error()
  if (input.modelId && object(result.model) && result.model.modelId !== input.modelId) throw new Error()
  if (input.deviceId && result.deviceId && result.deviceId !== input.deviceId) throw new Error()
  if (object(result.detail) && (!object(result.detail.device) || result.detail.device.deviceId !== input.deviceId)) throw new Error()
  if (object(result.group) && result.group.groupId !== input.groupId) throw new Error()
  if (object(result.preview) && input.joining !== undefined &&
    (result.preview.joining !== input.joining || !object(result.preview.group) || result.preview.group.groupId !== input.groupId)) throw new Error()
  if (object(result.receipt) && object(result.device) && result.receipt.targetId !== result.device.deviceId) throw new Error()
  if (result.batch && result.receipt) throw new Error()
}
const passiveMethods = new Set(['startMaterialPreview', 'readMaterialPreview', 'startMaterialDownload', 'readMaterialPart', 'putMaterialPart', 'prepareMaterialUpload', 'getMaterialUpload'])
const policy = (read: boolean, kib = 16, method = ''): RequestPolicy => ({
  read, maxBytes: kib * 1024, details: reasons, verify, passive: passiveMethods.has(method),
})
const read = policy(true), write = policy(false), selection = policy(true, 256)
const m = DeviceService.method
export const deviceRoutes = {
  listDevices: route(m.listDevices, selection),
  getDevice: route(m.getDevice, read),
  listDeviceHistory: route(m.listDeviceHistory, read),
  previewRegistration: route(m.previewRegistration, read),
  registerDevice: route(m.registerDevice, write),
  previewDeviceUpdate: route(m.previewDeviceUpdate, read),
  updateDevice: route(m.updateDevice, write),
  previewEnable: route(m.previewEnable, selection),
  enableDevices: route(m.enableDevices, write),
  previewDisable: route(m.previewDisable, selection),
  disableDevices: route(m.disableDevices, write),
  previewRetire: route(m.previewRetire, selection),
  retireDevices: route(m.retireDevices, write),
  previewDelete: route(m.previewDelete, selection),
  deleteDevices: route(m.deleteDevices, write),
  listDeviceGroups: route(m.listDeviceGroups, read),
  getDeviceGroup: route(m.getDeviceGroup, read),
  createDeviceGroup: route(m.createDeviceGroup, write),
  updateDeviceGroup: route(m.updateDeviceGroup, write),
  previewGroupDeletion: route(m.previewGroupDeletion, read),
  deleteDeviceGroup: route(m.deleteDeviceGroup, write),
  listMembershipOptions: route(m.listMembershipOptions, read),
  previewMembership: route(m.previewMembership, selection),
  changeMembership: route(m.changeMembership, write),
  listVisibleDeviceGroups: route(m.listVisibleDeviceGroups, read),
  getImportTemplate: route(m.getImportTemplate, read),
  previewImport: route(m.previewImport, policy(true, 3072)),
  listImportRows: route(m.listImportRows, read),
  importDevices: route(m.importDevices, policy(false, 256)),
  getImportResult: route(m.getImportResult, read),
  getImportFailures: route(m.getImportFailures, read),
  previewExport: route(m.previewExport, selection),
  startExport: route(m.startExport, policy(false, 256)),
  getExportStatus: route(m.getExportStatus, read),
  downloadExportPart: route(m.downloadExportPart, read),
  cancelExport: route(m.cancelExport, write),
  getMembershipResult: route(m.getMembershipResult, read),
  getDeviceOperation: route(m.getDeviceOperation, read),
  getGroupOperation: route(m.getGroupOperation, read),
  getGroupCreation: route(m.getGroupCreation, read),
  listDeviceTypes: route(m.listDeviceTypes, policy(true, 16, 'listDeviceTypes')),
  getDeviceType: route(m.getDeviceType, policy(true, 16, 'getDeviceType')),
  listTypeEvents: route(m.listTypeEvents, policy(true, 16, 'listTypeEvents')),
  createDeviceType: route(m.createDeviceType, policy(false, 16, 'createDeviceType')),
  previewTypeUpdate: route(m.previewTypeUpdate, policy(true, 16, 'previewTypeUpdate')),
  updateDeviceType: route(m.updateDeviceType, policy(false, 16, 'updateDeviceType')),
  previewTypeMove: route(m.previewTypeMove, policy(true, 16, 'previewTypeMove')),
  moveDeviceType: route(m.moveDeviceType, policy(false, 16, 'moveDeviceType')),
  previewTypeEnable: route(m.previewTypeEnable, policy(true, 16, 'previewTypeEnable')),
  enableDeviceType: route(m.enableDeviceType, policy(false, 16, 'enableDeviceType')),
  previewTypeDisable: route(m.previewTypeDisable, policy(true, 16, 'previewTypeDisable')),
  disableDeviceType: route(m.disableDeviceType, policy(false, 16, 'disableDeviceType')),
  previewTypeDeletion: route(m.previewTypeDeletion, policy(true, 16, 'previewTypeDeletion')),
  deleteDeviceType: route(m.deleteDeviceType, policy(false, 16, 'deleteDeviceType')),
  beginTypeSplit: route(m.beginTypeSplit, policy(false, 256, 'beginTypeSplit')),
  putTypeSplitPart: route(m.putTypeSplitPart, policy(false, 256, 'putTypeSplitPart')),
  previewTypeSplit: route(m.previewTypeSplit, policy(true, 16, 'previewTypeSplit')),
  splitDeviceType: route(m.splitDeviceType, policy(false, 16, 'splitDeviceType')),
  getTypeOperation: route(m.getTypeOperation, policy(true, 16, 'getTypeOperation')),
  listDeviceModels: route(m.listDeviceModels, policy(true, 16, 'listDeviceModels')),
  getDeviceModel: route(m.getDeviceModel, policy(true, 16, 'getDeviceModel')),
  previewModelCreation: route(m.previewModelCreation, policy(true, 256, 'previewModelCreation')),
  createDeviceModel: route(m.createDeviceModel, policy(false, 16, 'createDeviceModel')),
  previewModelUpdate: route(m.previewModelUpdate, policy(true, 256, 'previewModelUpdate')),
  updateDeviceModel: route(m.updateDeviceModel, policy(false, 16, 'updateDeviceModel')),
  previewModelCorrection: route(m.previewModelCorrection, policy(true, 16, 'previewModelCorrection')),
  correctModelIdentity: route(m.correctModelIdentity, policy(false, 16, 'correctModelIdentity')),
  previewModelEnable: route(m.previewModelEnable, policy(true, 256, 'previewModelEnable')),
  enableDeviceModels: route(m.enableDeviceModels, policy(false, 16, 'enableDeviceModels')),
  previewModelDisable: route(m.previewModelDisable, policy(true, 256, 'previewModelDisable')),
  disableDeviceModels: route(m.disableDeviceModels, policy(false, 16, 'disableDeviceModels')),
  previewModelDeletion: route(m.previewModelDeletion, policy(true, 16, 'previewModelDeletion')),
  deleteDeviceModel: route(m.deleteDeviceModel, policy(false, 16, 'deleteDeviceModel')),
  previewModelClassification: route(m.previewModelClassification, policy(true, 256, 'previewModelClassification')),
  classifyDeviceModels: route(m.classifyDeviceModels, policy(false, 16, 'classifyDeviceModels')),
  listModelEvents: route(m.listModelEvents, policy(true, 16, 'listModelEvents')),
  getModelOperation: route(m.getModelOperation, policy(true, 16, 'getModelOperation')),
  getLinkedModel: route(m.getLinkedModel, policy(true, 16, 'getLinkedModel')),
  listVisibleCatalogFilters: route(m.listVisibleCatalogFilters, policy(true, 16, 'listVisibleCatalogFilters')),
  listRegistrationOptions: route(m.listRegistrationOptions, policy(true, 16, 'listRegistrationOptions')),
  listDirectTypeOptions: route(m.listDirectTypeOptions, policy(true, 16, 'listDirectTypeOptions')),
  listModelBindingOptions: route(m.listModelBindingOptions, policy(true, 16, 'listModelBindingOptions')),
  listModelReplacementOptions: route(m.listModelReplacementOptions, policy(true, 16, 'listModelReplacementOptions')),
  listBatchBindingOptions: route(m.listBatchBindingOptions, policy(true, 256, 'listBatchBindingOptions')),
  previewModelBinding: route(m.previewModelBinding, policy(true, 16, 'previewModelBinding')),
  bindDeviceModel: route(m.bindDeviceModel, policy(false, 16, 'bindDeviceModel')),
  previewModelReplacement: route(m.previewModelReplacement, policy(true, 16, 'previewModelReplacement')),
  replaceDeviceModel: route(m.replaceDeviceModel, policy(false, 16, 'replaceDeviceModel')),
  previewModelDetachment: route(m.previewModelDetachment, policy(true, 16, 'previewModelDetachment')),
  unbindDeviceModel: route(m.unbindDeviceModel, policy(false, 16, 'unbindDeviceModel')),
  previewBatchModelBinding: route(m.previewBatchModelBinding, policy(true, 256, 'previewBatchModelBinding')),
  batchBindDeviceModel: route(m.batchBindDeviceModel, policy(false, 256, 'batchBindDeviceModel')),
  getBindingResult: route(m.getBindingResult, policy(true, 16, 'getBindingResult')),
  listPreviewMaterials: route(m.listPreviewMaterials, policy(true, 16, 'listPreviewMaterials')),
  listDownloadMaterials: route(m.listDownloadMaterials, policy(true, 16, 'listDownloadMaterials')),
  listVersionedMaterials: route(m.listVersionedMaterials, policy(true, 16, 'listVersionedMaterials')),
  listMaterialVersions: route(m.listMaterialVersions, policy(true, 16, 'listMaterialVersions')),
  startMaterialPreview: route(m.startMaterialPreview, policy(false, 16, 'startMaterialPreview')),
  readMaterialPreview: route(m.readMaterialPreview, policy(false, 16, 'readMaterialPreview')),
  startMaterialDownload: route(m.startMaterialDownload, policy(false, 16, 'startMaterialDownload')),
  readMaterialPart: route(m.readMaterialPart, policy(false, 16, 'readMaterialPart')),
  listManagedMaterials: route(m.listManagedMaterials, policy(true, 16, 'listManagedMaterials')),
  beginMaterialUpload: route(m.beginMaterialUpload, policy(false, 16, 'beginMaterialUpload')),
  putMaterialPart: route(m.putMaterialPart, policy(false, 256, 'putMaterialPart')),
  prepareMaterialUpload: route(m.prepareMaterialUpload, policy(false, 16, 'prepareMaterialUpload')),
  getMaterialUpload: route(m.getMaterialUpload, policy(true, 16, 'getMaterialUpload')),
  cancelMaterialUpload: route(m.cancelMaterialUpload, policy(false, 16, 'cancelMaterialUpload')),
  previewMaterialChange: route(m.previewMaterialChange, policy(true, 256, 'previewMaterialChange')),
  saveModelMaterial: route(m.saveModelMaterial, policy(false, 16, 'saveModelMaterial')),
  setModelCover: route(m.setModelCover, policy(false, 16, 'setModelCover')),
  listDeletableMaterials: route(m.listDeletableMaterials, policy(true, 16, 'listDeletableMaterials')),
  previewMaterialDeletion: route(m.previewMaterialDeletion, policy(true, 16, 'previewMaterialDeletion')),
  deleteModelMaterial: route(m.deleteModelMaterial, policy(false, 16, 'deleteModelMaterial')),
  getMaterialOperation: route(m.getMaterialOperation, policy(true, 16, 'getMaterialOperation')),
  listMetricStandards: route(m.listMetricStandards, read),
  getMetricStandard: route(m.getMetricStandard, read),
  listStandardEvents: route(m.listStandardEvents, read),
  listStandardReferences: route(m.listStandardReferences, read),
  previewStandardChange: route(m.previewStandardChange, read),
  saveMetricStandard: route(m.saveMetricStandard, write),
  previewStandardDeletion: route(m.previewStandardDeletion, read),
  deleteMetricStandard: route(m.deleteMetricStandard, write),
  getStandardOperation: route(m.getStandardOperation, read),
  getModelCapability: route(m.getModelCapability, read),
  listCapabilityStandards: route(m.listCapabilityStandards, read),
  previewCapabilityChange: route(m.previewCapabilityChange, selection),
  saveModelCapability: route(m.saveModelCapability, write),
  getCapabilityOperation: route(m.getCapabilityOperation, read),
  getAcquisitionSummary: route(m.getAcquisitionSummary, read),
  listAcquisitionChannels: route(m.listAcquisitionChannels, read),
  listDeviceMetrics: route(m.listDeviceMetrics, read),
  getAcquisitionCapability: route(m.getAcquisitionCapability, read),
  listMetricChoices: route(m.listMetricChoices, read),
  previewChannelChange: route(m.previewChannelChange, selection),
  saveChannelChange: route(m.saveChannelChange, write),
  previewMetricChange: route(m.previewMetricChange, selection),
  saveMetricChange: route(m.saveMetricChange, write),
  previewChannelGeneration: route(m.previewChannelGeneration, selection),
  generateChannels: route(m.generateChannels, write),
  listDeviceConnections: route(m.listDeviceConnections, read),
  listConnectionChoices: route(m.listConnectionChoices, read),
  previewConnectionChange: route(m.previewConnectionChange, selection),
  saveConnectionChange: route(m.saveConnectionChange, write),
  listAcquisitionHistory: route(m.listAcquisitionHistory, read),
  checkAcquisition: route(m.checkAcquisition, read),
  resolveCurrentMetric: route(m.resolveCurrentMetric, read),
  resolveHistoricalMetric: route(m.resolveHistoricalMetric, read),
  getAcquisitionOperation: route(m.getAcquisitionOperation, read),
} satisfies Record<keyof typeof m, ReturnType<typeof route>>
