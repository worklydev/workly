package metrics

import (
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func scrape(t *testing.T, r *Registry) string {
	t.Helper()
	var b strings.Builder
	w := bufio.NewWriter(&b)
	r.Write(t.Context(), w)
	w.Flush()
	return b.String()
}

func TestExposition(t *testing.T) {
	r := NewRegistry()
	c := r.Counter("jobs_total", "Jobs done.\nPer queue.", "queue", "outcome")
	g := r.Gauge("leader", "Leader or not.")
	h := r.Histogram("latency_seconds", "Latency.", []float64{0.1, 1}, "queue")

	c.Inc("b", "ok")
	c.Add(2, "a", `we"ird\`)
	g.Set(1)
	h.Observe(0.05, "a")
	h.Observe(0.1, "a")
	h.Observe(5, "a")

	want := `# HELP jobs_total Jobs done.\nPer queue.
# TYPE jobs_total counter
jobs_total{queue="a",outcome="we\"ird\\"} 2
jobs_total{queue="b",outcome="ok"} 1
# HELP leader Leader or not.
# TYPE leader gauge
leader 1
# HELP latency_seconds Latency.
# TYPE latency_seconds histogram
latency_seconds_bucket{queue="a",le="0.1"} 2
latency_seconds_bucket{queue="a",le="1"} 2
latency_seconds_bucket{queue="a",le="+Inf"} 3
latency_seconds_sum{queue="a"} 5.15
latency_seconds_count{queue="a"} 3
`
	if got := scrape(t, r); got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestCollectHookAndReset(t *testing.T) {
	r := NewRegistry()
	g := r.Gauge("queue_due", "Due.", "queue")
	calls := 0
	r.OnCollect(func(ctx context.Context) {
		calls++
		g.Reset()
		if calls == 1 {
			g.Set(3, "emails")
		}
	})
	if got := scrape(t, r); !strings.Contains(got, `queue_due{queue="emails"} 3`) {
		t.Fatalf("first scrape:\n%s", got)
	}
	// The queue is gone on the next scrape, and so is its series.
	if got := scrape(t, r); strings.Contains(got, "emails") {
		t.Fatalf("second scrape:\n%s", got)
	}
}

func TestWrongLabelCountPanics(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("no panic")
		}
	}()
	NewRegistry().Counter("c", "C.", "queue").Inc()
}

type blockingResponseWriter struct {
	header  http.Header
	writing chan struct{}
	release chan struct{}
}

func (b *blockingResponseWriter) Header() http.Header { return b.header }
func (b *blockingResponseWriter) WriteHeader(int)     {}
func (b *blockingResponseWriter) Write(p []byte) (int, error) {
	select {
	case b.writing <- struct{}{}:
	default:
	}
	<-b.release
	return len(p), nil
}

// TestSlowScrapeDoesNotBlockUpdates verifies that a stalled /metrics HTTP
// write never holds metric mutexes or blocks hot-path updates.
func TestSlowScrapeDoesNotBlockUpdates(t *testing.T) {
	r := NewRegistry()
	c := r.Counter("tasks_enqueued_total", "Enqueued.", "queue")
	g := r.Gauge("queue_due", "Due.", "queue")
	h := r.Histogram("dispatch_lag_seconds", "Lag.", []float64{0.01, 0.1, 1}, "queue")
	c.Inc("q1")
	g.Set(5, "q1")
	h.Observe(0.05, "q1")

	bw := &blockingResponseWriter{
		header:  http.Header{},
		writing: make(chan struct{}, 1),
		release: make(chan struct{}),
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		r.Handler().ServeHTTP(bw, httptest.NewRequest("GET", "/metrics", nil))
	}()

	select {
	case <-bw.writing:
	case <-time.After(5 * time.Second):
		t.Fatal("scrape did not start writing")
	}

	updated := make(chan struct{})
	go func() {
		defer close(updated)
		c.Inc("q1")
		g.Set(6, "q1")
		h.Observe(0.2, "q1")
	}()
	select {
	case <-updated:
	case <-time.After(2 * time.Second):
		close(bw.release)
		t.Fatal("metric updates blocked on stalled /metrics write")
	}

	close(bw.release)
	<-done
}

func BenchmarkCounterInc(b *testing.B) {
	r := NewRegistry()
	c := r.Counter("tasks_enqueued_total", "Enqueued.", "workspace", "queue")
	for b.Loop() {
		c.Inc("default", "emails")
	}
}

func BenchmarkHistogramObserve(b *testing.B) {
	r := NewRegistry()
	h := r.Histogram("dispatch_lag_seconds", "Lag.", []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60, 300, 900}, "workspace", "queue")
	for b.Loop() {
		h.Observe(0.042, "default", "emails")
	}
}

func BenchmarkScrape(b *testing.B) {
	r := NewRegistry()
	c := r.Counter("tasks_enqueued_total", "Enqueued.", "workspace", "queue")
	h := r.Histogram("dispatch_lag_seconds", "Lag.", []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60, 300, 900}, "workspace", "queue")
	for i := range 50 {
		q := "queue-" + string(rune('a'+i%26)) + string(rune('0'+i/26))
		c.Inc("default", q)
		h.Observe(0.042, "default", q)
	}
	var sb strings.Builder
	bw := bufio.NewWriter(&sb)
	ctx := b.Context()
	for b.Loop() {
		sb.Reset()
		bw.Reset(&sb)
		r.Write(ctx, bw)
		_ = bw.Flush()
	}
}
