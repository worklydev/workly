import type { ReactNode } from 'react';
import { Toast as ToastPrimitive } from '@base-ui/react/toast';
import { AlertCircle, CheckCircle2, Info, X } from 'lucide-react';
import { cn } from 'cn';

/**
 * Short notices about something the user just did ("Started run_…"), in the
 * bottom right corner, gone after a few seconds. Errors stay until closed.
 */
export function Toaster({ children }: { children: ReactNode }) {
  return (
    <ToastPrimitive.Provider timeout={4500} limit={3}>
      {children}
      <ToastPrimitive.Portal>
        <ToastPrimitive.Viewport className="fixed right-4 bottom-4 z-50 flex w-[calc(100vw-2rem)] max-w-sm flex-col gap-2 outline-none">
          <Toasts />
        </ToastPrimitive.Viewport>
      </ToastPrimitive.Portal>
    </ToastPrimitive.Provider>
  );
}

function ToastIcon({ type }: { type?: string }) {
  if (type === 'error') return <AlertCircle className="mt-0.5 size-4 shrink-0 text-destructive" />;
  if (type === 'success') return <CheckCircle2 className="mt-0.5 size-4 shrink-0 text-success" />;
  return <Info className="mt-0.5 size-4 shrink-0 text-muted-foreground" />;
}

function Toasts() {
  const { toasts } = ToastPrimitive.useToastManager();
  return toasts.map((t) => (
    <ToastPrimitive.Root
      key={t.id}
      toast={t}
      className={cn(
        'flex items-start gap-2.5 rounded-lg border bg-popover px-3.5 py-2.5 text-sm text-popover-foreground shadow-lg shadow-black/20 transition-[opacity,translate] duration-200',
        t.type === 'error' ? 'border-destructive/30' : 'border-input',
        'data-ending-style:translate-y-2 data-ending-style:opacity-0 data-starting-style:translate-y-2 data-starting-style:opacity-0',
      )}
    >
      <ToastIcon type={t.type} />
      <div className="flex min-w-0 flex-1 flex-col gap-0.5">
        <ToastPrimitive.Title className={cn('font-medium', t.type === 'error' && 'text-destructive')} />
        <ToastPrimitive.Description className="text-xs text-muted-foreground" />
      </div>
      <ToastPrimitive.Close
        aria-label="Close"
        className="-mr-1 cursor-pointer rounded-xs p-0.5 text-faint hover:text-foreground"
      >
        <X className="size-3.5" />
      </ToastPrimitive.Close>
    </ToastPrimitive.Root>
  ));
}
