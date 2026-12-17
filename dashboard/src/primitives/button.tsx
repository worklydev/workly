import { Button as ButtonPrimitive } from '@base-ui/react/button';
import { cva, type VariantProps } from 'class-variance-authority';
import { cn } from 'cn';

const buttonVariants = cva(
  "inline-flex shrink-0 items-center justify-center gap-1.5 rounded-md border border-transparent text-sm whitespace-nowrap transition-[color,background-color,border-color,transform] duration-150 outline-none select-none active:scale-[0.98] focus-visible:ring-2 focus-visible:ring-ring/40 disabled:pointer-events-none disabled:opacity-50 [&_svg]:pointer-events-none [&_svg]:shrink-0 [&_svg:not([class*='size-'])]:size-4",
  {
    variants: {
      variant: {
        default:
          'bg-primary font-medium text-primary-foreground shadow-[inset_0_1px_0_0_oklch(1_0_0/18%)] hover:bg-primary/90',
        secondary: 'border-border bg-card text-foreground hover:border-input hover:bg-muted',
        outline: 'border-input text-foreground hover:bg-muted',
        ghost: 'text-muted-foreground hover:bg-muted hover:text-foreground',
        destructive: 'bg-destructive/12 text-destructive hover:bg-destructive/20',
      },
      size: {
        default: 'h-7 px-2.5',
        sm: "h-6 px-2 text-xs [&_svg:not([class*='size-'])]:size-3.5",
        lg: 'h-8 px-3',
        icon: 'size-7',
      },
    },
    defaultVariants: {
      variant: 'secondary',
      size: 'default',
    },
  },
);

function Button({
  className,
  variant = 'secondary',
  size = 'default',
  ...props
}: ButtonPrimitive.Props & VariantProps<typeof buttonVariants>) {
  return <ButtonPrimitive data-slot="button" className={cn(buttonVariants({ variant, size, className }))} {...props} />;
}

export { Button };
