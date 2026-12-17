import { useLayoutEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { Link } from 'react-router';
import { cn } from 'cn';
import type { StepStatus } from '../../api';
import { StepStatusBadge } from '../../components/states';
import { layers, topoOrder } from '../../lib/workflows';

export type DagNode = {
  name: string;
  depends_on?: string[];
  /** A run's step has a status; a definition's doesn't. */
  status?: StepStatus;
  /** Why it is where it is, or what it calls. */
  detail?: ReactNode;
  /** Right of the name: a duration. */
  meta?: ReactNode;
  to?: string;
  /** Router state for `to`. */
  state?: unknown;
};

type Edge = { from: string; to: string; d: string };

const BORDER: Partial<Record<StepStatus, string>> = {
  running: 'border-primary/50',
  waiting: 'border-primary/50',
  failed: 'border-destructive/50',
};

/**
 * Steps as a DAG, left to right: a column per depth, edges drawn over them
 * in SVG, measured from the cards so they follow however the text wraps. An
 * edge is solid once its step has succeeded, so what's done reads at a
 * glance. On phones the same steps are a list, each after its dependencies.
 */
export function WorkflowDag({ nodes }: { nodes: DagNode[] }) {
  return (
    <>
      <DagColumns nodes={nodes} />
      <ol className="flex flex-col gap-2 sm:hidden">
        {topoOrder(nodes).map((n) => (
          <li key={n.name}>
            <StepCard node={n} after={n.depends_on} />
          </li>
        ))}
      </ol>
    </>
  );
}

/** An edge that skips columns passes each one through a gap of its own, rather than behind a card. */
type Via = { via: string };
const viaKey = (from: string, to: string, column: number) => `${from}>${to}@${column}`;

/** All upstream ancestors and downstream descendants of a step, including itself. */
function lineage(nodes: DagNode[], target: string): Set<string> {
  const parents = new Map<string, string[]>();
  const children = new Map<string, string[]>();
  for (const n of nodes) {
    parents.set(n.name, n.depends_on ?? []);
    for (const dep of n.depends_on ?? []) {
      const list = children.get(dep) ?? [];
      list.push(n.name);
      children.set(dep, list);
    }
  }
  const seen = new Set<string>([target]);
  const walk = (adj: Map<string, string[]>) => {
    const queue = [target];
    while (queue.length > 0) {
      const cur = queue.shift()!;
      for (const next of adj.get(cur) ?? []) {
        if (!seen.has(next)) {
          seen.add(next);
          queue.push(next);
        }
      }
    }
  };
  walk(parents);
  walk(children);
  return seen;
}

function DagColumns({ nodes }: { nodes: DagNode[] }) {
  const inner = useRef<HTMLDivElement>(null);
  const cards = useRef(new Map<string, HTMLElement>());
  const [edges, setEdges] = useState<Edge[]>([]);
  const [size, setSize] = useState({ w: 0, h: 0 });
  const [hovered, setHovered] = useState<string>();
  const status = new Map(nodes.map((n) => [n.name, n.status]));
  const related = useMemo(() => (hovered ? lineage(nodes, hovered) : undefined), [nodes, hovered]);
  // The edges' shape depends only on names and dependencies; statuses only recolor them.
  const shape = nodes.map((n) => `${n.name}<${(n.depends_on ?? []).join(',')}`).join(';');

  const columns: (DagNode | Via)[][] = layers(nodes);
  const rank = new Map(columns.flatMap((col, i) => col.map((n) => [(n as DagNode).name, i] as const)));
  for (const n of nodes) {
    for (const dep of n.depends_on ?? []) {
      const from = rank.get(dep);
      const to = rank.get(n.name);
      if (from === undefined || to === undefined) continue;
      for (let c = from + 1; c < to; c++) columns[c].push({ via: viaKey(dep, n.name, c) });
    }
  }

  useLayoutEffect(() => {
    const el = inner.current;
    if (!el) return;
    const measure = () => {
      const box = el.getBoundingClientRect();
      const left = (r: DOMRect) => [r.left - box.left, r.top + r.height / 2 - box.top] as const;
      const right = (r: DOMRect) => [r.right - box.left, r.top + r.height / 2 - box.top] as const;
      const curve = ([x1, y1]: readonly [number, number], [x2, y2]: readonly [number, number]) => {
        const dx = Math.max(16, (x2 - x1) / 2);
        return `C${x1 + dx},${y1} ${x2 - dx},${y2} ${x2},${y2}`;
      };
      const next: Edge[] = [];
      for (const n of nodes) {
        const to = cards.current.get(n.name)?.getBoundingClientRect();
        for (const dep of n.depends_on ?? []) {
          const from = cards.current.get(dep)?.getBoundingClientRect();
          if (!from || !to) continue;
          let at = right(from);
          let d = `M${at[0]},${at[1]}`;
          for (let c = (rank.get(dep) ?? 0) + 1; c < (rank.get(n.name) ?? 0); c++) {
            const via = cards.current.get(viaKey(dep, n.name, c))?.getBoundingClientRect();
            if (!via) continue;
            d += ` ${curve(at, left(via))}`;
            at = right(via);
            d += ` L${at[0]},${at[1]}`;
          }
          d += ` ${curve(at, left(to))}`;
          next.push({ from: dep, to: n.name, d });
        }
      }
      setEdges(next);
      setSize({ w: el.scrollWidth, h: el.scrollHeight });
    };
    measure();
    const ro = new ResizeObserver(measure);
    ro.observe(el);
    return () => ro.disconnect();
    // eslint-disable-next-line react-hooks/exhaustive-deps -- `shape` stands for the nodes' layout
  }, [shape]);

  const register = (key: string) => (el: HTMLElement | null) => {
    if (el) cards.current.set(key, el);
    else cards.current.delete(key);
  };

  return (
    // Wide DAGs scroll sideways inside their frame, never the page.
    <div className="hidden overflow-x-auto pb-1 sm:block">
      <div ref={inner} className="relative flex w-max items-stretch gap-12">
        <svg aria-hidden className="pointer-events-none absolute inset-0" width={size.w} height={size.h}>
          {edges.map((e) => {
            const fromStatus = status.get(e.from);
            const toStatus = status.get(e.to);
            const done = fromStatus === 'succeeded';
            const flowing = done && (toStatus === 'running' || toStatus === 'waiting');
            const onPath = related ? related.has(e.from) && related.has(e.to) : false;
            const dimmed = related !== undefined && !onPath;
            return (
              <path
                key={`${e.from}>${e.to}`}
                d={e.d}
                fill="none"
                strokeWidth={onPath ? 1.85 : flowing ? 1.6 : 1.25}
                strokeDasharray={flowing ? '6 6' : done || fromStatus === undefined ? undefined : '3 3'}
                className={cn(
                  'transition-[opacity,stroke] duration-150',
                  dimmed
                    ? 'stroke-muted-foreground/20 opacity-30'
                    : flowing
                      ? 'stroke-primary/80 motion-safe:animate-dash'
                      : onPath
                        ? done
                          ? 'stroke-success'
                          : 'stroke-primary'
                        : done
                          ? 'stroke-success/65'
                          : 'stroke-muted-foreground/40',
                )}
              />
            );
          })}
        </svg>
        {columns.map((column, i) => (
          <div key={i} className="relative flex flex-col justify-center gap-3">
            {column.map((n) =>
              'via' in n ? (
                <div key={n.via} ref={register(n.via)} aria-hidden className="h-3 w-56" />
              ) : (
                <StepCard
                  key={n.name}
                  node={n}
                  cardRef={register(n.name)}
                  dimmed={related !== undefined && !related.has(n.name)}
                  highlighted={related !== undefined && related.has(n.name) && hovered !== n.name}
                  onHover={(on) => setHovered(on ? n.name : undefined)}
                />
              ),
            )}
          </div>
        ))}
      </div>
    </div>
  );
}

function StepCard({
  node: n,
  after,
  cardRef,
  dimmed = false,
  highlighted = false,
  onHover,
}: {
  node: DagNode;
  /** In the phone list, which steps it follows. */
  after?: string[];
  cardRef?: (el: HTMLElement | null) => void;
  dimmed?: boolean;
  highlighted?: boolean;
  onHover?: (hovered: boolean) => void;
}) {
  const body = (
    <>
      <div className="flex items-center justify-between gap-2">
        <span className="truncate font-medium">{n.name}</span>
        {n.meta && <span className="shrink-0 font-mono text-xs text-faint">{n.meta}</span>}
      </div>
      {n.status && (
        <div>
          <StepStatusBadge status={n.status} />
        </div>
      )}
      {n.detail && <div className="line-clamp-2 text-xs text-muted-foreground">{n.detail}</div>}
      {after && after.length > 0 && <div className="text-xs text-faint">after {after.join(', ')}</div>}
    </>
  );
  const className = cn(
    'flex w-full flex-col gap-1.5 rounded-lg border bg-card px-3 py-2.5 transition-[opacity,background-color,border-color] duration-150 sm:w-56',
    (n.status && BORDER[n.status]) ?? 'border-border',
    highlighted && 'border-input bg-muted/60',
    n.status === 'skipped' && !dimmed && 'opacity-60',
    dimmed && 'opacity-30',
  );
  const hoverProps = onHover
    ? {
        onMouseEnter: () => onHover(true),
        onMouseLeave: () => onHover(false),
        onFocus: () => onHover(true),
        onBlur: () => onHover(false),
      }
    : undefined;
  if (n.to) {
    return (
      <Link
        ref={cardRef}
        to={n.to}
        state={n.state}
        {...hoverProps}
        className={cn(
          className,
          'outline-none hover:border-input hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring/40',
        )}
      >
        {body}
      </Link>
    );
  }
  return (
    <div ref={cardRef} {...hoverProps} className={className}>
      {body}
    </div>
  );
}
