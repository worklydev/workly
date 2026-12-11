package server_test

import (
	"bufio"
	"context"
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/worklydev/workly/server"
)

func TestCrossOriginProtection(t *testing.T) {
	h := newServer(t, server.Options{DisableDispatcher: true}).Handler()

	// Cross-origin POSTs with Origin or Sec-Fetch-Site are rejected.
	for name, headers := range map[string]map[string]string{
		"cross-origin header": {"Origin": "https://evil.test"},
		"sec-fetch-site":      {"Sec-Fetch-Site": "cross-site"},
	} {
		t.Run(name, func(t *testing.T) {
			req := httptest.NewRequest("POST", "/v1/queues/q/tasks", strings.NewReader(`{"url":"https://example.test"}`))
			req.Header.Set("Content-Type", "application/json")
			for k, v := range headers {
				req.Header.Set(k, v)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), `"forbidden"`) {
				t.Fatalf("POST with %s = %d %s", name, rec.Code, rec.Body.String())
			}
		})
	}

	// Same-origin browser requests and non-browser clients succeed.
	for name, headers := range map[string]map[string]string{
		"non-browser":    {},
		"same-origin":    {"Origin": "http://example.com", "Sec-Fetch-Site": "same-origin"},
		"sec-fetch-none": {"Sec-Fetch-Site": "none"},
	} {
		t.Run(name, func(t *testing.T) {
			req := httptest.NewRequest("POST", "/v1/queues/q/tasks", strings.NewReader(`{"url":"https://example.test"}`))
			req.Header.Set("Content-Type", "application/json")
			for k, v := range headers {
				req.Header.Set(k, v)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusCreated {
				t.Fatalf("POST %s = %d %s", name, rec.Code, rec.Body.String())
			}
		})
	}

	// /v1 responses carry Cache-Control: no-store.
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/v1/queues", nil))
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("GET /v1/queues Cache-Control = %q, want no-store", got)
	}
}

func TestMCPSecurityHardening(t *testing.T) {
	h := newServer(t, server.Options{DisableDispatcher: true, MCP: server.MCPFull}).Handler()

	// Sec-Fetch-Site: cross-site is rejected even without Origin.
	req := httptest.NewRequest("POST", "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("POST /mcp cross-site = %d %s", rec.Code, rec.Body.String())
	}

	// Over TLS, an http:// Origin matching the host is still rejected.
	req = httptest.NewRequest("POST", "https://example.com/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	req.TLS = &tls.ConnectionState{}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "http://example.com")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("POST https /mcp with http Origin = %d %s", rec.Code, rec.Body.String())
	}

	// ".." path segment in delete_queue gets redirected (307) by ServeMux and
	// must be reported as an error, not success.
	c := mcpClient{t: t, h: h}
	_, isErr := c.callRaw("delete_queue", map[string]any{"name": ".."})
	if !isErr {
		t.Fatal("delete_queue with '..' succeeded, want error")
	}
}

func TestReadyzSanitizesDatabaseErrors(t *testing.T) {
	st := newStore(t, true)
	h := newServer(t, server.Options{Store: st, DisableDispatcher: true}).Handler()
	st.Close()

	res := do(t, h, "GET", "/readyz", "")
	if res.status != 503 || errorCode(res) != "database_unavailable" {
		t.Fatalf("GET /readyz = %d %s", res.status, res.body)
	}
	if strings.Contains(res.body, "sql:") {
		t.Fatalf("GET /readyz leaked internal DB error: %s", res.body)
	}
}

type recordingAdmission struct {
	tasks  []int
	reject error
}

func (a *recordingAdmission) AdmitTasks(_ context.Context, _ server.WorkspaceID, n int) error {
	a.tasks = append(a.tasks, n)
	return a.reject
}

func (a *recordingAdmission) AdmitSchedule(_ context.Context, _ server.WorkspaceID, _ server.ScheduleAdmission) error {
	return nil
}

func TestAdmissionOnTriggerScheduleAndEmptyCloseGroup(t *testing.T) {
	adm := &recordingAdmission{}
	h := newServer(t, server.Options{
		DisableDispatcher: true,
		Admission:         adm,
	}).Handler()

	// URL schedule trigger admits 1 task.
	if r := doBody(t, h, "PUT", "/v1/schedules/daily", "", `{"cron":"0 * * * *","url":"https://example.test/hook"}`); r.status != 201 {
		t.Fatalf("PUT schedule = %d %s", r.status, r.body)
	}
	if r := do(t, h, "POST", "/v1/schedules/daily/trigger", ""); r.status != 201 {
		t.Fatalf("trigger URL schedule = %d %s", r.status, r.body)
	}

	// Workflow schedule trigger admits len(steps) tasks.
	if r := doBody(t, h, "PUT", "/v1/workflows/pipe", "", `{"steps":[
		{"name":"a","url":"https://example.test/a"},
		{"name":"b","url":"https://example.test/b","depends_on":["a"]},
		{"name":"c","url":"https://example.test/c","depends_on":["b"]}
	]}`); r.status != 201 {
		t.Fatalf("PUT workflow = %d %s", r.status, r.body)
	}
	if r := doBody(t, h, "PUT", "/v1/schedules/wf", "", `{"cron":"0 * * * *","workflow":"pipe"}`); r.status != 201 {
		t.Fatalf("PUT workflow schedule = %d %s", r.status, r.body)
	}
	if r := do(t, h, "POST", "/v1/schedules/wf/trigger", ""); r.status != 201 {
		t.Fatalf("trigger workflow schedule = %d %s", r.status, r.body)
	}

	// Closing an empty group with on_complete admits 1 callback task.
	g := doBody(t, h, "POST", "/v1/groups", "", `{"on_complete":{"url":"https://example.test/done"}}`)
	if g.status != 201 {
		t.Fatalf("POST group = %d %s", g.status, g.body)
	}
	gid := g.json["id"].(string)
	if r := do(t, h, "POST", "/v1/groups/"+gid+"/close", ""); r.status != 200 {
		t.Fatalf("close empty group = %d %s", r.status, r.body)
	}

	want := []int{1, 3, 1}
	if len(adm.tasks) != len(want) || adm.tasks[0] != want[0] || adm.tasks[1] != want[1] || adm.tasks[2] != want[2] {
		t.Fatalf("AdmitTasks counts = %v, want %v", adm.tasks, want)
	}
}

func TestValidationHardening(t *testing.T) {
	h := newServer(t, server.Options{DisableDispatcher: true}).Handler()

	bigVal := strings.Repeat("a", 9000)
	for name, body := range map[string]string{
		"content_type CRLF":      `{"url":"https://example.test","body":"hi","content_type":"text/plain\r\nX-Evil: 1"}`,
		"empty hostname":         `{"url":"http://:8080/path"}`,
		"oversized header":       `{"url":"https://example.test","headers":{"X-Big":"` + bigVal + `"}}`,
		"delay_seconds overflow": `{"url":"https://example.test","delay_seconds":1e12}`,
	} {
		t.Run(name, func(t *testing.T) {
			res := doBody(t, h, "POST", "/v1/queues/q/tasks", "", body)
			if res.status != 400 || errorCode(res) != "invalid_request" {
				t.Fatalf("POST %s = %d %s", name, res.status, res.body)
			}
		})
	}

	// Workflow max_duration_seconds overflow.
	res := doBody(t, h, "PUT", "/v1/workflows/w", "", `{"max_duration_seconds":1e12,"steps":[{"name":"a","url":"https://example.test"}]}`)
	if res.status != 400 || errorCode(res) != "invalid_request" {
		t.Fatalf("PUT workflow overflow = %d %s", res.status, res.body)
	}
}

func TestOpenStoreRedactsUnsupportedURL(t *testing.T) {
	_, err := server.OpenStore(t.Context(), "mysql://admin:super-secret-pw@db.internal/workly")
	if err == nil {
		t.Fatal("expected error")
	}
	if strings.Contains(err.Error(), "super-secret-pw") {
		t.Fatalf("OpenStore error leaked credentials: %v", err)
	}
}

func TestEventsConnectionLimit(t *testing.T) {
	ts := httptest.NewServer(newServer(t, server.Options{DisableDispatcher: true}).Handler())
	defer ts.Close()

	// Open 64 concurrent streams (the per-workspace cap) and wait for each to
	// flush its initial ready event so acquire() has definitely run.
	const capPerWS = 64
	cancels := make([]context.CancelFunc, 0, capPerWS)
	resps := make([]*http.Response, 0, capPerWS)
	defer func() {
		for _, c := range cancels {
			c()
		}
		for _, r := range resps {
			r.Body.Close()
		}
	}()
	for range capPerWS {
		ctx, cancel := context.WithCancel(t.Context())
		req, _ := http.NewRequestWithContext(ctx, "GET", ts.URL+"/v1/events", nil)
		resp, err := ts.Client().Do(req)
		if err != nil {
			cancel()
			t.Fatal(err)
		}
		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			cancel()
			t.Fatalf("stream status = %d, want 200", resp.StatusCode)
		}
		// Read the first line so we know the handler has registered the stream.
		_, _ = bufio.NewReader(resp.Body).ReadString('\n')
		cancels = append(cancels, cancel)
		resps = append(resps, resp)
	}

	resp, err := ts.Client().Get(ts.URL + "/v1/events")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("65th stream status = %d, want 429", resp.StatusCode)
	}
}
