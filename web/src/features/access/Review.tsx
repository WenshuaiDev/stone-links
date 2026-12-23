import { useEffect, useId, useRef, useState, type ReactNode } from 'react'
import { create, toJsonString, type MessageInitShape } from '@bufbuild/protobuf'
import { timestampDate } from '@bufbuild/protobuf/wkt'
import { api, usePrivateSession } from '@/app/session'
import { Button, Panel } from '@/components/ui'
import { FormActions } from '@/components/layout'
import { PreviewChangeRequestSchema, type Preview } from '@/gen/identity/v1/authorization_pb'
import { routes } from '@/lib/client'
import { dateTime } from '@/lib/utils'
import { Issue, useSubmission } from './Shared'

export type Draft = MessageInitShape<typeof PreviewChangeRequestSchema>

export function validReason(value: string) {
  return !!value.trim() && [...value.trim()].length <= 256 && !/[\p{Cc}\p{Cs}\p{Zl}\p{Zp}]/u.test(value)
}
export function Reason({ value, change }: { value: string; change(value: string): void }) {
  const id = useId()
  const invalid = !!value && !validReason(value)
  return <label>变更事由
    <input className="mt-2" autoComplete="off" value={value} onChange={event => change(event.target.value)}
      aria-invalid={invalid} aria-describedby={invalid ? id : undefined} aria-label="变更事由" required placeholder="1–256 个字符，请勿填写敏感信息" />
    {invalid && <span role="alert" id={id} className="text-destructive">请填写有效事由，最多 256 个字符</span>}
  </label>
}

function Impact({ preview }: { preview: Preview }) {
  const none = preview.uncertainActions.length ? '影响待核对' : '无'
  return <div className="my-5 space-y-2 rounded-lg bg-muted/70 p-4 text-sm leading-6 wrap-anywhere">
    <p className="font-semibold">涉及 {String(preview.affectedSubjects)} 个主体，{String(preview.affectedGrants)} 条授权</p>
    <p>影响对象数　{preview.affectedObjects === undefined ? '无法精确估算' : String(preview.affectedObjects)}</p>
    <p>本次记录新增的操作　{preview.added.join('、') || '无'}</p>
    <p>本次记录移除的操作　{preview.removed.join('、') || '无'}</p>
    <p>当前新增的有效操作　{preview.effectiveAdded.join('、') || none}</p>
    <p>当前失去的有效操作　{preview.effectiveRemoved.join('、') || none}</p>
    {!!preview.uncertainActions.length && <p className="note">影响待核对　{preview.uncertainActions.join('、')}。请使用权限检查核对目标。</p>}
    {!!preview.requiresRebind.length && <p>待补配　{preview.requiresRebind.join('、')}</p>}
    {!!preview.warnings.length && <section className="space-y-2 break-all" aria-label="实际影响与其他来源">
      <h3>影响说明</h3>
      {preview.warnings.map((warning, i) => <p className="note" key={i}>{warning}</p>)}
    </section>}
    <p className="hint border-t pt-3">同一操作可由多条授权提供。特定对象能否访问还取决于各来源的条件和依赖。</p>
    <p className="hint">权限版本 {String(preview.authorizationVersion)} · 预览于 {dateTime(preview.expiresAt)}（上海时间）失效</p>
  </div>
}

export function Review({ draft, children, before, commit, disabled, label = '预览影响', onPending, onError }: {
  draft: Draft
  children: ReactNode
  before?(): Promise<boolean>
  commit(token: string): Promise<void>
  disabled?: boolean
  label?: string
  onPending?(busy: boolean): void
  onError?(error: unknown): void
}) {
  const { revision } = usePrivateSession()
  const { pending, run, error, unknown } = useSubmission()
  const trigger = useRef<HTMLButtonElement>(null)
  const [checked, check] = useState(false)
  const [review, setReview] = useState<{ input: string; preview: Preview }>()
  const [expired, expire] = useState(false)
  const input = revision + toJsonString(PreviewChangeRequestSchema, create(PreviewChangeRequestSchema, draft), { alwaysEmitImplicit: true })
  const preview = review?.input === input ? review.preview : undefined
  useEffect(() => {
    if (review && review.input !== input) { setReview(undefined); check(false) }
  }, [review, input])
  useEffect(() => {
    if (!preview?.expiresAt) return
    const timer = setTimeout(() => expire(true), Math.max(0, timestampDate(preview.expiresAt).getTime() - Date.now()))
    return () => clearTimeout(timer)
  }, [preview])
  const submit = (write: boolean) => run(async () => {
    onPending?.(true)
    try {
      if (write) {
        if (!preview || !checked || expired || disabled) return
        // A suspended tab may not yet have run its expiry timer.
        if (!preview.expiresAt || timestampDate(preview.expiresAt).getTime() <= Date.now()) {
          expire(true)
          return
        }
        await commit(preview.previewToken)
        setReview(undefined)
      } else {
        if (before && !await before()) return
        const response = await api(routes.previewChange, draft)
        check(false)
        expire(false)
        setReview({ input, preview: response.preview! })
      }
    } catch (e) {
      setReview(undefined)
      onError?.(e)
      throw e
    } finally { onPending?.(false) }
  })
  const close = () => { if (!pending) setReview(undefined) }
  return <>
    <Issue error={error} />
    <Button ref={trigger} disabled={disabled || pending || unknown} onClick={() => submit(false)}>{pending ? '处理中…' : label}</Button>
    {preview && <Panel title="确认变更影响" description="以下为本次操作的影响。取消后不会保存。" busy={pending} onClose={close}
      onRestore={() => trigger.current?.focus()}>
      <div className="space-y-2 text-sm leading-6">{children}</div>
      <Impact preview={preview} />
      {expired ? <p role="alert" className="note">预览已失效，请返回重新预览。</p> :
        <label className="choice"><input type="checkbox" checked={checked} onChange={e => check(e.target.checked)} />已核对变更范围和影响</label>}
      <FormActions>
        <Button variant="outline" disabled={pending} onClick={close}>取消预览</Button>
        <Button disabled={pending || !checked || expired || disabled} onClick={() => submit(true)}>确认提交</Button>
      </FormActions>
    </Panel>}
  </>
}
