import { useState, type ReactNode } from 'react';
import {
  ArrowLeft,
  CircleCheck,
  GanttChart,
  GitFork,
  KeyRound,
  PanelRight,
  Pause,
  RotateCcw,
  Search,
  SquareStack,
} from 'lucide-react';
import { Link } from 'react-router';
import { cn } from 'cn';
import type { Attempt } from '../api';
import { ChartAxis, ChartEmpty, ChartSkeleton } from '../components/Chart';
import { CodePanel } from '../components/CodePanel';
import { CodeTabs } from '../components/CodeTabs';
import { ConfirmButton } from '../components/ConfirmButton';
import { DisabledReason } from '../components/DisabledReason';
import { EmptyState } from '../components/EmptyState';
import { HttpPanel, MethodBadge } from '../components/HttpPanel';
import { InlineFields } from '../components/InlineFields';
import { Logo } from '../components/Logo';
import { Notice } from '../components/Notice';
import { RowHint } from '../components/RowHint';
import { StatCard, StatStrip } from '../components/StatCard';
import {
  GroupStatusBadge,
  OutcomeBadge,
  StatusCode,
  StepStatusBadge,
  TaskStateBadge,
  WorkflowRunStatusBadge,
} from '../components/states';
import { ThemeToggle } from '../components/ThemeToggle';
import { useToast } from '../hooks/useToast';
import { AUTUMN_RIDGE_STOPS, PIGMENTS, type PigmentFamily } from '../lib/textures';
import { Badge } from '../primitives/badge';
import { Button } from '../primitives/button';
import { Checkbox } from '../primitives/checkbox';
import { Dialog, DialogContent, DialogTitle } from '../primitives/dialog';
import { Input } from '../primitives/input';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '../primitives/select';
import { Sheet, SheetContent, SheetTitle } from '../primitives/sheet';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '../primitives/table';
import { Tabs, TabsList, TabsTab } from '../primitives/tabs';
import { AutumnRidge } from '../primitives/texture';
import { Status } from './home/Status';
import { AttemptTimeline } from './tasks/AttemptTimeline';
import { WorkflowDag } from './workflows/WorkflowDag';

// Example times, fixed when the module loads so renders stay pure.
const LOADED = Date.now();
const ago = (ms: number) => new Date(LOADED - ms).toISOString();

const NAV_SECTIONS = [
  { id: 'color', label: 'Color' },
  { id: 'texture', label: 'Texture' },
  { id: 'type', label: 'Typography' },
  { id: 'controls', label: 'Controls' },
  { id: 'states', label: 'States' },
  { id: 'data', label: 'Data & HTTP' },
  { id: 'visualizations', label: 'Visualizations' },
] as const;

const SURFACES = [
  { token: 'background', role: 'Outer frame & sidebar' },
  { token: 'surface', role: 'Framed content sheet' },
  { token: 'card', role: 'Inputs, code panels, cards' },
  { token: 'popover', role: 'Menus, tooltips, toasts' },
  { token: 'muted', role: 'Hover & active nav' },
  { token: 'border', role: '1px hairlines' },
  { token: 'input', role: 'Control borders' },
];

const TEXT_TOKENS = [
  { token: 'foreground', role: 'Primary content' },
  { token: 'muted-foreground', role: 'Labels, secondary' },
  { token: 'faint', role: 'Meta, placeholders, icons' },
];

const SIGNALS = [
  { token: 'primary', role: 'Workly burnt orange' },
  { token: 'success', role: 'Koke moss · healthy' },
  { token: 'warning', role: 'Kohaku amber · retrying' },
  { token: 'warning-fill', role: 'Kohaku gold · run bar' },
  { token: 'destructive', role: 'Vermilion · failed' },
];

const CHARTS = ['chart-1', 'chart-2', 'chart-3', 'chart-4', 'chart-5', 'chart-other'];

const SELECT_ITEMS = [
  { value: 'all', label: 'All states' },
  { value: 'failed', label: 'Failed' },
  { value: 'pending', label: 'Pending' },
];

const SAMPLE_ATTEMPTS: Attempt[] = [
  {
    id: 'att_1',
    number: 1,
    started_at: ago(24_000),
    finished_at: ago(23_480),
    duration_ms: 520,
    outcome: 'http_error',
    status_code: 503,
    error: 'HTTP 503 Service Unavailable',
    response_headers: { 'content-type': 'application/json' },
    response_body: '{"error":"upstream overloaded"}',
  },
  {
    id: 'att_2',
    number: 2,
    started_at: ago(19_480),
    finished_at: ago(17_120),
    duration_ms: 2360,
    outcome: 'timeout',
    error: 'context deadline exceeded',
    response_headers: {},
  },
  {
    id: 'att_3',
    number: 3,
    started_at: ago(9_120),
    finished_at: ago(8_930),
    duration_ms: 190,
    outcome: 'success',
    status_code: 200,
    response_headers: { 'content-type': 'application/json' },
    response_body: '{"ok":true,"delivered":true}',
  },
];

const SAMPLE_YAML = `workflows:
  daily-refresh:
    max_duration_seconds: 900
    steps:
      - name: fetch
        url: https://api.example.com/prices/sync
      - name: transform
        depends_on: [fetch]
        url: https://api.example.com/prices/transform`;

/** Live reference for DESIGN.md, at /design. */
export function DesignPage() {
  const toast = useToast();
  const [viewMode, setViewMode] = useState<'dag' | 'timeline'>('dag');
  const [checked, setChecked] = useState(true);
  const [sheetOpen, setSheetOpen] = useState(false);
  const [dialogOpen, setDialogOpen] = useState(false);

  const copyToken = (token: string) => {
    navigator.clipboard?.writeText(`var(--${token})`).catch(() => {});
    toast.show({ title: `Copied var(--${token})` });
  };

  return (
    <div className="min-h-screen overflow-x-hidden bg-background text-foreground">
      <div className="mx-auto max-w-6xl px-3 py-3 sm:px-6 sm:py-6">
        <div className="overflow-hidden rounded-xl border border-border bg-surface">
          {/* Quiet masthead with a whisper-fine Autumn Ridge wash along the top edge */}
          <header className="relative overflow-hidden border-b border-border px-5 py-7 sm:px-8 sm:py-9">
            <AutumnRidge
              direction="horizontal"
              mask="fade-bottom"
              className="absolute inset-x-0 top-0 h-28 opacity-22 dark:opacity-28"
            />
            <div className="relative flex flex-col gap-6">
              <div className="flex items-center justify-between gap-3">
                <div className="flex items-center gap-3">
                  <Link
                    to="/home"
                    className="inline-flex h-7 items-center gap-1.5 rounded-md border border-border bg-surface/85 px-2.5 text-xs text-muted-foreground backdrop-blur-xs transition-colors hover:text-foreground"
                  >
                    <ArrowLeft className="size-3.5" />
                    Back to app
                  </Link>
                  <span className="hidden items-center gap-1.5 font-mono text-xs text-muted-foreground sm:inline-flex">
                    <Logo className="size-4" />
                    workly / design
                  </span>
                </div>
                <div className="rounded-md border border-border bg-surface/85 backdrop-blur-xs">
                  <ThemeToggle />
                </div>
              </div>

              <div className="flex flex-col gap-1.5">
                <h1 className="text-2xl tracking-[-0.02em]">Design system</h1>
                <p className="max-w-xl text-sm text-muted-foreground">
                  Flat surfaces, 1px hairlines, mineral pigments, and one fine texture — built for calm, dense
                  telemetry.
                </p>
              </div>
            </div>
          </header>

          {/* Mobile section jump bar */}
          <nav
            aria-label="Design system sections"
            className="flex items-center gap-1.5 overflow-x-auto border-b border-border px-4 py-2.5 lg:hidden"
          >
            {NAV_SECTIONS.map((s) => (
              <a
                key={s.id}
                href={`#${s.id}`}
                className="shrink-0 rounded-md px-2.5 py-1 text-xs text-muted-foreground transition-colors hover:bg-muted hover:text-foreground"
              >
                {s.label}
              </a>
            ))}
          </nav>

          {/* 2-column body */}
          <div className="grid grid-cols-[minmax(0,1fr)] lg:grid-cols-[11.5rem_minmax(0,1fr)]">
            <aside className="hidden border-r border-border lg:block">
              <nav aria-label="Design system sections" className="sticky top-0 flex flex-col gap-0.5 p-3">
                {NAV_SECTIONS.map((s, i) => (
                  <a
                    key={s.id}
                    href={`#${s.id}`}
                    className="flex h-7 items-center gap-2 rounded-md px-2.5 text-xs text-muted-foreground transition-colors hover:bg-muted/70 hover:text-foreground"
                  >
                    <span className="font-mono text-[10px] text-faint">{String(i + 1).padStart(2, '0')}</span>
                    {s.label}
                  </a>
                ))}
              </nav>
            </aside>

            <main className="flex min-w-0 flex-col divide-y divide-border px-5 py-6 sm:px-8 sm:py-8">
              {/* 01 Color */}
              <Section
                id="color"
                index="01"
                title="Color"
                description="Mineral pigments keep both themes warm and grounded: Sumi paper-stone and soot-ink neutrals, Workly burnt orange primary, Koke moss success, Kohaku amber warning, and Ruri lapis charts. Click any swatch to copy."
                first
              >
                {/* Mineral pigment reference strips */}
                <div className="grid grid-cols-2 gap-3 sm:grid-cols-4">
                  {PIGMENTS.map((p) => (
                    <PigmentCard key={p.name} pigment={p} />
                  ))}
                </div>

                {/* Surface elevation stack */}
                <div className="rounded-lg border border-border bg-background p-3">
                  <div className="mb-2 flex items-center justify-between font-mono text-[11px] text-faint">
                    <span>--background · outer frame & sidebar</span>
                    <span>0</span>
                  </div>
                  <div className="rounded-lg border border-border bg-surface p-3">
                    <div className="mb-2 flex items-center justify-between font-mono text-[11px] text-faint">
                      <span>--surface · framed content sheet</span>
                      <span>1</span>
                    </div>
                    <div className="grid gap-3 sm:grid-cols-2">
                      <div className="rounded-md border border-border bg-card p-3">
                        <div className="flex items-center justify-between font-mono text-[11px] text-muted-foreground">
                          <span>--card</span>
                          <span className="text-faint">2</span>
                        </div>
                        <p className="mt-1 text-xs text-muted-foreground">Inputs, code panels, secondary buttons</p>
                      </div>
                      <div className="rounded-md border border-input bg-popover p-3">
                        <div className="flex items-center justify-between font-mono text-[11px] text-muted-foreground">
                          <span>--popover</span>
                          <span className="text-faint">3</span>
                        </div>
                        <p className="mt-1 text-xs text-muted-foreground">Menus, chart tooltips, toasts</p>
                      </div>
                    </div>
                  </div>
                </div>

                <div className="flex flex-col gap-5">
                  <SwatchGroup label="Surfaces & Hairlines" items={SURFACES} onCopy={copyToken} />
                  <SwatchGroup label="Text Hierarchy" items={TEXT_TOKENS} onCopy={copyToken} />
                  <SwatchGroup label="Signals" items={SIGNALS} onCopy={copyToken} showTint />
                  <div className="flex flex-col gap-2">
                    <span className="text-xs text-muted-foreground">Chart series</span>
                    <div className="flex flex-wrap gap-2.5">
                      {CHARTS.map((token) => (
                        <button
                          key={token}
                          type="button"
                          onClick={() => copyToken(token)}
                          className="group flex cursor-pointer items-center gap-2 rounded-md border border-border bg-card px-2.5 py-1.5 transition-colors hover:border-input hover:bg-muted"
                        >
                          <span className="size-3 rounded-xs" style={{ background: `var(--${token})` }} />
                          <span className="font-mono text-xs text-muted-foreground group-hover:text-foreground">
                            {token}
                          </span>
                        </button>
                      ))}
                    </div>
                  </div>
                </div>
              </Section>

              {/* 02 Texture */}
              <Section
                id="texture"
                index="02"
                title="Texture"
                description="One fine signature texture — Autumn ridge with a tight 6px micro-diamond grain. Reserved exclusively for quiet atmospheric moments (auth, onboarding, masthead edges) and never placed behind dense data."
              >
                <div className="grid gap-5 md:grid-cols-[17rem_minmax(0,1fr)]">
                  {/* Single editorial specimen */}
                  <div className="flex flex-col overflow-hidden rounded-lg border border-border bg-card">
                    <div className="grid h-80 grid-cols-[4.25rem_1fr]">
                      <div className="flex flex-col">
                        {AUTUMN_RIDGE_STOPS.map((stop, i) => (
                          <div
                            key={stop.at}
                            className={cn(
                              'flex flex-1 flex-col justify-start px-2 py-1.5 font-mono text-[10px] leading-tight',
                              i >= 3 ? 'text-black/75' : 'text-white/80',
                            )}
                            style={{ backgroundColor: stop.hex }}
                          >
                            <span>{stop.at}</span>
                            <span className="opacity-75">{stop.hex}</span>
                          </div>
                        ))}
                      </div>
                      <div className="relative overflow-hidden">
                        <AutumnRidge cell={6} className="size-full" />
                        <div className="absolute inset-x-2.5 top-2.5 flex items-center justify-between gap-2">
                          <span className="font-mono text-[11px] text-white/85">01/01</span>
                          <span className="rounded-full border border-white/25 bg-black/25 px-2 py-0.5 font-mono text-[10px] text-white/90">
                            diamond dots
                          </span>
                        </div>
                        <div className="pointer-events-none absolute inset-0 flex items-center justify-center">
                          <span className="-rotate-90 text-xl tracking-[-0.02em] whitespace-nowrap text-white/95 select-none">
                            Autumn ridge
                          </span>
                        </div>
                      </div>
                    </div>
                    <div className="flex flex-col gap-1 border-t border-border bg-card px-3 py-2.5 font-mono text-[11px]">
                      <span className="text-foreground">--texture-autumn-ridge</span>
                      <div className="flex items-center justify-between text-faint">
                        <span>effect</span>
                        <span className="text-muted-foreground">diamond dots</span>
                      </div>
                      <div className="flex items-center justify-between text-faint">
                        <span>cell</span>
                        <span className="text-muted-foreground">6 px</span>
                      </div>
                    </div>
                  </div>

                  {/* Single quiet in-context application */}
                  <div className="flex flex-col justify-between gap-4">
                    <div className="relative overflow-hidden rounded-lg border border-border bg-surface">
                      <div className="relative h-28 overflow-hidden border-b border-border">
                        <AutumnRidge direction="horizontal" cell={6} className="size-full opacity-90" />
                        <div className="absolute inset-0 bg-gradient-to-t from-surface via-surface/35 to-transparent" />
                      </div>
                      <div className="flex flex-col gap-3.5 p-5">
                        <div className="flex items-center gap-2">
                          <Logo className="size-4" />
                          <span className="font-medium">API key required</span>
                        </div>
                        <p className="text-xs leading-relaxed text-muted-foreground">
                          Used softly at the top edge of sign-in or first-run onboarding cards. The fine 6px diamond
                          grain melts into the surface while inputs and actions stay crisp and flat.
                        </p>
                        <div className="flex gap-2">
                          <Input icon={<KeyRound />} placeholder="wrk_live_…" className="flex-1" readOnly />
                          <Button variant="default">Continue</Button>
                        </div>
                      </div>
                    </div>

                    <p className="text-xs text-faint">
                      Pure inline SVG pattern + CSS gradient (0 image requests). Never layered behind tables, stat
                      strips, or code blocks.
                    </p>
                  </div>
                </div>
              </Section>

              {/* 03 Typography */}
              <Section
                id="type"
                index="03"
                title="Typography"
                description="Geist Variable for prose (weights 400 and 500 only). JetBrains Mono Variable with tabular numerals for every ID, status code, duration, and timestamp."
              >
                <div className="divide-y divide-border rounded-lg border border-border bg-surface">
                  {[
                    {
                      role: 'Page title',
                      spec: '20px / 400',
                      sample: <span className="text-xl">Queues & schedules</span>,
                    },
                    {
                      role: 'Section title',
                      spec: '14px / 500',
                      sample: <span className="font-medium">Recent deliveries</span>,
                    },
                    {
                      role: 'Body',
                      spec: '14px / 400',
                      sample: <span>Workly delivers each task as an HTTP request with exponential backoff.</span>,
                    },
                    {
                      role: 'Secondary',
                      spec: '14px / muted',
                      sample: (
                        <span className="text-muted-foreground">
                          Retries stop on 3xx and non-408/429 4xx responses.
                        </span>
                      ),
                    },
                    {
                      role: 'Meta',
                      spec: '12px / faint',
                      sample: <span className="text-xs text-faint">Dec 17, 09:00 · 24-hour clock everywhere</span>,
                    },
                    {
                      role: 'Machine values',
                      spec: '12px / mono',
                      sample: (
                        <span className="font-mono text-xs">task_01J9ZK3M5Q · HTTP 503 · 1.24s · 10k+ · 98.4%</span>
                      ),
                    },
                  ].map((row) => (
                    <div key={row.role} className="grid items-baseline gap-2 px-4 py-3 sm:grid-cols-[9rem_6.5rem_1fr]">
                      <span className="text-xs text-muted-foreground">{row.role}</span>
                      <span className="font-mono text-[11px] text-faint">{row.spec}</span>
                      <div className="min-w-0 truncate">{row.sample}</div>
                    </div>
                  ))}
                </div>
              </Section>

              {/* 04 Controls */}
              <Section
                id="controls"
                index="04"
                title="Controls & Feedback"
                description="Flat buttons with at most one solid orange CTA per view. Destructive actions confirm in place; unavailable actions stay visible with DisabledReason."
              >
                <div className="divide-y divide-border rounded-lg border border-border bg-surface">
                  <ControlRow label="Buttons">
                    <Button variant="default">
                      <RotateCcw />
                      Retry
                    </Button>
                    <Button>
                      <Pause />
                      Pause
                    </Button>
                    <Button variant="outline">Outline</Button>
                    <Button variant="ghost">Ghost</Button>
                    <Button variant="destructive">Destructive</Button>
                    <Button size="sm">Small</Button>
                    <Button size="icon" variant="ghost" aria-label="Search">
                      <Search />
                    </Button>
                  </ControlRow>

                  <ControlRow label="Guards">
                    <ConfirmButton
                      confirmLabel="Cancel 42 pending?"
                      onConfirm={() => toast.show({ title: 'Confirmed' })}
                    >
                      Cancel pending
                    </ConfirmButton>
                    <DisabledReason reason="An attempt is in flight; retry once it finishes.">
                      <Button disabled>
                        <RotateCcw />
                        Disabled with reason
                      </Button>
                    </DisabledReason>
                  </ControlRow>

                  <ControlRow label="Inputs">
                    <Input icon={<Search />} placeholder="Task ID or idempotency key" className="w-60" />
                    <Select items={SELECT_ITEMS} defaultValue="all">
                      <SelectTrigger className="w-36">
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        {SELECT_ITEMS.map((item) => (
                          <SelectItem key={item.value} value={item.value}>
                            {item.label}
                          </SelectItem>
                        ))}
                      </SelectContent>
                    </Select>
                    <label className="flex cursor-pointer items-center gap-2 text-xs text-muted-foreground">
                      <Checkbox checked={checked} onChange={() => setChecked((v) => !v)} aria-label="Retry 4xx" />
                      Retry 4xx
                    </label>
                    <div className="inline-flex items-center rounded-md border border-border bg-card p-0.5 text-xs">
                      <button
                        type="button"
                        onClick={() => setViewMode('dag')}
                        className={cn(
                          'inline-flex h-6 cursor-pointer items-center gap-1.5 rounded-sm px-2 transition-colors',
                          viewMode === 'dag'
                            ? 'bg-muted text-foreground'
                            : 'text-muted-foreground hover:text-foreground',
                        )}
                      >
                        <GitFork className="size-3" />
                        DAG
                      </button>
                      <button
                        type="button"
                        onClick={() => setViewMode('timeline')}
                        className={cn(
                          'inline-flex h-6 cursor-pointer items-center gap-1.5 rounded-sm px-2 transition-colors',
                          viewMode === 'timeline'
                            ? 'bg-muted text-foreground'
                            : 'text-muted-foreground hover:text-foreground',
                        )}
                      >
                        <GanttChart className="size-3" />
                        Timeline
                      </button>
                    </div>
                  </ControlRow>

                  <ControlRow label="Tabs">
                    <Tabs defaultValue="all" className="w-full">
                      <TabsList>
                        <TabsTab value="all">All</TabsTab>
                        <TabsTab value="pending">Pending</TabsTab>
                        <TabsTab value="running">Running</TabsTab>
                        <TabsTab value="failed">Failed</TabsTab>
                      </TabsList>
                    </Tabs>
                  </ControlRow>

                  <ControlRow label="Toasts">
                    <Button
                      size="sm"
                      variant="outline"
                      onClick={() => toast.show({ title: 'Task queued for retry', description: 'task_01J9ZK3M5Q' })}
                    >
                      Success
                    </Button>
                    <Button
                      size="sm"
                      variant="outline"
                      onClick={() => toast.info('Paused emails', 'Pending tasks wait until resumed.')}
                    >
                      Info
                    </Button>
                    <Button
                      size="sm"
                      variant="outline"
                      onClick={() => toast.error('Could not cancel task', 'Task already succeeded.')}
                    >
                      Error
                    </Button>
                  </ControlRow>
                </div>
              </Section>

              {/* 05 States */}
              <Section
                id="states"
                index="05"
                title="States & Badges"
                description="Status colors use /12 tints so lists stay calm; live and running indicators carry a subtle ping halo."
              >
                <div className="flex flex-col gap-3">
                  <BadgeRow label="Task / run">
                    {(
                      [
                        'pending',
                        'scheduled',
                        'retrying',
                        'running',
                        'succeeded',
                        'failed',
                        'cancelled',
                        'skipped',
                      ] as const
                    ).map((s) => (
                      <TaskStateBadge key={s} state={s} />
                    ))}
                  </BadgeRow>
                  <BadgeRow label="Workflow step">
                    {(['blocked', 'pending', 'running', 'waiting', 'succeeded', 'failed', 'skipped'] as const).map(
                      (s) => (
                        <StepStatusBadge key={s} status={s} />
                      ),
                    )}
                  </BadgeRow>
                  <BadgeRow label="Group & run">
                    {(['open', 'running', 'succeeded', 'failed'] as const).map((s) => (
                      <GroupStatusBadge key={s} status={s} />
                    ))}
                    <span className="text-border">|</span>
                    {(['running', 'succeeded', 'failed', 'cancelled'] as const).map((s) => (
                      <WorkflowRunStatusBadge key={s} status={s} />
                    ))}
                  </BadgeRow>
                  <BadgeRow label="Outcome">
                    {(['success', 'http_error', 'timeout', 'network_error', 'lost'] as const).map((o) => (
                      <OutcomeBadge key={o} outcome={o} />
                    ))}
                  </BadgeRow>
                  <BadgeRow label="HTTP & live">
                    <Badge variant="success" dot pulse>
                      live
                    </Badge>
                    {(['GET', 'POST', 'PUT', 'PATCH', 'DELETE'] as const).map((m) => (
                      <MethodBadge key={m} method={m} />
                    ))}
                    <span className="flex items-center gap-2 font-mono text-xs">
                      <StatusCode code={200} />
                      <StatusCode code={404} />
                      <StatusCode code={503} />
                    </span>
                  </BadgeRow>
                </div>
              </Section>

              {/* 06 Data & HTTP */}
              <Section
                id="data"
                index="06"
                title="Data & HTTP Inspection"
                description="Hairline-divided stat strips, flat tables, structured HTTP headers with dimmed Workly delivery headers, and lazy Shiki syntax highlighting."
              >
                <StatStrip className="grid-cols-2 sm:grid-cols-4">
                  <StatCard label="Due now" value="12" detail="oldest 4s" />
                  <StatCard label="Running" value="3" detail="deliveries in flight" />
                  <StatCard label="Failed" value="4" tone="danger" detail="last 24h" />
                  <StatCard label="Success rate" value="98.4%" detail="of 256 finished" />
                </StatStrip>

                <InlineFields
                  items={[
                    { label: 'Queue', value: 'webhooks' },
                    { label: 'Max attempts', value: '5' },
                    { label: 'Backoff', value: '1s → 5m (×2)' },
                    { label: '4xx', value: 'only 408 and 429', prose: true },
                  ]}
                />

                <div className="flex flex-col gap-2">
                  <Notice
                    tone="warning"
                    detail="Pending tasks resume automatically once a probe succeeds or the queue is resumed."
                  >
                    Queue webhooks paused itself after 5 failures in a row: HTTP 503 Service Unavailable
                  </Notice>
                  <Notice
                    tone="danger"
                    detail="4xx responses other than 408 and 429 aren't retried. Turn on Retry 4xx in the queue's policy."
                  >
                    Failed after 1 attempt: HTTP 422 Unprocessable Entity
                  </Notice>
                </div>

                <Table>
                  <TableHeader>
                    <TableRow>
                      <TableHead>Task</TableHead>
                      <TableHead>State</TableHead>
                      <TableHead className="text-right">Status</TableHead>
                      <TableHead>Created</TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    <TableRow className="cursor-pointer bg-muted/70 shadow-[inset_2px_0_0_var(--primary)]">
                      <TableCell className="font-mono text-xs">
                        <span className="inline-flex items-center gap-1.5">
                          task_…0Y2Z4A
                          <RowHint />
                        </span>
                      </TableCell>
                      <TableCell>
                        <TaskStateBadge state="running" />
                      </TableCell>
                      <TableCell className="text-right font-mono text-xs">
                        <StatusCode code={200} />
                      </TableCell>
                      <TableCell className="text-xs text-muted-foreground">12s ago</TableCell>
                    </TableRow>
                    <TableRow className="cursor-pointer">
                      <TableCell className="font-mono text-xs">
                        <span className="inline-flex items-center gap-1.5">
                          task_…0Y2Z4B
                          <RowHint />
                        </span>
                      </TableCell>
                      <TableCell>
                        <TaskStateBadge state="failed" />
                      </TableCell>
                      <TableCell className="text-right font-mono text-xs">
                        <StatusCode code={503} />
                      </TableCell>
                      <TableCell className="text-xs text-muted-foreground">5m ago</TableCell>
                    </TableRow>
                  </TableBody>
                </Table>

                <Status
                  status={{
                    tone: 'danger',
                    title: '2 things need attention',
                    running: 3,
                    issues: [
                      {
                        key: '1',
                        tone: 'danger',
                        name: 'webhooks',
                        what: '23 failed',
                        detail: 'HTTP 503 Service Unavailable',
                        more: '+2 other errors',
                        at: ago(120_000),
                        to: '/queues/webhooks?state=failed',
                      },
                      {
                        key: '2',
                        tone: 'warning',
                        name: 'emails',
                        what: '4m 12s behind',
                        detail: '1,204 due now',
                        to: '/queues/emails',
                      },
                    ],
                  }}
                />

                <HttpPanel
                  method="POST"
                  url="https://api.example.com/webhooks/invoice-paid"
                  headers={{ 'Content-Type': 'application/json', 'X-Tenant-Id': 'org_northwind' }}
                  addedHeaders={{
                    'Workly-Task-Id': 'task_01J9ZK3M5Q8R2T4V6W8X0Y2Z4A',
                    'Workly-Attempt': '3',
                    'Workly-Signature': 'v1=0f8c45dade72fe33416cb0b64925be2cc0d865645c',
                  }}
                  payload={{
                    invoice_id: 'inv_94812',
                    amount_cents: 4900,
                    currency: 'usd',
                    retry_safe: true,
                  }}
                  collapsible
                  defaultOpen
                />

                <div className="grid gap-4 lg:grid-cols-2">
                  <CodePanel
                    title={<span className="font-mono">workly.yaml</span>}
                    code={SAMPLE_YAML}
                    lang="yaml"
                    copy={SAMPLE_YAML}
                  />
                  <CodeTabs
                    tabs={[
                      {
                        label: 'Python',
                        lang: 'python',
                        code: 'from workly import verify_signature\n\n# Raises if the request is not from Workly.\nverify_signature(raw_body, headers, secret)',
                      },
                      {
                        label: 'TypeScript',
                        lang: 'typescript',
                        code: "import { verifySignature } from '@worklydev/sdk';\n\n// Throws if the request is not from Workly.\nawait verifySignature(rawBody, headers, secret);",
                      },
                    ]}
                  />
                </div>
              </Section>

              {/* 07 Visualizations & Overlays */}
              <Section
                id="visualizations"
                index="07"
                title="Visualizations & Overlays"
                description="Interactive workflow DAGs (hover any step to highlight lineage), clickable attempt waterfalls, fixed-frame empty charts, and floating slide-over sheets."
              >
                <WorkflowDag
                  nodes={[
                    { name: 'fx', status: 'succeeded', detail: 'HTTP 200', meta: '340ms' },
                    { name: 'prices', status: 'waiting', detail: 'Waiting for group grp_…8K2M', meta: '4m 12s' },
                    { name: 'news', status: 'running', detail: 'Delivering attempt 1', meta: '120ms' },
                    {
                      name: 'analytics',
                      depends_on: ['prices', 'fx'],
                      status: 'blocked',
                      detail: 'Waiting for prices',
                    },
                    {
                      name: 'notify',
                      depends_on: ['analytics', 'news'],
                      status: 'blocked',
                      detail: 'Waiting for analytics, news',
                    },
                  ]}
                />

                <AttemptTimeline
                  task={{ state: 'succeeded', attempt_count: 3, run_at: ago(24_000) }}
                  attempts={SAMPLE_ATTEMPTS}
                  onSelect={(id) => toast.info(`Selected ${id}`, 'In the app this opens the full response dialog.')}
                />

                <div className="grid gap-6 lg:grid-cols-2">
                  <div className="flex flex-col gap-2">
                    <ChartSkeleton bars={24} />
                    <ChartAxis ticks={['Thu 10:00', 'Thu 22:00', 'now']} />
                  </div>
                  <div className="flex flex-col gap-2">
                    <ChartEmpty
                      bars={24}
                      title="No tasks created in the last 24h"
                      hint="Tasks you enqueue show up here, stacked by queue."
                      action={{ label: 'Show the last 7 days', onClick: () => toast.info('Switched range to 7d') }}
                    />
                    <ChartAxis ticks={['Thu 10:00', 'Thu 22:00', 'now']} />
                  </div>
                </div>

                <EmptyState
                  icon={CircleCheck}
                  tone="success"
                  title="Nothing failing"
                  hint="Failed tasks and schedule runs show up here, grouped by the error they ended with."
                />

                <div className="flex flex-wrap gap-2 pt-2">
                  <Button onClick={() => setSheetOpen(true)}>
                    <PanelRight />
                    Open slide-over Sheet
                  </Button>
                  <Button variant="outline" onClick={() => setDialogOpen(true)}>
                    <SquareStack />
                    Open Dialog
                  </Button>
                </div>

                <Sheet open={sheetOpen} onOpenChange={setSheetOpen}>
                  <SheetContent aria-label="Sample inspector">
                    <div className="flex items-center gap-2 border-b border-border px-5 py-3.5 pr-12">
                      <SheetTitle className="font-mono text-xs font-medium">task_01J9ZK3M5Q8R2T4V6W8X0Y2Z4A</SheetTitle>
                      <TaskStateBadge state="succeeded" />
                    </div>
                    <div className="flex flex-1 flex-col gap-5 overflow-y-auto p-5">
                      <p className="text-sm text-muted-foreground">
                        Right-side slide-over sheets let operators inspect tasks without leaving their filtered list.
                      </p>
                      <StatStrip className="grid-cols-3">
                        <StatCard label="Attempts" value="3" detail="max 5" />
                        <StatCard label="Last status" value={<StatusCode code={200} />} detail="success" />
                        <StatCard label="Total" value="15.1s" detail="from enqueue" />
                      </StatStrip>
                      <AttemptTimeline
                        task={{ state: 'succeeded', attempt_count: 3, run_at: ago(24_000) }}
                        attempts={SAMPLE_ATTEMPTS}
                        onSelect={() => {}}
                      />
                    </div>
                  </SheetContent>
                </Sheet>

                <Dialog open={dialogOpen} onOpenChange={setDialogOpen}>
                  <DialogContent className="w-[min(32rem,calc(100vw-2rem))]">
                    <DialogTitle className="text-base font-medium">Dialog specimen</DialogTitle>
                    <p className="text-sm text-muted-foreground">
                      Centered modal over a softly dimmed backdrop for forms, attempt responses, and shortcuts.
                    </p>
                    <div className="flex justify-end gap-2 pt-2">
                      <Button variant="ghost" onClick={() => setDialogOpen(false)}>
                        Cancel
                      </Button>
                      <Button variant="default" onClick={() => setDialogOpen(false)}>
                        Done
                      </Button>
                    </div>
                  </DialogContent>
                </Dialog>
              </Section>
            </main>
          </div>
        </div>
      </div>
    </div>
  );
}

function Section({
  id,
  index,
  title,
  description,
  first = false,
  children,
}: {
  id: string;
  index: string;
  title: string;
  description?: string;
  first?: boolean;
  children: ReactNode;
}) {
  return (
    <section id={id} className={cn('flex min-w-0 scroll-mt-6 flex-col gap-5', first ? 'pb-10' : 'py-10')}>
      <div className="flex flex-col gap-1">
        <div className="flex items-center gap-2">
          <span className="font-mono text-xs text-primary">{index}</span>
          <h2 className="text-base font-medium">{title}</h2>
        </div>
        {description && <p className="max-w-2xl text-xs text-muted-foreground">{description}</p>}
      </div>
      {children}
    </section>
  );
}

/** Compact mineral pigment card inspired by traditional Japanese color specimens. */
function PigmentCard({ pigment: p }: { pigment: PigmentFamily }) {
  const gradient = `linear-gradient(180deg, ${p.stops.map((s) => `${s.hex} ${s.at}`).join(', ')})`;
  const darkHeader = p.name === 'Sumi' || p.name === 'Ruri';
  return (
    <div className="flex flex-col overflow-hidden rounded-lg border border-border bg-card">
      <div className="relative flex h-28 flex-col justify-between p-3" style={{ backgroundImage: gradient }}>
        <div className={cn('flex items-start justify-between text-xs', darkHeader ? 'text-white/90' : 'text-black/80')}>
          <div className="flex flex-col">
            <span className="text-sm font-medium">{p.name}</span>
            <span className="text-[11px] opacity-75">{p.meaning}</span>
          </div>
          <span className="text-sm opacity-75">{p.kanji}</span>
        </div>
        <div className="flex items-center gap-1">
          {p.stops.map((s) => (
            <span
              key={s.at}
              title={`${s.hex} (${s.at})`}
              className="h-1.5 flex-1 rounded-full border border-black/10"
              style={{ backgroundColor: s.hex }}
            />
          ))}
        </div>
      </div>
      <div className="flex items-center justify-between border-t border-border px-2.5 py-1.5 text-[11px]">
        <span className="text-muted-foreground">{p.role}</span>
        <span className="font-mono text-faint">{p.stops[1].hex}</span>
      </div>
    </div>
  );
}

function SwatchGroup({
  label,
  items,
  onCopy,
  showTint = false,
}: {
  label: string;
  items: { token: string; role: string }[];
  onCopy: (token: string) => void;
  showTint?: boolean;
}) {
  return (
    <div className="flex flex-col gap-2">
      <span className="text-xs text-muted-foreground">{label}</span>
      <div className="grid grid-cols-2 gap-3 sm:grid-cols-3 md:grid-cols-4">
        {items.map(({ token, role }) => (
          <button
            key={token}
            type="button"
            onClick={() => onCopy(token)}
            title={`Click to copy var(--${token})`}
            className="group flex cursor-pointer flex-col overflow-hidden rounded-lg border border-border bg-surface text-left transition-colors hover:border-input"
          >
            <div className="relative h-11 w-full border-b border-border" style={{ background: `var(--${token})` }}>
              {showTint && (
                <span
                  className="absolute right-1.5 bottom-1.5 rounded-xs px-1.5 py-0.5 font-mono text-[10px]"
                  style={{
                    background: `color-mix(in oklch, var(--${token}) 14%, var(--surface))`,
                    color: `var(--${token})`,
                  }}
                >
                  /12
                </span>
              )}
            </div>
            <div className="flex flex-col gap-0.5 px-2.5 py-2">
              <span className="truncate font-mono text-xs text-foreground group-hover:text-primary">{token}</span>
              <span className="truncate text-[11px] text-faint">{role}</span>
            </div>
          </button>
        ))}
      </div>
    </div>
  );
}

function ControlRow({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="grid items-center gap-3 px-4 py-3.5 sm:grid-cols-[6.5rem_1fr]">
      <span className="text-xs text-faint">{label}</span>
      <div className="flex min-w-0 flex-wrap items-center gap-2">{children}</div>
    </div>
  );
}

function BadgeRow({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="flex flex-wrap items-center gap-2">
      <span className="w-24 shrink-0 text-xs text-faint">{label}</span>
      {children}
    </div>
  );
}
