package dispatch

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/worklydev/workly/internal/store"
	"github.com/worklydev/workly/internal/workspace"
)

func TestAutoPauseSignal(t *testing.T) {
	tests := []struct {
		name string
		r    result
		want autoPauseSignal
	}{
		{"2xx", result{outcome: store.OutcomeSuccess, status: 200}, signalSuccess},
		{"500", result{outcome: store.OutcomeHTTPError, status: 500}, signalFailure},
		{"503", result{outcome: store.OutcomeHTTPError, status: 503}, signalFailure},
		{"timeout", result{outcome: store.OutcomeTimeout}, signalFailure},
		{"network error", result{outcome: store.OutcomeNetworkError}, signalFailure},
		{"404", result{outcome: store.OutcomeHTTPError, status: 404}, signalNone},
		{"429", result{outcome: store.OutcomeHTTPError, status: 429}, signalNone},
		{"302", result{outcome: store.OutcomeHTTPError, status: 302}, signalNone},
		{"lost", result{outcome: store.OutcomeLost}, signalNone},
		{"refused", result{outcome: store.OutcomeNetworkError, final: true}, signalNone},
	}
	for _, tt := range tests {
		if got := autoPauseSignalOf(tt.r); got != tt.want {
			t.Errorf("%s: signal = %v, want %v", tt.name, got, tt.want)
		}
	}
}

func TestProbeDelay(t *testing.T) {
	first, most := 30*time.Second, 10*time.Minute
	want := []time.Duration{30 * time.Second, time.Minute, 2 * time.Minute, 4 * time.Minute, 8 * time.Minute, 10 * time.Minute, 10 * time.Minute}
	for failed, w := range want {
		if got := probeDelay(failed, first, most); got != w {
			t.Errorf("probeDelay(%d) = %v, want %v", failed, got, w)
		}
	}
	if got := probeDelay(100, first, most); got != most {
		t.Errorf("probeDelay(100) = %v, want %v", got, most)
	}
}

// TestAutoPause takes a queue's endpoint down: the queue pauses after its
// threshold, tasks wait without using attempts, probes go one at a time,
// and the first success once it's back resumes the queue and drains it.
func TestAutoPause(t *testing.T) {
	forEachStore(t, func(t *testing.T, open func() store.Store) {
		s := setup(t, open)
		putQueue(t, s, "q", func(c *store.QueueConfig) {
			c.AutoPauseAfter = 3
			c.MaxAttempts = 20
			c.MaxConcurrency = 1
		})
		var down atomic.Bool
		down.Store(true)
		rec := newRecorder(t, func(w http.ResponseWriter, r *http.Request) {
			if down.Load() {
				w.WriteHeader(http.StatusServiceUnavailable)
			}
		})
		var tasks []store.Task
		for range 5 {
			tasks = append(tasks, enqueue(t, s, store.NewTask{URL: rec.URL}))
		}
		var (
			mu     sync.Mutex
			events []store.AutoPauseEvent
		)
		start(t, s, func(o *Options) {
			o.FirstProbeDelay, o.MaxProbeDelay = 200*time.Millisecond, 400*time.Millisecond
			o.AutoPaused = func(ev store.AutoPauseEvent) {
				mu.Lock()
				events = append(events, ev)
				mu.Unlock()
			}
		})

		q := waitForQueue(t, s, "q", func(q store.Queue) bool { return q.AutoPaused != nil && q.AutoPaused.Probes >= 2 })
		if q.AutoPaused.Error != "HTTP 503 Service Unavailable" {
			t.Errorf("auto-pause error = %q", q.AutoPaused.Error)
		}
		// 3 failures paused it, then one probe at a time: nowhere near the
		// attempts the tasks had left.
		attempts := 0
		for _, task := range tasks {
			got, _ := s.GetTask(t.Context(), workspace.Default, task.ID)
			if got.State != store.TaskPending {
				t.Fatalf("task %s = %s while auto-paused, want pending", got.ID, got.State)
			}
			attempts += got.AttemptCount
		}
		if attempts < 5 || attempts > 7 {
			t.Errorf("attempts while auto-paused = %d, want 3 + the probes", attempts)
		}
		arrivals, _ := rec.snapshot()
		if len(arrivals) != attempts {
			t.Fatalf("deliveries = %d, attempts = %d", len(arrivals), attempts)
		}
		// Probes are spaced by their delay.
		for i := 4; i < len(arrivals); i++ {
			if gap := arrivals[i].Sub(arrivals[i-1]); gap < 150*time.Millisecond {
				t.Errorf("probe %d came %v after the previous delivery", i-2, gap)
			}
		}

		down.Store(false)
		waitAll(t, s, tasks, store.TaskSucceeded)
		if q, _ := s.GetQueue(t.Context(), workspace.Default, "q"); q.AutoPaused != nil {
			t.Fatalf("queue still auto-paused after the tasks succeeded: %+v", q.AutoPaused)
		}
		mu.Lock()
		defer mu.Unlock()
		if len(events) != 2 || events[0].Resumed || events[0].Failures != 3 || !events[1].Resumed {
			t.Fatalf("events = %+v, want a pause after 3 failures, then a resume", events)
		}
	})
}

// TestAutoPauseResumedByHand checks that a queue resumed by hand counts
// failures again, and pauses again.
func TestAutoPauseResumedByHand(t *testing.T) {
	forEachStore(t, func(t *testing.T, open func() store.Store) {
		s := setup(t, open)
		putQueue(t, s, "q", func(c *store.QueueConfig) {
			c.AutoPauseAfter = 2
			c.MaxAttempts = 20
			c.MaxConcurrency = 1
		})
		rec := newRecorder(t, func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusBadGateway)
		})
		enqueue(t, s, store.NewTask{URL: rec.URL})
		var pauses atomic.Int32
		start(t, s, func(o *Options) {
			o.FirstProbeDelay, o.MaxProbeDelay = time.Hour, time.Hour
			o.AutoPaused = func(ev store.AutoPauseEvent) {
				if !ev.Resumed {
					pauses.Add(1)
				}
			}
		})
		waitForQueue(t, s, "q", func(q store.Queue) bool { return q.AutoPaused != nil })
		if _, err := s.SetQueuePaused(context.Background(), workspace.Default, "q", false); err != nil {
			t.Fatal(err)
		}
		waitForQueue(t, s, "q", func(q store.Queue) bool { return q.AutoPaused != nil && pauses.Load() == 2 })
		if n := rec.count(); n != 4 {
			t.Errorf("deliveries = %d, want 2 before each pause", n)
		}
	})
}

func waitForQueue(t *testing.T, s store.Store, name string, ok func(store.Queue) bool) store.Queue {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		q, err := s.GetQueue(context.Background(), workspace.Default, name)
		if err != nil {
			t.Fatalf("GetQueue: %v", err)
		}
		if ok(q) {
			return q
		}
		if time.Now().After(deadline) {
			t.Fatalf("queue %s after 10s: %+v (auto-paused %+v)", name, q, q.AutoPaused)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

type hookAutoPauseStore struct {
	store.Store
	onAutoPause func()
}

func (h *hookAutoPauseStore) AutoPauseQueue(ctx context.Context, ws workspace.ID, name, errMsg string, now, nextProbe time.Time) (bool, error) {
	if h.onAutoPause != nil {
		h.onAutoPause()
	}
	return h.Store.AutoPauseQueue(ctx, ws, name, errMsg, now, nextProbe)
}

// TestAutoPauseConcurrentPauseAndSuccess verifies that a delivery succeeding
// while a failing delivery is about to write AutoPauseQueue cannot leave the
// queue stuck auto-paused.
func TestAutoPauseConcurrentPauseAndSuccess(t *testing.T) {
	forEachStore(t, func(t *testing.T, open func() store.Store) {
		s := setup(t, open)
		putQueue(t, s, "q", func(c *store.QueueConfig) {
			c.AutoPauseAfter = 2
			c.MaxConcurrency = 3
		})
		q, err := s.GetQueue(t.Context(), workspace.Default, "q")
		if err != nil {
			t.Fatal(err)
		}

		// Force the interleaving: T2 hits threshold and enters AutoPauseQueue
		// right as T3 succeeds; regardless of which wins autoPauseMu, the
		// queue must end up unpaused.
		enteredPause := make(chan struct{}, 1)
		releasePause := make(chan struct{})
		hs := &hookAutoPauseStore{
			Store: s,
			onAutoPause: func() {
				select {
				case enteredPause <- struct{}{}:
				default:
				}
				<-releasePause
			},
		}
		d := New(Options{
			Store:           hs,
			Logger:          slog.New(slog.DiscardHandler),
			SigningSecret:   secret,
			FirstProbeDelay: time.Hour,
			MaxProbeDelay:   time.Hour,
		})
		claimed := time.Now().Add(-time.Second)

		// Failure 1
		d.autoPause(t.Context(), q, claimed, result{outcome: store.OutcomeHTTPError, status: 503, err: "HTTP 503"}, false)

		// Failure 2 triggers pause; concurrent success runs while pause is in flight.
		var wg sync.WaitGroup
		wg.Go(func() {
			d.autoPause(t.Context(), q, claimed, result{outcome: store.OutcomeHTTPError, status: 503, err: "HTTP 503"}, false)
		})
		select {
		case <-enteredPause:
		case <-time.After(5 * time.Second):
			t.Fatal("AutoPauseQueue was not called")
		}
		wg.Go(func() {
			d.autoPause(t.Context(), q, claimed, result{outcome: store.OutcomeSuccess, status: 200}, false)
		})
		// Give T3 time to execute its d.mu critical section and wait on autoPauseMu.
		time.Sleep(50 * time.Millisecond)
		close(releasePause)
		wg.Wait()

		got, err := s.GetQueue(t.Context(), workspace.Default, "q")
		if err != nil {
			t.Fatal(err)
		}
		if got.AutoPaused != nil {
			t.Fatalf("queue left auto-paused after concurrent success: %+v", got.AutoPaused)
		}
	})
}

// TestAutoPauseInterruptedProbeDoesNotBackoff verifies that a probe cut off by
// dispatcher shutdown (OutcomeLost) does not call ProbeFailed or double backoff.
func TestAutoPauseInterruptedProbeDoesNotBackoff(t *testing.T) {
	forEachStore(t, func(t *testing.T, open func() store.Store) {
		s := setup(t, open)
		putQueue(t, s, "q", func(c *store.QueueConfig) {
			c.AutoPauseAfter = 1
		})
		now := time.Now().UTC().Truncate(time.Millisecond)
		if ok, err := s.AutoPauseQueue(t.Context(), workspace.Default, "q", "HTTP 503", now, now.Add(time.Minute)); err != nil || !ok {
			t.Fatalf("AutoPauseQueue = %v, %v", ok, err)
		}
		q, err := s.GetQueue(t.Context(), workspace.Default, "q")
		if err != nil {
			t.Fatal(err)
		}
		d := New(Options{Store: s, Logger: slog.New(slog.DiscardHandler), SigningSecret: secret})
		d.autoPause(t.Context(), q, now, result{outcome: store.OutcomeLost, err: "delivery interrupted by dispatcher shutdown"}, true)

		got, err := s.GetQueue(t.Context(), workspace.Default, "q")
		if err != nil {
			t.Fatal(err)
		}
		if got.AutoPaused == nil || got.AutoPaused.Probes != 0 || got.AutoPaused.Error != "HTTP 503" {
			t.Fatalf("after interrupted probe, AutoPaused = %+v, want Probes=0 Error=HTTP 503", got.AutoPaused)
		}
	})
}

// TestReleasedDoesNotClobberRateBucket verifies that finishing a task claimed
// under an old queue rate limit does not reset the bucket after a rate increase.
func TestReleasedDoesNotClobberRateBucket(t *testing.T) {
	d := New(Options{Logger: slog.New(slog.DiscardHandler), SigningSecret: secret})
	now := time.Now()
	oldQ := store.Queue{WorkspaceID: workspace.Default, Name: "q", QueueConfig: store.QueueConfig{RatePerSecond: 10}}
	newQ := store.Queue{WorkspaceID: workspace.Default, Name: "q", QueueConfig: store.QueueConfig{RatePerSecond: 1000}}

	d.reserve(oldQ, 1, now)
	// Rate is raised to 1000/s and bucket refills to burst=100.
	d.mu.Lock()
	st := d.queueState(newQ)
	st.bucket.refill(now.Add(time.Second))
	d.mu.Unlock()

	// Completing the task claimed under oldQ must not reset rate=10 / burst=1.
	d.released(oldQ)

	d.mu.Lock()
	defer d.mu.Unlock()
	if st.bucket.rate != 1000 || st.bucket.burst != 100 || st.bucket.tokens < 99 {
		t.Fatalf("bucket after released(oldQ) = rate:%v burst:%v tokens:%v", st.bucket.rate, st.bucket.burst, st.bucket.tokens)
	}
}

type fakeLeader struct {
	wake chan struct{}
	lost chan struct{}
	once sync.Once
}

func (l *fakeLeader) Wake() <-chan struct{} { return l.wake }
func (l *fakeLeader) Lost() <-chan struct{} { return l.lost }
func (l *fakeLeader) Release()              { l.lose() }
func (l *fakeLeader) lose()                 { l.once.Do(func() { close(l.lost) }) }

type fakeLeaderStore struct {
	store.Store
	leader *fakeLeader
}

func (f *fakeLeaderStore) TryLead(context.Context) (store.Leader, error) { return f.leader, nil }

type probeAlerts struct {
	started   chan struct{}
	cancelled chan struct{}
}

func (p *probeAlerts) Run(ctx context.Context) {
	select {
	case p.started <- struct{}{}:
	default:
	}
	<-ctx.Done()
	select {
	case p.cancelled <- struct{}{}:
	default:
	}
}

// TestLeaderLostStopsBackgroundBeforeDrain verifies that losing leadership
// clears IsLeader and cancels Alerts.Run immediately, before drain() finishes
// waiting for in-flight deliveries.
func TestLeaderLostStopsBackgroundBeforeDrain(t *testing.T) {
	forEachStore(t, func(t *testing.T, open func() store.Store) {
		s := setup(t, open)
		putQueue(t, s, "q", nil)

		deliveryStarted := make(chan struct{}, 1)
		releaseDelivery := make(chan struct{})
		ep := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			select {
			case deliveryStarted <- struct{}{}:
			default:
			}
			<-releaseDelivery
		}))
		defer ep.Close()
		var releaseOnce sync.Once
		release := func() { releaseOnce.Do(func() { close(releaseDelivery) }) }
		defer release()

		enqueue(t, s, store.NewTask{URL: ep.URL})

		fl := &fakeLeader{wake: make(chan struct{}, 1), lost: make(chan struct{})}
		pa := &probeAlerts{started: make(chan struct{}, 1), cancelled: make(chan struct{}, 1)}
		d := New(Options{
			Store:               &fakeLeaderStore{Store: s, leader: fl},
			Logger:              slog.New(slog.DiscardHandler),
			SigningSecret:       secret,
			PollInterval:        20 * time.Millisecond,
			ReapInterval:        time.Hour,
			LeaderRetryInterval: time.Hour,
			ShutdownTimeout:     5 * time.Second,
			Alerts:              pa,
		})

		runCtx, stopRun := context.WithCancel(t.Context())
		defer stopRun()
		leadDone := make(chan struct{})
		go func() {
			defer close(leadDone)
			d.lead(runCtx, fl)
		}()

		select {
		case <-deliveryStarted:
		case <-time.After(5 * time.Second):
			t.Fatal("delivery did not start")
		}
		select {
		case <-pa.started:
		case <-time.After(5 * time.Second):
			t.Fatal("alerts did not start")
		}

		// Trigger leadership loss while the delivery is still blocked in drain().
		fl.lose()

		select {
		case <-pa.cancelled:
		case <-time.After(2 * time.Second):
			t.Fatal("Alerts.Run was not cancelled before drain() finished")
		}
		if d.leading.Load() {
			t.Fatal("d.leading still true during drain() after leader.Lost()")
		}
		// Delivery is still draining, so lead() must still be running.
		select {
		case <-leadDone:
			t.Fatal("lead() returned before in-flight delivery finished")
		default:
		}
		release()
		select {
		case <-leadDone:
		case <-time.After(5 * time.Second):
			t.Fatal("lead() did not exit after delivery finished")
		}
	})
}
