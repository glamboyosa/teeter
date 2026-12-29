import { Button as ButtonPrimitive } from '@base-ui/react/button'
import { cva, type VariantProps } from 'class-variance-authority'
import { cn } from 'cn'

// Adapted from shadcn/ui (MIT).
const buttonVariants = cva(
  'inline-flex min-h-12 shrink-0 items-center justify-center gap-2 rounded-block px-5 font-semibold whitespace-nowrap transition-transform duration-150 ease-out select-none active:translate-y-0.5 disabled:pointer-events-none disabled:opacity-50',
  {
    variants: {
      variant: {
        solid: 'bg-ink text-paper',
        outline: 'border-2 border-ink bg-paper text-ink hover:bg-ink/8',
        quiet:
          'px-3 text-ink underline decoration-ink/40 underline-offset-4 hover:decoration-ink',
      },
    },
    defaultVariants: { variant: 'solid' },
  },
)

export const Button = ({
  className,
  variant,
  ...props
}: ButtonPrimitive.Props & VariantProps<typeof buttonVariants>) => (
  <ButtonPrimitive
    data-slot="button"
    className={cn(buttonVariants({ variant }), className)}
    {...props}
  />
)
