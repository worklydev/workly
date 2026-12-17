import { useState } from 'react';
import { cn } from 'cn';
import type { Attempt } from '../../api';
import { useNow } from '../../hooks/useNow';
import { formatDuration } from '../../lib/format';
import type { AttemptOwner } from './AttemptTable';

const ms = (iso: string) => new Date(iso).getTime();

const BAR_COLOR: Record<Attempt['outcome'], string> = {
  success: 'bg-success',
  http_error: 'bg-destructive',
  timeout: 'bg-destructive',
  network_error: 'bg-destructive',
  lost: 'bg-warning-fill',
};

/**
 * Compact execution waterfall above the attempt table: every attempt placed on
 * a shared timeline so delivery time vs retry backoff reads at a glance.
 * Clicking any segment opens that attempt's response dialog.
 */
export function AttemptTimeline({
  task,
  attempts,
  onSelect,
}: {
  task: AttemptOwner;
  attempts: Attempt[];
  onSelect: (attemptId: string) => void;
}) {
  const [hovered, setHovered] = useState<string>();
  const now = useNow(1_000);
  const running = task.state === 'running';
  // A single finished attempt has no retry/backoff story to visualize; show once there are 2+ attempts (or a retry in flight).
  if (attempts.length === 0 || (attempts.length === 1 && !running)) return null;

  // Attempts come oldest-first from the API.
  const firstStart = ms(attempts[0].started_at);
  const lastFinished = Math.max(...attempts.map((a) => ms(a.finished_at)));
  const end = running ? Math.max(lastFinished + 500, now) : lastFinished;
  const spanMs = Math.max(1, end - firstStart);
  const active = attempts.find((a) => a.id === hovered);

  return (
    <div className="flex flex-col gap-2 rounded-lg border border-border bg-card/60 px-3.5 py-3">
      <div className="flex min-h-4 flex-wrap items-center justify-between gap-2 text-xs">
        <span className="text-muted-foreground">
          {active ? (
            <span className="flex flex-wrap items-center gap-x-2 font-mono text-foreground">
              <span>Attempt {active.number}</span>
              <span className="text-faint">·</span>
              <span className={active.outcome === 'success' ? 'text-success' : 'text-destructive'}>
                {active.status_code ?? active.outcome.replace('_', ' ')}
              </span>
              <span className="text-faint">·</span>
              <span>{formatDuration(active.duration_ms)}</span>
            </span>
          ) : (
            <>
              Timeline{' '}
              <span className="font-mono text-faint">
                · {attempts.length} {attempts.length === 1 ? 'attempt' : 'attempts'} across {formatDuration(spanMs)}
              </span>
            </>
          )}
        </span>
        <span className="hidden text-[11px] text-faint sm:inline">Click a segment to inspect its response</span>
      </div>

      <div className="relative h-5 w-full rounded-sm bg-muted/70">
        {attempts.map((a) => {
          const startOffset = ((ms(a.started_at) - firstStart) / spanMs) * 100;
          const widthPct = (Math.max(1, a.duration_ms) / spanMs) * 100;
          const isHovered = hovered === a.id;
          return (
            <button
              key={a.id}
              type="button"
              onClick={() => onSelect(a.id)}
              onMouseEnter={() => setHovered(a.id)}
              onMouseLeave={() => setHovered(undefined)}
              onFocus={() => setHovered(a.id)}
              onBlur={() => setHovered(undefined)}
              title={`Attempt ${a.number}: ${a.status_code ?? a.outcome.replace('_', ' ')} (${formatDuration(a.duration_ms)})`}
              aria-label={`Inspect attempt ${a.number}`}
              className={cn(
                'absolute inset-y-0.5 min-w-2 cursor-pointer rounded-xs transition-[opacity,transform] duration-150 outline-none focus-visible:ring-2 focus-visible:ring-ring',
                BAR_COLOR[a.outcome],
                hovered && !isHovered && 'opacity-45',
                isHovered && 'z-10 scale-y-115',
              )}
              style={{
                left: `${Math.min(98, Math.max(0, startOffset))}%`,
                width: `${Math.min(100 - Math.max(0, startOffset), Math.max(0.8, widthPct))}%`,
              }}
            />
          );
        })}
        {running && (
          <div
            aria-label="Attempt in flight"
            className="absolute inset-y-0.5 right-0 min-w-2.5 animate-pulse rounded-xs bg-primary"
            style={{
              left: `${Math.min(96, ((lastFinished - firstStart) / spanMs) * 100)}%`,
            }}
          />
        )}
      </div>

      <div className="flex justify-between font-mono text-[11px] text-faint tabular-nums">
        <span>0ms</span>
        {spanMs >= 10 && <span>{formatDuration(Math.round(spanMs / 2))}</span>}
        <span>{formatDuration(spanMs)}</span>
      </div>
    </div>
  );
}
