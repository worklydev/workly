package alert

import (
	"cmp"
	"context"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/worklydev/workly/internal/store"
	"github.com/worklydev/workly/internal/workspace"
)

// Notifier sends the alerts. Run it on one process at a time (the
// dispatcher's leader).
type Notifier struct {
	Store  store.Store
	Sender *Sender
	Logger *slog.Logger
	// Interval is how often failures are checked. Default 1m.
	Interval time.Duration
	// Cooldown is how long a queue or schedule waits after an alert before
	// the next. Default 30m.
	Cooldown time.Duration
	// Settle leaves out failures this recent, whose results may still be
	// on their way to the database with an earlier finish time. Default
	// 15s.
	Settle time.Duration

	apMu     sync.Mutex
	apEvents []autoPauseItem
	apWake   chan struct{}
}

type autoPauseItem struct {
	ev store.AutoPauseEvent
	at time.Time
}

const maxAutoPauseQueue = 1024

// lookback bounds how far back a first alert, or one after a long outage,
// reaches.
const lookback = 24 * time.Hour

// sendTimeout bounds each message.
const sendTimeout = 20 * time.Second

// maxConcurrentAlertWorkspaces bounds how many workspaces Check notifies at
// once so one slow Slack webhook or SMTP server cannot stall all others.
const maxConcurrentAlertWorkspaces = 8

// Run checks for failures every Interval and delivers queued auto-pause alerts
// until ctx is cancelled.
func (n *Notifier) Run(ctx context.Context) {
	wake := n.autoPauseWake()
	var wg sync.WaitGroup
	wg.Go(func() { n.runAutoPause(ctx, wake) })
	defer func() {
		wg.Wait()
		n.apMu.Lock()
		n.apEvents = nil
		n.apMu.Unlock()
	}()

	interval := cmp.Or(n.Interval, time.Minute)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		n.Check(ctx, time.Now())
	}
}

func (n *Notifier) autoPauseWake() chan struct{} {
	n.apMu.Lock()
	defer n.apMu.Unlock()
	if n.apWake == nil {
		n.apWake = make(chan struct{}, 1)
	}
	return n.apWake
}

func (n *Notifier) runAutoPause(ctx context.Context, wake <-chan struct{}) {
	for {
		n.apMu.Lock()
		var item autoPauseItem
		hasItem := len(n.apEvents) > 0
		if hasItem {
			item = n.apEvents[0]
			n.apEvents[0] = autoPauseItem{}
			n.apEvents = n.apEvents[1:]
			if len(n.apEvents) == 0 {
				n.apEvents = nil
			}
		}
		n.apMu.Unlock()
		if hasItem {
			if ctx.Err() != nil {
				return
			}
			n.sendAutoPause(ctx, item.ev, item.at)
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-wake:
		}
	}
}

// Check sends the alerts due at now.
func (n *Notifier) Check(ctx context.Context, now time.Time) {
	channels, err := n.Store.AllAlertChannels(ctx)
	if err != nil {
		if ctx.Err() == nil {
			n.Logger.Warn("could not list alert channels", "err", err)
		}
		return
	}
	byWorkspace := map[workspace.ID][]store.AlertChannel{}
	var order []workspace.ID
	for _, c := range channels {
		if byWorkspace[c.WorkspaceID] == nil {
			order = append(order, c.WorkspaceID)
		}
		byWorkspace[c.WorkspaceID] = append(byWorkspace[c.WorkspaceID], c)
	}
	sem := make(chan struct{}, maxConcurrentAlertWorkspaces)
	var wg sync.WaitGroup
loop:
	for _, ws := range order {
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			break loop
		}
		chs := byWorkspace[ws]
		wg.Go(func() {
			defer func() { <-sem }()
			if ctx.Err() != nil {
				return
			}
			n.checkWorkspace(ctx, ws, chs, now)
		})
	}
	wg.Wait()
}

func (n *Notifier) checkWorkspace(ctx context.Context, ws workspace.ID, channels []store.AlertChannel, now time.Time) {
	log := n.Logger
	if ws != workspace.Default {
		log = log.With("workspace", ws)
	}
	w := store.AlertWindow{
		Now:      now.Add(-cmp.Or(n.Settle, 15*time.Second)),
		Cooldown: cmp.Or(n.Cooldown, 30*time.Minute),
	}
	// Failures from before the first channel was added aren't news.
	first := channels[0].CreatedAt
	for _, c := range channels {
		if c.CreatedAt.Before(first) {
			first = c.CreatedAt
		}
	}
	w.Since = first
	if earliest := w.Now.Add(-lookback); w.Since.Before(earliest) {
		w.Since = earliest
	}
	failures, err := n.Store.FailuresToAlert(ctx, ws, w)
	if err != nil {
		log.Warn("could not check failures for alerts", "err", err)
		return
	}
	if len(failures) == 0 {
		return
	}
	name, err := n.Sender.WorkspaceNameFor(ctx, n.Store, ws)
	if err != nil {
		log.Warn("could not check failures for alerts", "err", err)
		return
	}

	m := failureMessage(name, failures, n.Sender.Links, w.Cooldown)
	var (
		sent, tried atomic.Int32
		sendWG      sync.WaitGroup
	)
	for _, c := range channels {
		if !n.Sender.CanSend(c) {
			continue
		}
		tried.Add(1)
		sendWG.Go(func() {
			sendCtx, cancel := context.WithTimeout(ctx, sendTimeout)
			err := n.Sender.Send(sendCtx, c, m)
			cancel()
			if err != nil {
				log.Warn("could not send alert", "channel_id", c.ID, "type", c.Type, "err", err)
				return
			}
			sent.Add(1)
		})
	}
	sendWG.Wait()
	// If no channel took it, the next check tries again, with any newer
	// failures. Otherwise channels that missed it miss it.
	if tried.Load() > 0 && sent.Load() == 0 {
		return
	}
	subjects := make([]store.AlertSubject, len(failures))
	for i, f := range failures {
		subjects[i] = f.AlertSubject
	}
	if err := n.Store.MarkAlerted(ctx, ws, subjects, w.Now); err != nil {
		log.Warn("could not record alerts", "err", err)
		return
	}
	log.Info("sent alert", "subjects", len(subjects), "channels", sent.Load())
}

// WorkspaceName names the workspace in alerts, unless it's the only one.
func WorkspaceName(ctx context.Context, st store.Store, ws workspace.ID) (string, error) {
	if ws == workspace.Default {
		return "", nil
	}
	w, err := st.GetWorkspace(ctx, ws)
	if err != nil {
		return "", err
	}
	return cmp.Or(w.Name, string(ws)), nil
}

// WorkspaceNameFor names the workspace in alerts, unless it's the default
// workspace. When s.WorkspaceName is set, it is called instead of reading the
// workspaces table.
func (s *Sender) WorkspaceNameFor(ctx context.Context, st store.Store, ws workspace.ID) (string, error) {
	if ws == workspace.Default {
		return "", nil
	}
	if s != nil && s.WorkspaceName != nil {
		name, err := s.WorkspaceName(ctx, ws)
		if err != nil {
			return "", err
		}
		return cmp.Or(name, string(ws)), nil
	}
	return WorkspaceName(ctx, st, ws)
}

// Test sends a test alert to the channel of the named workspace.
func (s *Sender) Test(ctx context.Context, workspaceName string, c store.AlertChannel) error {
	return s.Send(ctx, c, testMessage(workspaceName, s.Links))
}

// AutoPaused queues the alert about a queue that paused itself or resumed,
// to be sent at once and in order by Run, outside the cooldown: both are
// news. It returns at once without blocking the caller.
func (n *Notifier) AutoPaused(ev store.AutoPauseEvent) {
	n.apMu.Lock()
	if n.apWake == nil {
		n.apWake = make(chan struct{}, 1)
	}
	if len(n.apEvents) < maxAutoPauseQueue {
		n.apEvents = append(n.apEvents, autoPauseItem{ev: ev, at: time.Now()})
	}
	wake := n.apWake
	n.apMu.Unlock()
	select {
	case wake <- struct{}{}:
	default:
	}
}

func (n *Notifier) sendAutoPause(ctx context.Context, ev store.AutoPauseEvent, now time.Time) {
	log := n.Logger.With("queue", ev.Queue)
	if ev.Workspace != workspace.Default {
		log = log.With("workspace", ev.Workspace)
	}
	dbCtx, cancelDB := context.WithTimeout(ctx, sendTimeout)
	channels, err := n.Store.ListAlertChannels(dbCtx, ev.Workspace)
	cancelDB()
	if err != nil {
		if ctx.Err() == nil {
			log.Warn("could not list alert channels", "err", err)
		}
		return
	}
	if len(channels) == 0 {
		return
	}
	dbCtx, cancelDB = context.WithTimeout(ctx, sendTimeout)
	name, err := n.Sender.WorkspaceNameFor(dbCtx, n.Store, ev.Workspace)
	cancelDB()
	if err != nil {
		if ctx.Err() == nil {
			log.Warn("could not send auto-pause alert", "err", err)
		}
		return
	}
	m := autoPauseMessage(name, ev, n.Sender.Links, now)
	for _, c := range channels {
		if !n.Sender.CanSend(c) {
			continue
		}
		sendCtx, cancel := context.WithTimeout(ctx, sendTimeout)
		err := n.Sender.Send(sendCtx, c, m)
		cancel()
		if err != nil {
			log.Warn("could not send alert", "channel_id", c.ID, "type", c.Type, "err", err)
		}
	}
}
