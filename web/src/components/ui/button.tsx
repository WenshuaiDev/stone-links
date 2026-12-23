import type { ComponentProps } from 'react'
import { Slot } from '@radix-ui/react-slot'
import { cva, type VariantProps } from 'class-variance-authority'
import { cn } from '@/lib/cn'

const buttonVariants = cva('btn', {
  variants: {
    variant: {
      default: 'btn-primary',
      outline: '',
      ghost: 'btn-ghost-secondary',
      link: 'btn-link',
      destructive: 'btn-danger',
    },
    size: { default: '', sm: 'btn-sm', lg: 'btn-lg', icon: 'btn-icon' },
  },
  defaultVariants: { variant: 'default', size: 'default' },
})

type Props = ComponentProps<'button'> & VariantProps<typeof buttonVariants> & { asChild?: boolean }

export function Button({ className, variant, size, asChild, type = 'button', ...props }: Props) {
  const Comp = asChild ? Slot : 'button'
  return <Comp data-slot="button" type={asChild ? undefined : type}
    className={cn(buttonVariants({ variant, size }), className)} {...props} />
}
