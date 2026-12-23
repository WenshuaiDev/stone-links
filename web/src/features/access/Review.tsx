import { useEffect, useId, useRef, useState, type ReactNode } from 'react'
import { create, toJsonString, type MessageInitShape } from '@bufbuild/protobuf'
import { timestampDate } from '@bufbuild/protobuf/wkt'
import { api, usePrivateSession } from '@/app/session'
import { Button, Panel } from '@/components/ui'
import { DetailGrid, FormActions } from '@/components/layout'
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
  return <label className="d-block">
    <span className="form-label required">变更事由</span>
    <input className={invalid ? 'form-control is-invalid' : 'form-control'} autoComplete="off" value={value} onChange={event => change(event.target.value)}
      aria-invalid={invalid} aria-describedby={invalid ? id : undefined} aria-label="变更事由" required placeholder="1–256 个字符，请勿填写敏感信息" />
    {invalid && <span role="alert" id={id} className="invalid-feedback">请填写有效事由，最多 256 个字符</span>}
  </label>
}

function Impact({ preview }: { preview: Preview }) {
  const none = preview.uncertainActions.length ? '影响待核对' : '无'
  const changes = [
    ['影响对象数', preview.affectedObjects === undefined ? '无法精确估算' : String(preview.affectedObjects)],
    ['本次记录新增的操作', preview.added.join('、') || '无'],
    ['本次记录移除的操作', preview.removed.join('、') || '无'],
    ['当前新增的有效操作', preview.effectiveAdded.join('、') || none],
    ['当前失去的有效操作', preview.effectiveRemoved.join('、') || none],
  ] as const
  return <div className="card card-body my-3 text-break">
    <h3 className="card-title">涉及 {String(preview.affectedSubjects)} 个主体，{String(preview.affectedGrants)} 条授权</h3>
    <DetailGrid className="gap-3 mb-3">
      {changes.map(([label, value]) => <div key={label} className="datagrid-item">
        <dt className="datagrid-title">{label}</dt>
        <dd className="datagrid-content">{value}</dd>
      </div>)}
    </DetailGrid>
    {!!preview.uncertainActions.length && <p className="alert alert-warning">影响待核对　{preview.uncertainActions.join('、')}。请使用权限检查核对目标。</p>}
    {!!preview.requiresRebind.length && <p>待补配　{preview.requiresRebind.join('、')}</p>}
    {!!preview.warnings.length && <section className="alert alert-warning" aria-label="实际影响与其他来源">
      <h4 className="alert-heading">影响说明</h4>
      {preview.warnings.map((warning, i) => <div key={i}>{warning}</div>)}
    </section>}
    <div className="text-secondary">权限版本 {String(preview.authorizationVersion)} · 预览于 {dateTime(preview.expiresAt)}（上海时间）失效</div>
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
    {preview && <Panel title="确认变更影响" busy={pending} onClose={close}
      onRestore={() => trigger.current?.focus()}>
      <div className="text-break">{children}</div>
      <Impact preview={preview} />
      {expired ? <p role="alert" className="alert alert-warning">预览已失效，请返回重新预览。</p> :
        <label className="form-check">
          <input className="form-check-input" type="checkbox" checked={checked} onChange={e => check(e.target.checked)} />
          <span className="form-check-label">已核对变更范围和影响</span>
        </label>}
      <FormActions>
        <Button variant="outline" disabled={pending} onClick={close}>取消预览</Button>
        <Button disabled={pending || !checked || expired || disabled} onClick={() => submit(true)}>确认提交</Button>
      </FormActions>
    </Panel>}
  </>
}
