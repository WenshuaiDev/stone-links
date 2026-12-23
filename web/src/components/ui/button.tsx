import type { ComponentProps } from 'react'
import { Slot } from '@radix-ui/react-slot'
import { cva, type VariantProps } from 'class-variance-authority'
import { cn } from '@/lib/cn'

const buttonVariants = cva(
  'inline-flex shrink-0 items-center justify-center gap-2 rounded-md border font-medium whitespace-nowrap transition-[color,background-color,border-color,box-shadow] cursor-pointer disabled:cursor-not-allowed disabled:opacity-50 [&_svg]:shrink-0 [&_svg]:size-5',
  {
    variants: {
      variant: {
        default: 'bg-primary text-white border-black/8 shadow-[inset_0_1px_0_#fff3,inset_0_-1px_0_#0001,0_1px_2px_#1018280d] hover:bg-[color-mix(in_srgb,var(--color-primary)_88%,black)] active:shadow-none',
        outline: 'bg-white border-border text-foreground shadow-xs hover:border-input hover:bg-neutral-50 active:bg-muted',
        ghost: 'border-transparent text-foreground hover:bg-muted',
        link: 'border-transparent text-primary underline-offset-4 hover:underline',
        destructive: 'bg-destructive text-white border-transparent shadow-xs hover:bg-red-700',
      },
      size: {
        default: 'h-(--control-height) px-4 text-sm',
        sm: 'min-h-11 px-2.5 text-sm sm:min-h-8 sm:text-xs sm:[&_svg]:size-4',
        lg: 'h-11 px-5 text-sm',
        icon: 'size-(--control-height)',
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

