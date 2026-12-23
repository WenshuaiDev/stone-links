import type { ComponentProps } from 'react'
import { Slot } from '@radix-ui/react-slot'
import { cva, type VariantProps } from 'class-variance-authority'
import { cn } from '@/lib/cn'

const buttonVariants = cva(
  'inline-flex shrink-0 items-center justify-center gap-2 rounded-xl border font-medium whitespace-nowrap transition-[color,background-color,border-color,box-shadow] cursor-pointer disabled:cursor-not-allowed disabled:opacity-50 [&_svg]:shrink-0 [&_svg]:size-[18px]',
  {
    variants: {
      variant: {
        default: 'bg-primary text-white border-transparent shadow-[0_4px_10px_#234fac20,inset_0_1px_0_#ffffff26] hover:bg-[color-mix(in_srgb,var(--color-primary)_88%,black)] active:shadow-none',
        outline: 'bg-white border-input text-foreground shadow-xs hover:border-primary/35 hover:text-primary hover:bg-primary/4',
        ghost: 'border-transparent text-foreground hover:bg-foreground/5',
        link: 'border-transparent text-primary underline-offset-4 hover:underline',
        destructive: 'bg-destructive text-white border-transparent shadow-xs hover:bg-[#a32c40]',
      },
      size: {
        default: 'h-11 px-4 text-sm',
        sm: 'min-h-11 px-2.5 text-sm rounded-lg',
        lg: 'h-12 px-5 text-base',
        icon: 'size-11',
      },
    },
    defaultVariants: { variant: 'default', size: 'default' },
  },
)

type Props = ComponentProps<'button'> & VariantProps<typeof buttonVariants> & { asChild?: boolean }

export function Button({ className, variant, size, asChild, type = 'button', ...props }: Props) {
  const Comp = asChild ? Slot : 'button'
  return <Comp data-slot="button" type={asChild ? undefined : type}
    className={cn(buttonVariants({ variant, size }), className)} {...props} />
}

