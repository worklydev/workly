import { Link } from 'react-router';
import { cn } from 'cn';
import type { WorkflowRunStatus, WorkflowRunSummary } from '../../api';
import { formatDate } from '../../lib/format';
import { RECENT } from './useRecentWorkflowRuns';
const TONE: Record<WorkflowRunStatus, string> = {
  succeeded: 'bg-success',
  failed: 'bg-destructive',
  running: 'bg-primary',
  cancelled: 'bg-muted-foreground/40',
};

/**
 * A workflow's latest runs as a strip, like a schedule's: oldest first, newest
 * on the right; only runs that happened, no placeholder slots.
 */
export function RecentWorkflowRuns({
  runs,
  phoneSlots = RECENT,
}: {
  runs?: WorkflowRunSummary[];
  phoneSlots?: number;
}) {
  if (runs === undefined) return <span className="text-xs text-faint">…</span>;
  if (runs.length === 0) return <span className="text-xs text-faint">none yet</span>;
  const shown = runs.slice(0, RECENT).reverse();
  // Counted from the oldest, the first shown - phoneSlots are wide-screen only.
  const wideOnly = (i: number) => i < shown.length - phoneSlots && 'max-sm:hidden';
  return (
    <div className="flex items-center gap-0.5" onClick={(e) => e.stopPropagation()}>
      {shown.map((r, i) => (
        <Link
          key={r.id}
          to={`/workflow-runs/${r.id}`}
          title={`${r.status} · ${formatDate(r.created_at)}`}
          className={cn('h-4 w-1.5 rounded-sm transition-opacity hover:opacity-70', TONE[r.status], wideOnly(i))}
        />
      ))}
    </div>
  );
}
