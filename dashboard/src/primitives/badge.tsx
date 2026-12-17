import { mergeProps } from '@base-ui/react/merge-props';
import { useRender } from '@base-ui/react/use-render';
import { cva, type VariantProps } from 'class-variance-authority';
import { cn } from 'cn';

const badgeVariants = cva(
  'inline-flex h-5 w-fit shrink-0 items-center gap-1.5 rounded-sm px-1.5 text-xs whitespace-nowrap [&>svg]:size-3',
  {
    variants: {
      variant: {
        neutral: 'bg-muted text-muted-foreground',
        success: 'bg-success/12 text-success',
        warning: 'bg-warning/12 text-warning',
        danger: 'bg-destructive/12 text-destructive',
        accent: 'bg-primary/12 text-primary',
      },
    },
    defaultVariants: {
      variant: 'neutral',
    },
  },
);

function Badge({
  className,
  variant = 'neutral',
  dot = false,
  pulse = false,
  children,
  render,
  ...props
}: useRender.ComponentProps<'span'> & VariantProps<typeof badgeVariants> & { dot?: boolean; pulse?: boolean }) {
  return useRender({
    defaultTagName: 'span',
    props: mergeProps<'span'>(
      {
        className: cn(badgeVariants({ variant }), className),
        children: (
          <>
            {dot && (
              <span className="relative flex size-1.5 shrink-0">
                {pulse && <span className="absolute inset-0 rounded-full bg-current motion-safe:animate-live-ping" />}
                <span className="relative size-1.5 rounded-full bg-current" />
              </span>
            )}
            {children}
          </>
        ),
      },
      props,
    ),
    render,
  });
}

export { Badge };
