import { useId, useState, type ComponentProps } from 'react'
import { Eye, EyeOff, type LucideIcon } from 'lucide-react'
import { Button } from './ui/button'
import { cn } from '@/lib/cn'

export function Field({ label, error, hint, type, className, startIcon: StartIcon, ...props }: ComponentProps<'input'> & {
  label: string
  startIcon?: LucideIcon
  error?: string
  hint?: string
}) {
  const id = useId()
  const [visible, show] = useState(false)
  const password = type === 'password'
  return <div>
    <label htmlFor={id}>{label}</label>
    <div className="relative">
      {StartIcon && <StartIcon aria-hidden="true" className="pointer-events-none absolute top-1/2 left-4 size-[19px] -translate-y-1/2 text-muted-foreground" />}
      <input id={id} type={password && visible ? 'text' : type} aria-invalid={!!error}
        aria-describedby={hint || error ? id + '-hint' : undefined}
        className={cn(StartIcon && 'pl-11', password && 'pr-12', className)} {...props} />
      {password && <Button variant="ghost" size="icon" className="absolute right-0.5 top-1/2 -translate-y-1/2 text-muted-foreground"
        aria-label={(visible ? '隐藏' : '显示') + label} aria-pressed={visible} onClick={() => show(!visible)}>
        {visible ? <EyeOff /> : <Eye />}
      </Button>}
    </div>
    {(error || hint) && <p id={id + '-hint'} className={cn('mt-1.5 text-xs leading-5', error ? 'text-destructive' : 'text-muted-foreground')}
      role={error ? 'alert' : undefined}>{error || hint}</p>}
  </div>
}

