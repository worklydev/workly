import { useEffect, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { ArrowUpRight, ChevronDown, ChevronUp, X } from 'lucide-react';
import { Link } from 'react-router';
import { getQueueOptions, getTaskOptions, listAttemptsOptions } from '../api/@tanstack/react-query.gen';
import type { Task } from '../api';
import { useNow } from '../hooks/useNow';
import { LIVE } from '../lib/api';
import { formatDate, formatDuration } from '../lib/format';
import { queueHeld } from '../lib/queues';
import { displayState } from '../lib/states';
import { Button } from '../primitives/button';
import { Sheet, SheetContent, SheetTitle } from '../primitives/sheet';
import { AttemptTable } from '../pages/tasks/AttemptTable';
import { TaskActions, TaskNotices, TaskRequest } from '../pages/tasks/TaskPage';
import { CopyButton } from './CopyButton';
import { InlineFields } from './InlineFields';
import { ErrorText, Muted } from './QueryState';
import { RelativeTime } from './RelativeTime';
import { Section } from './Section';
import { StatCard, StatStrip } from './StatCard';
import { StatusCode, TaskStateBadge } from './states';
import { NextRun } from './TaskTable';

/**
 * Slide-over task inspector so users can triage tasks (inspect payload,
 * attempts, retry, cancel) without leaving their filtered table.
 */
export function TaskDrawer({
  taskId,
  initialTask,
  from,
  hasPrev,
  hasNext,
  onPrev,
  onNext,
  onClose,
}: {
  taskId: string | null;
  /** Row data already in the table, shown immediately while the full query refreshes. */
  initialTask?: Task;
  from?: unknown;
  hasPrev?: boolean;
  hasNext?: boolean;
  onPrev?: () => void;
  onNext?: () => void;
  onClose: () => void;
}) {
  useEffect(() => {
    if (!taskId) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.metaKey || e.ctrlKey || e.altKey) return;
      const target = e.target as HTMLElement | null;
      if (target && (target.tagName === 'INPUT' || target.tagName === 'TEXTAREA' || target.isContentEditable)) return;
      // Don't hijack arrow keys when a nested AttemptDialog is open on top of the drawer.
      if (document.querySelectorAll('[role="dialog"]').length > 1) return;
      if ((e.key === 'j' || e.key === 'ArrowDown') && hasNext) {
        e.preventDefault();
        onNext?.();
      } else if ((e.key === 'k' || e.key === 'ArrowUp') && hasPrev) {
        e.preventDefault();
        onPrev?.();
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [taskId, hasPrev, hasNext, onPrev, onNext]);

  // Keep the last task mounted while the sheet fades out so it doesn't flash empty on close.
  const [shown, setShown] = useState<{ id: string; task?: Task } | null>(
    taskId ? { id: taskId, task: initialTask } : null,
  );
  if (taskId && (shown?.id !== taskId || (initialTask && shown.task !== initialTask))) {
    setShown({ id: taskId, task: initialTask });
  }

  return (
    <Sheet
      open={taskId !== null}
      onOpenChange={(open) => !open && onClose()}
      onOpenChangeComplete={(open) => !open && setShown(null)}
    >
      <SheetContent hideClose aria-label="Task details">
        {shown && (
          <TaskDrawerBody
            id={shown.id}
            initialTask={shown.task}
            from={from}
            hasPrev={hasPrev}
            hasNext={hasNext}
            onPrev={onPrev}
            onNext={onNext}
            onClose={onClose}
          />
        )}
      </SheetContent>
    </Sheet>
  );
}

function TaskDrawerBody({
  id,
  initialTask,
  from,
  hasPrev,
  hasNext,
  onPrev,
  onNext,
  onClose,
}: {
  id: string;
  initialTask?: Task;
  from?: unknown;
  hasPrev?: boolean;
  hasNext?: boolean;
  onPrev?: () => void;
  onNext?: () => void;
  onClose: () => void;
}) {
  const { data: fetched, error, isPending } = useQuery({ ...getTaskOptions({ path: { id } }), ...LIVE });
  const task = fetched ?? initialTask;
  const { data: queue } = useQuery({
    ...getQueueOptions({ path: { queue: task?.queue ?? '' } }),
    enabled: task !== undefined,
    ...LIVE,
  });
  const attempts = useQuery({ ...listAttemptsOptions({ path: { id } }), ...LIVE });
  const now = useNow(5_000);

  return (
    <>
      <div className="flex shrink-0 items-center justify-between gap-2 border-b border-border px-4 py-3">
        <div className="flex min-w-0 items-center gap-1.5">
          {(onPrev || onNext) && (
            <div className="mr-1 flex items-center gap-0.5">
              <Button
                variant="ghost"
                size="icon"
                aria-label="Previous task (k)"
                title="Previous task (k)"
                disabled={!hasPrev}
                onClick={onPrev}
              >
                <ChevronUp />
              </Button>
              <Button
                variant="ghost"
                size="icon"
                aria-label="Next task (j)"
                title="Next task (j)"
                disabled={!hasNext}
                onClick={onNext}
              >
                <ChevronDown />
              </Button>
            </div>
          )}
          <SheetTitle className="truncate font-mono text-xs font-medium">{id}</SheetTitle>
          <CopyButton text={id} title="Copy task ID" />
          {task && <TaskStateBadge state={displayState(task, now)} />}
        </div>
        <div className="flex shrink-0 items-center gap-1">
          <Link
            to={`/tasks/${id}`}
            state={from}
            onClick={onClose}
            className="inline-flex h-7 items-center gap-1 rounded-md px-2 text-xs text-muted-foreground transition-colors hover:bg-muted hover:text-foreground"
            title="Open full task page"
          >
            Open
            <ArrowUpRight className="size-3.5" />
          </Link>
          <Button variant="ghost" size="icon" aria-label="Close inspector" onClick={onClose}>
            <X />
          </Button>
        </div>
      </div>

      <div className="flex-1 overflow-y-auto px-5 py-4">
        <div className="flex flex-col gap-6">
          {isPending && !task ? (
            <Muted>Loading…</Muted>
          ) : error && !task ? (
            <ErrorText error={error} />
          ) : task ? (
            <>
              <div className="flex flex-wrap items-center justify-between gap-3">
                <InlineFields
                  items={[
                    {
                      label: 'Queue',
                      value: (
                        <Link
                          to={`/queues/${task.queue}`}
                          onClick={onClose}
                          className="underline decoration-border underline-offset-4 hover:text-primary hover:decoration-primary"
                        >
                          {task.queue}
                        </Link>
                      ),
                    },
                    { label: 'Created', value: <RelativeTime iso={task.created_at} /> },
                    ...(task.idempotency_key ? [{ label: 'Idempotency key', value: task.idempotency_key }] : []),
                  ]}
                />
                <div className="flex flex-wrap items-center gap-2">
                  <TaskActions task={task} />
                </div>
              </div>

              <TaskNotices task={task} queue={queue} attempts={attempts.data?.attempts} />

              <StatStrip className="grid-cols-2 sm:grid-cols-4">
                <StatCard
                  label="Attempts"
                  value={task.attempt_count}
                  detail={`max ${task.max_attempts ?? queue?.max_attempts ?? '…'}`}
                />
                <StatCard
                  label="Last status"
                  value={<StatusCode code={task.last_status} />}
                  detail={task.last_error?.replace(/^HTTP \d{3} /, '') ?? task.last_outcome?.replace('_', ' ')}
                  title={task.last_error}
                />
                <StatCard
                  label="Next run"
                  value={<NextRun task={task} now={now} paused={queue && queueHeld(queue)} />}
                />
                <StatCard
                  label="Last attempt"
                  value={
                    task.last_attempt_at ? (
                      <RelativeTime iso={task.last_attempt_at} />
                    ) : (
                      <span className="text-faint">—</span>
                    )
                  }
                  detail={
                    task.finished_at
                      ? formatDuration(
                          new Date(task.finished_at).getTime() - new Date(task.retried_at ?? task.created_at).getTime(),
                        )
                      : task.last_attempt_at
                        ? formatDate(task.last_attempt_at, { seconds: false })
                        : undefined
                  }
                />
              </StatStrip>

              <TaskRequest key={task.id} task={task} defaultOpen />

              <Section title="Attempts">
                {attempts.isPending ? (
                  <Muted>Loading…</Muted>
                ) : attempts.error ? (
                  <ErrorText error={attempts.error} />
                ) : (
                  <AttemptTable task={task} attempts={attempts.data.attempts} />
                )}
              </Section>
            </>
          ) : null}
        </div>
      </div>
    </>
  );
}
