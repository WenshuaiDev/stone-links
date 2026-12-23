import { IconAlertCircle, IconCircleCheck } from '@tabler/icons-react'
import type { ReactNode } from 'react'
import { ApiFailure } from '@/lib/client'
import { issueText } from '@/lib/issues'
import { Button } from './ui/button'

export function Problem({ error, children, onRetry }: { error: unknown; children?: ReactNode; onRetry?: () => void }) {
  if (!error || (error instanceof DOMException && error.name === 'AbortError')) return null
  return <div role="alert" className="alert alert-danger d-flex align-items-start gap-2 text-break">
    <IconAlertCircle className="icon flex-shrink-0" />
    <div className="min-w-0 flex-1 break-words">
      <p className="alert-title">{issueText(error)}</p>
      {children}
      {error instanceof ApiFailure && <div className="alert-description mt-1 user-select-text">
        {error.operationId && <p>操作编号 <code>{error.operationId}</code></p>}
        {error.clientRequestId && <p>客户端请求编号 <code>{error.clientRequestId}</code></p>}
        {error.requestId && <p>请求编号 <code>{error.requestId}</code></p>}
      </div>}
      {onRetry && <Button className="mt-2" size="sm" variant="outline" onClick={onRetry}>重新查询</Button>}
    </div>
  </div>
}

export function Notice({ text, onClose }: { text: string; onClose?: () => void }) {
  return <div role="status" className="alert alert-success alert-dismissible d-flex align-items-center gap-2">
    <IconCircleCheck className="icon" /><span className="min-w-0 flex-1 break-words">{text}</span>
    {onClose && <button type="button" aria-label="关闭提示" className="btn-close" onClick={onClose} />}
  </div>
}

export { Pending } from './ui/pending'
