import { useState } from 'react'
import { api } from '@/app/session'
import { Button } from '@/components/ui'
import { FormActions } from '@/components/layout'
import { deviceRoutes as routes } from '@/features/device/api'
import { refreshRecords, useTask } from '@/features/device/shared'
import { IdentityField, ModelField, ModelStatus, type CatalogPreview, type DeviceType, type DeviceModel } from '@/gen/device/v1/catalog_pb'
import type { Receipt } from '@/gen/device/v1/shared_pb'
import { CatalogSheet, Done, modelRef, path, Review, statuses, typeRef, TypeSelect } from './Shared'

export const forms = { create: '新建型号', update: '编辑型号', correct: '身份纠错', delete: '删除型号' }
export type EditAction = keyof typeof forms

const lines = (s: string) => s.trim() ? s.trim().split(/\r?\n/) : []
export function ModelEditor({ row, action, close, saved }: {
  row?: DeviceModel; action: EditAction; close(): void; saved(id?: string): void
}) {
  const task = useTask()
  const creating = action === 'create'
  const editing = action === 'update'
  const correcting = action === 'correct'
  const deleting = action === 'delete'
  const identityRequired = correcting && row?.status !== ModelStatus.PENDING
  const [type, select] = useState<DeviceType>()
  const [code, setCode] = useState(row?.code ?? '')
  const [name, setName] = useState(row?.name ?? '')
  const [manufacturer, maker] = useState(row?.manufacturer ?? '')
  const [vendorModel, vendor] = useState(row?.vendorModel ?? '')
  const [hardwareVersion, version] = useState(row?.hardwareVersion ?? '')
  const [description, describe] = useState(row?.descriptionLines.join('\n') ?? '')
  const [specification, specify] = useState(row?.specificationLines.join('\n') ?? '')
  const [reason, explain] = useState('')
  const [preview, show] = useState<CatalogPreview>()
  const [receipt, finish] = useState<Receipt>()
  const [assigned, identify] = useState('')
  const [dirty, mark] = useState(false)
  const [issue, warn] = useState('')
  const blocked = task.pending || !!task.unknown
  const check = () => {
    warn('')
    const modelFields: ModelField[] = []
    const identityFields: IdentityField[] = []
    const text = { name: name.trim(), code: code.trim().toUpperCase() }
    const identity = { manufacturer: manufacturer.trim(), vendorModel: vendorModel.trim(), hardwareVersion: hardwareVersion.trim() }
    if (creating && !type) { warn('请选择可用的末级类型。'); return }
    if (editing) {
      if (text.code !== row!.code) modelFields.push(ModelField.CODE)
      if (text.name !== row!.name) modelFields.push(ModelField.NAME)
      if (description.trim() !== row!.descriptionLines.join('\n')) modelFields.push(ModelField.DESCRIPTION)
      if (specification.trim() !== row!.specificationLines.join('\n')) modelFields.push(ModelField.SPECIFICATION)
      if (!modelFields.length) { warn('请先修改一项型号资料。'); return }
    }
    if (correcting) {
      if (identity.manufacturer !== row!.manufacturer) identityFields.push(IdentityField.MANUFACTURER)
      if (identity.vendorModel !== row!.vendorModel) identityFields.push(IdentityField.VENDOR_MODEL)
      if (identity.hardwareVersion !== row!.hardwareVersion) identityFields.push(IdentityField.HARDWARE_VERSION)
      if (!identityFields.length) { warn('请先更正一项身份资料。'); return }
    }
    void task.run(async signal => {
      const response = creating ? await api(routes.previewModelCreation, { input: {
        type: typeRef(type!), name: text.name, code: text.code || undefined,
        manufacturer: identity.manufacturer || undefined, vendorModel: identity.vendorModel || undefined, hardwareVersion: identity.hardwareVersion || undefined,
        descriptionLines: lines(description), specificationLines: lines(specification),
      } }, signal)
        : editing ? await api(routes.previewModelUpdate, {
          target: modelRef(row!), changedFields: modelFields, name: modelFields.includes(ModelField.NAME) ? text.name : undefined,
          code: modelFields.includes(ModelField.CODE) ? text.code : undefined,
          descriptionLines: modelFields.includes(ModelField.DESCRIPTION) ? lines(description) : [],
          specificationLines: modelFields.includes(ModelField.SPECIFICATION) ? lines(specification) : [],
        }, signal)
          : correcting ? await api(routes.previewModelCorrection, {
            target: modelRef(row!), changedFields: identityFields, reason,
            manufacturer: identityFields.includes(IdentityField.MANUFACTURER) ? identity.manufacturer : undefined,
            vendorModel: identityFields.includes(IdentityField.VENDOR_MODEL) ? identity.vendorModel : undefined,
            hardwareVersion: identityFields.includes(IdentityField.HARDWARE_VERSION) ? identity.hardwareVersion : undefined,
          }, signal)
            : await api(routes.previewModelDeletion, { target: modelRef(row!), reason }, signal)
      show(response.preview)
    })
  }
  const submit = () => {
    const operationId = crypto.randomUUID()
    const input = { operationId, previewToken: preview!.previewToken }
    const confirmModelDuplicate = preview!.duplicateModel
    void task.run(async signal => {
      if (deleting) {
        finish((await api(routes.deleteDeviceModel, input, signal)).receipt)
      } else {
        const data = creating ? await api(routes.createDeviceModel, { ...input, confirmModelDuplicate }, signal)
          : correcting ? await api(routes.correctModelIdentity, { ...input, confirmModelDuplicate, confirmDeviceDuplicate: preview!.duplicateDevice }, signal)
            : await api(routes.updateDeviceModel, input, signal)
        identify(data.model?.code ?? '')
        finish(data.receipt)
      }
      refreshRecords()
    }, { type: 'model', id: operationId })
  }
  const done = () => saved(deleting ? undefined : receipt?.targetId)
  return <CatalogSheet title={forms[action]} close={receipt ? done : close} busy={task.pending} dirty={dirty && !receipt}>
    {row && <p>{row.code} · {row.name} · {statuses[row.status]}<br />{path(row.effectiveType!.pathNames)}</p>}
    {task.feedback}
    {receipt ? <Done receipt={receipt} close={done}>{assigned && <p>型号编码　{assigned}</p>}</Done> : preview ? <>
      {creating && !preview.modelInput?.code && <p className="note">确认提交后自动分配型号编码。</p>}
      {reason && <p>事由　{reason}</p>}
      <Review value={preview} submit={submit} back={() => show(undefined)} blocked={blocked} destructive={deleting} existing={saved} />
    </> : <form className="space-y-4" onChange={() => mark(true)} onSubmit={e => { e.preventDefault(); check() }}>
      {creating && <>
        <p className="hint">新建后为待启用状态，启用前可补充厂商及厂商型号。</p>
        <TypeSelect value={type} change={select} />
      </>}
      {(creating || editing) && <>
        <label>型号名称<input required data-limit={100} value={name} onChange={e => setName(e.target.value)} /></label>
        <label>型号编码<input required={editing} data-limit={64} readOnly={row?.codeLocked} placeholder="留空自动分配"
          value={code} onChange={e => setCode(e.target.value)} data-code="true" /></label>
        <p className="hint">{row?.codeLocked ? '已首次使用，编码永久锁定。' : '以字母或数字开头，可含点、下划线、短横线。字母自动转为大写。'}</p>
      </>}
      {correcting && <p className="note">身份更正将影响所有现有关联设备，退役快照保持原值。实际更换硬件款式请新建型号。</p>}
      {(creating || correcting) && <>
        <label>厂商<input data-limit={128} required={identityRequired} value={manufacturer} onChange={e => maker(e.target.value)} /></label>
        <div className="catalog-pair">
          <label>厂商型号<input data-limit={100} required={identityRequired} value={vendorModel} onChange={e => vendor(e.target.value)} /></label>
          <label>硬件版本<input data-limit={64} value={hardwareVersion} onChange={e => version(e.target.value)} /></label>
        </div>
      </>}
      {(creating || editing) && <>
        <label>型号说明<textarea data-limit={2000} value={description} onChange={e => describe(e.target.value)} /></label>
        <label>技术规格<textarea data-limit={4000} value={specification} onChange={e => specify(e.target.value)} /></label>
      </>}
      {deleting && <p className="note">删除将释放编码。曾被使用或仍有关联资料的型号无法删除。</p>}
      {(correcting || deleting) && <label>事由<input required data-limit={256} value={reason} onChange={e => explain(e.target.value)} /></label>}
      {issue && <p role="alert">{issue}</p>}
      <FormActions><Button type="submit" disabled={blocked}>预览变更</Button></FormActions>
    </form>}
  </CatalogSheet>
}
