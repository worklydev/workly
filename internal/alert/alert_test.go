package alert

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/worklydev/workly/internal/store"
	"github.com/worklydev/workly/internal/store/sqlite"
	"github.com/worklydev/workly/internal/workspace"
)

func TestParseTarget(t *testing.T) {
	tests := []struct {
		typ    store.AlertChannelType
		target string
		want   string // "" for an error
	}{
		{store.AlertEmail, "ops@example.com", "ops@example.com"},
		{store.AlertEmail, " ops@example.com ", "ops@example.com"},
		{store.AlertEmail, "Ops <ops@example.com>", ""},
		{store.AlertEmail, "ops", ""},
		{store.AlertEmail, "ops@example.com\r\nBcc: x@example.com", ""},
		{store.AlertSlack, "https://hooks.slack.com/services/T0/B0/abc", "https://hooks.slack.com/services/T0/B0/abc"},
		{store.AlertSlack, "https://hooks.slack.com/", ""},
		{store.AlertSlack, "https://hooks.slack.com/services/T0\tB0/abc", ""},
		{store.AlertSlack, "https://hooks.slack.com/services/T0/B0/abc?foo=bar", ""},
		{store.AlertSlack, "https://hooks.slack.com/services/T0/B0/abc#frag", ""},
		{store.AlertSlack, "https://hooks.slack.com/services/" + strings.Repeat("a", 2048), ""},
		{store.AlertSlack, "https://hooks.slack.com.evil.test/services/x", ""},
		{store.AlertSlack, "http://hooks.slack.com/services/x", ""},
		{store.AlertSlack, "https://example.com/hook", ""},
		{"sms", "+46700000000", ""},
	}
	for _, tt := range tests {
		got, err := ParseTarget(tt.typ, tt.target)
		if tt.want == "" && err == nil || tt.want != "" && (err != nil || got != tt.want) {
			t.Errorf("ParseTarget(%s, %q) = %q, %v; want %q", tt.typ, tt.target, got, err, tt.want)
		}
	}
}

func TestMasked(t *testing.T) {
	tests := []struct {
		c    store.AlertChannel
		want string
	}{
		{store.AlertChannel{Type: store.AlertEmail, Target: "ops@example.com"}, "ops@example.com"},
		{store.AlertChannel{Type: store.AlertSlack, Target: "https://hooks.slack.com/services/T0/B0/abcdefgh1234"},
			"https://hooks.slack.com/services/…1234"},
		{store.AlertChannel{Type: store.AlertSlack, Target: "https://hooks.slack.com/services/ab"},
			"https://hooks.slack.com/services/…"},
		{store.AlertChannel{Type: store.AlertSlack, Target: "https://hooks.slack.com/secret-without-slash"},
			"https://hooks.slack.com/…"},
	}
	for _, tt := range tests {
		if got := Masked(tt.c); got != tt.want {
			t.Errorf("Masked(%q) = %q, want %q", tt.c.Target, got, tt.want)
		}
	}
}

func TestFailureMessage(t *testing.T) {
	since := time.Date(2026, 10, 6, 14, 2, 0, 0, time.UTC)
	emails := store.AlertFailures{
		AlertSubject: store.AlertSubject{Kind: store.AlertQueue, Name: "emails"},
		Since:        since,
		Total:        16,
		Groups: []store.AlertErrorGroup{
			{Error: "HTTP 503 <html>", Count: 9},
			{Error: "no response within 30s", Count: 3},
			{Error: "", Count: 2},
			{Error: "HTTP 500", Count: 1},
			{Error: "HTTP 502", Count: 1},
		},
	}
	nightly := store.AlertFailures{
		AlertSubject: store.AlertSubject{Kind: store.AlertSchedule, Name: "nightly"},
		Since:        since,
		Total:        1,
		Groups:       []store.AlertErrorGroup{{Error: "HTTP 500", Count: 1}},
	}

	m := failureMessage("", []store.AlertFailures{emails}, "https://workly.example.com/", 30*time.Minute)
	if m.Subject != "Queue emails: 16 tasks failed" {
		t.Errorf("subject = %q", m.Subject)
	}
	for _, want := range []string{
		"Queue emails: 16 tasks failed since Oct 6, 14:02 UTC.",
		"  9 × HTTP 503 <html>\n  3 × no response within 30s\n  2 × no error recorded\n  2 more with 2 other errors\n",
		"https://workly.example.com/queues/emails?state=failed",
		"every 30 minutes",
		"Manage alerts: https://workly.example.com/alerts",
	} {
		if !strings.Contains(m.Text, want) {
			t.Errorf("text doesn't contain %q:\n%s", want, m.Text)
		}
	}
	for _, want := range []string{
		"*Queue `emails`*: 16 tasks failed",
		"> 9 × HTTP 503 &lt;html&gt;",
		"<https://workly.example.com/queues/emails?state=failed|Open in Workly>",
	} {
		if !strings.Contains(m.Slack, want) {
			t.Errorf("Slack text doesn't contain %q:\n%s", want, m.Slack)
		}
	}
	if strings.Contains(m.Text, "Workspace") {
		t.Errorf("the only workspace is named:\n%s", m.Text)
	}

	m = failureMessage("Acme\r\nBcc: x", []store.AlertFailures{emails, nightly}, "", time.Hour)
	if m.Subject != "[Acme Bcc: x] Failures in emails and nightly" {
		t.Errorf("subject = %q", m.Subject)
	}
	if !strings.Contains(m.Text, "Schedule nightly: 1 run failed") || !strings.Contains(m.Text, "every hour") ||
		strings.Contains(m.Text, "http") {
		t.Errorf("text without links:\n%s", m.Text)
	}
}

func TestSlack(t *testing.T) {
	var got map[string]any
	status := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&got)
		w.WriteHeader(status)
		_, _ = io.WriteString(w, "no_service")
	}))
	defer srv.Close()
	s := NewSender(nil, "")
	s.Client.Transport = to(srv)

	c := store.AlertChannel{Type: store.AlertSlack, Target: SlackPrefix + "services/T0/B0/secret"}
	if err := s.Send(t.Context(), c, Message{Slack: "hi"}); err != nil || got["text"] != "hi" {
		t.Fatalf("Send = %v, posted %v", err, got)
	}
	status = http.StatusNotFound
	if err := s.Send(t.Context(), c, Message{Slack: "hi"}); err == nil || !strings.Contains(err.Error(), "no_service") {
		t.Fatalf("Send to a removed webhook = %v", err)
	}
	srv.Close()
	err := s.Send(t.Context(), c, Message{Slack: "hi"})
	if err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatalf("Send to nowhere = %v; want an error without the URL", err)
	}

	// Malformed URLs must not echo the webhook secret either.
	bad := store.AlertChannel{Type: store.AlertSlack, Target: SlackPrefix + "services/T0/%ZZ/supersecret"}
	if err := s.Send(t.Context(), bad, Message{Slack: "hi"}); err == nil || strings.Contains(err.Error(), "supersecret") {
		t.Fatalf("Send to malformed URL = %v; want an error without the secret", err)
	}

	// DialControl must be applied to the Slack client and disable env proxies.
	var dialed bool
	blocked := NewSender(nil, "", func(network, address string, _ syscall.RawConn) error {
		dialed = true
		return errors.New("blocked by policy")
	})
	if tr, ok := blocked.Client.Transport.(*http.Transport); !ok || tr.Proxy != nil {
		t.Fatalf("expected custom transport with Proxy=nil when DialControl is set")
	}
	local := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer local.Close()
	if err := blocked.Send(t.Context(), store.AlertChannel{Type: store.AlertSlack, Target: local.URL}, Message{Slack: "hi"}); err == nil || !dialed {
		t.Fatalf("Send with DialControl = %v (dialed=%v), want policy error", err, dialed)
	}

	if err := s.Send(t.Context(), store.AlertChannel{Type: store.AlertEmail, Target: "a@example.com"}, Message{}); err != ErrNoMailer {
		t.Fatalf("email without a mailer = %v", err)
	}
}

func TestSMTPSecretAndHostRedaction(t *testing.T) {
	if _, err := NewSMTP("smtp://user:supersecret@host:badport", "ops@example.com"); err == nil || strings.Contains(err.Error(), "supersecret") {
		t.Fatalf("NewSMTP parse error leaked secret: %v", err)
	}
	// Reserve and close a port so Dial fails immediately.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	m, err := NewSMTP("smtp://"+addr, "ops@example.com")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Send(t.Context(), workspace.Default, Email{To: "to@example.com", Subject: "s", Text: "b"}); err == nil || strings.Contains(err.Error(), addr) {
		t.Fatalf("SMTP.Send error = %v; want error without internal host %s", err, addr)
	}
}

// to sends every request to srv, whatever its URL.
func to(srv *httptest.Server) http.RoundTripper {
	target, _ := url.Parse(srv.URL)
	return roundTripper(func(r *http.Request) (*http.Response, error) {
		r = r.Clone(r.Context())
		r.URL.Scheme, r.URL.Host = target.Scheme, target.Host
		return http.DefaultTransport.RoundTrip(r)
	})
}

type roundTripper func(*http.Request) (*http.Response, error)

func (f roundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestSMTP(t *testing.T) {
	smtpd := fakeSMTP(t)
	m, err := NewSMTP("smtp://"+smtpd.addr, "Workly <alerts@example.com>")
	if err != nil {
		t.Fatal(err)
	}
	err = m.Send(t.Context(), workspace.Default, Email{To: "ops@example.com", Subject: "Queue émails: 2 tasks failed", Text: "line one\nline two\n"})
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	got := smtpd.messages()
	if len(got) != 1 {
		t.Fatalf("got %d messages", len(got))
	}
	msg := got[0]
	for _, want := range []string{
		"MAIL FROM:<alerts@example.com>",
		"RCPT TO:<ops@example.com>",
		`From: "Workly" <alerts@example.com>`,
		"Subject: =?utf-8?q?Queue_=C3=A9mails:_2_tasks_failed?=",
		"Auto-Submitted: auto-generated",
		"line one\r\nline two\r\n",
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("message doesn't contain %q:\n%s", want, msg)
		}
	}

	for _, bad := range []string{"http://mail.example.com", "smtp://", "smtp://mail.example.com"} {
		from := "alerts@example.com"
		if bad == "smtp://mail.example.com" {
			from = ""
		}
		if _, err := NewSMTP(bad, from); err == nil {
			t.Errorf("NewSMTP(%q, %q) = nil error", bad, from)
		}
	}
}

type smtpServer struct {
	addr string
	mu   sync.Mutex
	msgs []string
}

func (s *smtpServer) messages() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.msgs
}

// fakeSMTP accepts mail on localhost, without TLS or auth, and keeps each
// conversation's commands and data.
func fakeSMTP(t *testing.T) *smtpServer {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	s := &smtpServer{addr: ln.Addr().String()}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				r := bufio.NewReader(conn)
				var transcript strings.Builder
				reply := func(line string) { _, _ = io.WriteString(conn, line+"\r\n") }
				reply("220 localhost")
				for {
					line, err := r.ReadString('\n')
					if err != nil {
						return
					}
					transcript.WriteString(line)
					switch cmd := strings.ToUpper(strings.Fields(line + " x")[0]); cmd {
					case "EHLO", "HELO":
						reply("250 localhost")
					case "DATA":
						reply("354 go ahead")
						for {
							l, err := r.ReadString('\n')
							if err != nil || l == ".\r\n" {
								break
							}
							transcript.WriteString(l)
						}
						reply("250 ok")
					case "QUIT":
						// Record before replying: the client returns once it
						// reads the reply, and the test reads msgs right after.
						s.mu.Lock()
						s.msgs = append(s.msgs, transcript.String())
						s.mu.Unlock()
						reply("221 bye")
						return
					default:
						reply("250 ok")
					}
				}
			}()
		}
	}()
	return s
}

func TestNotifier(t *testing.T) {
	ctx := t.Context()
	st, err := sqlite.Open(filepath.Join(t.TempDir(), "workly.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := st.EnsureWorkspace(ctx, workspace.Default, "default"); err != nil {
		t.Fatal(err)
	}

	var (
		mu     sync.Mutex
		posted []string
		down   bool
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if down {
			http.Error(w, "down", http.StatusInternalServerError)
			return
		}
		var body struct{ Text string }
		_ = json.NewDecoder(r.Body).Decode(&body)
		posted = append(posted, body.Text)
	}))
	defer srv.Close()
	sender := NewSender(nil, "http://workly.test")
	sender.Client.Transport = to(srv)
	n := &Notifier{Store: st, Sender: sender, Logger: slog.New(slog.DiscardHandler), Cooldown: time.Hour, Settle: time.Nanosecond}
	takePosted := func() []string {
		mu.Lock()
		defer mu.Unlock()
		p := posted
		posted = nil
		return p
	}

	fail := func(errText string) {
		task, _, err := st.CreateTask(ctx, workspace.Default, store.NewTask{Queue: "emails", Method: "POST", URL: "http://example.test", RunAt: time.Now()}, true)
		if err != nil {
			t.Fatal(err)
		}
		q, _ := st.GetQueue(ctx, workspace.Default, "emails")
		claimed, err := st.ClaimTasks(ctx, q, 1, time.Now(), time.Minute)
		if err != nil || len(claimed) != 1 || claimed[0].ID != task.ID {
			t.Fatalf("ClaimTasks = %v, %v", claimed, err)
		}
		_, err = st.FinishAttempt(ctx, workspace.Default, store.AttemptResult{
			Attempt:   store.Attempt{TaskID: task.ID, Number: 1, StartedAt: time.Now(), FinishedAt: time.Now(), Outcome: store.OutcomeHTTPError, Error: errText},
			NextState: store.TaskFailed,
		})
		if err != nil {
			t.Fatal(err)
		}
	}

	// Failures before there's a channel aren't alerted about.
	fail("HTTP 500")
	time.Sleep(2 * time.Millisecond)
	if _, err := st.CreateAlertChannel(ctx, workspace.Default, store.AlertSlack, SlackPrefix+"services/x"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateAlertChannel(ctx, workspace.Default, store.AlertEmail, "ops@example.com"); err != nil {
		t.Fatal(err)
	}
	n.Check(ctx, time.Now())
	if p := takePosted(); len(p) != 0 {
		t.Fatalf("posted %q before any new failure", p)
	}

	fail("HTTP 503")
	fail("HTTP 503")
	time.Sleep(2 * time.Millisecond)
	// Slack is down: nothing is sent (email can't be), so the next check tries again.
	mu.Lock()
	down = true
	mu.Unlock()
	n.Check(ctx, time.Now())
	mu.Lock()
	down = false
	mu.Unlock()
	n.Check(ctx, time.Now())
	p := takePosted()
	if len(p) != 1 || !strings.Contains(p[0], "2 tasks failed") || !strings.Contains(p[0], "> 2 × HTTP 503") ||
		!strings.Contains(p[0], "http://workly.test/queues/emails?state=failed") {
		t.Fatalf("posted %q; want one alert about 2 tasks", p)
	}

	// Within the cooldown, new failures wait.
	fail("timeout")
	time.Sleep(2 * time.Millisecond)
	n.Check(ctx, time.Now())
	if p := takePosted(); len(p) != 0 {
		t.Fatalf("posted %q during the cooldown", p)
	}
	n.Check(ctx, time.Now().Add(time.Hour+time.Minute))
	if p := takePosted(); len(p) != 1 || !strings.Contains(p[0], "1 task failed") || !strings.Contains(p[0], "1 × timeout") {
		t.Fatalf("posted %q after the cooldown; want the one new failure", p)
	}
}

var _ Mailer = (*SMTP)(nil)

func TestAutoPauseMessage(t *testing.T) {
	since := time.Date(2026, 11, 19, 9, 0, 0, 0, time.UTC)
	paused := autoPauseMessage("Acme", store.AutoPauseEvent{Queue: "emails", Since: since, Error: "HTTP 503 Service Unavailable", Failures: 20},
		"http://workly.test", since)
	if paused.Subject != "[Acme] Queue emails paused itself after 20 failures in a row" {
		t.Errorf("subject = %q", paused.Subject)
	}
	for _, want := range []string{"The last: HTTP 503 Service Unavailable.", "wait without using attempts", "http://workly.test/queues/emails", "Workspace: Acme"} {
		if !strings.Contains(paused.Text, want) {
			t.Errorf("text lacks %q:\n%s", want, paused.Text)
		}
	}
	if !strings.Contains(paused.Slack, "<http://workly.test/queues/emails|Open in Workly>") {
		t.Errorf("slack = %s", paused.Slack)
	}

	resumed := autoPauseMessage("", store.AutoPauseEvent{Queue: "emails", Resumed: true, Since: since},
		"", since.Add(95*time.Minute))
	if resumed.Subject != "Queue emails resumed" ||
		!strings.Contains(resumed.Text, "after it was paused for 1 hour 35 minutes") || strings.Contains(resumed.Text, "Workspace") {
		t.Errorf("resumed = %+v", resumed)
	}
}

func TestPausedFor(t *testing.T) {
	for d, want := range map[time.Duration]string{
		time.Second:                  "1 second",
		40 * time.Second:             "40 seconds",
		time.Minute:                  "1 minute",
		12*time.Minute + time.Second: "12 minutes",
		2 * time.Hour:                "2 hours",
		61 * time.Minute:             "1 hour 1 minute",
	} {
		if got := pausedFor(d); got != want {
			t.Errorf("pausedFor(%v) = %q, want %q", d, got, want)
		}
	}
}

func TestSendAutoPause(t *testing.T) {
	ctx := t.Context()
	st, err := sqlite.Open(filepath.Join(t.TempDir(), "workly.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := st.EnsureWorkspace(ctx, workspace.Default, "default"); err != nil {
		t.Fatal(err)
	}
	var posted []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Text string }
		_ = json.NewDecoder(r.Body).Decode(&body)
		posted = append(posted, body.Text)
	}))
	defer srv.Close()
	sender := NewSender(nil, "http://workly.test")
	sender.Client.Transport = to(srv)
	n := &Notifier{Store: st, Sender: sender, Logger: slog.New(slog.DiscardHandler)}

	ev := store.AutoPauseEvent{Workspace: workspace.Default, Queue: "emails", Since: time.Now(), Error: "HTTP 500", Failures: 5}
	n.sendAutoPause(ctx, ev, time.Now()) // no channels: nothing to do
	if _, err := st.CreateAlertChannel(ctx, workspace.Default, store.AlertSlack, SlackPrefix+"services/x"); err != nil {
		t.Fatal(err)
	}
	n.sendAutoPause(ctx, ev, time.Now())
	if len(posted) != 1 || !strings.Contains(posted[0], "paused itself after 5 failures in a row") {
		t.Fatalf("posted = %q", posted)
	}
}

func TestAutoPausedOrderedAndDrainedOnStop(t *testing.T) {
	ctx := t.Context()
	st, err := sqlite.Open(filepath.Join(t.TempDir(), "workly.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := st.EnsureWorkspace(ctx, workspace.Default, "default"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateAlertChannel(ctx, workspace.Default, store.AlertSlack, SlackPrefix+"services/x"); err != nil {
		t.Fatal(err)
	}

	var (
		mu          sync.Mutex
		posted      []string
		firstHit    = make(chan struct{}, 1)
		releasePost = make(chan struct{})
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Text string }
		_ = json.NewDecoder(r.Body).Decode(&body)
		select {
		case firstHit <- struct{}{}:
			<-releasePost
		default:
		}
		mu.Lock()
		posted = append(posted, body.Text)
		mu.Unlock()
	}))
	defer srv.Close()

	sender := NewSender(nil, "http://workly.test")
	sender.Client.Transport = to(srv)
	n := &Notifier{Store: st, Sender: sender, Logger: slog.New(slog.DiscardHandler), Interval: time.Hour}

	runCtx, cancel := context.WithCancel(ctx)
	runDone := make(chan struct{})
	go func() {
		defer close(runDone)
		n.Run(runCtx)
	}()

	now := time.Now()
	n.AutoPaused(store.AutoPauseEvent{Workspace: workspace.Default, Queue: "emails", Since: now, Error: "HTTP 503", Failures: 3})
	n.AutoPaused(store.AutoPauseEvent{Workspace: workspace.Default, Queue: "emails", Resumed: true, Since: now, Error: "HTTP 503"})

	select {
	case <-firstHit:
	case <-time.After(5 * time.Second):
		t.Fatal("first auto-pause alert did not start")
	}
	close(releasePost)

	deadline := time.Now().Add(5 * time.Second)
	for {
		mu.Lock()
		got := len(posted)
		mu.Unlock()
		if got == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("got %d alerts, want 2", got)
		}
		time.Sleep(10 * time.Millisecond)
	}

	cancel()
	select {
	case <-runDone:
	case <-time.After(5 * time.Second):
		t.Fatal("Notifier.Run did not stop cleanly")
	}

	mu.Lock()
	defer mu.Unlock()
	if !strings.Contains(posted[0], "paused itself") || !strings.Contains(posted[1], "resumed") {
		t.Fatalf("alerts arrived out of order: %q", posted)
	}
}

func TestSMTPSendRespectsCancelAfterDial(t *testing.T) {
	// Accept TCP connection and stall without sending an SMTP banner.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	accepted := make(chan net.Conn, 1)
	go func() {
		if c, err := ln.Accept(); err == nil {
			accepted <- c
		}
	}()
	defer func() {
		select {
		case c := <-accepted:
			c.Close()
		default:
		}
	}()

	s, err := NewSMTP("smtp://"+ln.Addr().String(), "alerts@example.com")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	go func() {
		time.Sleep(50 * time.Millisecond)
		cancel()
	}()
	start := time.Now()
	err = s.Send(ctx, workspace.Default, Email{To: "ops@example.com", Subject: "Hi", Text: "Test"})
	if err == nil {
		t.Fatal("expected error after cancelling context")
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("SMTP.Send took %v after cancel, want < 2s", elapsed)
	}
}

func TestNotifierCheckConcurrentWorkspaces(t *testing.T) {
	ctx := t.Context()
	st, err := sqlite.Open(filepath.Join(t.TempDir(), "workly.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	wsA, wsB := workspace.ID("ws_a"), workspace.ID("ws_b")
	for _, ws := range []workspace.ID{wsA, wsB} {
		if _, err := st.EnsureWorkspace(ctx, ws, string(ws)); err != nil {
			t.Fatal(err)
		}
		if _, err := st.CreateAlertChannel(ctx, ws, store.AlertSlack, SlackPrefix+"services/"+string(ws)); err != nil {
			t.Fatal(err)
		}
		task, _, err := st.CreateTask(ctx, ws, store.NewTask{Queue: "q", Method: "POST", URL: "http://example.test", RunAt: time.Now()}, true)
		if err != nil {
			t.Fatal(err)
		}
		q, _ := st.GetQueue(ctx, ws, "q")
		claimed, err := st.ClaimTasks(ctx, q, 1, time.Now(), time.Minute)
		if err != nil || len(claimed) != 1 {
			t.Fatalf("ClaimTasks: %v", err)
		}
		if _, err := st.FinishAttempt(ctx, ws, store.AttemptResult{
			Attempt:   store.Attempt{TaskID: task.ID, Number: 1, StartedAt: time.Now(), FinishedAt: time.Now(), Outcome: store.OutcomeHTTPError, Error: "HTTP 500"},
			NextState: store.TaskFailed,
		}); err != nil {
			t.Fatal(err)
		}
	}

	releaseA := make(chan struct{})
	bNotified := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "ws_a") {
			<-releaseA
			return
		}
		select {
		case bNotified <- struct{}{}:
		default:
		}
	}))
	defer srv.Close()

	sender := NewSender(nil, "http://workly.test")
	sender.Client.Transport = to(srv)
	n := &Notifier{Store: st, Sender: sender, Logger: slog.New(slog.DiscardHandler), Cooldown: time.Hour, Settle: time.Nanosecond}

	done := make(chan struct{})
	go func() {
		defer close(done)
		n.Check(ctx, time.Now().Add(time.Second))
	}()

	// ws_b must be notified while ws_a is still blocked.
	select {
	case <-bNotified:
	case <-time.After(3 * time.Second):
		close(releaseA)
		t.Fatal("ws_b alert was head-of-line blocked by slow ws_a webhook")
	}
	close(releaseA)
	<-done
}

func TestWorkspaceNameFor(t *testing.T) {
	ctx := t.Context()
	st, err := sqlite.Open(filepath.Join(t.TempDir(), "workly.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := st.EnsureWorkspace(ctx, "ws_1", "Personal"); err != nil {
		t.Fatal(err)
	}

	s := NewSender(nil, "")
	// Without the hook, reads Workly's workspaces table.
	if got, err := s.WorkspaceNameFor(ctx, st, "ws_1"); err != nil || got != "Personal" {
		t.Fatalf("fallback = %q, %v; want Personal", got, err)
	}
	// Default workspace never prefixes alerts, even with a hook.
	s.WorkspaceName = func(_ context.Context, ws workspace.ID) (string, error) {
		if ws == "ws_1" {
			return "Renamed", nil
		}
		return "", nil
	}
	if got, err := s.WorkspaceNameFor(ctx, st, workspace.Default); err != nil || got != "" {
		t.Fatalf("default = %q, %v; want empty", got, err)
	}
	if got, err := s.WorkspaceNameFor(ctx, st, "ws_1"); err != nil || got != "Renamed" {
		t.Fatalf("hook = %q, %v; want Renamed", got, err)
	}
	// Empty hook result falls back to the workspace ID.
	if got, err := s.WorkspaceNameFor(ctx, st, "ws_empty"); err != nil || got != "ws_empty" {
		t.Fatalf("empty hook = %q, %v; want ws_empty", got, err)
	}
}
