import { useEffect, useRef, useState } from 'react';
import { useNavigate } from 'react-router';
import { Dialog, DialogContent, DialogTitle } from '../primitives/dialog';

const GO_TO: Record<string, { to: string; label: string }> = {
  h: { to: '/home', label: 'Home' },
  q: { to: '/queues', label: 'Queues' },
  t: { to: '/tasks', label: 'Tasks' },
  g: { to: '/groups', label: 'Groups' },
  s: { to: '/schedules', label: 'Schedules' },
  w: { to: '/workflows', label: 'Workflows' },
  f: { to: '/failures', label: 'Failures' },
  a: { to: '/alerts', label: 'Alerts' },
};

function isTyping(target: EventTarget | null): boolean {
  const el = target as HTMLElement | null;
  if (!el) return false;
  return (
    el.tagName === 'INPUT' ||
    el.tagName === 'TEXTAREA' ||
    el.tagName === 'SELECT' ||
    el.isContentEditable ||
    el.closest('[contenteditable="true"]') !== null
  );
}

/**
 * Global keyboard shortcuts (Linear/GitHub-style `g` navigation chords, `/`
 * to focus search, and `?` for the shortcuts reference dialog).
 */
export function KeyboardNav() {
  const navigate = useNavigate();
  const [open, setOpen] = useState(false);
  const [chord, setChord] = useState(false);
  const timer = useRef<number>(undefined);

  useEffect(() => {
    const clearChord = () => {
      window.clearTimeout(timer.current);
      setChord(false);
    };
    const onOpen = () => setOpen(true);

    const onKeyDown = (e: KeyboardEvent) => {
      if (e.metaKey || e.ctrlKey || e.altKey) return;
      if (isTyping(e.target)) return;

      // `?` toggles the shortcuts sheet when no other modal is active.
      if (e.key === '?') {
        const dialogs = document.querySelectorAll('[role="dialog"]').length;
        if (dialogs === 0 || open) {
          e.preventDefault();
          clearChord();
          setOpen((v) => !v);
        }
        return;
      }

      // Skip navigation shortcuts while any dialog or drawer is open.
      if (document.querySelector('[role="dialog"]')) {
        clearChord();
        return;
      }

      if (chord) {
        const dest = GO_TO[e.key.toLowerCase()];
        clearChord();
        if (dest) {
          e.preventDefault();
          navigate(dest.to);
        }
        return;
      }

      if (e.key === 'g') {
        setChord(true);
        window.clearTimeout(timer.current);
        timer.current = window.setTimeout(() => setChord(false), 900);
        return;
      }

      if (e.key === '/') {
        const search = document.querySelector<HTMLInputElement>('main input[type="search"], main input:not([type])');
        if (search) {
          e.preventDefault();
          search.focus();
          search.select();
        }
      }
    };

    window.addEventListener('keydown', onKeyDown);
    window.addEventListener('workly:shortcuts', onOpen);
    return () => {
      window.clearTimeout(timer.current);
      window.removeEventListener('keydown', onKeyDown);
      window.removeEventListener('workly:shortcuts', onOpen);
    };
  }, [chord, navigate, open]);

  return (
    <>
      {chord && (
        <div
          aria-live="polite"
          className="fixed bottom-4 left-1/2 z-50 flex -translate-x-1/2 items-center gap-2 rounded-lg border border-input bg-popover px-3 py-1.5 text-xs text-popover-foreground shadow-lg shadow-black/20"
        >
          <span className="text-muted-foreground">Go to</span>
          <Kbd>h</Kbd>
          <Kbd>q</Kbd>
          <Kbd>t</Kbd>
          <Kbd>g</Kbd>
          <Kbd>s</Kbd>
          <Kbd>w</Kbd>
          <Kbd>f</Kbd>
          <Kbd>a</Kbd>
        </div>
      )}
      <Dialog open={open} onOpenChange={setOpen}>
        <DialogContent className="w-[min(36rem,calc(100vw-2rem))]">
          <DialogTitle className="text-base font-medium">Keyboard shortcuts</DialogTitle>
          <div className="grid gap-6 sm:grid-cols-2">
            <ShortcutGroup title="Navigation">
              {Object.entries(GO_TO).map(([key, { label }]) => (
                <ShortcutRow key={key} label={label} keys={['g', key]} />
              ))}
            </ShortcutGroup>
            <div className="flex flex-col gap-6">
              <ShortcutGroup title="Global">
                <ShortcutRow label="Command palette" keys={['⌘', 'K']} />
                <ShortcutRow label="Focus search" keys={['/']} />
                <ShortcutRow label="Toggle shortcuts" keys={['?']} />
              </ShortcutGroup>
              <ShortcutGroup title="Tasks & inspector">
                <ShortcutRow label="Next / previous row" keys={['j', 'k']} />
                <ShortcutRow label="Open inspector" keys={['Enter']} />
                <ShortcutRow label="Step in inspector" keys={['↑', '↓']} />
                <ShortcutRow label="Close panel" keys={['Esc']} />
              </ShortcutGroup>
            </div>
          </div>
        </DialogContent>
      </Dialog>
    </>
  );
}

function ShortcutGroup({ title, children }: { title: string; children: React.ReactNode }) {
  return (
    <section className="flex flex-col gap-2">
      <h3 className="text-xs font-medium text-muted-foreground">{title}</h3>
      <div className="flex flex-col divide-y divide-border">{children}</div>
    </section>
  );
}

function ShortcutRow({ label, keys }: { label: string; keys: string[] }) {
  return (
    <div className="flex items-center justify-between gap-4 py-1.5 text-sm">
      <span className="text-foreground">{label}</span>
      <span className="flex items-center gap-1">
        {keys.map((k, i) => (
          <Kbd key={`${k}-${i}`}>{k}</Kbd>
        ))}
      </span>
    </div>
  );
}

function Kbd({ children }: { children: React.ReactNode }) {
  return (
    <kbd className="inline-flex h-5 min-w-5 items-center justify-center rounded-sm border border-input bg-card px-1.5 font-mono text-[11px] text-muted-foreground">
      {children}
    </kbd>
  );
}
