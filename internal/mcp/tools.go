package mcp

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/worklydev/workly/internal/workspace"
)

type tool struct {
	Name        string         `json:"name"`
	Title       string         `json:"title"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
	Annotations annotations    `json:"annotations"`

	run func(ctx context.Context, api apiClient, args json.RawMessage) (any, error)
}

// annotations tell clients how careful to be: most auto-approve read-only
// tools and ask before the others.
type annotations struct {
	Title           string `json:"title,omitempty"`
	ReadOnlyHint    bool   `json:"readOnlyHint"`
	DestructiveHint bool   `json:"destructiveHint"`
	IdempotentHint  bool   `json:"idempotentHint"`
	// OpenWorldHint: the tool makes Workly call an endpoint, now (enqueue,
	// trigger, retry, resume) or on a timetable (update_schedule). Cancelling
	// and pausing only stop deliveries, so they aren't.
	OpenWorldHint bool `json:"openWorldHint"`
}

var readOnly = annotations{ReadOnlyHint: true, IdempotentHint: true}

// newTool builds a tool whose arguments decode into A. Arguments are checked
// against the schema first, so an error names the argument at fault, and
// unknown ones are rejected, so a misspelled filter isn't silently ignored.
func newTool[A any](name, title, description string, schema map[string]any, ann annotations,
	run func(ctx context.Context, api apiClient, args A) (any, error),
) *tool {
	ann.Title = title
	return &tool{
		Name: name, Title: title, Description: description, InputSchema: schema, Annotations: ann,
		run: func(ctx context.Context, api apiClient, raw json.RawMessage) (any, error) {
			if err := checkArguments(schema, raw); err != nil {
				return nil, argumentError{err}
			}
			var args A
			if len(raw) > 0 && string(raw) != "null" {
				dec := json.NewDecoder(bytes.NewReader(raw))
				dec.DisallowUnknownFields()
				if err := dec.Decode(&args); err != nil {
					return nil, argumentError{err}
				}
			}
			return run(ctx, api, args)
		},
	}
}

// checkArguments checks arguments against a tool's input schema: required
// ones are present, and each has the type, enum value and format the schema
// gives. Ranges are left to the API, whose messages name the field.
func checkArguments(schema map[string]any, raw json.RawMessage) error {
	args := map[string]json.RawMessage{}
	if len(raw) > 0 && string(raw) != "null" {
		if err := json.Unmarshal(raw, &args); err != nil {
			return errors.New("arguments must be a JSON object")
		}
	}
	properties, _ := schema["properties"].(map[string]any)
	required, _ := schema["required"].([]string)
	for _, k := range required {
		if v, ok := args[k]; !ok || string(v) == "null" || string(v) == `""` {
			return fmt.Errorf("%s is required", k)
		}
	}
	// Sorted, so the error is the same each time.
	keys := slices.Sorted(maps.Keys(args))
	for _, k := range keys {
		p, ok := properties[k].(map[string]any)
		if !ok {
			continue // decoding reports unknown arguments
		}
		v := args[k]
		got := jsonType(v)
		if got == "null" {
			// Some clients send null for arguments they leave out; decoding
			// treats it as absent.
			continue
		}
		if want, ok := p["type"].(string); ok && !typeMatches(want, got, v) {
			return fmt.Errorf("%s must be %s, not %s", k, article(want), got)
		}
		if types, ok := p["type"].([]string); ok && !slices.ContainsFunc(types, func(t string) bool { return typeMatches(t, got, v) }) {
			return fmt.Errorf("%s must be %s, not %s", k, article(types[0]), got)
		}
		var str string
		if got == "string" {
			_ = json.Unmarshal(v, &str)
		}
		if enum, ok := p["enum"].([]string); ok && got == "string" && !slices.Contains(enum, str) {
			return fmt.Errorf("%s must be one of %s, not %q", k, strings.Join(enum, ", "), str)
		}
		if p["format"] == "date-time" && got == "string" {
			if _, err := time.Parse(time.RFC3339Nano, str); err != nil {
				return fmt.Errorf("%s must be an RFC 3339 time such as 2026-01-02T15:04:05Z, not %q", k, str)
			}
		}
	}
	return nil
}

// jsonType is the JSON Schema type of a JSON value ("number" for any number).
func jsonType(v json.RawMessage) string {
	v = bytes.TrimSpace(v)
	if len(v) == 0 {
		return "null"
	}
	switch v[0] {
	case '"':
		return "string"
	case '{':
		return "object"
	case '[':
		return "array"
	case 't', 'f':
		return "boolean"
	case 'n':
		return "null"
	}
	return "number"
}

func typeMatches(want, got string, v json.RawMessage) bool {
	if want == "integer" {
		var n float64
		return got == "number" && json.Unmarshal(v, &n) == nil && n == math.Trunc(n)
	}
	return want == got
}

func article(typ string) string {
	switch typ {
	case "integer", "object", "array":
		return "an " + typ
	}
	return "a " + typ
}

type argumentError struct{ err error }

func (e argumentError) Error() string { return "invalid arguments: " + e.err.Error() }

// call runs a tool. Failures the agent can act on (bad arguments, API
// errors such as task_not_found) are tool results with isError, so the model
// sees them; only protocol problems are JSON-RPC errors.
func (s *server) call(r *http.Request, t *tool, args json.RawMessage) map[string]any {
	ctx := r.Context()
	start := time.Now()
	out, err := t.run(ctx, s.api, args)
	log := []any{"tool", t.Name, "duration_ms", time.Since(start).Milliseconds()}
	if err != nil {
		log = append(log, "error", err.Error())
	}
	s.opts.Logger.InfoContext(ctx, "mcp tool call", log...)

	if text, ok := out.(markdown); ok && err == nil {
		return map[string]any{"content": []any{textContent(string(text))}}
	}
	if err == nil {
		// Without HTML escaping, so URLs and curl commands read as they are
		// (& rather than \u0026).
		var b strings.Builder
		enc := json.NewEncoder(&b)
		enc.SetEscapeHTML(false)
		enc.SetIndent("", "  ")
		if err := enc.Encode(out); err != nil {
			s.opts.Logger.ErrorContext(ctx, "mcp result", "tool", t.Name, "err", err)
			return toolError("internal error")
		}
		return map[string]any{"content": []any{textContent(strings.TrimSuffix(b.String(), "\n"))}}
	}
	if e, ok := errors.AsType[argumentError](err); ok {
		return toolError(e.Error())
	}
	if e, ok := errors.AsType[*apiError](err); ok {
		return toolError(e.Error())
	}
	if errors.Is(err, context.Canceled) {
		return toolError("cancelled")
	}
	s.opts.Logger.ErrorContext(ctx, "mcp tool error", "tool", t.Name, "err", err)
	return toolError("internal error")
}

func toolError(message string) map[string]any {
	return map[string]any{"content": []any{textContent(message)}, "isError": true}
}

func textContent(text string) map[string]any { return map[string]any{"type": "text", "text": text} }

// Schema helpers: JSON Schema, as MCP clients expect for inputSchema.

func object(properties map[string]any, required ...string) map[string]any {
	s := map[string]any{"type": "object", "properties": properties, "additionalProperties": false}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

// nullable is a prop that also accepts null.
func nullable(typ, description string, extra ...any) map[string]any {
	p := prop(typ, description, extra...)
	p["type"] = []string{typ, "null"}
	return p
}

func prop(typ, description string, extra ...any) map[string]any {
	p := map[string]any{"type": typ, "description": description}
	for i := 0; i+1 < len(extra); i += 2 {
		p[extra[i].(string)] = extra[i+1]
	}
	return p
}

var (
	queueProp  = prop("string", "Queue name.")
	taskIDProp = prop("string", `Task ID, e.g. "task_01J9ZK3M5Q8R2T4V6W8X0Y2Z4A".`)
	timeProp   = func(d string) map[string]any { return prop("string", d+" RFC 3339.", "format", "date-time") }
	taskStates = []string{"pending", "running", "succeeded", "failed", "cancelled"}
)

func allTools() []*tool {
	return []*tool{
		listQueues, getQueue, listTasks, getTask, getTaskDelivery, waitForTask, listGroups, getGroup,
		listSchedules, getSchedule, listRuns, getRun, getRunDelivery, waitForRun,
		listWorkflows, getWorkflow, listWorkflowRuns, getWorkflowRun, getDocs,
		enqueueTask, retryTask, cancelTask, retryFailedTasks, cancelPendingTasks, pauseQueue, resumeQueue,
		updateQueuePolicy, deleteQueue,
		updateSchedule, triggerSchedule, pauseSchedule, resumeSchedule, retryRun, cancelRun, deleteSchedule,
		triggerWorkflow, cancelWorkflowRun, retryWorkflowRun, deleteWorkflow,
	}
}

// Read tools.

var listQueues = newTool("list_queues", "List queues",
	"All queues, each with whether it is paused by hand (paused) or paused itself after failures in a row (auto_paused, null if not: since, the error, failed probes and next_probe_at), its limits (rate_per_second, max_concurrency), its current work (stats: due now, scheduled for later including retries, running and failed task counts, and oldest_due_at, how far behind the queue is) and the last 24 hours (last_24h: tasks succeeded, failed and cancelled, and the median and 95th percentile duration of their latest attempt, p50_duration_ms and p95_duration_ms, taken over duration_samples attempts; with few samples they say little, and with none they are null). internal is true for Workly's own queues (_workflows delivers workflow steps, _callbacks callbacks); they fill up from workflows and on_complete rather than enqueue_task, can't be deleted, and pausing one holds up every workflow or callback. Use get_queue for the rest of the delivery policy and failures.",
	object(map[string]any{}), readOnly,
	func(ctx context.Context, api apiClient, _ struct{}) (any, error) {
		var out struct {
			Queues []map[string]any `json:"queues"`
		}
		if err := api.do(ctx, "GET", "/v1/queues", nil, nil, &out); err != nil {
			return nil, err
		}
		for i, q := range out.Queues {
			name, _ := q["name"].(string)
			day, err := lastDay(ctx, api, name)
			if err != nil {
				return nil, err
			}
			out.Queues[i] = queueOverview(q, day)
		}
		return out, nil
	})

// queueOverview is what list_queues shows of a queue: enough to tell whether
// it is healthy, without the retry policy.
func queueOverview(q, lastDay map[string]any) map[string]any {
	out := map[string]any{"last_24h": lastDay, "internal": internalQueue(q["name"])}
	queueStats(q)
	for _, k := range []string{"name", "paused", "auto_paused", "rate_per_second", "max_concurrency", "stats"} {
		out[k] = q[k]
	}
	return out
}

// lastDay is a queue's activity over the last 24 hours: how many tasks
// finished each way, and how long their latest attempts took.
func lastDay(ctx context.Context, api apiClient, queue string) (map[string]any, error) {
	var a map[string]any
	q := url.Values{"since": {time.Now().Add(-24 * time.Hour).UTC().Format(time.RFC3339Nano)}}
	if err := api.do(ctx, "GET", apiPath("/v1/queues/%s/activity", queue), q, nil, &a); err != nil {
		return nil, err
	}
	out := map[string]any{}
	for _, k := range []string{"succeeded", "failed", "cancelled", "duration_samples", "p50_duration_ms", "p95_duration_ms"} {
		out[k] = a[k]
	}
	// Retention shorter than a day leaves fewer finished tasks to count.
	if r, ok := a["retention_seconds"].(float64); ok && r < 24*60*60 {
		out["retention_seconds"] = r
	}
	return out, nil
}

var getQueue = newTool("get_queue", "Get queue",
	"A queue's delivery policy, current work (due, scheduled, running, failed), the last 24 hours (last_24h, as in list_queues), activity (how many tasks succeeded, failed and were cancelled since `since`, default the last 7 days, limited by the server's retention, with p50_duration_ms and p95_duration_ms of their latest attempt over duration_samples attempts, null when there are none) and failures: its failed tasks grouped by error, most common first, each with a count, the latest task and the start of its response body. Start here to find out why a queue's tasks fail.",
	object(map[string]any{
		"queue": queueProp,
		"since": timeProp("Start of the activity period."),
	}, "queue"), readOnly,
	func(ctx context.Context, api apiClient, args struct {
		Queue string `json:"queue"`
		Since string `json:"since"`
	}) (any, error) {
		var queue, activity, failures map[string]any
		if err := api.do(ctx, "GET", apiPath("/v1/queues/%s", args.Queue), nil, nil, &queue); err != nil {
			return nil, err
		}
		q := url.Values{}
		if args.Since != "" {
			q.Set("since", args.Since)
		}
		if err := api.do(ctx, "GET", apiPath("/v1/queues/%s/activity", args.Queue), q, nil, &activity); err != nil {
			return nil, err
		}
		if err := api.do(ctx, "GET", apiPath("/v1/queues/%s/failures", args.Queue), nil, nil, &failures); err != nil {
			return nil, err
		}
		day, err := lastDay(ctx, api, args.Queue)
		if err != nil {
			return nil, err
		}
		groups, _ := failures["groups"].([]any)
		for _, g := range groups {
			if g, ok := g.(map[string]any); ok {
				withNulls(g, "outcome", "status_code", "response_body")
			}
		}
		return map[string]any{"queue": queueView(queue), "last_24h": day, "activity": activity, "failures": groups}, nil
	})

// internalQueue reports whether a queue is one of Workly's own (_workflows,
// _callbacks), as api.Reserved does; that package imports this one.
func internalQueue(name any) bool {
	n, _ := name.(string)
	return strings.HasPrefix(n, "_")
}

var listTasks = newTool("list_tasks", "List tasks",
	`Tasks, newest first unless sorted otherwise, filtered by any of queue, state, group, idempotency key, last error and creation time. To see what runs next, list pending tasks sorted by run_at. Returns summaries (state, URL, attempts, last status and error), each with the same fields, null where there is no value; use get_task for payloads and attempt details. started_at is when the first attempt started, so started_at minus created_at is time spent waiting in the queue; last_duration_ms is how long the latest attempt took in the handler. Both are null before the first attempt. Pass next_cursor as cursor for the next page. A "pending" task whose run_at is in the future is scheduled or waiting to retry.`,
	object(map[string]any{
		"queue":           queueProp,
		"state":           prop("string", "Only tasks in this state.", "enum", taskStates),
		"group_id":        prop("string", "Only the tasks of this group."),
		"idempotency_key": prop("string", "Only the task with this idempotency key."),
		"last_error":      prop("string", "Only tasks whose last_error is exactly this, e.g. an error from get_queue's failures."),
		"created_after":   timeProp("Only tasks created at or after this time."),
		"created_before":  timeProp("Only tasks created before this time."),
		"sort":            prop("string", "Order by: created_at (default), run_at (when it runs next), last_attempt_at or attempt_count.", "enum", []string{"created_at", "run_at", "last_attempt_at", "attempt_count"}),
		"order":           prop("string", "asc or desc. Defaults to asc (soonest first) for run_at, desc for the rest.", "enum", []string{"asc", "desc"}),
		"limit":           prop("integer", "Tasks per page (default 20).", "minimum", 1, "maximum", 100),
		"cursor":          prop("string", "next_cursor from the previous page."),
	}), readOnly,
	func(ctx context.Context, api apiClient, args struct {
		Queue          string `json:"queue"`
		State          string `json:"state"`
		GroupID        string `json:"group_id"`
		IdempotencyKey string `json:"idempotency_key"`
		LastError      string `json:"last_error"`
		CreatedAfter   string `json:"created_after"`
		CreatedBefore  string `json:"created_before"`
		Sort           string `json:"sort"`
		Order          string `json:"order"`
		Limit          int    `json:"limit"`
		Cursor         string `json:"cursor"`
	}) (any, error) {
		q := url.Values{}
		for k, v := range map[string]string{
			"queue": args.Queue, "state": args.State, "group_id": args.GroupID, "idempotency_key": args.IdempotencyKey, "last_error": args.LastError,
			"created_after": args.CreatedAfter, "created_before": args.CreatedBefore, "sort": args.Sort, "order": args.Order,
			"cursor": args.Cursor,
		} {
			if v != "" {
				q.Set(k, v)
			}
		}
		q.Set("limit", strconv.Itoa(cmp.Or(min(args.Limit, 100), 20)))
		var page struct {
			Tasks      []map[string]any `json:"tasks"`
			NextCursor string           `json:"next_cursor,omitempty"`
		}
		if err := api.do(ctx, "GET", "/v1/tasks", q, nil, &page); err != nil {
			return nil, err
		}
		for i, t := range page.Tasks {
			page.Tasks[i] = summary(t)
		}
		return page, nil
	})

var getTask = newTool("get_task", "Get task",
	"A task with its delivery attempts, oldest first: each attempt's outcome, status code, error, response headers, the start of the response body and its duration. Attempts with retried_at followed a manual retry. effective_max_attempts is the task's max_attempts, or its queue's when the task has none; attempts_remaining is how many of those are left since the task was enqueued or last retried by hand (null once it has finished), since attempt_count counts every attempt ever made. Large payloads and response bodies are truncated.",
	object(map[string]any{"id": taskIDProp}, "id"), readOnly,
	func(ctx context.Context, api apiClient, args struct {
		ID string `json:"id"`
	}) (any, error) {
		var task map[string]any
		var attempts struct {
			Attempts []map[string]any `json:"attempts"`
		}
		if err := api.do(ctx, "GET", apiPath("/v1/tasks/%s", args.ID), nil, nil, &task); err != nil {
			return nil, err
		}
		if err := api.do(ctx, "GET", apiPath("/v1/tasks/%s/attempts", args.ID), nil, nil, &attempts); err != nil {
			return nil, err
		}
		limit, err := effectiveMaxAttempts(ctx, api, task)
		if err != nil {
			return nil, err
		}
		out := map[string]any{"task": fullTask(task), "effective_max_attempts": limit, "attempts_remaining": nil}
		if !finished(task) {
			out["attempts_remaining"] = max(0, limit-currentAttempts(task, attempts.Attempts))
		}
		list := attempts.Attempts
		if omitted := len(list) - maxAttempts; omitted > 0 {
			list = list[omitted:]
			out["attempts_omitted"] = fmt.Sprintf("%d earlier attempts not shown", omitted)
		}
		for _, a := range list {
			attemptView(a)
		}
		out["attempts"] = list
		return out, nil
	})

var getTaskDelivery = newTool("get_task_delivery", "Get task delivery request",
	"The exact HTTP request Workly sends to deliver a task, freshly signed (Workly-Signature), plus a curl command that sends it. Nothing is sent. Use it to replay a delivery against a handler you are fixing, e.g. after changing the URL's host to a local one. The signature covers the body, so keep the body byte for byte.",
	object(map[string]any{"id": taskIDProp}, "id"), readOnly,
	func(ctx context.Context, api apiClient, args struct {
		ID string `json:"id"`
	}) (any, error) {
		var d struct {
			Method  string            `json:"method"`
			URL     string            `json:"url"`
			Headers map[string]string `json:"headers"`
			Body    string            `json:"body"`
		}
		if err := api.do(ctx, "GET", apiPath("/v1/tasks/%s/delivery", args.ID), nil, nil, &d); err != nil {
			return nil, err
		}
		if len(d.Body) > maxDeliveryBody {
			return map[string]any{
				"method": d.Method, "url": d.URL, "headers": d.Headers,
				"body":         truncate(d.Body, maxDeliveryBody),
				"body_omitted": "the body is too large to show in full, so there is no curl command; get it from GET /v1/tasks/{id}/delivery",
			}, nil
		}
		return map[string]any{"method": d.Method, "url": d.URL, "headers": d.Headers, "body": d.Body, "curl": curl(d.Method, d.URL, d.Headers, d.Body)}, nil
	})

var waitForTask = newTool("wait_for_task", "Wait for task",
	"Waits until the task has had a delivery attempt since it was enqueued or last retried by hand, or has finished, then returns the task and latest_attempt: the latest attempt in that time, so not the first if the wait began after several (null if there was none, e.g. a task cancelled before delivery). attempted says whether there was such an attempt; finished whether the task is in a final state (succeeded, failed or cancelled). attempted with finished false means the task will be delivered again: it is waiting to retry, or a retry is in flight. Returns at once if either already holds. Use it after enqueue_task or retry_task. When there is no attempt to report it returns attempted and finished false, a reason and a reason_code: at once with \"queue_paused\" if the task's queue is paused, or \"scheduled_for_later\" (with run_at) if the task isn't due before the wait would end; after timeout_seconds with \"running\" if an attempt is still in flight, or \"timeout\" if the task is due but hasn't been delivered yet (see get_queue for its limits and backlog).",
	object(map[string]any{
		"id":              taskIDProp,
		"timeout_seconds": prop("number", "How long to wait (default 30).", "minimum", 1, "maximum", 60),
	}, "id"), readOnly,
	func(ctx context.Context, api apiClient, args struct {
		ID             string  `json:"id"`
		TimeoutSeconds float64 `json:"timeout_seconds"`
	}) (any, error) {
		return waitFor(ctx, api, args.TimeoutSeconds, "task", apiPath("/v1/tasks/%s", args.ID), summary, taskHeldUp)
	})

// heldUp says why a task or run that hasn't been attempted won't be before
// deadline, as a reason_code and a reason, or returns "" if it may be.
type heldUp func(ctx context.Context, api apiClient, v map[string]any, deadline time.Time) (code, reason string, err error)

// waitFor waits for a task or run at path until it has been attempted or has
// finished, for wait_for_task and wait_for_run; kind names it in the result.
// When api.live is set, it subscribes to workspace changes instead of polling
// aggressively and exits promptly on server shutdown.
// held, if not nil, ends the wait early when nothing can happen before it
// would time out, so an agent isn't kept waiting for a paused queue.
func waitFor(parentCtx context.Context, api apiClient, timeoutSeconds float64, kind, path string, view func(map[string]any) map[string]any, held heldUp) (any, error) {
	timeout := time.Duration(min(cmp.Or(timeoutSeconds, 30), 60) * float64(time.Second))
	deadline := time.Now().Add(timeout)
	ctx, cancel := context.WithDeadline(parentCtx, deadline)
	defer cancel()

	var (
		changes <-chan struct{}
		stopped <-chan struct{}
		step    = pollInterval
	)
	if api.live != nil {
		ws, _ := workspace.FromContext(parentCtx)
		var unsub func()
		changes, unsub = api.live.Subscribe(ws)
		defer unsub()
		stopped = api.live.Stopped()
		// Fallback poll in case a notice is dropped or the hub isn't running.
		step = 2 * time.Second
	}

	var v map[string]any
	checked := false
	for {
		err := api.do(ctx, "GET", path, nil, nil, &v)
		if err != nil {
			if parentCtx.Err() != nil {
				return nil, parentCtx.Err()
			}
			if ctx.Err() == nil {
				return nil, err
			}
		}
		if err == nil && (attempted(v) || finished(v)) {
			break
		}
		if err == nil && held != nil && !checked {
			checked = true
			code, reason, err := held(ctx, api, v, deadline)
			if err != nil {
				if parentCtx.Err() != nil {
					return nil, parentCtx.Err()
				}
				if ctx.Err() == nil {
					return nil, err
				}
			}
			if code != "" {
				return waitResult(kind, view(v), code, reason), nil
			}
		}
		timer := time.NewTimer(step)
		select {
		case <-parentCtx.Done():
			timer.Stop()
			return nil, parentCtx.Err()
		case <-stopped:
			timer.Stop()
			if v == nil {
				return nil, context.Canceled
			}
			return waitResult(kind, view(v), "shutdown", "server is shutting down"), nil
		case <-ctx.Done():
			timer.Stop()
			if v == nil {
				return nil, ctx.Err()
			}
			if v["state"] == "running" {
				return waitResult(kind, view(v), "running", fmt.Sprintf("an attempt is in flight but hadn't finished after %v", timeout)), nil
			}
			return waitResult(kind, view(v), "timeout", fmt.Sprintf("no attempt within %v: it is due but hasn't been delivered yet", timeout)), nil
		case <-changes:
			timer.Stop()
		case <-timer.C:
		}
	}
	out := map[string]any{"attempted": attempted(v), "finished": finished(v), kind: view(v), "latest_attempt": nil}
	if attempted(v) {
		latestCtx, cancelLatest := context.WithTimeout(context.WithoutCancel(parentCtx), 5*time.Second)
		latest, err := latestAttempt(latestCtx, api, path+"/attempts")
		cancelLatest()
		if err != nil {
			return nil, err
		}
		out["latest_attempt"] = latest
	}
	return out, nil
}

// effectiveMaxAttempts is how many attempts task gets: its own max_attempts,
// or its queue's.
func effectiveMaxAttempts(ctx context.Context, api apiClient, task map[string]any) (int, error) {
	if n, ok := task["max_attempts"].(float64); ok {
		return int(n), nil
	}
	queue, _ := task["queue"].(string)
	var q struct {
		MaxAttempts int `json:"max_attempts"`
	}
	err := api.do(ctx, "GET", apiPath("/v1/queues/%s", queue), nil, nil, &q)
	return q.MaxAttempts, err
}

// currentAttempts counts the attempts since task was enqueued or last
// retried by hand. The first attempt after a manual retry records it, so
// the current ones start at the last attempt that does.
func currentAttempts(task map[string]any, attempts []map[string]any) int {
	retried := timeField(task, "retried_at")
	if retried.IsZero() {
		return len(attempts)
	}
	for i := len(attempts) - 1; i >= 0; i-- {
		if timeField(attempts[i], "retried_at").Equal(retried) {
			return len(attempts) - i
		}
	}
	return 0 // retried, and not attempted since
}

// waitResult is what waitFor returns when there is no attempt to report.
func waitResult(kind string, v map[string]any, code, reason string) map[string]any {
	return map[string]any{
		"attempted": false, "finished": false, kind: v, "latest_attempt": nil,
		"reason": reason, "reason_code": code,
	}
}

// taskHeldUp is wait_for_task's heldUp: a task isn't delivered while its
// queue is paused, or before its run_at.
func taskHeldUp(ctx context.Context, api apiClient, task map[string]any, deadline time.Time) (string, string, error) {
	if task["state"] != "pending" {
		return "", "", nil
	}
	queue, _ := task["queue"].(string)
	var q struct {
		Paused     bool `json:"paused"`
		AutoPaused *struct {
			Error       string    `json:"error"`
			NextProbeAt time.Time `json:"next_probe_at"`
		} `json:"auto_paused"`
	}
	if err := api.do(ctx, "GET", apiPath("/v1/queues/%s", queue), nil, nil, &q); err != nil {
		return "", "", err
	}
	if q.Paused {
		return "queue_paused", fmt.Sprintf("queue %s is paused: the task won't be delivered until it's resumed (resume_queue)", queue), nil
	}
	if p := q.AutoPaused; p != nil {
		return "queue_auto_paused", fmt.Sprintf("queue %s paused itself after failures in a row (%s): its tasks wait until a probe succeeds, the next at %s, or the queue is resumed (resume_queue)",
			queue, truncate(p.Error, maxErrorLength), p.NextProbeAt.UTC().Format(time.RFC3339)), nil
	}
	if runAt := timeField(task, "run_at"); runAt.After(deadline) {
		return "scheduled_for_later", fmt.Sprintf("the task isn't due until %s", runAt.UTC().Format(time.RFC3339)), nil
	}
	return "", "", nil
}

// attempted reports whether a task or run has had an attempt since it was
// created or last retried by hand. Comparing times rather than counting
// attempts from when the wait began means a fast endpoint can't answer
// before the wait starts and be missed.
func attempted(task map[string]any) bool {
	last := timeField(task, "last_attempt_at")
	return !last.IsZero() && !last.Before(timeField(task, "created_at")) && !last.Before(timeField(task, "retried_at"))
}

func timeField(m map[string]any, key string) time.Time {
	s, _ := m[key].(string)
	t, _ := time.Parse(time.RFC3339Nano, s)
	return t
}

// Write tools.

var enqueueTask = newTool("enqueue_task", "Enqueue task",
	"Enqueues a task: Workly will send an HTTP request to url and retry it with backoff until the endpoint answers 2xx or the queue's max_attempts run out. The queue is created with default settings if it doesn't exist. Returns the task, with created false if a task in the queue already had idempotency_key: that task is returned as it is, and this request's url, payload and settings are ignored. Follow up with wait_for_task to see the first attempt.",
	object(map[string]any{
		"queue":           queueProp,
		"url":             prop("string", "The http(s) URL to deliver to."),
		"payload":         map[string]any{"description": "A JSON body (any JSON value). Use this or body."},
		"body":            prop("string", "A raw text body. Use this or payload."),
		"content_type":    prop("string", "Content type of body (default text/plain; charset=utf-8)."),
		"method":          prop("string", "HTTP method (default POST).", "enum", []string{"GET", "POST", "PUT", "PATCH", "DELETE"}),
		"headers":         prop("object", "Headers sent with every delivery. Workly-* headers are reserved.", "additionalProperties", map[string]any{"type": "string"}),
		"delay_seconds":   prop("number", "Deliver after this delay. Use this or run_at.", "minimum", 0),
		"run_at":          timeProp("Deliver at this time. Use this or delay_seconds."),
		"idempotency_key": prop("string", "If a task in the queue has this key, it is returned (with created false) and nothing is enqueued."),
		"max_attempts":    prop("integer", "Overrides the queue's max_attempts.", "minimum", 1, "maximum", 1000),
		"timeout_seconds": prop("number", "Overrides the queue's response timeout.", "minimum", 1, "maximum", 1800),
		"group_id":        prop("string", "Adds the task to this task group, which must be open."),
		"on_complete":     onCompleteProp("Callback: each time the task succeeds, fails or is cancelled, Workly POSTs a JSON summary of it (task_id, state, attempt_count, last_status, last_error) to url, as a task in the _callbacks queue."),
	}, "queue", "url"),
	annotations{OpenWorldHint: true},
	func(ctx context.Context, api apiClient, args enqueueArgs) (any, error) {
		var task map[string]any
		status, err := api.doStatus(ctx, "POST", apiPath("/v1/queues/%s/tasks", args.Queue), nil, args.enqueueRequest, &task)
		if err != nil {
			return nil, err
		}
		out := fullTask(task)
		out["created"] = status == http.StatusCreated
		return out, nil
	})

type enqueueArgs struct {
	Queue string `json:"queue"`
	enqueueRequest
}

// enqueueRequest is the body of POST /v1/queues/{queue}/tasks.
type enqueueRequest struct {
	URL            string            `json:"url"`
	Payload        json.RawMessage   `json:"payload,omitempty"`
	Body           *string           `json:"body,omitempty"`
	ContentType    string            `json:"content_type,omitempty"`
	Method         string            `json:"method,omitempty"`
	Headers        map[string]string `json:"headers,omitempty"`
	DelaySeconds   *float64          `json:"delay_seconds,omitempty"`
	RunAt          string            `json:"run_at,omitempty"`
	IdempotencyKey string            `json:"idempotency_key,omitempty"`
	MaxAttempts    *int              `json:"max_attempts,omitempty"`
	TimeoutSeconds *float64          `json:"timeout_seconds,omitempty"`
	GroupID        string            `json:"group_id,omitempty"`
	OnComplete     json.RawMessage   `json:"on_complete,omitempty"`
}

func onCompleteProp(description string) map[string]any {
	return map[string]any{
		"type":        "object",
		"description": description,
		"properties": map[string]any{
			"url":     prop("string", "The http(s) URL to POST the summary to."),
			"headers": prop("object", "Headers sent with the callback. Workly-* headers are reserved.", "additionalProperties", map[string]any{"type": "string"}),
		},
		"required": []string{"url"},
	}
}

var retryTask = newTool("retry_task", "Retry task",
	"Delivers a task again now. A pending task (e.g. waiting to retry) becomes due at once; a failed, succeeded or cancelled task is replayed with a fresh set of attempts: up to max_attempts more. attempt_count and started_at still count from the first delivery, so attempt_count keeps climbing. Returns the task; follow up with wait_for_task. Fails with invalid_state for a running task.",
	object(map[string]any{"id": taskIDProp}, "id"),
	annotations{OpenWorldHint: true},
	func(ctx context.Context, api apiClient, args struct {
		ID string `json:"id"`
	}) (any, error) {
		return taskAction(ctx, api, args.ID, "retry")
	})

var cancelTask = newTool("cancel_task", "Cancel task",
	"Cancels a pending or running task, so it isn't delivered (again). A delivery already in flight finishes but isn't retried. Returns the task. Fails with invalid_state for a finished task.",
	object(map[string]any{"id": taskIDProp}, "id"),
	annotations{DestructiveHint: true, IdempotentHint: true},
	func(ctx context.Context, api apiClient, args struct {
		ID string `json:"id"`
	}) (any, error) {
		return taskAction(ctx, api, args.ID, "cancel")
	})

var retryFailedTasks = newTool("retry_failed_tasks", "Retry failed tasks",
	"Retries the failed tasks in a queue now, each with a fresh set of attempts, e.g. after fixing the endpoint they failed on. With last_error, only the tasks that failed with exactly that error (a group from get_queue's failures) are retried. Returns how many were retried.",
	object(map[string]any{
		"queue":      queueProp,
		"last_error": prop("string", "Only tasks whose last_error is exactly this."),
	}, "queue"),
	annotations{OpenWorldHint: true},
	func(ctx context.Context, api apiClient, args struct {
		Queue     string `json:"queue"`
		LastError string `json:"last_error"`
	}) (any, error) {
		q := url.Values{}
		if args.LastError != "" {
			q.Set("last_error", args.LastError)
		}
		var out map[string]any
		err := api.do(ctx, "POST", apiPath("/v1/queues/%s/retry-failed", args.Queue), q, nil, &out)
		return out, err
	})

var cancelPendingTasks = newTool("cancel_pending_tasks", "Cancel pending tasks",
	"Cancels every pending task in a queue, including scheduled ones and ones waiting to retry, so they aren't delivered. Running tasks finish. Cancelled tasks can be retried later. Returns how many were cancelled.",
	object(map[string]any{"queue": queueProp}, "queue"),
	annotations{DestructiveHint: true, IdempotentHint: true},
	func(ctx context.Context, api apiClient, args struct {
		Queue string `json:"queue"`
	}) (any, error) {
		return queueAction(ctx, api, args.Queue, "cancel-pending")
	})

var pauseQueue = newTool("pause_queue", "Pause queue",
	"Stops delivering a queue's tasks. Deliveries in flight finish, and enqueueing still works; tasks wait until the queue is resumed. Pausing one of Workly's own queues (_workflows, _callbacks) holds up every workflow step or callback delivered from it. Returns the queue.",
	object(map[string]any{"queue": queueProp}, "queue"),
	annotations{IdempotentHint: true},
	func(ctx context.Context, api apiClient, args struct {
		Queue string `json:"queue"`
	}) (any, error) {
		return changeQueue(ctx, api, args.Queue, "pause")
	})

var resumeQueue = newTool("resume_queue", "Resume queue",
	"Resumes delivering a paused queue's tasks. It also ends an auto-pause (auto_paused): the queue's waiting tasks go to its endpoint at once instead of after the next successful probe, so check the endpoint is back first. Returns the queue.",
	object(map[string]any{"queue": queueProp}, "queue"),
	annotations{IdempotentHint: true, OpenWorldHint: true},
	func(ctx context.Context, api apiClient, args struct {
		Queue string `json:"queue"`
	}) (any, error) {
		return changeQueue(ctx, api, args.Queue, "resume")
	})

var updateQueuePolicy = newTool("update_queue_policy", "Update queue policy",
	"Changes a queue's delivery policy. Only the settings given change; the others keep their current values. Pass null for rate_per_second to remove the rate limit, or for auto_pause to turn it off. Creates the queue if it doesn't exist. Returns the queue, with created true if it was just created, which for a queue you meant to change means a misspelt name. Workly's own queues can be tuned too: _workflows' and _callbacks' concurrency and rate limits are how hard workflow steps and callbacks hit your endpoints.",
	object(map[string]any{
		"queue":               queueProp,
		"max_attempts":        prop("integer", "Total delivery attempts before a task fails.", "minimum", 1, "maximum", 1000),
		"min_backoff_seconds": prop("number", "Shortest wait before a retry.", "minimum", 0),
		"max_backoff_seconds": prop("number", "Longest wait before a retry.", "minimum", 0),
		"backoff_multiplier":  prop("number", "Retry n waits up to min_backoff_seconds * backoff_multiplier^(n-1), capped at max_backoff_seconds.", "minimum", 1),
		"timeout_seconds":     prop("number", "How long to wait for a response.", "minimum", 1, "maximum", 1800),
		"retry_on_4xx":        prop("boolean", "Retry 4xx responses. By default only 408 and 429 are retried."),
		"rate_per_second":     nullable("number", "Most deliveries started per second; null for no limit.", "exclusiveMinimum", 0, "maximum", 10000),
		"max_concurrency":     prop("integer", "Most deliveries in flight at once.", "minimum", 1, "maximum", 10000),
		"auto_pause": map[string]any{
			"type":        []string{"object", "null"},
			"description": "Pause the queue by itself after after_failures attempts in a row end with a 5xx, a timeout or a network error; null to turn it off. While auto-paused, tasks wait without using attempts and one task goes as a probe now and then (30 s after the pause, doubling up to every 10 minutes); the first success resumes the queue. Only for queues whose tasks go to one service: in a queue that delivers to many endpoints, one being down would hold up the rest. Not allowed on _workflows and _callbacks.",
			"properties": map[string]any{
				"after_failures": prop("integer", "Failures in a row that pause the queue.", "minimum", 1, "maximum", 10000),
			},
			"required":             []string{"after_failures"},
			"additionalProperties": false,
		},
	}, "queue"),
	annotations{IdempotentHint: true},
	func(ctx context.Context, api apiClient, args map[string]json.RawMessage) (any, error) {
		var queue string
		if err := json.Unmarshal(args["queue"], &queue); err != nil || queue == "" {
			return nil, argumentError{errors.New("queue is required")}
		}
		delete(args, "queue")
		for k := range args {
			if !slices.Contains(policyFields, k) {
				return nil, argumentError{fmt.Errorf("unknown setting %q", k)}
			}
		}

		var current map[string]any
		err := api.do(ctx, "GET", apiPath("/v1/queues/%s", queue), nil, nil, &current)
		if ae, ok := errors.AsType[*apiError](err); ok && ae.Code == "queue_not_found" {
			current = map[string]any{}
		} else if err != nil {
			return nil, err
		}
		// PUT is declarative, so start from the current policy.
		config := map[string]any{}
		for _, k := range policyFields {
			if v, ok := current[k]; ok {
				config[k] = v
			}
		}
		for k, v := range args {
			if string(v) == "null" {
				delete(config, k)
			} else {
				config[k] = v
			}
		}
		status, err := api.doStatus(ctx, "PUT", apiPath("/v1/queues/%s", queue), nil, config, nil)
		if err != nil {
			return nil, err
		}
		q, err := getQueueView(ctx, api, queue)
		if err != nil {
			return nil, err
		}
		q["created"] = status == http.StatusCreated
		return q, nil
	})

var policyFields = []string{
	"max_attempts", "min_backoff_seconds", "max_backoff_seconds", "backoff_multiplier", "timeout_seconds",
	"retry_on_4xx", "rate_per_second", "max_concurrency", "auto_pause",
}

func taskAction(ctx context.Context, api apiClient, id, action string) (any, error) {
	var task map[string]any
	if err := api.do(ctx, "POST", apiPath("/v1/tasks/%s/", id)+action, nil, nil, &task); err != nil {
		return nil, err
	}
	return summary(task), nil
}

var deleteQueue = newTool("delete_queue", "Delete queue",
	"Deletes a queue with its settings and its finished tasks. It can't be undone, and enqueueing to the name creates the queue again with default settings. Refuses (invalid_state) while the queue has tasks due, scheduled or running, so no work is lost: cancel_pending_tasks first if they should go. Returns tasks_deleted: how many succeeded, failed and cancelled tasks went with it, and their total; each count stops at 10,000, so 10000 means 10,000 or more. Workly's own queues (_workflows, _callbacks) can't be deleted.",
	object(map[string]any{"queue": queueProp}, "queue"),
	annotations{DestructiveHint: true},
	func(ctx context.Context, api apiClient, args struct {
		Queue string `json:"queue"`
	}) (any, error) {
		// The API refuses too; refusing first says so even before the queue
		// exists, rather than queue_not_found.
		if args.Queue == "_workflows" || args.Queue == "_callbacks" {
			return nil, &apiError{Status: http.StatusConflict, Code: "invalid_state", Message: "queue " + args.Queue + " is Workly's own and can't be deleted"}
		}
		var q struct {
			Stats struct {
				Due, Scheduled, Running, Failed int
			} `json:"stats"`
		}
		if err := api.do(ctx, "GET", apiPath("/v1/queues/%s", args.Queue), nil, nil, &q); err != nil {
			return nil, err
		}
		// Checked here rather than left to the API, which deletes the tasks
		// too: an agent shouldn't lose work it may not know about.
		if n := q.Stats.Due + q.Stats.Scheduled + q.Stats.Running; n > 0 {
			return nil, &apiError{Status: http.StatusConflict, Code: "invalid_state", Message: fmt.Sprintf(
				"queue %s still has tasks to deliver (%d due, %d scheduled, %d running); cancel_pending_tasks first, or wait for them to finish",
				args.Queue, q.Stats.Due, q.Stats.Scheduled, q.Stats.Running)}
		}
		// With nothing left to deliver, every task left is finished, so the
		// activity since the start counts them all, by state. The API
		// doesn't report what it deleted.
		var a struct{ Succeeded, Failed, Cancelled int }
		since := url.Values{"since": {time.Unix(0, 0).UTC().Format(time.RFC3339)}}
		if err := api.do(ctx, "GET", apiPath("/v1/queues/%s/activity", args.Queue), since, nil, &a); err != nil {
			return nil, err
		}
		if err := api.do(ctx, "DELETE", apiPath("/v1/queues/%s", args.Queue), nil, nil, nil); err != nil {
			return nil, err
		}
		return map[string]any{"queue": args.Queue, "deleted": true, "tasks_deleted": map[string]any{
			"succeeded": a.Succeeded, "failed": a.Failed, "cancelled": a.Cancelled,
			"total": a.Succeeded + a.Failed + a.Cancelled,
		}}, nil
	})

func queueAction(ctx context.Context, api apiClient, queue, action string) (any, error) {
	var out map[string]any
	err := api.do(ctx, "POST", apiPath("/v1/queues/%s/", queue)+action, nil, nil, &out)
	return out, err
}

// changeQueue pauses or resumes a queue and returns it as get_queue does;
// the API's answer has no stats.
func changeQueue(ctx context.Context, api apiClient, queue, action string) (any, error) {
	if _, err := queueAction(ctx, api, queue, action); err != nil {
		return nil, err
	}
	return getQueueView(ctx, api, queue)
}

// Limits on what goes back to the model, which pays for every byte.
const (
	maxAttempts     = 20
	maxResponseBody = 2000
	maxTaskBody     = 8000
	maxDeliveryBody = 32000
	maxErrorLength  = 500
	pollInterval    = 250 * time.Millisecond
)

// taskSummaryKeys are the fields of a task summary, and of every task a tool
// returns.
var taskSummaryKeys = []string{
	"id", "queue", "state", "method", "url", "run_at", "attempt_count", "max_attempts", "last_status",
	"last_outcome", "last_error", "idempotency_key", "group_id", "created_at", "started_at", "finished_at",
	"last_attempt_at", "last_duration_ms", "retried_at", "callback_task_id",
}

// taskKeys are the fields of a full task (enqueue_task, get_task): the
// summary's and its request and settings. Of payload and body, the one not in
// use is null.
var taskKeys = append(slices.Clone(taskSummaryKeys),
	"headers", "payload", "body", "timeout_seconds", "on_complete", "workflow_step", "updated_at")

// fullTask is a task as enqueue_task and get_task return it.
func fullTask(t map[string]any) map[string]any {
	truncateBody(t)
	return withNulls(t, taskKeys...)
}

// attemptKeys are the fields of every attempt a tool returns, a task's or a
// run's: a network error has no status_code, and an empty response no
// response_body, but both are there as null.
var attemptKeys = []string{
	"id", "number", "started_at", "finished_at", "duration_ms", "outcome", "status_code", "error",
	"response_headers", "response_body", "retried_at",
}

func attemptView(a map[string]any) map[string]any {
	if body, ok := a["response_body"].(string); ok {
		a["response_body"] = truncate(body, maxResponseBody)
	}
	return withNulls(a, attemptKeys...)
}

// latestAttempt is the latest of the attempts at path, or nil if there are
// none.
func latestAttempt(ctx context.Context, api apiClient, path string) (map[string]any, error) {
	var attempts struct {
		Attempts []map[string]any `json:"attempts"`
	}
	if err := api.do(ctx, "GET", path, nil, nil, &attempts); err != nil {
		return nil, err
	}
	if n := len(attempts.Attempts); n > 0 {
		return attemptView(attempts.Attempts[n-1]), nil
	}
	return nil, nil
}

// queueView is a queue as get_queue and the tools that change one return it:
// its policy, internal and current work (stats), with no limit as null.
func queueView(q map[string]any) map[string]any {
	q["internal"] = internalQueue(q["name"])
	queueStats(q)
	return withNulls(q, "rate_per_second", "auto_pause", "auto_paused")
}

// queueStats gives a queue's stats every key: oldest_due_at is null when
// nothing is due.
func queueStats(q map[string]any) {
	if s, ok := q["stats"].(map[string]any); ok {
		withNulls(s, "oldest_due_at")
	}
}

// getQueueView reads a queue, for tools whose API call returns less of it.
func getQueueView(ctx context.Context, api apiClient, name string) (map[string]any, error) {
	var q map[string]any
	if err := api.do(ctx, "GET", apiPath("/v1/queues/%s", name), nil, nil, &q); err != nil {
		return nil, err
	}
	return queueView(q), nil
}

// summary is a task without its payload, body and headers: what list views
// need.
func summary(t map[string]any) map[string]any {
	out := map[string]any{}
	for _, k := range taskSummaryKeys {
		out[k] = t[k]
	}
	if e, ok := out["last_error"].(string); ok {
		out["last_error"] = truncate(e, maxErrorLength)
	}
	return out
}

// finished reports whether a task or run is in a final state.
func finished(t map[string]any) bool {
	switch t["state"] {
	case "succeeded", "failed", "cancelled", "skipped":
		return true
	}
	return false
}

// withNulls sets each of keys that m lacks to null. The API leaves out fields
// with no value; tools return them as null, so every record of a kind has the
// same keys and a missing value can't be mistaken for a missing field.
func withNulls(m map[string]any, keys ...string) map[string]any {
	for _, k := range keys {
		if _, ok := m[k]; !ok {
			m[k] = nil
		}
	}
	return m
}

// truncateBody shortens a task's payload or body in place.
func truncateBody(t map[string]any) {
	if body, ok := t["body"].(string); ok {
		t["body"] = truncate(body, maxTaskBody)
	}
	if p, ok := t["payload"]; ok {
		b, _ := json.Marshal(p)
		if len(b) > maxTaskBody {
			delete(t, "payload")
			t["payload_truncated"] = truncate(string(b), maxTaskBody)
		}
	}
}

// truncate cuts s to at most n bytes, on a rune boundary, and says so.
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	cut := n
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + fmt.Sprintf("… [truncated: %d of %d bytes shown]", cut, len(s))
}

// curl builds a POSIX shell command that sends the request exactly, like the
// dashboard's "Copy as curl".
func curl(method, target string, headers map[string]string, body string) string {
	lines := []string{"curl -X " + method + " " + shellQuote(target)}
	keys := make([]string, 0, len(headers))
	for k := range headers {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		lines = append(lines, "-H "+shellQuote(k+": "+headers[k]))
	}
	if body != "" {
		lines = append(lines, "--data-raw "+shellQuote(body))
	}
	return strings.Join(lines, " \\\n  ")
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
