package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/worklydev/workly/internal/store"
	"github.com/worklydev/workly/server"
)

// mcpClient talks JSON-RPC to /mcp, like an agent's MCP client.
type mcpClient struct {
	t    *testing.T
	h    http.Handler
	auth string
}

func (c mcpClient) post(body string, header ...string) *httptest.ResponseRecorder {
	c.t.Helper()
	req := httptest.NewRequest("POST", "/mcp", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if c.auth != "" {
		req.Header.Set("Authorization", c.auth)
	}
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	rec := httptest.NewRecorder()
	c.h.ServeHTTP(rec, req)
	return rec
}

type rpcResponse struct {
	ID     json.RawMessage `json:"id"`
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func (c mcpClient) rpc(method string, params any) rpcResponse {
	c.t.Helper()
	p, _ := json.Marshal(params)
	rec := c.post(fmt.Sprintf(`{"jsonrpc":"2.0","id":7,"method":%q,"params":%s}`, method, p))
	if rec.Code != 200 {
		c.t.Fatalf("%s: HTTP %d %s", method, rec.Code, rec.Body)
	}
	var res rpcResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		c.t.Fatalf("%s: %v: %s", method, err, rec.Body)
	}
	if string(res.ID) != "7" {
		c.t.Fatalf("%s: id = %s, want 7", method, res.ID)
	}
	return res
}

type toolResult struct {
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
	IsError bool `json:"isError"`
}

// call runs a tool and returns its text, failing the test on any error.
func (c mcpClient) call(name string, args any) map[string]any {
	c.t.Helper()
	text, isError := c.callRaw(name, args)
	if isError {
		c.t.Fatalf("%s: tool error: %s", name, text)
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		c.t.Fatalf("%s: result is not a JSON object: %s", name, text)
	}
	return out
}

func (c mcpClient) callRaw(name string, args any) (string, bool) {
	c.t.Helper()
	res := c.rpc("tools/call", map[string]any{"name": name, "arguments": args})
	if res.Error != nil {
		c.t.Fatalf("%s: JSON-RPC error %d %s", name, res.Error.Code, res.Error.Message)
	}
	var r toolResult
	if err := json.Unmarshal(res.Result, &r); err != nil || len(r.Content) != 1 || r.Content[0].Type != "text" {
		c.t.Fatalf("%s: unexpected result %s", name, res.Result)
	}
	return r.Content[0].Text, r.IsError
}

func (c mcpClient) toolNames() []string {
	c.t.Helper()
	var list struct {
		Tools []struct {
			Name        string         `json:"name"`
			Description string         `json:"description"`
			InputSchema map[string]any `json:"inputSchema"`
			Annotations map[string]any `json:"annotations"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(c.rpc("tools/list", nil).Result, &list); err != nil {
		c.t.Fatal(err)
	}
	var names []string
	for _, tool := range list.Tools {
		if tool.Description == "" || tool.InputSchema["type"] != "object" || tool.Annotations["title"] == nil {
			c.t.Errorf("tool %s is incomplete: %+v", tool.Name, tool)
		}
		names = append(names, tool.Name)
	}
	return names
}

var readTools = []string{"list_queues", "get_queue", "list_tasks", "get_task", "get_task_delivery", "wait_for_task",
	"list_groups", "get_group", "list_schedules", "get_schedule", "list_runs", "get_run", "get_run_delivery", "wait_for_run",
	"list_workflows", "get_workflow", "list_workflow_runs", "get_workflow_run", "get_docs"}

func TestMCPProtocol(t *testing.T) {
	c := mcpClient{t: t, h: newServer(t, server.Options{DisableDispatcher: true, Version: "1.2.3"}).Handler()}

	var init struct {
		ProtocolVersion string `json:"protocolVersion"`
		Capabilities    struct {
			Tools map[string]any `json:"tools"`
		} `json:"capabilities"`
		ServerInfo   map[string]string `json:"serverInfo"`
		Instructions string            `json:"instructions"`
	}
	res := c.rpc("initialize", map[string]any{
		"protocolVersion": "2025-06-18", "capabilities": map[string]any{},
		"clientInfo": map[string]any{"name": "test", "version": "1"},
	})
	if err := json.Unmarshal(res.Result, &init); err != nil {
		t.Fatal(err)
	}
	if init.ProtocolVersion != "2025-06-18" || init.Capabilities.Tools == nil ||
		init.ServerInfo["name"] != "workly" || init.ServerInfo["version"] != "1.2.3" ||
		!strings.Contains(init.Instructions, "untrusted") {
		t.Fatalf("initialize = %s", res.Result)
	}
	// An unknown version gets the newest one this server speaks.
	json.Unmarshal(c.rpc("initialize", map[string]any{"protocolVersion": "2099-01-01"}).Result, &init)
	if init.ProtocolVersion != "2025-11-25" {
		t.Errorf("negotiated %q for an unknown version", init.ProtocolVersion)
	}

	if rec := c.post(`{"jsonrpc":"2.0","method":"notifications/initialized"}`); rec.Code != http.StatusAccepted || rec.Body.Len() != 0 {
		t.Errorf("notification = %d %q", rec.Code, rec.Body)
	}
	if res := c.rpc("ping", nil); string(res.Result) != "{}" {
		t.Errorf("ping = %s", res.Result)
	}
	if res := c.rpc("resources/list", nil); res.Error == nil || res.Error.Code != -32601 {
		t.Errorf("unknown method = %+v", res)
	}
	if res := c.rpc("tools/call", map[string]any{"name": "nope"}); res.Error == nil || res.Error.Code != -32602 {
		t.Errorf("unknown tool = %+v", res)
	}

	for name, tc := range map[string]struct {
		body   string
		header []string
		status int
	}{
		"parse error":      {`{"jsonrpc":`, nil, 400},
		"batch":            {`[{"jsonrpc":"2.0","id":1,"method":"ping"}]`, nil, 400},
		"wrong version":    {`{"jsonrpc":"1.0","id":1,"method":"ping"}`, nil, 400},
		"unknown protocol": {`{"jsonrpc":"2.0","id":1,"method":"ping"}`, []string{"MCP-Protocol-Version", "2000-01-01"}, 400},
		"known protocol":   {`{"jsonrpc":"2.0","id":1,"method":"ping"}`, []string{"MCP-Protocol-Version", "2025-06-18"}, 200},
		"other origin":     {`{"jsonrpc":"2.0","id":1,"method":"ping"}`, []string{"Origin", "https://evil.example"}, 403},
		"same origin":      {`{"jsonrpc":"2.0","id":1,"method":"ping"}`, []string{"Origin", "http://example.com"}, 200},
	} {
		t.Run(name, func(t *testing.T) {
			if rec := c.post(tc.body, tc.header...); rec.Code != tc.status {
				t.Errorf("HTTP %d %s, want %d", rec.Code, rec.Body, tc.status)
			}
		})
	}

	// No server-initiated stream.
	rec := httptest.NewRecorder()
	c.h.ServeHTTP(rec, httptest.NewRequest("GET", "/mcp", nil))
	if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != "POST" {
		t.Errorf("GET /mcp = %d", rec.Code)
	}
}

func TestMCPModes(t *testing.T) {
	for _, tc := range []struct {
		mode  server.MCPMode
		tools []string
	}{
		{"", readTools}, // read-only by default
		{server.MCPReadOnly, readTools},
		{server.MCPFull, append(slices.Clone(readTools), "enqueue_task", "retry_task", "cancel_task",
			"retry_failed_tasks", "cancel_pending_tasks", "pause_queue", "resume_queue", "update_queue_policy", "delete_queue",
			"update_schedule", "trigger_schedule", "pause_schedule", "resume_schedule", "retry_run", "cancel_run", "delete_schedule",
			"trigger_workflow", "cancel_workflow_run", "retry_workflow_run", "delete_workflow")},
	} {
		t.Run(string(tc.mode), func(t *testing.T) {
			c := mcpClient{t: t, h: newServer(t, server.Options{DisableDispatcher: true, MCP: tc.mode}).Handler()}
			if got := c.toolNames(); !slices.Equal(got, tc.tools) {
				t.Errorf("tools = %v, want %v", got, tc.tools)
			}
		})
	}

	c := mcpClient{t: t, h: newServer(t, server.Options{DisableDispatcher: true}).Handler()}
	res := c.rpc("tools/call", map[string]any{"name": "enqueue_task", "arguments": map[string]any{"queue": "q", "url": "http://x.test"}})
	if res.Error == nil || !strings.Contains(res.Error.Message, "read-only") {
		t.Errorf("write tool on a read-only server = %+v", res)
	}

	h := newServer(t, server.Options{DisableDispatcher: true, MCP: server.MCPOff}).Handler()
	if res := doBody(t, h, "POST", "/mcp", "", `{"jsonrpc":"2.0","id":1,"method":"ping"}`); res.status != 404 || errorCode(res) != "not_found" {
		t.Errorf("MCP off = %d %s", res.status, res.body)
	}
}

func TestMCPAPIKey(t *testing.T) {
	h := newServer(t, server.Options{
		DisableDispatcher: true, WorkspaceResolver: server.StaticResolver("secret"), MCP: server.MCPFull,
	}).Handler()
	if rec := (mcpClient{t: t, h: h}).post(`{"jsonrpc":"2.0","id":1,"method":"ping"}`); rec.Code != 401 {
		t.Fatalf("without key = %d", rec.Code)
	}
	c := mcpClient{t: t, h: h, auth: "Bearer secret"}
	c.call("enqueue_task", map[string]any{"queue": "q", "url": "http://x.test"})
	if res := do(t, h, "GET", "/v1/queues/q", "Bearer secret"); res.json["stats"].(map[string]any)["due"] != 1.0 {
		t.Errorf("task enqueued over MCP isn't in the workspace: %s", res.body)
	}
}

// TestMCPModeFor: per-request modes narrow the server's, never widen it.
func TestMCPModeFor(t *testing.T) {
	readOnlyKey := func(r *http.Request) server.MCPMode {
		if r.Header.Get("Authorization") == "Bearer read" {
			return server.MCPReadOnly
		}
		return server.MCPFull
	}
	for _, tc := range []struct {
		name      string
		mode      server.MCPMode
		auth      string
		wantWrite bool
		reason    string
	}{
		{"full server, full credentials", server.MCPFull, "Bearer write", true, ""},
		{"full server, read credentials", server.MCPFull, "Bearer read", false, "credentials only allow reading"},
		{"read-only server, full credentials", server.MCPReadOnly, "Bearer write", false, "WORKLY_MCP=read-only"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newServer(t, server.Options{DisableDispatcher: true, MCP: tc.mode, MCPModeFor: readOnlyKey}).Handler()
			c := mcpClient{t: t, h: h, auth: tc.auth}
			if got := slices.Contains(c.toolNames(), "enqueue_task"); got != tc.wantWrite {
				t.Errorf("enqueue_task listed = %v, want %v", got, tc.wantWrite)
			}
			res := c.rpc("tools/call", map[string]any{"name": "enqueue_task", "arguments": map[string]any{"queue": "q", "url": "http://x.test"}})
			if tc.wantWrite {
				if res.Error != nil {
					t.Errorf("enqueue_task = %+v", res.Error)
				}
				return
			}
			if res.Error == nil || !strings.Contains(res.Error.Message, tc.reason) {
				t.Errorf("enqueue_task = %+v, want an error saying %q", res.Error, tc.reason)
			}
			var init struct {
				Instructions string `json:"instructions"`
			}
			_ = json.Unmarshal(c.rpc("initialize", map[string]any{"protocolVersion": "2025-11-25"}).Result, &init)
			if !strings.Contains(init.Instructions, "read-only") {
				t.Errorf("instructions don't say read-only: %s", init.Instructions)
			}
		})
	}
}

func TestMCPResourceMetadata(t *testing.T) {
	const meta = "https://api.example.com/.well-known/oauth-protected-resource"
	for _, tc := range []struct {
		name, metadata, path, want string
	}{
		{"configured", meta, "/mcp", `Bearer resource_metadata="` + meta + `"`},
		{"not configured", "", "/mcp", ""},
		{"only on /mcp", meta, "/v1/queues", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newServer(t, server.Options{
				DisableDispatcher: true, WorkspaceResolver: server.StaticResolver("secret"), MCPResourceMetadata: tc.metadata,
			}).Handler()
			method := "GET"
			if tc.path == "/mcp" {
				method = "POST"
			}
			req := httptest.NewRequest(method, tc.path, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != 401 {
				t.Fatalf("status = %d, want 401", rec.Code)
			}
			if got := rec.Header().Get("WWW-Authenticate"); got != tc.want {
				t.Errorf("WWW-Authenticate = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestMCPTools(t *testing.T) {
	h := newServer(t, server.Options{DisableDispatcher: true, MCP: server.MCPFull}).Handler()
	c := mcpClient{t: t, h: h}

	task := c.call("enqueue_task", map[string]any{
		"queue": "emails", "url": "http://api.test/send", "payload": map[string]any{"user_id": 7},
		"headers": map[string]string{"X-Tenant": "acme"}, "idempotency_key": "k1",
	})
	id, _ := task["id"].(string)
	if !strings.HasPrefix(id, "task_") || task["state"] != "pending" || task["payload"].(map[string]any)["user_id"] != 7.0 ||
		task["created"] != true || !nullKeys(task, "body", "on_complete", "timeout_seconds", "group_id") {
		t.Fatalf("enqueue_task = %v", task)
	}
	// The same idempotency key returns the first task, and says so.
	again := c.call("enqueue_task", map[string]any{"queue": "emails", "url": "http://api.test/other", "idempotency_key": "k1"})
	if again["id"] != id || again["created"] != false || again["url"] != "http://api.test/send" {
		t.Errorf("enqueue_task with a used idempotency key = %v", again)
	}
	// URLs come back as they are, not HTML-escaped.
	if text, _ := c.callRaw("enqueue_task", map[string]any{"queue": "other", "url": "http://api.test/?a=1&b=2"}); !strings.Contains(text, "?a=1&b=2") {
		t.Errorf("enqueue_task escapes the URL: %s", text)
	}

	// Errors the agent can fix come back as tool errors.
	for name, tc := range map[string]struct {
		tool string
		args map[string]any
		want string
	}{
		"API validation":  {"enqueue_task", map[string]any{"queue": "emails", "url": "ftp://x"}, "invalid_request"},
		"unknown task":    {"get_task", map[string]any{"id": "task_nope"}, "task_not_found"},
		"unknown queue":   {"get_queue", map[string]any{"queue": "nope"}, "queue_not_found"},
		"unknown arg":     {"list_tasks", map[string]any{"queu": "emails"}, `unknown field "queu"`},
		"unknown setting": {"update_queue_policy", map[string]any{"queue": "emails", "retries": 3}, `unknown setting "retries"`},
		// Errors name the argument at fault.
		"wrong arg type": {"get_task", map[string]any{"id": 5}, "id must be a string, not number"},
		"missing arg":    {"get_task", map[string]any{}, "id is required"},
		"empty arg":      {"get_queue", map[string]any{"queue": ""}, "queue is required"},
		"not an integer": {"list_tasks", map[string]any{"limit": 2.5}, "limit must be an integer"},
		"bad enum":       {"list_tasks", map[string]any{"state": "done"}, `state must be one of pending, running, succeeded, failed, cancelled, not "done"`},
		"bad time":       {"enqueue_task", map[string]any{"queue": "emails", "url": "http://api.test", "run_at": "soon"}, `run_at must be an RFC 3339 time`},
		"setting type":   {"update_queue_policy", map[string]any{"queue": "emails", "max_attempts": "3"}, "max_attempts must be an integer, not string"},
		"setting range":  {"update_queue_policy", map[string]any{"queue": "emails", "backoff_multiplier": 0.5}, "backoff_multiplier must be at least 1"},
	} {
		t.Run(name, func(t *testing.T) {
			text, isError := c.callRaw(tc.tool, tc.args)
			if !isError || !strings.Contains(text, tc.want) {
				t.Errorf("%s = %v %q, want an error containing %q", tc.tool, isError, text, tc.want)
			}
		})
	}

	// Clients that send null for arguments they leave out still work.
	if got := c.call("list_tasks", map[string]any{"queue": "emails", "state": nil, "cursor": nil}); len(got["tasks"].([]any)) != 1 {
		t.Errorf("list_tasks with nulls = %v", got)
	}

	got := c.call("get_task", map[string]any{"id": id})
	if got["task"].(map[string]any)["id"] != id || len(got["attempts"].([]any)) != 0 {
		t.Errorf("get_task = %v", got)
	}

	list := c.call("list_tasks", map[string]any{"queue": "emails", "state": "pending", "sort": "run_at"})
	tasks := list["tasks"].([]any)
	if len(tasks) != 1 {
		t.Fatalf("list_tasks = %v", list)
	}
	if s := tasks[0].(map[string]any); s["id"] != id || s["payload"] != nil || s["headers"] != nil {
		t.Errorf("list_tasks returns summaries without payloads, got %v", s)
	}

	d := c.call("get_task_delivery", map[string]any{"id": id})
	curl, _ := d["curl"].(string)
	if d["url"] != "http://api.test/send" || !strings.Contains(curl, "-H 'X-Tenant: acme'") ||
		!strings.Contains(curl, `--data-raw '{"user_id":7}'`) || !strings.Contains(curl, "Workly-Signature: v1=") {
		t.Errorf("get_task_delivery = %v", d)
	}

	q := c.call("get_queue", map[string]any{"queue": "emails"})
	if q["queue"].(map[string]any)["stats"].(map[string]any)["due"] != 1.0 || q["activity"].(map[string]any)["succeeded"] != 0.0 ||
		len(q["failures"].([]any)) != 0 || q["queue"].(map[string]any)["max_attempts"] == nil {
		t.Errorf("get_queue = %v", q)
	}
	if day, _ := q["last_24h"].(map[string]any); day["succeeded"] != 0.0 || day["failed"] != 0.0 || day["duration_samples"] != 0.0 ||
		!nullKeys(day, "p50_duration_ms", "p95_duration_ms") {
		t.Errorf("get_queue last_24h = %v", q["last_24h"])
	}
	// A task not yet attempted has its timings as null, not left out.
	if s := c.call("list_tasks", map[string]any{"queue": "emails"})["tasks"].([]any)[0].(map[string]any); !nullKeys(s, "started_at", "last_duration_ms", "finished_at") {
		t.Errorf("list_tasks summary of a pending task = %v", s)
	}
	if s := c.call("get_task", map[string]any{"id": id})["task"].(map[string]any); !nullKeys(s, "started_at", "last_duration_ms", "finished_at") {
		t.Errorf("get_task of a pending task = %v", s)
	}
	// list_queues is an overview: current work, the last day and the
	// limits, but not the retry policy.
	c.call("update_queue_policy", map[string]any{"queue": "emails", "max_concurrency": 1, "rate_per_second": 1})
	qs := c.call("list_queues", nil)["queues"].([]any)
	if len(qs) != 2 {
		t.Fatalf("list_queues = %v", qs)
	}
	overview := qs[0].(map[string]any)
	if overview["name"] != "emails" || overview["paused"] != false || overview["max_concurrency"] != 1.0 ||
		overview["rate_per_second"] != 1.0 || overview["stats"].(map[string]any)["due"] != 1.0 ||
		overview["last_24h"].(map[string]any)["succeeded"] != 0.0 {
		t.Errorf("list_queues queue = %v", overview)
	}
	for _, k := range []string{"max_attempts", "min_backoff_seconds", "timeout_seconds", "retry_on_4xx", "created_at"} {
		if _, ok := overview[k]; ok {
			t.Errorf("list_queues shows %s: %v", k, overview)
		}
	}

	if !nullKeys(overview, "auto_paused") {
		t.Errorf("list_queues auto_paused = %v, want null", overview["auto_paused"])
	}
	// auto_pause is set like the other settings, and null turns it off.
	q = c.call("update_queue_policy", map[string]any{"queue": "emails", "auto_pause": map[string]any{"after_failures": 10}})
	if fmt.Sprint(q["auto_pause"]) != "map[after_failures:10]" || !nullKeys(q, "auto_paused") || q["max_concurrency"] != 1.0 {
		t.Errorf("update_queue_policy auto_pause = %v", q)
	}
	q = c.call("update_queue_policy", map[string]any{"queue": "emails", "auto_pause": nil})
	if !nullKeys(q, "auto_pause") {
		t.Errorf("update_queue_policy auto_pause null = %v", q)
	}

	if q := c.call("pause_queue", map[string]any{"queue": "emails"}); q["paused"] != true || q["stats"] == nil || q["internal"] != false {
		t.Errorf("pause_queue = %v", q)
	}
	if q := c.call("resume_queue", map[string]any{"queue": "emails"}); q["paused"] != false {
		t.Errorf("resume_queue = %v", q)
	}

	if got := c.call("cancel_task", map[string]any{"id": id}); got["state"] != "cancelled" {
		t.Errorf("cancel_task = %v", got)
	}
	if got := c.call("cancel_task", map[string]any{"id": id}); got["state"] != "cancelled" {
		t.Errorf("cancelling twice = %v", got) // idempotent, like the API
	}
	if got := c.call("retry_task", map[string]any{"id": id}); got["state"] != "pending" || got["retried_at"] == nil {
		t.Errorf("retry_task = %v", got)
	}
	if got := c.call("retry_failed_tasks", map[string]any{"queue": "emails", "last_error": "HTTP 500"}); got["retried"] != 0.0 {
		t.Errorf("retry_failed_tasks = %v", got)
	}
	if got := c.call("list_tasks", map[string]any{"last_error": "HTTP 500"}); len(got["tasks"].([]any)) != 0 {
		t.Errorf("list_tasks by last error = %v", got)
	}
	if got := c.call("cancel_pending_tasks", map[string]any{"queue": "emails"}); got["cancelled"] != 1.0 {
		t.Errorf("cancel_pending_tasks = %v", got)
	}
}

func TestMCPUpdateQueuePolicy(t *testing.T) {
	h := newServer(t, server.Options{DisableDispatcher: true, MCP: server.MCPFull}).Handler()
	c := mcpClient{t: t, h: h}

	// Creates a missing queue.
	q := c.call("update_queue_policy", map[string]any{"queue": "q", "max_attempts": 3, "rate_per_second": 50, "max_concurrency": 4})
	if q["max_attempts"] != 3.0 || q["rate_per_second"] != 50.0 || q["max_concurrency"] != 4.0 || q["stats"] == nil || q["internal"] != false ||
		q["created"] != true {
		t.Fatalf("create = %v", q)
	}
	// Nothing is due, so how far behind the queue is has no value.
	if !nullKeys(q["stats"].(map[string]any), "oldest_due_at") {
		t.Errorf("stats = %v", q["stats"])
	}
	// Only the settings given change.
	q = c.call("update_queue_policy", map[string]any{"queue": "q", "rate_per_second": 200})
	if q["max_attempts"] != 3.0 || q["rate_per_second"] != 200.0 || q["max_concurrency"] != 4.0 || q["created"] != false {
		t.Fatalf("update = %v", q)
	}
	if s := c.call("list_queues", nil)["queues"].([]any)[0].(map[string]any)["stats"].(map[string]any); !nullKeys(s, "oldest_due_at") {
		t.Errorf("list_queues stats = %v", s)
	}
	// null removes the rate limit.
	q = c.call("update_queue_policy", map[string]any{"queue": "q", "rate_per_second": nil, "timeout_seconds": 5})
	if !nullKeys(q, "rate_per_second") || q["max_concurrency"] != 4.0 || q["timeout_seconds"] != 5.0 || q["max_attempts"] != 3.0 {
		t.Fatalf("null = %v", q)
	}
	if text, isError := c.callRaw("update_queue_policy", map[string]any{"queue": "q", "max_attempts": 0}); !isError || !strings.Contains(text, "invalid_request") {
		t.Errorf("invalid setting = %q", text)
	}
}

func TestMCPWaitForTask(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
		fmt.Fprint(w, `{"error":"database is down"}`)
	}))
	defer target.Close()

	// Run for the dispatcher; requests go straight to the handler.
	srv := newServer(t, server.Options{Addr: "127.0.0.1:0", MCP: server.MCPFull})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- srv.Run(ctx) }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Run: %v", err)
		}
	}()
	c := mcpClient{t: t, h: srv.Handler()}
	c.call("update_queue_policy", map[string]any{"queue": "q", "max_attempts": 3, "min_backoff_seconds": 60})

	task := c.call("enqueue_task", map[string]any{"queue": "q", "url": target.URL})
	got := c.call("wait_for_task", map[string]any{"id": task["id"], "timeout_seconds": 10})
	attempt, _ := got["latest_attempt"].(map[string]any)
	// Attempted, but not finished: it will be retried.
	if got["attempted"] != true || got["finished"] != false || attempt["status_code"] != 503.0 ||
		!strings.Contains(attempt["response_body"].(string), "database is down") || !nullKeys(attempt, "retried_at") {
		t.Fatalf("wait_for_task = %v", got)
	}
	// The summary tells queue wait from handler time.
	if s := got["task"].(map[string]any); s["started_at"] == nil || s["last_duration_ms"] != attempt["duration_ms"] {
		t.Errorf("wait_for_task task = %v, latest attempt %v", s, attempt)
	}
	if s := c.call("list_tasks", map[string]any{"queue": "q"})["tasks"].([]any)[0].(map[string]any); s["started_at"] == nil || s["last_duration_ms"] == nil {
		t.Errorf("list_tasks summary = %v", s)
	}
	// The first attempt already happened, so waiting again returns at once
	// rather than waiting a minute for the retry.
	start := time.Now()
	if got := c.call("wait_for_task", map[string]any{"id": task["id"], "timeout_seconds": 10}); got["attempted"] != true {
		t.Fatalf("second wait = %v", got)
	}
	if time.Since(start) > time.Second {
		t.Errorf("second wait took %v", time.Since(start))
	}
	// One of the queue's 3 attempts used, and 2 left while it waits to retry.
	if got := c.call("get_task", map[string]any{"id": task["id"]}); got["effective_max_attempts"] != 3.0 || got["attempts_remaining"] != 2.0 {
		t.Errorf("get_task attempts = %v of %v left", got["attempts_remaining"], got["effective_max_attempts"])
	}

	// A task scheduled for after the wait would end: no point waiting.
	later := c.call("enqueue_task", map[string]any{"queue": "q", "url": target.URL, "delay_seconds": 3600})
	start = time.Now()
	if got := c.call("wait_for_task", map[string]any{"id": later["id"], "timeout_seconds": 10}); got["attempted"] != false || got["finished"] != false ||
		got["reason_code"] != "scheduled_for_later" || !nullKeys(got, "latest_attempt") {
		t.Errorf("wait for a scheduled task = %v", got)
	}
	if time.Since(start) > time.Second {
		t.Errorf("wait for a scheduled task took %v", time.Since(start))
	}
	// Nor for a paused queue.
	c.call("update_queue_policy", map[string]any{"queue": "held"})
	c.call("pause_queue", map[string]any{"queue": "held"})
	held := c.call("enqueue_task", map[string]any{"queue": "held", "url": target.URL})
	if got := c.call("wait_for_task", map[string]any{"id": held["id"], "timeout_seconds": 10}); got["reason_code"] != "queue_paused" ||
		!strings.Contains(got["reason"].(string), "held") {
		t.Errorf("wait for a task in a paused queue = %v", got)
	}
	// Cancelled before its first attempt: finished, never attempted.
	c.call("cancel_task", map[string]any{"id": later["id"]})
	if got := c.call("wait_for_task", map[string]any{"id": later["id"], "timeout_seconds": 1}); got["attempted"] != false || got["finished"] != true ||
		!nullKeys(got, "latest_attempt") {
		t.Errorf("wait for a cancelled task = %v", got)
	}

	// A network error: the attempt has status_code and response_body as
	// null, and so does its failure group.
	c.call("update_queue_policy", map[string]any{"queue": "down", "max_attempts": 1})
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	refused := c.call("enqueue_task", map[string]any{"queue": "down", "url": closed.URL})
	got = c.call("wait_for_task", map[string]any{"id": refused["id"], "timeout_seconds": 10})
	if a, _ := got["latest_attempt"].(map[string]any); got["finished"] != true || a["outcome"] != "network_error" ||
		!nullKeys(a, "status_code", "response_body") || !strings.Contains(a["error"].(string), "connection refused") {
		t.Fatalf("wait for a refused connection = %v", got)
	}
	groups := c.call("get_queue", map[string]any{"queue": "down"})["failures"].([]any)
	if g := groups[0].(map[string]any); len(groups) != 1 || g["count"] != 1.0 || !nullKeys(g, "status_code", "response_body") {
		t.Errorf("get_queue failures = %v", groups)
	}
}

func TestMCPSchedules(t *testing.T) {
	h := newServer(t, server.Options{DisableDispatcher: true, MCP: server.MCPFull}).Handler()
	c := mcpClient{t: t, h: h}

	// A new schedule needs cron and url; the result previews its slots.
	if text, isError := c.callRaw("update_schedule", map[string]any{"schedule": "nightly", "cron": "@daily"}); !isError || !strings.Contains(text, "invalid_request") {
		t.Errorf("create without url = %q", text)
	}
	sc := c.call("update_schedule", map[string]any{
		"schedule": "nightly", "cron": "0 3 * * *", "timezone": "Europe/Stockholm",
		"url": "http://api.test/report", "payload": map[string]any{"kind": "daily"}, "max_attempts": 5,
	})
	if sc["cron"] != "0 3 * * *" || len(sc["next_runs"].([]any)) != 5 || sc["max_attempts"] != 5.0 {
		t.Fatalf("update_schedule create = %v", sc)
	}
	// Only the settings given change.
	sc = c.call("update_schedule", map[string]any{"schedule": "nightly", "overlap": "allow"})
	if sc["overlap"] != "allow" || sc["max_attempts"] != 5.0 || sc["timezone"] != "Europe/Stockholm" || sc["payload"] == nil {
		t.Fatalf("update_schedule merge = %v", sc)
	}
	// Switching to a text body drops the JSON Content-Type.
	sc = c.call("update_schedule", map[string]any{"schedule": "nightly", "body": "a,b", "content_type": "text/csv"})
	if sc["body"] != "a,b" || sc["payload"] != nil || sc["headers"].(map[string]any)["Content-Type"] != "text/csv" {
		t.Fatalf("update_schedule body = %v", sc)
	}
	if text, isError := c.callRaw("update_schedule", map[string]any{"schedule": "nightly", "retries": 3}); !isError || !strings.Contains(text, `unknown setting "retries"`) {
		t.Errorf("unknown setting = %q", text)
	}
	// Slots carry the schedule's offset, so they read in its timezone.
	if sc["next_run_at"] != sc["next_runs"].([]any)[0] {
		t.Errorf("next_run_at %v, next_runs[0] %v", sc["next_run_at"], sc["next_runs"].([]any)[0])
	}
	if s := c.call("list_schedules", nil)["schedules"].([]any)[0].(map[string]any); s["next_run_at"] != sc["next_run_at"] {
		t.Errorf("list_schedules next_run_at = %v, want %v", s["next_run_at"], sc["next_run_at"])
	}
	for _, slot := range sc["next_runs"].([]any) {
		if s := slot.(string); !strings.HasSuffix(s, "+01:00") && !strings.HasSuffix(s, "+02:00") {
			t.Errorf("next_runs slot %q isn't in Europe/Stockholm", s)
		}
	}

	// A paused schedule's slots are only what would happen if resumed.
	paused := c.call("pause_schedule", map[string]any{"schedule": "nightly"})
	if paused["paused"] != true || paused["paused_at"] == nil || len(paused["next_runs"].([]any)) != 0 || paused["next_run_at"] != nil ||
		len(paused["next_runs_if_resumed"].([]any)) != 5 {
		t.Errorf("pause_schedule = %v", paused)
	}
	if got := c.call("get_schedule", map[string]any{"schedule": "nightly"})["schedule"].(map[string]any); len(got["next_runs"].([]any)) != 0 ||
		got["next_runs_if_resumed"] == nil || got["paused_at"] != paused["paused_at"] {
		t.Errorf("get_schedule while paused = %v", got)
	}
	if got := c.call("list_schedules", nil)["schedules"].([]any)[0].(map[string]any); got["paused_at"] != paused["paused_at"] || got["next_run_at"] != nil {
		t.Errorf("list_schedules while paused = %v", got)
	}
	run := c.call("trigger_schedule", map[string]any{"schedule": "nightly"})
	id, _ := run["id"].(string)
	if !strings.HasPrefix(id, "run_") || run["trigger"] != "manual" || run["state"] != "pending" {
		t.Fatalf("trigger_schedule = %v", run)
	}
	// A pending run has its timings as null, not left out.
	if !nullKeys(run, "started_at", "last_duration_ms", "finished_at") {
		t.Errorf("trigger_schedule of a pending run = %v", run)
	}
	if r := c.call("list_runs", nil)["runs"].([]any)[0].(map[string]any); !nullKeys(r, "started_at", "last_duration_ms") {
		t.Errorf("list_runs summary of a pending run = %v", r)
	}
	if r := c.call("get_run", map[string]any{"id": id})["run"].(map[string]any); !nullKeys(r, "started_at", "last_duration_ms") {
		t.Errorf("get_run of a pending run = %v", r)
	}
	// A running schedule still has paused_at, as null.
	resumed := c.call("resume_schedule", map[string]any{"schedule": "nightly"})
	if resumed["paused"] != false || !nullKeys(resumed, "paused_at") ||
		len(resumed["next_runs"].([]any)) != 5 || resumed["next_runs_if_resumed"] != nil {
		t.Errorf("resume_schedule = %v", resumed)
	}
	if got := c.call("get_schedule", map[string]any{"schedule": "nightly"})["schedule"].(map[string]any); !nullKeys(got, "paused_at") {
		t.Errorf("get_schedule while running = %v", got)
	}
	if got := c.call("list_schedules", nil)["schedules"].([]any)[0].(map[string]any); !nullKeys(got, "paused_at") || got["next_run_at"] == nil {
		t.Errorf("list_schedules while running = %v", got)
	}

	got := c.call("get_schedule", map[string]any{"schedule": "nightly"})
	recent := got["recent_runs"].([]any)
	if got["schedule"].(map[string]any)["name"] != "nightly" || len(recent) != 1 || recent[0].(map[string]any)["id"] != id {
		t.Errorf("get_schedule = %v", got)
	}
	// list_schedules is a summary; the request and policy are in get_schedule.
	list := c.call("list_schedules", nil)["schedules"].([]any)
	if len(list) != 1 {
		t.Fatalf("list_schedules = %v", list)
	}
	summary := list[0].(map[string]any)
	if summary["name"] != "nightly" || summary["cron"] != "0 3 * * *" || summary["timezone"] != "Europe/Stockholm" ||
		summary["url"] != "http://api.test/report" || summary["paused"] != false || summary["next_run_at"] == nil ||
		summary["last_run"].(map[string]any)["id"] != id {
		t.Errorf("list_schedules schedule = %v", summary)
	}
	for _, k := range []string{"headers", "body", "max_attempts", "timeout_seconds", "next_runs", "overlap"} {
		if _, ok := summary[k]; ok {
			t.Errorf("list_schedules shows %s: %v", k, summary)
		}
	}
	if got := c.call("list_runs", map[string]any{"schedule": "nightly", "state": "pending"}); len(got["runs"].([]any)) != 1 {
		t.Errorf("list_runs = %v", got)
	}
	// Without a schedule, runs of every schedule, newest first.
	c.call("update_schedule", map[string]any{"schedule": "hourly", "cron": "@hourly", "url": "http://api.test/sync"})
	hourly := c.call("trigger_schedule", map[string]any{"schedule": "hourly"})
	all := c.call("list_runs", map[string]any{"state": "pending"})["runs"].([]any)
	if len(all) != 2 || all[0].(map[string]any)["id"] != hourly["id"] || all[0].(map[string]any)["schedule"] != "hourly" ||
		all[1].(map[string]any)["schedule"] != "nightly" {
		t.Errorf("list_runs across schedules = %v", all)
	}
	if got := c.call("get_run", map[string]any{"id": id}); got["run"].(map[string]any)["id"] != id || len(got["attempts"].([]any)) != 0 {
		t.Errorf("get_run = %v", got)
	}
	d := c.call("get_run_delivery", map[string]any{"id": id})
	if curl, _ := d["curl"].(string); !strings.Contains(curl, "Workly-Run-Id: "+id) || !strings.Contains(curl, "--data-raw 'a,b'") {
		t.Errorf("get_run_delivery = %v", d)
	}
	if got := c.call("cancel_run", map[string]any{"id": id}); got["state"] != "cancelled" {
		t.Errorf("cancel_run = %v", got)
	}
	if got := c.call("retry_run", map[string]any{"id": id}); got["state"] != "pending" {
		t.Errorf("retry_run = %v", got)
	}
	for name, tc := range map[string]struct {
		tool string
		args map[string]any
		want string
	}{
		"unknown schedule": {"get_schedule", map[string]any{"schedule": "nope"}, "schedule_not_found"},
		"unknown run":      {"get_run", map[string]any{"id": "run_nope"}, "run_not_found"},
		"bad state":        {"list_runs", map[string]any{"schedule": "nightly", "state": "done"}, "state must be one of"},
		"runs of unknown":  {"list_runs", map[string]any{"schedule": "nope"}, "schedule_not_found"},
	} {
		t.Run(name, func(t *testing.T) {
			text, isError := c.callRaw(tc.tool, tc.args)
			if !isError || !strings.Contains(text, tc.want) {
				t.Errorf("%s = %v %q, want an error containing %q", tc.tool, isError, text, tc.want)
			}
		})
	}
}

func TestMCPGroups(t *testing.T) {
	st := newStore(t, true)
	h := newServer(t, server.Options{Store: st, DisableDispatcher: true, MCP: server.MCPFull}).Handler()
	c := mcpClient{t: t, h: h}

	res := doBody(t, h, "POST", "/v1/groups", "", `{"name": "prices", "on_complete": {"url": "https://example.test/done"}}`)
	id := res.json["id"].(string)
	ok := c.call("enqueue_task", map[string]any{"queue": "prices", "url": "https://example.test/ok", "group_id": id})
	bad := c.call("enqueue_task", map[string]any{"queue": "prices", "url": "https://example.test/bad", "group_id": id})
	if ok["group_id"] != id {
		t.Fatalf("enqueue_task = %v", ok)
	}
	do(t, h, "POST", "/v1/groups/"+id+"/close", "")

	q, err := st.GetQueue(t.Context(), server.DefaultWorkspace, "prices")
	if err != nil {
		t.Fatal(err)
	}
	claimed, err := st.ClaimTasks(t.Context(), q, 10, time.Now(), time.Minute)
	if err != nil || len(claimed) != 2 {
		t.Fatalf("ClaimTasks = %d, %v", len(claimed), err)
	}
	for _, task := range claimed {
		r := store.AttemptResult{
			Attempt:   store.Attempt{TaskID: task.ID, Number: 1, StartedAt: time.Now(), FinishedAt: time.Now(), Outcome: store.OutcomeSuccess},
			NextState: store.TaskSucceeded,
		}
		if task.ID == bad["id"] {
			status := 400
			r.Outcome, r.StatusCode, r.Error, r.NextState = store.OutcomeHTTPError, &status, "HTTP 400", store.TaskFailed
		}
		if _, err := st.FinishAttempt(t.Context(), server.DefaultWorkspace, r); err != nil {
			t.Fatal(err)
		}
	}

	if got := c.call("list_groups", map[string]any{"status": "failed"}); len(got["groups"].([]any)) != 1 ||
		!nullKeys(got["groups"].([]any)[0].(map[string]any), "idempotency_key") {
		t.Errorf("list_groups = %v", got)
	}
	got := c.call("get_group", map[string]any{"id": id})
	failed := got["failed_tasks"].([]any)
	if got["group"].(map[string]any)["status"] != "failed" || len(failed) != 1 || failed[0].(map[string]any)["id"] != bad["id"] ||
		got["callback_task"].(map[string]any)["queue"] != "_callbacks" {
		t.Errorf("get_group = %v", got)
	}
	if got := c.call("list_tasks", map[string]any{"group_id": id}); len(got["tasks"].([]any)) != 2 {
		t.Errorf("list_tasks(group_id) = %v", got)
	}
	if text, isError := c.callRaw("get_group", map[string]any{"id": "grp_nope"}); !isError || !strings.Contains(text, "group_not_found") {
		t.Errorf("get_group(unknown) = %q", text)
	}
}

func TestMCPWaitForRun(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"rows":42}`)
	}))
	defer target.Close()
	srv := newServer(t, server.Options{Addr: "127.0.0.1:0", MCP: server.MCPFull})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- srv.Run(ctx) }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Run: %v", err)
		}
	}()
	c := mcpClient{t: t, h: srv.Handler()}
	c.call("update_schedule", map[string]any{"schedule": "report", "cron": "@yearly", "url": target.URL})
	run := c.call("trigger_schedule", map[string]any{"schedule": "report"})
	got := c.call("wait_for_run", map[string]any{"id": run["id"], "timeout_seconds": 10})
	attempt, _ := got["latest_attempt"].(map[string]any)
	if got["attempted"] != true || got["finished"] != true || got["run"].(map[string]any)["state"] != "succeeded" || !strings.Contains(attempt["response_body"].(string), "42") {
		t.Fatalf("wait_for_run = %v", got)
	}
	if r := got["run"].(map[string]any); r["started_at"] == nil || r["last_duration_ms"] != attempt["duration_ms"] {
		t.Errorf("wait_for_run run = %v, latest attempt %v", r, attempt)
	}
	// After a success, the queue-like health numbers for the day.
	q := c.call("enqueue_task", map[string]any{"queue": "fast", "url": target.URL})
	c.call("wait_for_task", map[string]any{"id": q["id"], "timeout_seconds": 10})
	day := c.call("list_queues", nil)["queues"].([]any)[0].(map[string]any)["last_24h"].(map[string]any)
	if day["succeeded"] != 1.0 || day["duration_samples"] != 1.0 || day["p50_duration_ms"] == nil || day["p95_duration_ms"] == nil {
		t.Errorf("list_queues last_24h = %v", day)
	}
}

// nullKeys reports whether m has each of keys, as null: tools return fields
// with no value as null rather than leaving them out.
func nullKeys(m map[string]any, keys ...string) bool {
	for _, k := range keys {
		if v, ok := m[k]; !ok || v != nil {
			return false
		}
	}
	return true
}

func TestMCPWorkflows(t *testing.T) {
	h := newServer(t, server.Options{DisableDispatcher: true, MCP: server.MCPFull}).Handler()
	c := mcpClient{t: t, h: h}
	doBody(t, h, "PUT", "/v1/workflows/refresh", "", `{"steps": [
		{"name": "prices", "url": "https://example.test/prices"},
		{"name": "analytics", "url": "https://example.test/analytics", "depends_on": ["prices"]}]}`)

	list := c.call("list_workflows", map[string]any{})
	w := list["workflows"].([]any)[0].(map[string]any)
	if w["name"] != "refresh" || fmt.Sprint(w["steps"]) != "[map[depends_on:[] name:prices] map[depends_on:[prices] name:analytics]]" {
		t.Fatalf("list_workflows = %v", list)
	}
	run := c.call("trigger_workflow", map[string]any{"workflow": "refresh", "input": map[string]any{"date": "2026-11-13"}, "idempotency_key": "d1"})
	id, _ := run["id"].(string)
	steps := run["steps"].([]any)
	if run["status"] != "running" || steps[1].(map[string]any)["status"] != "blocked" {
		t.Fatalf("trigger_workflow = %v", run)
	}
	if again := c.call("trigger_workflow", map[string]any{"workflow": "refresh", "idempotency_key": "d1"}); again["id"] != id {
		t.Fatalf("trigger_workflow again = %v", again)
	}
	got := c.call("get_workflow_run", map[string]any{"id": id})
	if fmt.Sprint(got["steps"].([]any)[1].(map[string]any)["blocked_by"]) != "[prices]" {
		t.Fatalf("get_workflow_run = %v", got)
	}
	got = c.call("get_workflow", map[string]any{"workflow": "refresh"})
	if len(got["recent_runs"].([]any)) != 1 {
		t.Fatalf("get_workflow = %v", got)
	}
	// A step's unset fields are there: depends_on empty, the rest null.
	first := got["workflow"].(map[string]any)["steps"].([]any)[0].(map[string]any)
	if fmt.Sprint(first["depends_on"]) != "[]" || !nullKeys(first, "headers", "payload", "body", "timeout_seconds") {
		t.Errorf("get_workflow first step = %v", first)
	}
	if got := c.call("cancel_workflow_run", map[string]any{"id": id}); got["status"] != "cancelled" {
		t.Fatalf("cancel_workflow_run = %v", got)
	}
	if got := c.call("list_workflow_runs", map[string]any{"status": "cancelled"}); len(got["workflow_runs"].([]any)) != 1 {
		t.Fatalf("list_workflow_runs = %v", got)
	}
	if got := c.call("retry_workflow_run", map[string]any{"id": id}); got["status"] != "running" || got["attempt"] != float64(2) {
		t.Fatalf("retry_workflow_run = %v", got)
	}
	// last_run is the same summary as the run's own.
	runSummary := c.call("list_workflow_runs", map[string]any{"workflow": "refresh"})["workflow_runs"].([]any)[0].(map[string]any)
	if runSummary["attempt"] != float64(2) || runSummary["version"] != float64(1) {
		t.Fatalf("list_workflow_runs = %v", runSummary)
	}
	listed := c.call("list_workflows", map[string]any{})["workflows"].([]any)[0].(map[string]any)["last_run"]
	detail := c.call("get_workflow", map[string]any{"workflow": "refresh"})["workflow"].(map[string]any)
	for name, last := range map[string]any{"list_workflows": listed, "get_workflow": detail["last_run"]} {
		last := last.(map[string]any)
		for _, k := range []string{"id", "attempt", "version", "status", "retried_at", "idempotency_key"} {
			if fmt.Sprint(last[k]) != fmt.Sprint(runSummary[k]) {
				t.Errorf("%s last_run %s = %v, want %v", name, k, last[k], runSummary[k])
			}
		}
	}

	// update_schedule switches a schedule between calling a URL and
	// starting a workflow.
	s := c.call("update_schedule", map[string]any{"schedule": "nightly", "cron": "0 3 * * *", "url": "https://example.test/x"})
	if s["url"] != "https://example.test/x" {
		t.Fatalf("update_schedule = %v", s)
	}
	s = c.call("update_schedule", map[string]any{"schedule": "nightly", "workflow": "refresh"})
	// A workflow schedule has no url, and no request settings.
	if s["workflow"] != "refresh" || !nullKeys(s, "url", "method", "headers", "timeout_seconds") {
		t.Fatalf("update_schedule to a workflow = %v", s)
	}
	if got := c.call("list_schedules", nil)["schedules"].([]any)[0].(map[string]any); got["workflow"] != "refresh" || !nullKeys(got, "url") {
		t.Fatalf("list_schedules of a workflow schedule = %v", got)
	}
	if s = c.call("update_schedule", map[string]any{"schedule": "nightly", "timezone": "Europe/Stockholm"}); s["workflow"] != "refresh" {
		t.Fatalf("update_schedule of a workflow schedule = %v", s)
	}
	if s = c.call("update_schedule", map[string]any{"schedule": "nightly", "url": "https://example.test/y"}); s["url"] != "https://example.test/y" ||
		!nullKeys(s, "workflow") || s["method"] != "POST" {
		t.Fatalf("update_schedule back to a url = %v", s)
	}

	// Workly's own queues are marked internal; the application's aren't.
	c.call("enqueue_task", map[string]any{"queue": "emails", "url": "https://example.test/hook"})
	internal := map[string]any{}
	for _, q := range c.call("list_queues", nil)["queues"].([]any) {
		q := q.(map[string]any)
		internal[q["name"].(string)] = q["internal"]
	}
	if internal["_workflows"] != true || internal["emails"] != false {
		t.Errorf("list_queues internal = %v", internal)
	}
	if q := c.call("get_queue", map[string]any{"queue": "_workflows"})["queue"].(map[string]any); q["internal"] != true {
		t.Errorf("get_queue _workflows = %v", q)
	}
}

func TestMCPDelete(t *testing.T) {
	h := newServer(t, server.Options{DisableDispatcher: true, MCP: server.MCPFull}).Handler()
	c := mcpClient{t: t, h: h}

	// A queue with work still to deliver isn't deleted.
	c.call("enqueue_task", map[string]any{"queue": "emails", "url": "https://example.test/hook"})
	if text, isError := c.callRaw("delete_queue", map[string]any{"queue": "emails"}); !isError || !strings.Contains(text, "invalid_state") || !strings.Contains(text, "still has tasks to deliver (1 due") {
		t.Errorf("delete_queue with a pending task = %q", text)
	}
	c.call("enqueue_task", map[string]any{"queue": "emails", "url": "https://example.test/hook"})
	c.call("cancel_pending_tasks", map[string]any{"queue": "emails"})
	// It reports what went with it, by state.
	if got := c.call("delete_queue", map[string]any{"queue": "emails"}); got["deleted"] != true ||
		fmt.Sprint(got["tasks_deleted"]) != "map[cancelled:2 failed:0 succeeded:0 total:2]" {
		t.Errorf("delete_queue = %v", got)
	}
	if text, isError := c.callRaw("get_queue", map[string]any{"queue": "emails"}); !isError || !strings.Contains(text, "queue_not_found") {
		t.Errorf("get_queue after delete = %q", text)
	}
	if text, isError := c.callRaw("delete_queue", map[string]any{"queue": "_workflows"}); !isError || !strings.Contains(text, "Workly's own") {
		t.Errorf("delete_queue _workflows = %q", text)
	}

	c.call("update_schedule", map[string]any{"schedule": "nightly", "cron": "@daily", "url": "https://example.test/x"})
	if got := c.call("delete_schedule", map[string]any{"schedule": "nightly"}); got["deleted"] != true {
		t.Errorf("delete_schedule = %v", got)
	}
	if text, isError := c.callRaw("delete_schedule", map[string]any{"schedule": "nightly"}); !isError || !strings.Contains(text, "not_found") {
		t.Errorf("delete_schedule again = %q", text)
	}

	doBody(t, h, "PUT", "/v1/workflows/refresh", "", `{"steps": [{"name": "prices", "url": "https://example.test/prices"}]}`)
	if got := c.call("delete_workflow", map[string]any{"workflow": "refresh"}); got["deleted"] != true {
		t.Errorf("delete_workflow = %v", got)
	}
	if got := c.call("list_workflows", map[string]any{}); len(got["workflows"].([]any)) != 0 {
		t.Errorf("list_workflows after delete = %v", got)
	}
}

func TestMCPDocs(t *testing.T) {
	c := mcpClient{t: t, h: newServer(t, server.Options{DisableDispatcher: true}).Handler()}

	list := c.call("get_docs", map[string]any{})
	pages, _ := list["pages"].([]any)
	var names []string
	for _, p := range pages {
		names = append(names, p.(map[string]any)["page"].(string))
	}
	for _, want := range []string{"index", "quickstart", "workflows", "sdks/python", "sdks/typescript", "cli"} {
		if !slices.Contains(names, want) {
			t.Errorf("pages = %v, missing %s", names, want)
		}
	}
	if names[0] != "index" || names[1] != "quickstart" {
		t.Errorf("pages start %v, want the sidebar's order", names[:2])
	}

	// A page is Markdown as it is, not JSON, with links to other pages on the
	// docs site.
	text, isError := c.callRaw("get_docs", map[string]any{"page": "quickstart"})
	if isError || !strings.HasPrefix(text, "# Quickstart\n") {
		t.Fatalf("quickstart = %.200s", text)
	}
	if !strings.Contains(text, "](https://workly.run/docs/schedules/)") || strings.Contains(text, "](schedules.md") {
		t.Errorf("quickstart's links aren't absolute:\n%s", text)
	}
	if text, _ := c.callRaw("get_docs", map[string]any{"page": "sdks/python"}); !strings.Contains(text, "client.workflows.put(") {
		t.Errorf("sdks/python = %.200s", text)
	}

	if text, isError := c.callRaw("get_docs", map[string]any{"page": "nope"}); !isError || !strings.Contains(text, "page") {
		t.Errorf("unknown page = %q, error %v", text, isError)
	}
}

// TestMCPWaitForExitsOnShutdown verifies that an active 60s wait_for_task
// returns promptly when the server shuts down rather than blocking
// srv.Shutdown until ShutdownTimeout.
func TestMCPWaitForExitsOnShutdown(t *testing.T) {
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case started <- struct{}{}:
		default:
		}
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer target.Close()
	defer close(release)

	ready := make(chan net.Addr, 1)
	srv := newServer(t, server.Options{
		Addr:            "127.0.0.1:0",
		MCP:             server.MCPFull,
		ShutdownTimeout: 3 * time.Second,
		OnReady:         func(addr net.Addr) { ready <- addr },
	})
	ctx, cancel := context.WithCancel(context.Background())
	runDone := make(chan error, 1)
	go func() { runDone <- srv.Run(ctx) }()
	base := "http://" + (<-ready).String()

	callMCP := func(name string, args map[string]any) map[string]any {
		t.Helper()
		body, _ := json.Marshal(map[string]any{
			"jsonrpc": "2.0", "id": 1, "method": "tools/call",
			"params": map[string]any{"name": name, "arguments": args},
		})
		resp, err := http.Post(base+"/mcp", "application/json", bytes.NewReader(body))
		if err != nil {
			t.Fatalf("POST /mcp %s: %v", name, err)
		}
		defer resp.Body.Close()
		var rpc struct {
			Result struct {
				Content []struct{ Text string } `json:"content"`
			} `json:"result"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&rpc); err != nil {
			t.Fatalf("decode %s: %v", name, err)
		}
		var out map[string]any
		if len(rpc.Result.Content) > 0 {
			_ = json.Unmarshal([]byte(rpc.Result.Content[0].Text), &out)
		}
		return out
	}

	task := callMCP("enqueue_task", map[string]any{"queue": "slow", "url": target.URL})
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("delivery did not start")
	}

	waitRes := make(chan map[string]any, 1)
	go func() {
		waitRes <- callMCP("wait_for_task", map[string]any{"id": task["id"], "timeout_seconds": 60})
	}()
	// Give wait_for_task a moment to enter its select.
	time.Sleep(100 * time.Millisecond)

	begin := time.Now()
	cancel()
	select {
	case got := <-waitRes:
		if got["reason_code"] != "shutdown" {
			t.Fatalf("wait_for_task on shutdown = %v, want reason_code=shutdown", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("wait_for_task did not exit promptly on server shutdown")
	}
	if err := <-runDone; err != nil {
		t.Fatalf("Run shutdown error (took %v): %v", time.Since(begin), err)
	}
}
