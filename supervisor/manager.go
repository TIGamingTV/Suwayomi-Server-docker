package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sync"
	"syscall"
	"time"
)

// State of the Suwayomi JVM.
type State string

const (
	Asleep   State = "asleep"   // not running; the next request that may wake it starts it
	Starting State = "starting" // launched, not answering yet
	Running  State = "running"  // answering
	Draining State = "draining" // a restart is due: new requests wait, the ones in flight finish first
	Stopping State = "stopping" // asked to exit
	Failed   State = "failed"   // exited on its own or never answered; started again after a backoff
)

// Mode is how the JVM was started.
type Mode string

const (
	Slim    Mode = "slim"    // no Chromium, no Xvfb
	WebView Mode = "webview" // with Chromium (KCEF) and Xvfb, as upstream
)

// Proc is one running JVM.
type Proc interface {
	Pid() int
	// Wait blocks until the process exits.
	Wait() error
	Signal(sig syscall.Signal) error
	// KillGroup kills whatever the launch left behind in its process group (Xvfb, Chromium helpers).
	KillGroup()
}

// Launcher starts the JVM in a mode.
type Launcher interface {
	Start(mode Mode) (Proc, error)
}

// ErrNotAwake is returned to a request that may not wake the server while it is not running.
type ErrNotAwake struct{ State State }

func (e ErrNotAwake) Error() string { return fmt.Sprintf("the server is %s", e.State) }

var errShuttingDown = errors.New("the supervisor is shutting down")

// Ask describes one request.
type Ask struct {
	// Wake starts the server when it is not running. Without it the request fails with ErrNotAwake instead.
	Wake bool
	// Touch counts the request as activity, which postpones the next sleep.
	Touch bool
	// WebView needs Chromium: in on-demand mode a slim server is restarted with it first.
	WebView bool
	Reason  string
}

type run struct {
	proc Proc
	done chan struct{}
	// wake: started for a request (or to keep an always-on server up), which counts as activity. A restart the
	// supervisor decides on its own -- a WebView mode change -- is not: the idle clock runs on through it.
	wake bool
}

// Manager owns the JVM's lifecycle.
type Manager struct {
	Settings     func() Settings
	Launcher     Launcher
	Ready        func(ctx context.Context) bool
	Now          func() time.Time
	Log          *log.Logger
	StartTimeout time.Duration
	StopTimeout  time.Duration
	DrainTimeout time.Duration
	// WebViewIdle: in on-demand mode, how long Chromium may go unused before the server goes back to slim.
	WebViewIdle time.Duration
	// Stopped runs, under the lock, each time the JVM has exited and nothing replaces it. Must be quick.
	Stopped func()

	mu           sync.Mutex
	changed      chan struct{}
	state        State
	mode         Mode
	cur          *run
	stopReason   string
	pendingMode  Mode
	pendingWake  bool
	inflight     int
	webviewConns int
	lastActivity time.Time
	lastWebView  time.Time
	startedAt    time.Time
	readyAt      time.Time
	lastError    string
	wakeReason   string
	failures     []time.Time
	retryAt      time.Time
	starts       int
	shuttingDown bool
}

func (m *Manager) init() {
	if m.changed == nil {
		m.changed = make(chan struct{})
		m.state = Asleep
		m.mode = Slim
	}
}

func (m *Manager) logf(format string, args ...any) {
	if m.Log != nil {
		m.Log.Printf(format, args...)
	}
}

func (m *Manager) notifyLocked() {
	close(m.changed)
	m.changed = make(chan struct{})
}

func (m *Manager) setStateLocked(s State) {
	if m.state != s {
		m.state = s
		m.notifyLocked()
	}
}

// Acquire waits until the server can take a request and counts it in flight. Call the returned release once the
// request is over (for a WebSocket: once the socket closed).
func (m *Manager) Acquire(ctx context.Context, ask Ask) (release func(), err error) {
	for {
		m.mu.Lock()
		m.init()
		if m.shuttingDown {
			m.mu.Unlock()
			return nil, errShuttingDown
		}
		s := m.Settings()
		wantWebView := ask.WebView && s.WebView != WebViewOff
		switch m.state {
		case Running:
			if wantWebView && m.mode == Slim {
				if !ask.Wake {
					m.mu.Unlock()
					return nil, ErrNotAwake{State: m.state}
				}
				m.restartLocked(WebView, "a WebView was asked for", true)
				break
			}
			m.inflight++
			now := m.Now()
			if ask.Touch {
				m.lastActivity = now
			}
			if ask.WebView {
				m.webviewConns++
				m.lastWebView = now
			}
			m.mu.Unlock()
			var once sync.Once
			return func() { once.Do(func() { m.release(ask) }) }, nil
		case Asleep, Failed:
			if !ask.Wake {
				st := m.state
				m.mu.Unlock()
				return nil, ErrNotAwake{State: st}
			}
			if m.state == Failed && m.Now().Before(m.retryAt) {
				msg := m.lastError
				m.mu.Unlock()
				return nil, fmt.Errorf("the server failed to start (%s); next try at %s", msg, m.retryAt.Format(time.RFC3339))
			}
			mode := Slim
			if s.WebView == WebViewAlways || wantWebView {
				mode = WebView
			}
			m.startLocked(mode, ask.Reason, true)
			if m.state == Failed {
				// The launch itself failed: nothing will change the state until the backoff ends, so say why now
				// instead of waiting for the change below until the request times out.
				m.mu.Unlock()
				continue
			}
		default: // Starting, Draining, Stopping
			if !ask.Wake {
				st := m.state
				m.mu.Unlock()
				return nil, ErrNotAwake{State: st}
			}
			if wantWebView && m.state == Starting && m.mode == Slim {
				// It would only have to be restarted once up: restart now.
				m.restartLocked(WebView, "a WebView was asked for", true)
				break
			}
		}
		ch := m.changed
		m.mu.Unlock()
		select {
		case <-ch:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

func (m *Manager) release(ask Ask) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.inflight--
	now := m.Now()
	if ask.Touch {
		m.lastActivity = now
	}
	if ask.WebView {
		m.webviewConns--
		m.lastWebView = now
	}
	if m.state == Draining && m.inflight == 0 {
		m.stopLocked(m.stopReason)
	}
}

// startLocked launches the JVM. wake: see run.wake. The caller holds the lock.
func (m *Manager) startLocked(mode Mode, reason string, wake bool) {
	now := m.Now()
	m.mode = mode
	m.startedAt = now
	m.readyAt = time.Time{}
	if wake {
		m.lastActivity = now
	}
	m.wakeReason = reason
	m.stopReason = ""
	m.pendingMode = ""
	m.starts++
	m.logf("starting the server (%s mode): %s", mode, reason)
	p, err := m.Launcher.Start(mode)
	if err != nil {
		m.failLocked(fmt.Sprintf("could not start: %v", err))
		return
	}
	r := &run{proc: p, done: make(chan struct{}), wake: wake}
	m.cur = r
	m.setStateLocked(Starting)
	go m.watch(r)
	go m.waitReady(r)
}

func (m *Manager) failLocked(msg string) {
	now := m.Now()
	m.lastError = msg
	recent := m.failures[:0]
	for _, t := range m.failures {
		if now.Sub(t) < 10*time.Minute {
			recent = append(recent, t)
		}
	}
	m.failures = append(recent, now)
	backoff := 5 * time.Second << min(len(m.failures)-1, 6) // 5 s, 10 s, ... 320 s
	m.retryAt = now.Add(backoff)
	m.logf("%s; next try in %s", msg, backoff)
	m.setStateLocked(Failed)
}

func (m *Manager) watch(r *run) {
	err := r.proc.Wait()
	r.proc.KillGroup()
	close(r.done)
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cur != r {
		return
	}
	m.cur = nil
	switch {
	case m.state == Stopping && m.stopReason == "failed-start":
		m.failLocked("the server did not answer in time")
	case m.state == Stopping:
		if m.pendingMode != "" && !m.shuttingDown {
			m.startLocked(m.pendingMode, m.stopReason, m.pendingWake)
			return
		}
		m.logf("the server stopped (%s)", m.stopReason)
		if m.Stopped != nil {
			m.Stopped()
		}
		m.setStateLocked(Asleep)
	default:
		m.failLocked(fmt.Sprintf("the server exited on its own (%v)", err))
	}
}

func (m *Manager) waitReady(r *run) {
	deadline := m.Now().Add(m.StartTimeout)
	for {
		m.mu.Lock()
		if m.cur != r || m.state != Starting {
			m.mu.Unlock()
			return
		}
		m.mu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		ok := m.Ready(ctx)
		cancel()
		m.mu.Lock()
		if m.cur != r || m.state != Starting {
			m.mu.Unlock()
			return
		}
		if ok {
			now := m.Now()
			m.readyAt = now
			if r.wake {
				m.lastActivity = now
			}
			if m.mode == WebView {
				m.lastWebView = now
			}
			m.failures = nil
			m.lastError = ""
			m.logf("the server is up after %s (%s mode)", now.Sub(m.startedAt).Round(100*time.Millisecond), m.mode)
			m.setStateLocked(Running)
			m.mu.Unlock()
			return
		}
		if !m.Now().Before(deadline) {
			m.stopLocked("failed-start")
			m.mu.Unlock()
			return
		}
		m.mu.Unlock()
		select {
		case <-r.done:
		case <-time.After(500 * time.Millisecond):
		}
	}
}

// restartLocked restarts the JVM in a mode once the requests in flight are over (at most DrainTimeout). wake: see
// run.wake.
func (m *Manager) restartLocked(mode Mode, reason string, wake bool) {
	m.pendingMode = mode
	m.pendingWake = wake
	m.stopReason = reason
	if m.state == Starting || m.inflight == 0 {
		m.stopLocked(reason)
		return
	}
	m.logf("restarting in %s mode once %d request(s) are done: %s", mode, m.inflight, reason)
	m.setStateLocked(Draining)
	r := m.cur
	time.AfterFunc(m.DrainTimeout, func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.cur == r && m.state == Draining {
			m.stopLocked(m.stopReason)
		}
	})
}

// stopLocked asks the JVM to exit (SIGTERM: it closes its database) and kills it after StopTimeout.
func (m *Manager) stopLocked(reason string) {
	r := m.cur
	if r == nil {
		return
	}
	m.stopReason = reason
	m.setStateLocked(Stopping)
	go func() {
		_ = r.proc.Signal(syscall.SIGTERM)
		select {
		case <-r.done:
		case <-time.After(m.StopTimeout):
			m.logf("the server did not exit within %s, killing it", m.StopTimeout)
			r.proc.KillGroup()
		}
	}()
}

// Tick applies the settings: sleep when idle, back to slim when Chromium went unused, keep an always-on server up.
func (m *Manager) Tick() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.init()
	if m.shuttingDown {
		return
	}
	s := m.Settings()
	now := m.Now()
	switch m.state {
	case Running:
		if m.inflight > 0 {
			return
		}
		idle := time.Duration(s.IdleMinutes) * time.Minute
		// Going to sleep within the WebView's own idle time anyway: a restart without Chromium first would cost a JVM
		// start to save its memory for a few minutes at most.
		sleepsSoon := s.Sleep && m.lastActivity.Add(idle).Sub(now) <= m.WebViewIdle
		switch {
		case s.Sleep && now.Sub(m.lastActivity) >= idle:
			m.pendingMode = ""
			m.stopLocked(fmt.Sprintf("asleep after %d idle minute(s)", s.IdleMinutes))
		case m.mode == WebView && s.WebView == WebViewOff:
			m.restartLocked(Slim, "the WebView was switched off", false)
		case m.mode == WebView && s.WebView == WebViewOnDemand && m.webviewConns == 0 && now.Sub(m.lastWebView) >= m.WebViewIdle && !sleepsSoon:
			m.restartLocked(Slim, "the WebView went unused", false)
		case m.mode == Slim && s.WebView == WebViewAlways:
			m.restartLocked(WebView, "the WebView was switched to always", false)
		}
	case Asleep:
		if !s.Sleep {
			mode := Slim
			if s.WebView == WebViewAlways {
				mode = WebView
			}
			m.startLocked(mode, "always on", true)
		}
	case Failed:
		if !s.Sleep && !now.Before(m.retryAt) {
			mode := Slim
			if s.WebView == WebViewAlways {
				mode = WebView
			}
			m.startLocked(mode, "restart after a failure", true)
		}
	}
}

// Shutdown stops the JVM and waits for it to exit.
func (m *Manager) Shutdown(timeout time.Duration) {
	m.mu.Lock()
	m.init()
	m.shuttingDown = true
	r := m.cur
	if r != nil {
		m.pendingMode = ""
		m.stopLocked("shutdown")
	}
	m.notifyLocked()
	m.mu.Unlock()
	if r != nil {
		select {
		case <-r.done:
		case <-time.After(timeout):
		}
	}
}

// Status is what the control API reports.
type Status struct {
	State        State      `json:"state"`
	Mode         Mode       `json:"mode"`
	Pid          int        `json:"pid,omitempty"`
	Inflight     int        `json:"inflight"`
	WebViewConns int        `json:"webviewConnections"`
	StartedAt    *time.Time `json:"startedAt,omitempty"`
	ReadyAt      *time.Time `json:"readyAt,omitempty"`
	LastActivity *time.Time `json:"lastActivity,omitempty"`
	SleepsAt     *time.Time `json:"sleepsAt,omitempty"`
	WakeReason   string     `json:"wakeReason,omitempty"`
	LastError    string     `json:"lastError,omitempty"`
	RetryAt      *time.Time `json:"retryAt,omitempty"`
	Starts       int        `json:"starts"`
}

func tp(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

func (m *Manager) Status() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.init()
	st := Status{
		State: m.state, Mode: m.mode, Inflight: m.inflight, WebViewConns: m.webviewConns,
		WakeReason: m.wakeReason, LastError: m.lastError, Starts: m.starts,
	}
	if m.cur != nil {
		st.Pid = m.cur.proc.Pid()
		st.StartedAt = tp(m.startedAt)
		st.ReadyAt = tp(m.readyAt)
	}
	st.LastActivity = tp(m.lastActivity)
	if m.state == Failed {
		st.RetryAt = tp(m.retryAt)
	}
	if s := m.Settings(); s.Sleep && m.state == Running {
		st.SleepsAt = tp(m.lastActivity.Add(time.Duration(s.IdleMinutes) * time.Minute))
	}
	return st
}

// State is the current state alone.
func (m *Manager) State() State {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.init()
	return m.state
}

// Pid of the running JVM, or 0.
func (m *Manager) Pid() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cur == nil {
		return 0
	}
	return m.cur.proc.Pid()
}
