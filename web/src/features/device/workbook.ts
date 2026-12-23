import type { Workbook } from '@/gen/device/v1/device_pb'
import { api } from '@/app/session'
import { deviceRoutes as routes } from './api'

const mediaType = 'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet'
const maxBytes = 16 * 1024 * 1024
export function fileError(file?: File) {
  if (!file || !/\.xlsx$/i.test(file.name)) return '请选择 .xlsx 文件'
  if (!file.size || file.size > 2 * 1024 * 1024) return '文件不能为空且不能超过 2 MiB'
}
export async function encode(file: File) {
  if (fileError(file)) throw new Error()
  const data = new Uint8Array(await file.arrayBuffer())
  const blocks: string[] = []
  for (let offset = 0; offset < data.length; offset += 8192) {
    blocks.push(String.fromCharCode(...data.subarray(offset, offset + 8192)))
  }
  return { fileName: file.name, contentBase64: btoa(blocks.join('')) }
}
function decode(part: Workbook, limit = maxBytes) {
  if (!part.contentBase64 || part.mediaType !== mediaType || !/^[^/\\\p{Cc}]+\.xlsx$/iu.test(part.fileName)) throw new Error()
  const bytes = atob(part.contentBase64)
  if (bytes.length > limit || btoa(bytes) !== part.contentBase64) throw new Error()
  return Uint8Array.from(bytes, c => c.charCodeAt(0))
}
function save(fileName: string, blocks: BlobPart[]) {
  const blob = new Blob(blocks, { type: mediaType })
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = fileName
  a.hidden = true
  document.body.append(a)
  a.click()
  a.remove()
  setTimeout(() => URL.revokeObjectURL(url), 100)
}
export function saveWorkbook(workbook: Workbook) {
  save(workbook.fileName, [decode(workbook)])
}
export async function download(exportId: string, count: number, signal: AbortSignal, progress: (n: number) => void) {
  if (count < 1 || count > 64) throw new Error()
  let size = 0n
  let total = 0n
  let name = ''
  const blocks: Uint8Array<ArrayBuffer>[] = []
  try {
    for (let part = 1; part <= count; part++) {
      signal.throwIfAborted()
      const out = await api(routes.downloadExportPart, { exportId, part }, signal, true)
      if (!out.workbook || out.parts !== count || out.totalBytes < 1n || out.totalBytes > BigInt(maxBytes)) throw new Error()
      if (part === 1) { total = out.totalBytes; name = out.workbook.fileName }
      if (out.totalBytes !== total || name !== out.workbook.fileName) throw new Error()
      const block = decode(out.workbook, 256 * 1024)
      blocks.push(block)
      size += BigInt(block.length)
      if (size > total) throw new Error()
      progress(part)
    }
    if (size !== total) throw new Error()
    signal.throwIfAborted()
    save(name, blocks)
  } finally {
    for (const block of blocks) block.fill(0)
  }
}
