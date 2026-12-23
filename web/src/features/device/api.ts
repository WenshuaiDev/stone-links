import type { JsonValue } from '@bufbuild/protobuf'
import { DeviceService } from '@/gen/device/v1/device_pb'
import { idPattern, route, type RequestPolicy } from '@/lib/client'

export const reasons: Record<string, string> = {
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
const verify: RequestPolicy['verify'] = (input, result) => {
  checkIds(result)
  if (object(result.batch)) verifyBatch(result.batch, false)
  if (object(result.preview) && result.preview.counts) verifyBatch(result.preview, true)
  if (object(result.job) && (!['QUEUED', 'GENERATING', 'CANCELLED', 'FAILED', 'EXPIRED', 'READY'].includes(String(result.job.status)) ||
    Number(result.job.rowCount) < 1 || Number(result.job.rowCount) > 10000 || Number(result.job.progress) < 0 || Number(result.job.progress) > 100)) throw new Error()
  const proof = result.receipt ?? result.batch ?? result.job
  if (input.operationId && (!object(proof) || proof.operationId !== input.operationId)) throw new Error()
  if (input.batchId && object(result.batch) && result.batch.batchId !== input.batchId) throw new Error()
  if (input.exportId && (object(result.job) ? result.job.exportId
    : object(result.receipt) ? result.receipt.targetId : result.exportId) !== input.exportId) throw new Error()
  if (input.part && input.part !== result.part) throw new Error()
  if (object(result.detail) && (!object(result.detail.device) || result.detail.device.deviceId !== input.deviceId)) throw new Error()
  if (object(result.group) && result.group.groupId !== input.groupId) throw new Error()
  if (object(result.preview) && input.joining !== undefined &&
    (result.preview.joining !== input.joining || !object(result.preview.group) || result.preview.group.groupId !== input.groupId)) throw new Error()
  if (object(result.receipt) && object(result.device) && result.receipt.targetId !== result.device.deviceId) throw new Error()
  if (result.batch && result.receipt) throw new Error()
}
const policy = (read: boolean, kib = 16): RequestPolicy => ({ read, maxBytes: kib * 1024, details: reasons, verify })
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
} satisfies Record<keyof typeof m, ReturnType<typeof route>>
