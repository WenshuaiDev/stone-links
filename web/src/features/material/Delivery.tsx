import { useEffect, useRef, useState } from 'react'
import { api } from '@/app/session'
import { FormActions } from '@/components/layout'
import { Button, Panel } from '@/components/ui'
import { Problem } from '@/components/Feedback'
import { deviceRoutes as routes } from '@/features/device/api'
import { time, useExpiry } from '@/features/device/shared'
import type { MaterialDelivery, MaterialRow } from '@/gen/device/v1/material_pb'
import { bytes, deliveryRequest, materialTarget, receive, type Source } from './files'

type Props = { source: Source; row: MaterialRow; preview: boolean; close(): void }
export function Delivery({ source, row, preview, close }: Props) {
  const [ticket, setTicket] = useState<MaterialDelivery>()
  const [url, display] = useState('')
  const [page, move] = useState(1)
  const [zoom, scale] = useState(1)
  const [angle, rotate] = useState(0)
  const [ratio, resize] = useState(1)
  const sideways = angle % 180 !== 0
  const [error, fail] = useState<unknown>()
  const [running, busy] = useState(false)
  const [state, message] = useState('')
  const controller = useRef<AbortController | undefined>(undefined)
  const blob = useRef('')
  const expired = useExpiry(ticket?.expiresAt)
  const title = preview ? '预览资料' : row.external ? '访问外部链接' : '下载原件'
  function clear() {
    if (blob.current) URL.revokeObjectURL(blob.current)
    blob.current = ''
    display('')
  }
  useEffect(() => {
    const discard = () => {
      controller.current?.abort()
      clear()
      setTicket(undefined)
    }
    window.addEventListener('pagehide', discard)
    return () => {
      window.removeEventListener('pagehide', discard)
      controller.current?.abort()
      if (blob.current) URL.revokeObjectURL(blob.current)
    }
  }, [])
  useEffect(() => {
    if (expired) {
      controller.current?.abort()
      clear()
      setTicket(undefined)
      message('交付已到期，请重新申请。')
    }
  }, [expired])
  async function run(work: (signal: AbortSignal) => Promise<void>) {
    if (controller.current) return
    const control = new AbortController()
    controller.current = control
    fail(undefined); busy(true); message('正在核验访问资格…')
    try { await work(control.signal) }
    catch (e) {
      if (!control.signal.aborted) {
        clear(); fail(e); setTicket(undefined); message('内容已清除，请关闭后重新核对。')
      }
    } finally {
      if (controller.current === control) { controller.current = undefined; busy(false) }
    }
  }
  function cancel() {
    controller.current?.abort()
    controller.current = undefined
    clear()
    if (!ticket) { close(); return }
    setTicket(undefined)
    void run(async signal => {
      const request = deliveryRequest(ticket)
      const action = { case: 'cancel', value: true } as const
      const reply = preview
        ? await api(routes.readMaterialPreview, { ...request, action }, signal, true)
        : await api(routes.readMaterialPart, { ...request, action }, signal, true)
      if (!reply.cancelled || reply.chunk || reply.receipt?.targetId !== ticket.deliveryId) throw new Error()
      message('已取消，交付已关闭。')
    })
  }
  function read(number: number) {
    void run(async signal => {
      clear()
      const input = { operationId: crypto.randomUUID(), source, target: materialTarget(row), historical: !row.current }
      const active = ticket ?? (preview
        ? await api(routes.startMaterialPreview, input, signal, true)
        : await api(routes.startMaterialDownload, input, signal, true)).delivery
      if (!active || active.revisionId !== row.revisionId || active.external !== row.external
        || !active.expiresAt || !active.ticket || (preview && (number < 1 || number > active.pages))) throw new Error()
      setTicket(active)
      if (row.external) {
        const result = await api(routes.readMaterialPart, { ...deliveryRequest(active), action: { case: 'openExternal', value: true } }, signal, true)
        const address = new URL(result.externalUrl ?? '')
        if (address.protocol !== 'https:' || address.username || address.password || result.chunk) throw new Error()
        signal.throwIfAborted()
        display(address.href)
        message('仅保留登记时的地址，外站内容可能已改变。')
        return
      }
      const data = await receive(active, row, preview ? number : undefined, signal,
        (part, total) => message('接收第 ' + part + ' / ' + total + ' 片'))
      signal.throwIfAborted()
      const object = URL.createObjectURL(data)
      blob.current = object
      if (preview) {
        display(object); move(number); scale(1); rotate(0)
        message('第 ' + number + ' / ' + active.pages + ' 页')
      } else {
        const link = document.createElement('a')
        link.href = object; link.download = active.fileName!
        document.body.append(link); link.click(); link.remove()
        setTimeout(() => URL.revokeObjectURL(object), 100)
        setTicket(undefined); message('校验通过，已交给浏览器保存。')
      }
    })
  }
  return <Panel title={title} description={row.metadata!.title + ' · 修订 ' + row.revisionNo + (row.current ? '（当前）' : '（历史）')}
    onClose={close}>
    <div className="device-sheet d-flex flex-column gap-3">
      {row.external ? <p className="alert alert-warning">将离开平台前往外部网站。请确认来源可信后取址。</p>
        : <p className="text-secondary">{row.mediaType} · {bytes(row.size)} · {time(row.updatedAt)}（北京）</p>}
      <Problem error={error} />
      {state && <p role="status">{state}</p>}
      {!!url && !expired && (row.external
        ? <a href={url} target="_blank" rel="noopener noreferrer" referrerPolicy="no-referrer" className="link-primary">在新窗口打开外站</a>
        : <div className="material-page bg-muted-lt rounded border overflow-auto" tabIndex={0} aria-label="资料预览，可滚动">
          <div style={{ width: zoom * 100 + '%', aspectRatio: sideways ? 1 / ratio : ratio }}>
            <img src={url} alt={row.metadata!.title + ' 第 ' + page + ' 页'}
              onLoad={e => resize(e.currentTarget.naturalWidth / e.currentTarget.naturalHeight)}
              style={{ transform: 'translate(-50%, -50%) rotate(' + angle + 'deg)', width: (sideways ? ratio * 100 : 100) + '%' }} />
          </div>
        </div>)}
      {ticket && preview && !expired && <div className="btn-list align-items-center">
        <Button variant="outline" disabled={running || page <= 1} onClick={() => read(page - 1)}>上一页</Button>
        <Button variant="outline" disabled={running || page >= ticket.pages} onClick={() => read(page + 1)}>下一页</Button>
        <Button variant="ghost" disabled={!url || zoom >= 3} onClick={() => scale(zoom + .5)}>放大</Button>
        <Button variant="ghost" disabled={!url || zoom <= .5} onClick={() => scale(zoom - .5)}>缩小</Button>
        <Button variant="ghost" disabled={!url} onClick={() => rotate((angle + 90) % 360)}>旋转</Button>
      </div>}
      <FormActions>
        {(running || ticket && !row.external) && <Button variant="outline" onClick={cancel}>取消{preview ? '预览' : '下载'}</Button>}
        {!state && <Button onClick={() => read(1)}>{preview ? '查看预览' : row.external ? '确认取址' : '确认下载'}</Button>}
        <Button variant="ghost" onClick={close}>返回</Button>
      </FormActions>
    </div>
  </Panel>
}
