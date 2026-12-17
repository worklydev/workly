import { Link } from 'react-router';
import { cn } from 'cn';
import type { StepStatus, WorkflowRun, WorkflowStep } from '../../api';
import { StepStatusBadge } from '../../components/states';
import { useFromHere } from '../../lib/from';
import { formatDuration } from '../../lib/format';
import { stepDuration, topoOrder } from '../../lib/workflows';

const ms = (iso: string) => new Date(iso).getTime();

const HTTP_BAR: Record<StepStatus, string> = {
  blocked: 'bg-muted',
  pending: 'bg-muted-foreground/40',
  running: 'bg-primary animate-pulse',
  waiting: 'bg-success',
  succeeded: 'bg-success',
  failed: 'bg-destructive',
  skipped: 'bg-muted/60',
};

/**
 * Gantt-style waterfall of a workflow run's steps, aligned to the run's start.
 * Shows parallel execution, bottlenecks, and Wait-For group spans at a glance.
 */
export function WorkflowTimeline({ run, now }: { run: WorkflowRun; now: number }) {
  const from = useFromHere();
  const ordered = topoOrder(run.steps);
  const runStart = ms(run.created_at);
  const runEnd = run.finished_at
    ? ms(run.finished_at)
    : Math.max(
        now,
        runStart + 1000,
        ...run.steps.map((s) => (s.finished_at ? ms(s.finished_at) : s.ready_at ? ms(s.ready_at) : runStart)),
      );
  const totalMs = Math.max(1, runEnd - runStart);

  return (
    <div className="flex flex-col rounded-lg border border-border bg-card/50">
      <div className="grid grid-cols-[minmax(10rem,14rem)_1fr_4.5rem] items-center gap-3 border-b border-border px-3.5 py-2 text-xs text-muted-foreground">
        <span>Step</span>
        <div className="flex justify-between font-mono text-[11px] text-faint tabular-nums">
          <span>0ms</span>
          <span>{formatDuration(Math.round(totalMs / 2))}</span>
          <span>{formatDuration(totalMs)}</span>
        </div>
        <span className="text-right">Took</span>
      </div>

      <div className="divide-y divide-border">
        {ordered.map((step) => (
          <StepRow key={step.id} step={step} runStart={runStart} totalMs={totalMs} now={now} from={from} />
        ))}
      </div>
    </div>
  );
}

function StepRow({
  step,
  runStart,
  totalMs,
  now,
  from,
}: {
  step: WorkflowStep;
  runStart: number;
  totalMs: number;
  now: number;
  from: unknown;
}) {
  const start = step.ready_at ? ms(step.ready_at) : undefined;
  const httpEnd = step.http_done_at
    ? ms(step.http_done_at)
    : step.finished_at
      ? ms(step.finished_at)
      : step.status === 'running' || step.status === 'pending'
        ? now
        : undefined;
  const waitEnd = step.http_done_at ? (step.finished_at ? ms(step.finished_at) : now) : undefined;

  const pct = (t: number) => Math.min(100, Math.max(0, ((t - runStart) / totalMs) * 100));
  const httpLeft = start !== undefined ? pct(start) : 0;
  const httpWidth = start !== undefined && httpEnd !== undefined ? Math.max(1.2, pct(httpEnd) - httpLeft) : 0;
  const waitLeft = step.http_done_at ? pct(ms(step.http_done_at)) : 0;
  const waitWidth = step.http_done_at && waitEnd !== undefined ? Math.max(1.2, pct(waitEnd) - waitLeft) : 0;

  const content = (
    <div
      className={cn(
        'grid grid-cols-[minmax(10rem,14rem)_1fr_4.5rem] items-center gap-3 px-3.5 py-2.5 text-sm transition-colors',
        step.task_id && 'hover:bg-muted/60',
        step.status === 'skipped' && 'opacity-55',
      )}
    >
      <div className="flex min-w-0 items-center justify-between gap-2">
        <span className="truncate font-medium">{step.name}</span>
        <StepStatusBadge status={step.status} />
      </div>

      <div className="relative h-4 w-full rounded-sm bg-muted/50">
        {httpWidth > 0 && (
          <div
            className={cn('absolute inset-y-0.5 min-w-1.5 rounded-xs', HTTP_BAR[step.status])}
            style={{ left: `${httpLeft}%`, width: `${Math.min(100 - httpLeft, httpWidth)}%` }}
            title={`HTTP delivery: ${formatDuration(Math.max(0, (httpEnd ?? runStart) - (start ?? runStart)))}`}
          />
        )}
        {waitWidth > 0 && (
          <div
            className={cn(
              'absolute inset-y-0.5 min-w-1.5 rounded-r-xs bg-primary/35',
              step.status === 'waiting' && 'animate-pulse',
            )}
            style={{ left: `${waitLeft}%`, width: `${Math.min(100 - waitLeft, waitWidth)}%` }}
            title={`Waiting for group: ${formatDuration(Math.max(0, (waitEnd ?? runStart) - ms(step.http_done_at!)))}`}
          />
        )}
      </div>

      <div className="text-right font-mono text-xs text-muted-foreground tabular-nums">
        {stepDuration(step) ?? <span className="text-faint">—</span>}
      </div>
    </div>
  );

  if (step.task_id) {
    return (
      <Link to={`/tasks/${step.task_id}`} state={from} className="block outline-none focus-visible:bg-muted/60">
        {content}
      </Link>
    );
  }
  return content;
}
