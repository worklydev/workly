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
  ...props
}: DialogPrimitive.Popup.Props & { hideClose?: boolean }) {
  return (
    <DialogPrimitive.Portal>
      <DialogPrimitive.Backdrop className="fixed inset-0 z-50 bg-black/30 backdrop-blur-[1px] duration-150 data-open:animate-in data-open:fade-in-0 data-closed:animate-out data-closed:fade-out-0" />
      <DialogPrimitive.Popup
        className={cn(
          'fixed inset-y-0 right-0 z-50 flex w-[min(42rem,100vw)] flex-col border-l border-input bg-surface text-foreground shadow-xl shadow-black/25 outline-none duration-200 data-open:animate-in data-open:slide-in-from-right data-closed:animate-out data-closed:slide-out-to-right sm:inset-y-2 sm:right-2 sm:rounded-xl sm:border',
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
