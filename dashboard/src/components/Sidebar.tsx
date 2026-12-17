import { useState, type ReactNode } from 'react';
import { Dialog as DialogPrimitive } from '@base-ui/react/dialog';
import { useQuery } from '@tanstack/react-query';
import { Keyboard, Menu, X } from 'lucide-react';
import { Link, useLocation } from 'react-router';
import { cn } from 'cn';
import { listQueuesOptions, listSchedulesOptions, listWorkflowsOptions } from '../api/@tanstack/react-query.gen';
import { useSlots, type NavItem } from '../context';
import { LIVE } from '../lib/api';
import { formatCount } from '../lib/format';
import { ITEMS } from '../lib/nav';
import { useFrom } from '../lib/from';
import { queueHeld } from '../lib/queues';
import { WORKFLOW_QUEUE } from '../lib/workflows';
import { Button } from '../primitives/button';
import { Logo } from './Logo';

export function Sidebar() {
  return (
    <aside className="hidden w-56 shrink-0 flex-col sm:flex">
      <SidebarContent />
    </aside>
  );
}

/**
 * Below `sm` the sidebar is hidden, so the header opens it as a drawer from
 * the left. Following a link closes it.
 */
export function MobileNav() {
  const [open, setOpen] = useState(false);
  return (
    <DialogPrimitive.Root open={open} onOpenChange={setOpen}>
      <DialogPrimitive.Trigger
        render={
          <Button variant="ghost" size="icon" aria-label="Open navigation" className="-ml-2 shrink-0 sm:hidden" />
        }
      >
        <Menu className="size-4" />
      </DialogPrimitive.Trigger>
      <DialogPrimitive.Portal>
        <DialogPrimitive.Backdrop className="fixed inset-0 z-50 bg-black/40 duration-150 data-open:animate-in data-open:fade-in-0 data-closed:animate-out data-closed:fade-out-0" />
        <DialogPrimitive.Popup
          aria-label="Navigation"
          className="fixed inset-y-0 left-0 z-50 flex w-64 max-w-[85vw] flex-col border-r border-input bg-background text-foreground shadow-lg shadow-black/20 outline-none duration-150 data-open:animate-in data-open:slide-in-from-left data-closed:animate-out data-closed:slide-out-to-left"
        >
          <SidebarContent onNavigate={() => setOpen(false)} />
          <DialogPrimitive.Close
            aria-label="Close navigation"
            className="absolute top-4 right-3 cursor-pointer rounded-md p-1 text-faint hover:bg-muted hover:text-foreground"
          >
            <X className="size-4" />
          </DialogPrimitive.Close>
        </DialogPrimitive.Popup>
      </DialogPrimitive.Portal>
    </DialogPrimitive.Root>
  );
}

function SidebarContent({ onNavigate }: { onNavigate?: () => void }) {
  const { nav } = useSlots();
  const location = useLocation();
  const from = useFrom();
  const signals = useNavSignals();
  // A task opened from a queue belongs to Queues; a run always belongs to Schedules.
  const path =
    (location.pathname.startsWith('/tasks/') && from?.split('?')[0]) ||
    (location.pathname.startsWith('/runs/') && '/schedules') ||
    (location.pathname.startsWith('/workflow-runs/') && '/workflows') ||
    location.pathname;
  const items = [...ITEMS, ...nav];
  const active = items.find((item) => path === item.to || path.startsWith(item.to + '/'));

  return (
    <>
      <Link
        to="/home"
        onClick={onNavigate}
        className="flex h-14 shrink-0 items-center gap-2 px-4 font-mono text-sm tracking-[-0.02em] sm:mt-1 sm:h-12"
      >
        <Logo className="size-5" />
        Workly
      </Link>
      <nav className="flex flex-1 flex-col gap-0.5 overflow-y-auto px-2.5 py-1">
        {ITEMS.map((item) => (
          <NavLink key={item.to} item={item} active={item === active} signal={signals[item.to]} onClick={onNavigate} />
        ))}
        {nav.length > 0 && (
          <>
            <div className="my-2 border-t border-border" />
            {nav.map((item) => (
              <NavLink
                key={item.to}
                item={item}
                active={item === active}
                signal={signals[item.to]}
                onClick={onNavigate}
              />
            ))}
          </>
        )}
      </nav>
      <div className="hidden shrink-0 px-2.5 py-3 sm:block">
        <button
          type="button"
          onClick={() => window.dispatchEvent(new CustomEvent('workly:shortcuts'))}
          className="flex h-8 w-full cursor-pointer items-center justify-between rounded-md px-2.5 text-xs text-faint transition-colors hover:bg-muted/60 hover:text-muted-foreground"
        >
          <span className="flex items-center gap-2">
            <Keyboard className="size-3.5" />
            Shortcuts
          </span>
          <kbd className="rounded-sm border border-border bg-card px-1.5 py-0.5 font-mono text-[10px] leading-none">
            ?
          </kbd>
        </button>
      </div>
    </>
  );
}

/** Live workspace signals shown subtly beside sidebar links (uses already-cached list queries). */
function useNavSignals(): Record<string, ReactNode> {
  const queues = useQuery({ ...listQueuesOptions(), ...LIVE });
  const schedules = useQuery({ ...listSchedulesOptions(), ...LIVE });
  const workflows = useQuery({ ...listWorkflowsOptions(), ...LIVE });

  const qList = queues.data?.queues ?? [];
  const pausedQueues = qList.filter((q) => queueHeld(q)).length;
  const runningTasks = qList.reduce((n, q) => n + (q.stats?.running ?? 0), 0);
  const failedTasks = qList.reduce((n, q) => n + (q.name === WORKFLOW_QUEUE ? 0 : (q.stats?.failed ?? 0)), 0);
  const failedSchedules = (schedules.data?.schedules ?? []).filter((s) => s.last_run?.state === 'failed').length;
  const failedWorkflows = (workflows.data?.workflows ?? []).filter((w) => w.last_run?.status === 'failed').length;
  const failures = failedTasks + failedSchedules + failedWorkflows;

  const signals: Record<string, ReactNode> = {};
  if (pausedQueues > 0) {
    signals['/queues'] = (
      <span
        className="size-1.5 shrink-0 rounded-full bg-warning"
        title={`${pausedQueues} ${pausedQueues === 1 ? 'queue is' : 'queues are'} paused`}
      />
    );
  }
  if (runningTasks > 0) {
    signals['/tasks'] = (
      <span
        className="flex items-center gap-1.5 font-mono text-[11px] text-primary tabular-nums"
        title={`${runningTasks} ${runningTasks === 1 ? 'task' : 'tasks'} running`}
      >
        <span className="relative flex size-1.5">
          <span className="absolute inset-0 rounded-full bg-primary motion-safe:animate-live-ping" />
          <span className="relative size-1.5 rounded-full bg-primary" />
        </span>
        {formatCount(runningTasks)}
      </span>
    );
  }
  if (failures > 0) {
    signals['/failures'] = (
      <span className="rounded-sm bg-destructive/12 px-1.5 py-0.5 font-mono text-[11px] leading-none text-destructive tabular-nums">
        {formatCount(failures)}
      </span>
    );
  }
  return signals;
}

function NavLink({
  item: { to, label, icon: Icon },
  active,
  signal,
  onClick,
}: {
  item: NavItem;
  active: boolean;
  signal?: ReactNode;
  onClick?: () => void;
}) {
  return (
    <Link
      to={to}
      onClick={onClick}
      aria-current={active ? 'page' : undefined}
      className={cn(
        'relative flex h-8 items-center gap-2.5 rounded-md px-2.5 transition-colors',
        active
          ? 'bg-muted font-medium text-foreground before:absolute before:inset-y-1.5 before:left-0 before:w-0.5 before:rounded-full before:bg-primary [&_svg]:text-primary'
          : 'text-muted-foreground hover:bg-muted/60 hover:text-foreground',
      )}
    >
      <Icon className="size-4 shrink-0" />
      <span className="min-w-0 flex-1 truncate">{label}</span>
      {signal}
    </Link>
  );
}
