import { useState } from 'react';
import { keepPreviousData, useInfiniteQuery, useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Pause, Pencil, Play, Trash2 } from 'lucide-react';
import { Link, useNavigate, useParams, useSearchParams } from 'react-router';
import {
  deleteScheduleMutation,
  getScheduleOptions,
  listRunsInfiniteOptions,
  listRunsOptions,
  pauseScheduleMutation,
  resumeScheduleMutation,
  triggerScheduleMutation,
} from '../../api/@tanstack/react-query.gen';
import type { ListRunsData, RunState, Schedule } from '../../api';
import { CodePanel } from '../../components/CodePanel';
import { HttpPanel } from '../../components/HttpPanel';
import { ConfirmItem, MoreActions } from '../../components/MoreActions';
import { LastResult } from '../../components/LastResult';
import { TaskStateBadge } from '../../components/states';
import { PageHeader } from '../../components/PageHeader';
import { InlineFields } from '../../components/InlineFields';
import { ErrorText, Muted } from '../../components/QueryState';
import { RelativeTime } from '../../components/RelativeTime';
import { Section } from '../../components/Section';
import { StatCard, StatStrip } from '../../components/StatCard';
import { errorMessage, LIVE } from '../../lib/api';
import { describeCron } from '../../lib/cron';
import { formatDate, formatSeconds } from '../../lib/format';
import { useFromHere } from '../../lib/from';
import { formatRunsPerMonth, useRunsPerMonth } from '../../hooks/useRunsPerMonth';
import { Badge } from '../../primitives/badge';
import { Button } from '../../primitives/button';
import { Tabs, TabsList, TabsTab } from '../../primitives/tabs';
import { useToast } from '../../hooks/useToast';
import { EditSchedule } from './EditSchedule';
import { RecentRuns } from './RecentRuns';
import { runPaging } from '../../lib/runs';
import { RunTable } from './RunTable';
import { PAGE_SIZE } from '../../hooks/useListPage';

const STATES: (RunState | 'all')[] = ['all', 'pending', 'running', 'succeeded', 'failed', 'skipped', 'cancelled'];

export function SchedulePage() {
  const name = useParams().schedule!;
  const {
    data: schedule,
    error,
    isPending,
  } = useQuery({
    ...getScheduleOptions({ path: { schedule: name } }),
    ...LIVE,
  });

  if (isPending) return <Muted>Loading…</Muted>;
  if (error) return <ErrorText error={error} />;

  return (
    <>
      {/* What the schedule is set to sits with the title; below it, how it's doing. */}
      <div className="flex flex-col gap-3">
        <PageHeader
          title={schedule.name}
          description={
            <span className="flex flex-wrap items-baseline gap-x-2">
              <span className="text-foreground">{describeCron(schedule.cron) ?? 'Custom timetable'}</span>
              <span className="font-mono text-xs">
                {schedule.cron} · {schedule.timezone}
              </span>
              <RunsPerMonth schedule={schedule} />
            </span>
          }
          badge={schedule.paused && <Badge variant="warning">paused</Badge>}
        >
          <ScheduleActions schedule={schedule} />
        </PageHeader>
        <InlineFields
          items={[
            { label: 'Max attempts', value: schedule.max_attempts },
            {
              label: 'Backoff',
              value: `${formatSeconds(schedule.min_backoff_seconds)} → ${formatSeconds(schedule.max_backoff_seconds)}, ×${schedule.backoff_multiplier}`,
            },
            { label: 'Timeout', value: formatSeconds(schedule.timeout_seconds) },
            { label: 'Retry 4xx', value: schedule.retry_on_4xx ? 'yes' : 'only 408 and 429', prose: true },
            {
              label: 'If still running',
              value: schedule.overlap === 'skip' ? 'skip the slot' : 'run alongside',
              prose: true,
            },
            {
              label: 'If missed',
              value: schedule.missed === 'skip' ? 'skip, record it' : 'catch up once',
              prose: true,
            },
            {
              label: 'Callback',
              value: schedule.on_complete ? schedule.on_complete.url : <span className="text-faint">none</span>,
            },
          ]}
        />
      </div>
      <Overview schedule={schedule} />
      <div className="grid gap-8 md:grid-cols-[minmax(0,2fr)_minmax(0,1fr)]">
        <Request schedule={schedule} />
        <Upcoming schedule={schedule} />
      </div>
      <Runs schedule={schedule.name} callback={schedule.on_complete !== undefined} />
    </>
  );
}

/** When it runs next, how the last run went, and the latest dozen at a glance. */
function Overview({ schedule }: { schedule: Schedule }) {
  const { data } = useQuery({
    ...listRunsOptions({ query: { schedule: schedule.name, limit: 12 } }),
    ...LIVE,
  });
  const runs = data?.runs;
  const last = runs?.[0];
  const count = (state: RunState) => runs?.filter((r) => r.state === state).length ?? 0;
  const tally = (['succeeded', 'failed', 'skipped'] as const)
    .filter((s) => count(s) > 0)
    .map((s) => `${count(s)} ${s}`)
    .join(' · ');

  return (
    <StatStrip className="grid-cols-1 sm:grid-cols-3">
      <StatCard
        label="Next run"
        value={
          schedule.next_run_at ? (
            <RelativeTime iso={schedule.next_run_at} />
          ) : (
            <span className="text-warning">paused</span>
          )
        }
        detail={schedule.next_run_at ? formatDate(schedule.next_run_at, { seconds: false }) : 'resume it to run again'}
      />
      <StatCard
        label="Last run"
        value={
          last ? (
            // A state is a word, not a number: a badge, at the height of the mono values beside it.
            <span className="flex h-7 items-center gap-2 font-sans text-sm">
              <TaskStateBadge state={last.state} />
              <span className="text-muted-foreground">
                <RelativeTime iso={last.finished_at ?? last.created_at} />
              </span>
            </span>
          ) : (
            <span className="text-faint">—</span>
          )
        }
        detail={last ? <LastResult result={last} /> : runs ? 'no runs yet' : undefined}
        to={last ? `/runs/${last.id}` : undefined}
      />
      <StatCard
        label="Recent runs"
        value={
          <div className="flex h-7 items-center">
            <RecentRuns runs={runs} />
          </div>
        }
        detail={tally || undefined}
      />
    </StatStrip>
  );
}

function ScheduleActions({ schedule }: { schedule: Schedule }) {
  const qc = useQueryClient();
  const toast = useToast();
  const onSuccess = () => qc.invalidateQueries();
  const pause = useMutation({
    ...pauseScheduleMutation(),
    onSuccess: () => {
      toast.show({ title: `Paused ${schedule.name}` });
      return onSuccess();
    },
    onError: (err) => toast.error('Could not pause schedule', errorMessage(err)),
  });
  const resume = useMutation({
    ...resumeScheduleMutation(),
    onSuccess: () => {
      toast.show({ title: `Resumed ${schedule.name}` });
      return onSuccess();
    },
    onError: (err) => toast.error('Could not resume schedule', errorMessage(err)),
  });
  const from = useFromHere();
  const trigger = useMutation({
    ...triggerScheduleMutation(),
    onSuccess: (run) => {
      toast.show({
        title: 'Run started',
        description: (
          <Link to={`/runs/${run.id}`} state={from} className="font-mono underline underline-offset-4">
            {run.id}
          </Link>
        ),
      });
      return onSuccess();
    },
    onError: (err) => toast.error('Could not start a run', errorMessage(err)),
  });
  const navigate = useNavigate();
  const remove = useMutation({
    ...deleteScheduleMutation(),
    onSuccess: () => {
      toast.show({ title: `Deleted ${schedule.name}` });
      // Leave first, so the page doesn't refetch a schedule that's gone.
      navigate('/schedules', { replace: true });
      return qc.invalidateQueries();
    },
    onError: (err) => toast.error('Could not delete schedule', errorMessage(err)),
  });
  const path = { path: { schedule: schedule.name } };
  const [editing, setEditing] = useState(false);

  return (
    <>
      <Button variant="ghost" size="sm" onClick={() => setEditing(true)}>
        <Pencil />
        Edit
      </Button>
      <EditSchedule schedule={schedule} open={editing} onClose={() => setEditing(false)} />
      {schedule.paused ? (
        <Button variant="ghost" size="sm" onClick={() => resume.mutate(path)} disabled={resume.isPending}>
          <Play />
          Resume
        </Button>
      ) : (
        <Button variant="ghost" size="sm" onClick={() => pause.mutate(path)} disabled={pause.isPending}>
          <Pause />
          Pause
        </Button>
      )}
      <Button
        title="Call the endpoint now, outside the timetable. Works while paused, and doesn't move the next run."
        onClick={() => trigger.mutate(path)}
        disabled={trigger.isPending}
      >
        <Play />
        Run now
      </Button>
      <MoreActions label="More schedule actions">
        <ConfirmItem
          icon={<Trash2 />}
          title="Delete the schedule and all its runs. A run in flight finishes, but its result isn't recorded."
          confirmLabel="Delete schedule and runs?"
          onConfirm={() => remove.mutate(path)}
        >
          Delete schedule
        </ConfirmItem>
      </MoreActions>
    </>
  );
}

/** How often it runs, as a month's count: one every minute is 43,200. */
function RunsPerMonth({ schedule }: { schedule: Schedule }) {
  const n = useRunsPerMonth(schedule.cron, schedule.timezone);
  if (n === undefined) return null;
  return (
    <span className="text-xs text-faint" title="Runs in the next 30 days">
      {formatRunsPerMonth(n)}
    </span>
  );
}

/** The next slots, so a cron expression can be checked at a glance. */
function Upcoming({ schedule }: { schedule: Schedule }) {
  return (
    <Section title={schedule.paused ? 'Upcoming, if resumed now' : 'Upcoming'}>
      <ol className="flex flex-col gap-1.5">
        {(schedule.next_runs_if_resumed ?? schedule.next_runs).map((t) => (
          <li key={t} className="flex items-center gap-3 text-sm">
            <span className="w-36 font-mono text-xs">{formatDate(t, { seconds: false })}</span>
            <span className="text-xs text-muted-foreground">
              <RelativeTime iso={t} />
            </span>
          </li>
        ))}
      </ol>
      <p className="text-xs text-faint">Times are shown in your browser's timezone.</p>
    </Section>
  );
}

function Request({ schedule: s }: { schedule: Schedule }) {
  if (s.workflow) return <StartsWorkflow schedule={s} workflow={s.workflow} />;
  return (
    <Section title="Request">
      <HttpPanel method={s.method} url={s.url} headers={s.headers} payload={s.payload} body={s.body} />
      <p className="text-xs text-faint">
        Each run also gets Workly-Run-Id, Workly-Schedule, Workly-Scheduled-For and a signature.
      </p>
    </Section>
  );
}

function Runs({ schedule, callback }: { schedule: string; callback: boolean }) {
  const [params, setParams] = useSearchParams();
  const state = (params.get('state') ?? 'all') as RunState | 'all';
  const query: ListRunsData['query'] =
    state === 'all' ? { schedule, limit: PAGE_SIZE } : { schedule, state, limit: PAGE_SIZE };
  const pages = useInfiniteQuery({
    ...listRunsInfiniteOptions({ query }),
    ...runPaging,
    ...LIVE,
    placeholderData: keepPreviousData,
  });

  return (
    <Section title="Runs">
      <Tabs
        value={state}
        onValueChange={(value) => {
          const next = new URLSearchParams(params);
          if (value === 'all') next.delete('state');
          else next.set('state', String(value));
          setParams(next, { replace: true });
        }}
      >
        <TabsList>
          {STATES.map((s) => (
            <TabsTab key={s} value={s}>
              {s === 'all' ? 'All' : s.charAt(0).toUpperCase() + s.slice(1)}
            </TabsTab>
          ))}
        </TabsList>
      </Tabs>
      <RunTable pages={pages} callback={callback} empty={state === 'all' ? 'No runs yet.' : `No ${state} runs.`} />
    </Section>
  );
}

/** A schedule that starts a workflow run instead of calling a URL. */
function StartsWorkflow({ schedule: s, workflow }: { schedule: Schedule; workflow: string }) {
  const input = s.payload !== undefined ? JSON.stringify(s.payload, null, 2) : undefined;
  return (
    <Section title="Starts">
      <CodePanel
        title={
          <span>
            A run of workflow{' '}
            <Link
              to={`/workflows/${encodeURIComponent(workflow)}`}
              className="font-mono text-foreground hover:underline"
            >
              {workflow}
            </Link>
            {input !== undefined && ', with this input'}
          </span>
        }
        code={input}
        lang={input !== undefined ? 'json' : undefined}
        copy={input}
      />
      <p className="text-xs text-faint">
        A run succeeds once the workflow run has started; how the workflow went is on the workflow run's page.
      </p>
    </Section>
  );
}
