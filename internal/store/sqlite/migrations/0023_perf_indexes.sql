-- Auto-paused queues ordered by next_probe_at, for the dispatcher's NextRunAt query.
CREATE INDEX queues_next_probe ON queues (next_probe_at)
    WHERE auto_paused_at IS NOT NULL AND NOT paused;

-- Running workflow runs started by a schedule, for FireSchedule's overlap check.
CREATE INDEX workflow_runs_schedule_running ON workflow_runs (workspace_id, schedule_run_id)
    WHERE status = 'running' AND schedule_run_id IS NOT NULL;
