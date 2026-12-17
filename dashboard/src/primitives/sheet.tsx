import { useRef } from 'react';
import { Dialog as DialogPrimitive } from '@base-ui/react/dialog';
import { X } from 'lucide-react';
import { cn } from 'cn';

/**
 * Right-side slide-over inspector sheet, so users can inspect a task or run
 * without leaving their filtered list or losing scroll position.
 */
const Sheet = DialogPrimitive.Root;
const SheetTitle = DialogPrimitive.Title;

function SheetContent({
  className,
  children,
  hideClose = false,
  initialFocus,
  ...props
}: DialogPrimitive.Popup.Props & { hideClose?: boolean }) {
  // Focus the sheet container itself rather than its first button (e.g. a prev/next arrow).
  const popup = useRef<HTMLDivElement>(null);
  return (
    <DialogPrimitive.Portal>
      <DialogPrimitive.Backdrop className="fixed inset-0 z-50 bg-black/30 transition-opacity duration-150 data-ending-style:opacity-0 data-starting-style:opacity-0" />
      <DialogPrimitive.Popup
        ref={popup}
        initialFocus={initialFocus ?? popup}
        className={cn(
          'fixed inset-y-0 right-0 z-50 flex w-[min(42rem,100vw)] flex-col border-l border-input bg-surface text-foreground shadow-xl shadow-black/20 transition-[transform,opacity] duration-150 ease-out outline-none data-ending-style:translate-x-6 data-ending-style:opacity-0 data-starting-style:translate-x-6 data-starting-style:opacity-0 sm:inset-y-2 sm:right-2 sm:rounded-xl sm:border',
          className,
        )}
        {...props}
      >
        {children}
        {!hideClose && (
          <DialogPrimitive.Close
            aria-label="Close"
            className="absolute top-3.5 right-3.5 cursor-pointer rounded-md p-1 text-faint hover:bg-muted hover:text-foreground"
          >
            <X className="size-4" />
          </DialogPrimitive.Close>
        )}
      </DialogPrimitive.Popup>
    </DialogPrimitive.Portal>
  );
}

export { Sheet, SheetContent, SheetTitle };
