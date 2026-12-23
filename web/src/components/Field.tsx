import { useId, useState, type ComponentProps } from 'react'
import { IconEye, IconEyeOff, type TablerIcon } from '@tabler/icons-react'
import { cn } from '@/lib/cn'

export function Field({ label, error, hint, type, className, startIcon: StartIcon, ...props }: ComponentProps<'input'> & {
  label: string
  startIcon?: TablerIcon
  error?: string
  hint?: string
}) {
  const id = useId()
  const [visible, show] = useState(false)
  const password = type === 'password'
  const control = <input id={id} type={password && visible ? 'text' : type} aria-invalid={!!error}
    aria-describedby={hint || error ? id + '-hint' : undefined}
    className={cn('form-control', error && 'is-invalid', className)} {...props} />
  return <div className="mb-3">
    <label className="form-label" htmlFor={id}>{label}</label>
    {password || StartIcon ? <div className="input-group input-group-flat">
      {StartIcon && <span className="input-group-text"><StartIcon className="icon" aria-hidden /></span>}
      {control}
      {password && <span className="input-group-text p-0">
        <button type="button" className="input-group-link text-secondary align-self-stretch px-3 my-0" aria-label={(visible ? '隐藏' : '显示') + label}
          aria-pressed={visible} onClick={() => show(!visible)}>
          {visible ? <IconEyeOff className="icon" /> : <IconEye className="icon" />}
        </button>
      </span>}
    </div> : control}
    {(error || hint) && <div id={id + '-hint'} className={error ? 'invalid-feedback d-block' : 'form-hint'}
      role={error ? 'alert' : undefined}>{error || hint}</div>}
  </div>
}
