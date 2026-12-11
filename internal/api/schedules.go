package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/worklydev/workly/internal/cron"
	"github.com/worklydev/workly/internal/store"
)

func scheduleNotFound(name string) error {
	return &apiError{http.StatusNotFound, "schedule_not_found", fmt.Sprintf("schedule %q does not exist", name)}
}

func runNotFound(id string) error {
	return &apiError{http.StatusNotFound, "run_not_found", fmt.Sprintf("run %q does not exist", id)}
}

// nextRunsShown is how many upcoming slots a schedule lists.
const nextRunsShown = 5

// parseSchedule parses a schedule's cron expression and timezone.
func parseSchedule(expr, tz string) (cron.Schedule, *time.Location, error) {
	c, err := cron.Parse(expr)
	if err != nil {
		return c, nil, invalid("cron: %v", err)
	}
	loc, err := cron.LoadLocation(tz)
	if err != nil {
		return c, nil, invalid("timezone: %v", err)
	}
	return c, loc, nil
}

// scheduleConfig applies defaults to omitted fields and checks bounds.
func scheduleConfig(in ScheduleConfig, maxBody int64) (store.ScheduleConfig, cron.Schedule, *time.Location, error) {
	cfg := store.DefaultScheduleConfig()
	cfg.Cron = strings.TrimSpace(in.Cron)
	if in.Timezone != nil {
		cfg.Timezone = *in.Timezone
	}
	c, loc, err := parseSchedule(cfg.Cron, cfg.Timezone)
	if err != nil {
		return cfg, c, nil, err
	}
	if in.Workflow != nil {
		// The payload is the workflow run's input; there is no request.
		switch {
		case in.Url != nil:
			return cfg, c, nil, invalid("use either url or workflow, not both")
		case in.Method != nil || in.Headers != nil || in.Body != nil || in.ContentType != nil:
			return cfg, c, nil, invalid("a schedule that starts a workflow takes only a payload, as the run's input")
		}
		if err := validateName("workflow", *in.Workflow); err != nil {
			return cfg, c, nil, err
		}
		cfg.Workflow, cfg.Headers = *in.Workflow, map[string]string{}
		if in.Payload != nil && string(*in.Payload) != "null" {
			if int64(len(*in.Payload)) > maxBody {
				return cfg, c, nil, payloadTooLarge(maxBody)
			}
			cfg.Body = *in.Payload
			cfg.Headers["Content-Type"] = "application/json"
		}
	} else {
		if in.Url == nil {
			return cfg, c, nil, invalid("a schedule needs a url, or a workflow to start")
		}
		r, err := validateRequest(request{*in.Url, in.Method, in.Headers, in.Payload, in.Body, in.ContentType}, maxBody)
		if err != nil {
			return cfg, c, nil, err
		}
		cfg.Method, cfg.URL, cfg.Headers, cfg.Body = r.method, r.url, r.headers, r.body
	}

	if in.TimeoutSeconds != nil {
		d, ok := parseDuration(*in.TimeoutSeconds)
		if !ok {
			return cfg, c, nil, invalid("timeout_seconds must be between %d and %d", int(minTimeout.Seconds()), int(maxTimeout.Seconds()))
		}
		cfg.Timeout = d
	}
	if in.MaxAttempts != nil {
		cfg.MaxAttempts = *in.MaxAttempts
	}
	if in.MinBackoffSeconds != nil {
		d, ok := parseDuration(*in.MinBackoffSeconds)
		if !ok {
			return cfg, c, nil, invalid("min_backoff_seconds is out of range")
		}
		cfg.MinBackoff = d
	}
	if in.MaxBackoffSeconds != nil {
		d, ok := parseDuration(*in.MaxBackoffSeconds)
		if !ok {
			return cfg, c, nil, invalid("max_backoff_seconds is out of range")
		}
		cfg.MaxBackoff = d
	}
	if in.BackoffMultiplier != nil {
		cfg.BackoffMultiplier = *in.BackoffMultiplier
	}
	if in.RetryOn4xx != nil {
		cfg.RetryOn4xx = *in.RetryOn4xx
	}
	if in.Overlap != nil {
		cfg.Overlap = store.OverlapPolicy(*in.Overlap)
	}
	if in.Missed != nil {
		cfg.Missed = store.MissedPolicy(*in.Missed)
	}
	if cfg.OnComplete, err = validateCallback(in.OnComplete, maxBody); err != nil {
		return cfg, c, nil, err
	}

	switch {
	case cfg.Timeout < minTimeout || cfg.Timeout > maxTimeout:
		return cfg, c, nil, invalid("timeout_seconds must be between %d and %d", int(minTimeout.Seconds()), int(maxTimeout.Seconds()))
	case cfg.MaxAttempts < 1 || cfg.MaxAttempts > maxAttemptsLimit:
		return cfg, c, nil, invalid("max_attempts must be between 1 and %d", maxAttemptsLimit)
	case cfg.MinBackoff < 0:
		return cfg, c, nil, invalid("min_backoff_seconds must not be negative")
	case cfg.MaxBackoff < cfg.MinBackoff:
		return cfg, c, nil, invalid("max_backoff_seconds must be at least min_backoff_seconds")
	case cfg.BackoffMultiplier < 1 || math.IsNaN(cfg.BackoffMultiplier) || math.IsInf(cfg.BackoffMultiplier, 0):
		return cfg, c, nil, invalid("backoff_multiplier must be at least 1")
	case cfg.Overlap != store.OverlapSkip && cfg.Overlap != store.OverlapAllow:
		return cfg, c, nil, invalid("overlap must be skip or allow")
	case cfg.Missed != store.MissedSkip && cfg.Missed != store.MissedCatchUp:
		return cfg, c, nil, invalid("missed must be skip or catch_up")
	}
	return cfg, c, loc, nil
}

func toSchedule(sc store.Schedule, now time.Time) Schedule {
	out := Schedule{
		Name:              sc.Name,
		Workflow:          optional(sc.Workflow),
		Cron:              sc.Cron,
		Timezone:          sc.Timezone,
		Method:            HTTPMethod(sc.Method),
		Url:               sc.URL,
		Headers:           sc.Headers,
		TimeoutSeconds:    seconds(sc.Timeout),
		MaxAttempts:       sc.MaxAttempts,
		MinBackoffSeconds: seconds(sc.MinBackoff),
		MaxBackoffSeconds: seconds(sc.MaxBackoff),
		BackoffMultiplier: sc.BackoffMultiplier,
		RetryOn4xx:        sc.RetryOn4xx,
		Overlap:           OverlapPolicy(sc.Overlap),
		Missed:            MissedPolicy(sc.Missed),
		Paused:            sc.Paused,
		PausedAt:          sc.PausedAt,
		NextRunAt:         sc.NextRunAt,
		NextRuns:          []time.Time{},
		CreatedAt:         sc.CreatedAt,
		UpdatedAt:         sc.UpdatedAt,
		OnComplete:        toCallback(sc.OnComplete),
	}
	out.Payload, out.Body = bodyFields(sc.Headers, sc.Body)
	// A schedule saved by an older server can only fail to parse if its
	// zoneinfo went away; it then lists no upcoming slots.
	if c, loc, err := parseSchedule(sc.Cron, sc.Timezone); err == nil {
		var next []time.Time
		t := now
		if sc.NextRunAt != nil {
			next = append(next, *sc.NextRunAt)
			t = *sc.NextRunAt
		}
		for len(next) < nextRunsShown {
			if t = c.Next(t, loc); t.IsZero() {
				break
			}
			next = append(next, t)
		}
		// A paused schedule won't run at these times, so they're only what
		// would happen if it were resumed now.
		if sc.Paused && next != nil {
			out.NextRunsIfResumed = &next
		} else if !sc.Paused && next != nil {
			out.NextRuns = next
		}
	}
	if l := sc.LastRun; l != nil {
		out.LastRun = &LastRun{
			Id:           l.ID,
			State:        RunState(l.State),
			Trigger:      RunTrigger(l.Trigger),
			ScheduledFor: l.ScheduledFor,
			FinishedAt:   l.FinishedAt,
			LastStatus:   l.LastStatus,
			LastError:    optional(l.LastError),
		}
		out.LastRun.WorkflowRunId = optional(l.WorkflowRunID)
		if l.WorkflowRunStatus != "" {
			status := WorkflowRunStatus(l.WorkflowRunStatus)
			out.LastRun.WorkflowRunStatus = &status
		}
	}
	return out
}

func toRun(r store.Run) Run {
	out := Run{
		Id:            r.ID,
		Schedule:      r.Schedule,
		State:         RunState(r.State),
		Trigger:       RunTrigger(r.Trigger),
		ScheduledFor:  r.ScheduledFor,
		Method:        HTTPMethod(r.Method),
		Url:           r.URL,
		Headers:       r.Headers,
		RunAt:         r.RunAt,
		AttemptCount:  r.AttemptCount,
		LastStatus:    r.LastStatus,
		LastError:     optional(r.LastError),
		CreatedAt:     r.CreatedAt,
		UpdatedAt:     r.UpdatedAt,
		FinishedAt:    r.FinishedAt,
		LastAttemptAt: r.LastAttemptAt,
		StartedAt:     r.StartedAt,
		RetriedAt:     r.RetriedAt,
	}
	out.CallbackTaskId = optional(r.CallbackTaskID)
	if r.CallbackState != "" {
		state := TaskState(r.CallbackState)
		out.CallbackState = &state
	}
	out.WorkflowRunId = optional(r.WorkflowRunID)
	if r.WorkflowRunStatus != "" {
		status := WorkflowRunStatus(r.WorkflowRunStatus)
		out.WorkflowRunStatus = &status
	}
	out.LastDurationMs = durationMillis(r.LastDuration)
	out.Payload, out.Body = bodyFields(r.Headers, r.Body)
	if r.SkipReason != "" {
		reason := SkipReason(r.SkipReason)
		out.SkipReason = &reason
	}
	if r.LastOutcome != "" {
		o := Outcome(r.LastOutcome)
		out.LastOutcome = &o
	}
	return out
}

// bodyFields returns a body as JSON payload or text, as tasks show it.
func bodyFields(headers map[string]string, body []byte) (*json.RawMessage, *string) {
	if len(body) == 0 {
		return nil, nil
	}
	if isJSON(headers) && json.Valid(body) {
		raw := json.RawMessage(body)
		return &raw, nil
	}
	text := string(body)
	return nil, &text
}

func (h Handlers) ListSchedules(ctx context.Context, _ ListSchedulesRequestObject) (ListSchedulesResponseObject, error) {
	schedules, err := h.Store.ListSchedules(ctx, workspaceID(ctx))
	if err != nil {
		return nil, err
	}
	now := time.Now()
	out := ListSchedules200JSONResponse{Schedules: make([]Schedule, len(schedules))}
	for i, sc := range schedules {
		out.Schedules[i] = toSchedule(sc, now)
	}
	return out, nil
}

func (h Handlers) GetSchedule(ctx context.Context, req GetScheduleRequestObject) (GetScheduleResponseObject, error) {
	sc, err := h.Store.GetSchedule(ctx, workspaceID(ctx), req.Schedule)
	if errors.Is(err, store.ErrNotFound) {
		return nil, scheduleNotFound(req.Schedule)
	}
	if err != nil {
		return nil, err
	}
	return GetSchedule200JSONResponse(toSchedule(sc, time.Now())), nil
}

func (h Handlers) PutSchedule(ctx context.Context, req PutScheduleRequestObject) (PutScheduleResponseObject, error) {
	if err := validateScheduleName(req.Schedule); err != nil {
		return nil, err
	}
	cfg, c, loc, err := scheduleConfig(*req.Body, h.MaxPayloadBytes)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	ws := workspaceID(ctx)
	if h.Admission != nil {
		old, err := h.Store.GetSchedule(ctx, ws, req.Schedule)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return nil, err
		}
		adm := ScheduleAdmission{Name: req.Schedule, Exists: err == nil, Interval: shortestInterval(c, loc, now)}
		if adm.Exists {
			// A stored timetable parsed when it was saved; if it no longer
			// does, there's no previous interval to keep.
			if oc, oloc, err := parseSchedule(old.Cron, old.Timezone); err == nil {
				adm.PreviousInterval = shortestInterval(oc, oloc, now)
			}
		}
		if err := h.Admission.AdmitSchedule(ctx, ws, adm); err != nil {
			return nil, err
		}
	}
	if cfg.Workflow != "" {
		if _, err := h.Store.GetWorkflow(ctx, ws, cfg.Workflow); errors.Is(err, store.ErrNotFound) {
			return nil, workflowNotFound(cfg.Workflow)
		} else if err != nil {
			return nil, err
		}
	}
	sc, created, err := h.Store.PutSchedule(ctx, ws, req.Schedule, cfg, c.Next(now, loc))
	if err != nil {
		return nil, err
	}
	if created {
		return PutSchedule201JSONResponse(toSchedule(sc, now)), nil
	}
	return PutSchedule200JSONResponse(toSchedule(sc, now)), nil
}

func (h Handlers) DeleteSchedule(ctx context.Context, req DeleteScheduleRequestObject) (DeleteScheduleResponseObject, error) {
	err := h.Store.DeleteSchedule(ctx, workspaceID(ctx), req.Schedule)
	if errors.Is(err, store.ErrNotFound) {
		return nil, scheduleNotFound(req.Schedule)
	}
	if err != nil {
		return nil, err
	}
	return DeleteSchedule204Response{}, nil
}

func (h Handlers) PauseSchedule(ctx context.Context, req PauseScheduleRequestObject) (PauseScheduleResponseObject, error) {
	sc, err := h.Store.SetSchedulePaused(ctx, workspaceID(ctx), req.Schedule, true, time.Time{})
	if errors.Is(err, store.ErrNotFound) {
		return nil, scheduleNotFound(req.Schedule)
	}
	if err != nil {
		return nil, err
	}
	return PauseSchedule200JSONResponse(toSchedule(sc, time.Now())), nil
}

func (h Handlers) ResumeSchedule(ctx context.Context, req ResumeScheduleRequestObject) (ResumeScheduleResponseObject, error) {
	ws := workspaceID(ctx)
	sc, err := h.Store.GetSchedule(ctx, ws, req.Schedule)
	if errors.Is(err, store.ErrNotFound) {
		return nil, scheduleNotFound(req.Schedule)
	}
	if err != nil {
		return nil, err
	}
	c, loc, err := parseSchedule(sc.Cron, sc.Timezone)
	if err != nil {
		return nil, err
	}
	// Slots that passed while paused aren't run.
	now := time.Now()
	sc, err = h.Store.SetSchedulePaused(ctx, ws, req.Schedule, false, c.Next(now, loc))
	if errors.Is(err, store.ErrNotFound) {
		return nil, scheduleNotFound(req.Schedule)
	}
	if err != nil {
		return nil, err
	}
	return ResumeSchedule200JSONResponse(toSchedule(sc, now)), nil
}

func (h Handlers) TriggerSchedule(ctx context.Context, req TriggerScheduleRequestObject) (TriggerScheduleResponseObject, error) {
	ws := workspaceID(ctx)
	if h.Admission != nil {
		sc, err := h.Store.GetSchedule(ctx, ws, req.Schedule)
		if errors.Is(err, store.ErrNotFound) {
			return nil, scheduleNotFound(req.Schedule)
		}
		if err != nil {
			return nil, err
		}
		count := 1
		if sc.Workflow != "" {
			if w, err := h.Store.GetWorkflow(ctx, ws, sc.Workflow); err == nil && len(w.Steps) > 0 {
				count = len(w.Steps)
			} else if err != nil && !errors.Is(err, store.ErrNotFound) {
				return nil, err
			}
		}
		if err := h.Admission.AdmitTasks(ctx, ws, count); err != nil {
			return nil, err
		}
	}
	r, err := h.Store.TriggerSchedule(ctx, ws, req.Schedule, time.Now())
	if errors.Is(err, store.ErrNotFound) {
		return nil, scheduleNotFound(req.Schedule)
	}
	if err != nil {
		return nil, err
	}
	return TriggerSchedule201JSONResponse(toRun(r)), nil
}

func (h Handlers) ListRuns(ctx context.Context, req ListRunsRequestObject) (ListRunsResponseObject, error) {
	ws := workspaceID(ctx)
	p := req.Params
	f := store.RunFilter{Limit: 50}
	if p.Limit != nil {
		if *p.Limit < 1 || *p.Limit > 200 {
			return nil, invalid("limit must be between 1 and 200")
		}
		f.Limit = *p.Limit
	}
	if p.State != nil {
		switch s := store.RunState(*p.State); s {
		case store.RunPending, store.RunRunning, store.RunSucceeded, store.RunFailed, store.RunCancelled, store.RunSkipped:
			f.State = s
		default:
			return nil, invalid("unknown state %q", *p.State)
		}
	}
	if p.Cursor != nil {
		f.Cursor = *p.Cursor
	}
	if p.Schedule != nil {
		f.Schedule = *p.Schedule
		// Distinguish a schedule with no runs from a missing one.
		if _, err := h.Store.GetSchedule(ctx, ws, f.Schedule); errors.Is(err, store.ErrNotFound) {
			return nil, scheduleNotFound(f.Schedule)
		} else if err != nil {
			return nil, err
		}
	}
	runs, cursor, err := h.Store.ListRuns(ctx, ws, f)
	if errors.Is(err, store.ErrInvalidCursor) {
		return nil, invalid("cursor is not valid")
	}
	if err != nil {
		return nil, err
	}
	out := ListRuns200JSONResponse{Runs: make([]Run, len(runs)), NextCursor: optional(cursor)}
	for i, r := range runs {
		out.Runs[i] = toRun(r)
	}
	return out, nil
}

func (h Handlers) GetRun(ctx context.Context, req GetRunRequestObject) (GetRunResponseObject, error) {
	r, err := h.Store.GetRun(ctx, workspaceID(ctx), req.Id)
	if errors.Is(err, store.ErrNotFound) {
		return nil, runNotFound(req.Id)
	}
	if err != nil {
		return nil, err
	}
	return GetRun200JSONResponse(toRun(r)), nil
}

func (h Handlers) ListRunAttempts(ctx context.Context, req ListRunAttemptsRequestObject) (ListRunAttemptsResponseObject, error) {
	ws := workspaceID(ctx)
	if _, err := h.Store.GetRun(ctx, ws, req.Id); errors.Is(err, store.ErrNotFound) {
		return nil, runNotFound(req.Id)
	} else if err != nil {
		return nil, err
	}
	attempts, err := h.Store.ListRunAttempts(ctx, ws, req.Id)
	if err != nil {
		return nil, err
	}
	out := ListRunAttempts200JSONResponse{Attempts: make([]Attempt, len(attempts))}
	for i, a := range attempts {
		out.Attempts[i] = toAttempt(a)
	}
	return out, nil
}

func (h Handlers) GetRunDelivery(ctx context.Context, req GetRunDeliveryRequestObject) (GetRunDeliveryResponseObject, error) {
	r, err := h.Store.GetRun(ctx, workspaceID(ctx), req.Id)
	if errors.Is(err, store.ErrNotFound) {
		return nil, runNotFound(req.Id)
	}
	if err != nil {
		return nil, err
	}
	// As for tasks: the next attempt if one is to come, otherwise the latest.
	attempt := max(r.AttemptCount, 1)
	if r.State == store.RunPending || r.State == store.RunSkipped {
		attempt = r.AttemptCount + 1
	}
	out := GetRunDelivery200JSONResponse{
		Method:  HTTPMethod(r.Method),
		Url:     r.URL,
		Headers: map[string]string{},
		Body:    string(r.Body),
	}
	header, err := h.Signer.RunHeader(ctx, r, attempt, time.Now())
	if err != nil {
		return nil, err
	}
	for k, v := range header {
		out.Headers[k] = strings.Join(v, ", ")
	}
	return out, nil
}

func (h Handlers) CancelRun(ctx context.Context, req CancelRunRequestObject) (CancelRunResponseObject, error) {
	r, err := h.Store.CancelRun(ctx, workspaceID(ctx), req.Id)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return nil, runNotFound(req.Id)
	case errors.Is(err, store.ErrInvalidState):
		return nil, invalidState("run %q already %s and can't be cancelled", req.Id, r.State)
	case err != nil:
		return nil, err
	}
	return CancelRun200JSONResponse(toRun(r)), nil
}

func (h Handlers) RetryRun(ctx context.Context, req RetryRunRequestObject) (RetryRunResponseObject, error) {
	r, err := h.Store.RetryRun(ctx, workspaceID(ctx), req.Id)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return nil, runNotFound(req.Id)
	case errors.Is(err, store.ErrInvalidState):
		return nil, invalidState("run %q has an attempt in flight; retry it once the attempt finishes", req.Id)
	case err != nil:
		return nil, err
	}
	return RetryRun200JSONResponse(toRun(r)), nil
}

func (h Handlers) PreviewCron(ctx context.Context, req PreviewCronRequestObject) (PreviewCronResponseObject, error) {
	tz := "UTC"
	if req.Params.Timezone != nil && *req.Params.Timezone != "" {
		tz = *req.Params.Timezone
	}
	c, loc, err := parseSchedule(strings.TrimSpace(req.Params.Cron), tz)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	out := PreviewCron200JSONResponse{NextRuns: make([]time.Time, 0, nextRunsShown)}
	for t := now; len(out.NextRuns) < nextRunsShown; {
		t = c.Next(t, loc)
		out.NextRuns = append(out.NextRuns, t.UTC())
	}
	out.IntervalSeconds = int(shortestInterval(c, loc, now).Seconds())

	from, until := req.Params.From, req.Params.Until
	if (from == nil) != (until == nil) {
		return nil, invalid("from and until go together")
	}
	if from != nil {
		if !until.After(*from) || until.Sub(*from) > maxPreviewWindow {
			return nil, invalid("until must be after from, and at most 35 days later")
		}
		spans := cronSpans(c, loc, *from, *until)
		out.Spans = &spans
	}
	return out, nil
}

// maxPreviewWindow bounds the runs a preview lists: 35 days of a schedule
// running every minute is about 50,000 of them to step through.
const maxPreviewWindow = 35 * 24 * time.Hour

// cronSpans lists the runs in [from, until) as runs at a fixed interval:
// each run extends the current span if it comes one interval after its last.
func cronSpans(c cron.Schedule, loc *time.Location, from, until time.Time) []CronSpan {
	spans := []CronSpan{}
	var last time.Time
	for t := c.Next(from.Add(-time.Nanosecond), loc); !t.IsZero() && t.Before(until); t = c.Next(t, loc) {
		n := len(spans)
		switch {
		case n > 0 && spans[n-1].Count == 1:
			spans[n-1].EverySeconds = int(t.Sub(last).Seconds())
			spans[n-1].Count = 2
		case n > 0 && int(t.Sub(last).Seconds()) == spans[n-1].EverySeconds:
			spans[n-1].Count++
		default:
			spans = append(spans, CronSpan{Start: t.UTC(), Count: 1})
		}
		last = t
	}
	return spans
}
