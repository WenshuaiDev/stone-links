import { AlertCircle, CheckCircle2, LoaderCircle, X } from 'lucide-react'
import type { ReactNode } from 'react'
import { ApiFailure } from '@/lib/client'
import { issueText } from '@/lib/issues'
import { Button } from './ui/button'

export function Problem({ error, children, onRetry }: { error: unknown; children?: ReactNode; onRetry?: () => void }) {
  if (!error || (error instanceof DOMException && error.name === 'AbortError')) return null
  return <div role="alert" className="flex items-start gap-3 rounded-xl border border-[#f4d3d9] bg-[#fff6f7] p-3.5 text-sm leading-6 text-[#a42e45]">
    <AlertCircle className="mt-0.5 size-5 shrink-0" />
    <div className="min-w-0 flex-1 break-words">
      <p className="font-medium">{issueText(error)}</p>
      {children}
      {error instanceof ApiFailure && <div className="mt-1 text-xs leading-5 select-text">
        {error.operationId && <p>操作编号 <code>{error.operationId}</code></p>}
        {error.clientRequestId && <p>客户端请求编号 <code>{error.clientRequestId}</code></p>}
        {error.requestId && <p>请求编号 <code>{error.requestId}</code></p>}
      </div>}
      {onRetry && <Button className="mt-2" size="sm" variant="outline" onClick={onRetry}>重新查询</Button>}
    </div>
  </div>
}

export function Notice({ text, onClose }: { text: string; onClose?: () => void }) {
  return <div role="status" className="flex items-center gap-3 rounded-xl border border-[#cde8cb] bg-[#f4fcf2] px-4 py-2.5 text-sm text-[#27743c]">
    <CheckCircle2 className="size-5 shrink-0" /><span className="min-w-0 flex-1 break-words">{text}</span>
    {onClose && <button type="button" aria-label="关闭提示" className="grid size-11 shrink-0 cursor-pointer place-items-center rounded-lg hover:bg-black/5" onClick={onClose}><X className="size-4" /></button>}
  </div>
}

export function Pending({ children }: { children: ReactNode }) {
  return <div role="status" className="flex min-h-32 items-center justify-center gap-2 text-sm text-muted-foreground">
    <LoaderCircle className="size-5 animate-spin text-primary" />{children}
  </div>
}

