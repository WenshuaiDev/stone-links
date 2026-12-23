import { api } from '@/app/session'
import { deviceRoutes as routes } from '@/features/device/api'
import type { MaterialDelivery, MaterialRow, MaterialUpload } from '@/gen/device/v1/material_pb'
import type { ModelTarget } from '@/gen/device/v1/shared_pb'

export type Model = Pick<ModelTarget, 'modelId' | 'expectedVersion' | 'catalogStamp'>
export type Source = { source: 'L1' | 'L2'; modelId: string; sourceDeviceId?: string }
export const materialTarget = (row: MaterialRow) => ({
  assetId: row.assetId, expectedVersion: row.version, revisionId: row.revisionId,
})
export const materialCodes = {
  preview: 'device.material.preview', download: 'device.material.download', history: 'device.material.history',
  manage: 'device.material.manage', remove: 'device.material.delete',
}
export const bytes = (size: bigint) => size >= 1048576n
  ? (Number(size) / 1048576).toFixed(2) + ' MiB'
  : size >= 1024n ? (Number(size) / 1024).toFixed(1) + ' KiB' : String(size) + ' 字节'

const partLimit = 128 * 1024
const types: Record<string, string> = {
  png: 'image/png', jpg: 'image/jpeg', jpeg: 'image/jpeg', webp: 'image/webp', pdf: 'application/pdf',
  docx: 'application/vnd.openxmlformats-officedocument.wordprocessingml.document',
  xlsx: 'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet',
}
function media(fileName: string) {
  const ext = fileName.split('.').pop()?.toLowerCase() ?? ''
  return Object.hasOwn(types, ext) ? types[ext] : undefined
}
export function checkFile(file: File, image: boolean) {
  const type = media(file.name)
  if (!type || image && !type.startsWith('image/')) return image ? '请选择 JPEG、PNG 或 WebP 图片。' : '不支持此文件格式。'
  if (!file.size) return '不能上传空文件。'
  const max = type.startsWith('image/') ? 8 : 20
  if (file.size > max * 1048576) return '文件不能超过 ' + max + ' MiB。'
  if ([...file.name].length > 255 || file.name !== file.name.trim() || file.name.startsWith('.') ||
      /[/\\:\p{Cc}\p{Cs}\p{Zl}\p{Zp}]/u.test(file.name)) return '请使用不含路径的文件名，最多 255 字。'
}
async function sha256(buffer: Uint8Array<ArrayBuffer>) {
  const hash = new Uint8Array(await crypto.subtle.digest('SHA-256', buffer))
  return Array.from(hash, n => n.toString(16).padStart(2, '0')).join('')
}
function encode(data: Uint8Array) {
  const blocks = []
  for (let i = 0; i < data.length; i += 8192) blocks.push(String.fromCharCode(...data.subarray(i, i + 8192)))
  return btoa(blocks.join(''))
}

export async function upload(
  model: Model, replacement: MaterialRow | undefined, file: File, taskId: string, signal: AbortSignal,
  status: (task: MaterialUpload) => void, progress: (n: number) => void,
) {
  const data = new Uint8Array(await file.arrayBuffer())
  try {
    const hash = await sha256(data)
    signal.throwIfAborted()
    const { upload: task } = taskId
      ? await api(routes.getMaterialUpload, { uploadId: taskId }, signal, true)
      : await api(routes.beginMaterialUpload, {
        operationId: crypto.randomUUID(), model, replacement: replacement && materialTarget(replacement),
        fileName: file.name, mediaType: media(file.name), size: BigInt(file.size), sha256: hash,
      }, signal)
    if (!task || task.modelId !== model.modelId || task.replacement?.revisionId !== replacement?.revisionId
      || task.size !== BigInt(data.length) || task.fileName !== file.name || task.sha256 !== hash || task.state !== 'RECEIVING') {
      throw new Error('FILE_CHANGED')
    }
    const { uploadId } = task
    status(task)
    let part = task.nextPart
    let offset = Number(task.receivedBytes)
    while (offset < data.length) {
      const block = data.subarray(offset, offset + partLimit)
      signal.throwIfAborted()
      const result = await api(routes.putMaterialPart, { uploadId, part, operationId: crypto.randomUUID(),
        contentBase64: encode(block), sha256: await sha256(block) }, signal, true)
      if (result.nextPart !== part + 1 || result.receipt?.targetId !== uploadId) throw new Error()
      part = result.nextPart
      offset += block.length
      progress(offset)
    }
    signal.throwIfAborted()
    const checking = await api(routes.prepareMaterialUpload, { uploadId, parts: part - 1, operationId: crypto.randomUUID(), sha256: hash }, signal, true)
    if (!checking.upload || checking.upload.uploadId !== uploadId) throw new Error()
    status(checking.upload)
  } finally {
    data.fill(0)
  }
}

export const deliveryRequest = ({ ticket, deliveryId }: MaterialDelivery) => ({ ticket, deliveryId, operationId: crypto.randomUUID() })

// A preview receives only a rendered JPEG. Never reuse its ticket or endpoint
// for original content. Verify the entire object before making a Blob URL.
export async function receive(
  delivery: MaterialDelivery, row: MaterialRow, page: number | undefined,
  signal: AbortSignal, progress: (part: number, total: number) => void,
) {
  const blocks: Uint8Array<ArrayBuffer>[] = []
  let length = 0
  let parts = delivery.parts
  let hash = delivery.sha256
  try {
    for (let part = 1; ; part++) {
      signal.throwIfAborted()
      const input = deliveryRequest(delivery)
      const { chunk } = page
        ? await api(routes.readMaterialPreview, { ...input, action: { case: 'read', value: { page, part } } }, signal, true)
        : await api(routes.readMaterialPart, { ...input, action: { case: 'part', value: part } }, signal, true)
      if (!chunk || chunk.deliveryId !== delivery.deliveryId || chunk.revisionId !== row.revisionId
        || chunk.part !== part || chunk.page !== page || chunk.parts < part
        || chunk.mediaType !== (page ? 'image/jpeg' : row.mediaType)) throw new Error()
      if (page && part === 1) {
        if (!chunk.width || !chunk.height || chunk.width > 2048 || chunk.height > 2048) throw new Error()
        parts = chunk.parts
        hash = chunk.objectSha256
      }
      if (chunk.parts !== parts || chunk.objectSha256 !== hash) throw new Error()
      const block = Uint8Array.from(atob(chunk.contentBase64), c => c.charCodeAt(0))
      blocks.push(block)
      length += block.length
      if (!block.length || block.length > partLimit || length > (page ? 64 : 20) * 1048576
        || await sha256(block) !== chunk.sha256) throw new Error()
      progress(part, parts)
      if (part === parts) break
    }
    if (!page && (BigInt(length) !== delivery.size || delivery.size !== row.size || !delivery.fileName
      || /[/\\:\p{Cc}]/u.test(delivery.fileName) || media(delivery.fileName) !== row.mediaType)) throw new Error()
    const blob = new Blob(blocks, { type: page ? 'image/jpeg' : row.mediaType })
    const combined = new Uint8Array(await blob.arrayBuffer())
    try {
      if (await sha256(combined) !== hash) throw new Error()
    } finally { combined.fill(0) }
    signal.throwIfAborted()
    return blob
  } finally {
    for (const block of blocks) block.fill(0)
  }
}
