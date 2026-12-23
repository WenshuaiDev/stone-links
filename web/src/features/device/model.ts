import { createContext, useContext } from 'react'
import type { MessageInitShape } from '@bufbuild/protobuf'
import { DeviceStatus as S, type DeviceInput, type DeviceLabel, type GroupRow, type DeviceFilterSchema } from '@/gen/device/v1/device_pb'

export const stateNames: Record<S, string> = { [S.PENDING]: '待启用', [S.ENABLED]: '已启用', [S.DISABLED]: '已停用', [S.RETIRED]: '已退役', [S.UNSPECIFIED]: '未知状态' }
export const states = [S.PENDING, S.ENABLED, S.DISABLED, S.RETIRED] as const
export const actions = {
  enable: '启用', disable: '停用', retire: '退役', delete: '删除', join: '加入分组', leave: '移出分组', import: '导入',
}
export const grants = {
  read: 'device.item.read', edit: 'device.item.update', create: 'device.item.create',
  enable: 'device.item.enable', disable: 'device.item.disable', retire: 'device.item.retire', delete: 'device.item.delete',
  history: 'device.item.history', import: 'device.item.import', export: 'device.item.export',
  groups: 'device.group.read', addGroup: 'device.group.create', editGroup: 'device.group.update', removeGroup: 'device.group.delete',
  member: 'device.membership.manage',
}
export const stateActions = ['enable', 'disable', 'retire', 'delete'] as const
export type StateAction = typeof stateActions[number]
export type BatchAction = keyof typeof actions
export type Picked = Pick<DeviceLabel, 'deviceId' | 'deviceCode' | 'version' | 'membershipVersion' | 'name'>
export const target = (d: Picked) => ({ deviceId: d.deviceId, expectedVersion: d.version, expectedMembershipVersion: d.membershipVersion })
export type Filter = MessageInitShape<typeof DeviceFilterSchema>

export const operationTypes = {
  item: '设备登记、编辑或状态变更', creation: '创建分组', group: '修改或删除分组', member: '成员调整', import: '导入', export: '导出',
}
export type Check = { type: keyof typeof operationTypes; id: string; batchId?: string }
export type Dialog =
  | { kind: 'view'; id: string }
  | { kind: 'edit'; id?: string }
  | { kind: 'group'; id: string }
  | { kind: 'groupForm'; row?: GroupRow }
  | { kind: 'removeGroup'; row: GroupRow }
  | { kind: 'batch'; action: BatchAction; items: Picked[]; group?: GroupRow }
  | { kind: 'export'; items?: Picked[]; filter?: Filter }
  | { kind: 'check'; check?: Check }

export const Workspace = createContext<{
  open(dialog: Dialog): void
  close(): void
  restore(): void
  record(check: Check): void
  recent: Check[]
} | null>(null)
export const useWorkspace = () => useContext(Workspace)!

export const labels = {
  deviceCode: '设备编码', name: '设备名称', typeName: '设备类型', manufacturer: '设备厂商', model: '设备型号',
  serialNumber: '出厂序列号', remark: '备注',
}
export type Field = keyof typeof labels
export const fields = Object.keys(labels) as Field[]
export const limits: Record<Field, number> = { deviceCode: 64, name: 100, typeName: 64, manufacturer: 128, model: 100, serialNumber: 128, remark: 500 }
export function validate(value: string, max: number, required = false) {
  if (required && !value.trim()) return '请填写此项'
  if (/[\p{Cc}\p{Cs}\p{Zl}\p{Zp}]/u.test(value)) return '请使用单行纯文本，不能包含控制字符'
  if ([...value.trim()].length > max) return '不能超过 ' + max + ' 个字符'
}
export function validateInput(input: Partial<DeviceInput>, editableCode: boolean, registering: boolean) {
  const errors: Partial<Record<Field, string>> = {}
  for (const field of fields) {
    if (!editableCode && field === 'deviceCode') continue
    const text = input[field] ?? ''
    const required = field === 'name' || field === 'typeName' || (!registering && field === 'deviceCode')
    const message = validate(text, limits[field], required)
    if (message) errors[field] = message
    else if (field === 'deviceCode' && text.trim() && !/^[a-zA-Z0-9][a-zA-Z0-9._-]*$/.test(text.trim())) {
      errors[field] = '以英文字母或数字开头，可使用英文字母、数字、点、短横线和下划线'
    }
  }
  return errors
}
