package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

type fakeProc struct {
	pid    int
	exit   chan struct{}
	once   sync.Once
	termed atomic.Bool
}

func (p *fakeProc) Pid() int    { return p.pid }
func (p *fakeProc) Wait() error { <-p.exit; return nil }
func (p *fakeProc) Signal(sig syscall.Signal) error {
	if sig == syscall.SIGTERM {
		p.termed.Store(true)
		p.die()
	}
	return nil
}
func (p *fakeProc) KillGroup() { p.die() }
func (p *fakeProc) die()       { p.once.Do(func() { close(p.exit) }) }

type fakeLauncher struct {
	mu    sync.Mutex
	modes []Mode
	procs []*fakeProc
	fail  bool
}

func (l *fakeLauncher) Start(mode Mode) (Proc, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.fail {
		return nil, errors.New("boom")
	}
	p := &fakeProc{pid: 100 + len(l.procs), exit: make(chan struct{})}
	l.modes = append(l.modes, mode)
	l.procs = append(l.procs, p)
	return p, nil
}

func (l *fakeLauncher) started() []Mode {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]Mode(nil), l.modes...)
}

func (l *fakeLauncher) last() *fakeProc {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.procs[len(l.procs)-1]
}

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) Add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

type rig struct {
	m        *Manager
	l        *fakeLauncher
	c        *clock
	settings *Settings
	smu      *sync.Mutex
	stopped  atomic.Int32
}

func newRig(s Settings) *rig {
	r := &rig{l: &fakeLauncher{}, c: &clock{t: time.Unix(1_700_000_000, 0)}, settings: &s, smu: &sync.Mutex{}}
	r.m = &Manager{
		Settings:     func() Settings { r.smu.Lock(); defer r.smu.Unlock(); return *r.settings },
		Launcher:     r.l,
		Ready:        func(context.Context) bool { return true },
		Now:          r.c.Now,
		StartTimeout: time.Second,
		StopTimeout:  time.Second,
		DrainTimeout: 300 * time.Millisecond,
		WebViewIdle:  10 * time.Minute,
		Stopped:      func() { r.stopped.Add(1) },
	}
	return r
}

func (r *rig) set(f func(*Settings)) { r.smu.Lock(); f(r.settings); r.smu.Unlock() }

func waitState(t *testing.T, m *Manager, want State) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if m.State() == want {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("state %s, want %s", m.State(), want)
}

func ctx(t *testing.T) context.Context {
	c, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	t.Cleanup(cancel)
	return c
}

var sleepy = Settings{Sleep: true, IdleMinutes: 15, WebView: WebViewOnDemand}

func TestRequestWakesSleepingServer(t *testing.T) {
	r := newRig(sleepy)
	rel, err := r.m.Acquire(ctx(t), Ask{Wake: true, Touch: true, Reason: "search"})
	if err != nil {
		t.Fatal(err)
	}
	rel()
	if got := r.l.started(); len(got) != 1 || got[0] != Slim {
		t.Fatalf("launches %v, want one slim", got)
	}
	if r.m.State() != Running {
		t.Fatalf("state %s", r.m.State())
	}
}

func TestNoWakeRequestLeavesItAsleep(t *testing.T) {
	r := newRig(sleepy)
	_, err := r.m.Acquire(ctx(t), Ask{Wake: false})
	var na ErrNotAwake
	if !errors.As(err, &na) || na.State != Asleep {
		t.Fatalf("err %v, want ErrNotAwake(asleep)", err)
	}
	if len(r.l.started()) != 0 {
		t.Fatal("started the server")
	}
}

func TestConcurrentWakesStartOnce(t *testing.T) {
	r := newRig(sleepy)
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rel, err := r.m.Acquire(ctx(t), Ask{Wake: true, Touch: true})
			if err != nil {
				t.Error(err)
				return
			}
			rel()
		}()
	}
	wg.Wait()
	if n := len(r.l.started()); n != 1 {
		t.Fatalf("%d launches", n)
	}
}

func TestSleepsAfterIdleAndClearsCache(t *testing.T) {
	r := newRig(sleepy)
	rel, _ := r.m.Acquire(ctx(t), Ask{Wake: true, Touch: true})
	rel()
	r.c.Add(14 * time.Minute)
	r.m.Tick()
	if r.m.State() != Running {
		t.Fatal("slept too early")
	}
	r.c.Add(2 * time.Minute)
	r.m.Tick()
	waitState(t, r.m, Asleep)
	if !r.l.last().termed.Load() {
		t.Fatal("not stopped with SIGTERM")
	}
	if r.stopped.Load() != 1 {
		t.Fatal("page cache not cleared")
	}
}

func TestNoSleepWhileRequestInFlight(t *testing.T) {
	r := newRig(sleepy)
	rel, _ := r.m.Acquire(ctx(t), Ask{Wake: true, Touch: true})
	r.c.Add(time.Hour)
	r.m.Tick()
	if r.m.State() != Running {
		t.Fatal("slept under a request")
	}
	rel()
}

func TestUntouchedRequestsDoNotPostponeSleep(t *testing.T) {
	r := newRig(sleepy)
	rel, _ := r.m.Acquire(ctx(t), Ask{Wake: true, Touch: true})
	rel()
	for i := 0; i < 4; i++ {
		r.c.Add(5 * time.Minute)
		if rel, err := r.m.Acquire(ctx(t), Ask{Wake: false, Touch: false}); err == nil {
			rel()
		}
		r.m.Tick()
	}
	waitState(t, r.m, Asleep)
}

func TestRideAlongRequestsKeepItAwake(t *testing.T) {
	r := newRig(sleepy)
	rel, _ := r.m.Acquire(ctx(t), Ask{Wake: true, Touch: true})
	rel()
	for i := 0; i < 6; i++ {
		r.c.Add(10 * time.Minute)
		rel, err := r.m.Acquire(ctx(t), Ask{Wake: false, Touch: true})
		if err != nil {
			t.Fatal(err)
		}
		rel()
		r.m.Tick()
	}
	if r.m.State() != Running {
		t.Fatalf("state %s", r.m.State())
	}
}

func TestWebViewOnDemandRestartsWithChromium(t *testing.T) {
	r := newRig(sleepy)
	rel, _ := r.m.Acquire(ctx(t), Ask{Wake: true, Touch: true})
	rel()
	rel, err := r.m.Acquire(ctx(t), Ask{Wake: true, Touch: true, WebView: true})
	if err != nil {
		t.Fatal(err)
	}
	if got := r.l.started(); len(got) != 2 || got[1] != WebView {
		t.Fatalf("launches %v", got)
	}
	rel()
	// Unused for the idle time: back to slim, without sleep.
	r.set(func(s *Settings) { s.Sleep = false })
	r.c.Add(11 * time.Minute)
	r.m.Tick()
	waitState(t, r.m, Running)
	deadline := time.Now().Add(2 * time.Second)
	for len(r.l.started()) < 3 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if got := r.l.started(); len(got) != 3 || got[2] != Slim {
		t.Fatalf("launches %v", got)
	}
}

func TestWebViewWaitsForRequestsInFlight(t *testing.T) {
	r := newRig(sleepy)
	first, _ := r.m.Acquire(ctx(t), Ask{Wake: true, Touch: true})
	done := make(chan struct{})
	go func() {
		rel, err := r.m.Acquire(ctx(t), Ask{Wake: true, Touch: true, WebView: true})
		if err == nil {
			rel()
		}
		close(done)
	}()
	waitState(t, r.m, Draining)
	if r.l.procs[0].termed.Load() {
		t.Fatal("stopped under a request")
	}
	first()
	<-done
	if got := r.l.started(); len(got) != 2 || got[1] != WebView {
		t.Fatalf("launches %v", got)
	}
}

func TestWebViewOffNeverRestarts(t *testing.T) {
	r := newRig(Settings{Sleep: false, IdleMinutes: 15, WebView: WebViewOff})
	rel, err := r.m.Acquire(ctx(t), Ask{Wake: true, Touch: true, WebView: true})
	if err != nil {
		t.Fatal(err)
	}
	rel()
	if got := r.l.started(); len(got) != 1 || got[0] != Slim {
		t.Fatalf("launches %v", got)
	}
}

func TestAlwaysOnStartsAndRestartsAfterCrash(t *testing.T) {
	r := newRig(Settings{Sleep: false, IdleMinutes: 15, WebView: WebViewOnDemand})
	r.m.Tick()
	waitState(t, r.m, Running)
	r.l.last().die() // crash
	waitState(t, r.m, Failed)
	r.m.Tick()
	if len(r.l.started()) != 1 {
		t.Fatal("restarted before the backoff")
	}
	r.c.Add(6 * time.Second)
	r.m.Tick()
	waitState(t, r.m, Running)
	if n := len(r.l.started()); n != 2 {
		t.Fatalf("%d launches", n)
	}
}

func TestStartTimeoutFails(t *testing.T) {
	r := newRig(sleepy)
	r.m.Ready = func(context.Context) bool { return false }
	r.m.StartTimeout = 0
	_, err := r.m.Acquire(ctx(t), Ask{Wake: true})
	if err == nil {
		t.Fatal("expected an error")
	}
	if r.m.State() != Failed {
		t.Fatalf("state %s", r.m.State())
	}
}

func TestLaunchFailureAnswersAtOnce(t *testing.T) {
	r := newRig(sleepy)
	r.l.fail = true
	t0 := time.Now()
	_, err := r.m.Acquire(ctx(t), Ask{Wake: true})
	if err == nil || !strings.Contains(err.Error(), "could not start: boom") {
		t.Fatalf("err %v, want the launch error", err)
	}
	if d := time.Since(t0); d > time.Second {
		t.Fatalf("answered after %s: waited for the request's deadline", d)
	}
	if r.m.State() != Failed {
		t.Fatalf("state %s", r.m.State())
	}
}

// waitLaunches waits for n launches and the server running again.
func waitLaunches(t *testing.T, r *rig, n int) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for len(r.l.started()) < n && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if got := len(r.l.started()); got != n {
		t.Fatalf("%d launches, want %d", got, n)
	}
	waitState(t, r.m, Running)
}

func TestWebViewToSlimKeepsTheIdleClock(t *testing.T) {
	r := newRig(Settings{Sleep: true, IdleMinutes: 60, WebView: WebViewOnDemand})
	rel, _ := r.m.Acquire(ctx(t), Ask{Wake: true, Touch: true, WebView: true})
	rel()
	r.c.Add(11 * time.Minute)
	r.m.Tick()
	waitLaunches(t, r, 2)
	if got := r.l.started()[1]; got != Slim {
		t.Fatalf("restarted in %s", got)
	}
	// The restart is the supervisor's own doing, not a request: it sleeps 60 minutes after the last request, not 60
	// minutes after the restart.
	r.c.Add(50 * time.Minute)
	r.m.Tick()
	waitState(t, r.m, Asleep)
	if n := len(r.l.started()); n != 2 {
		t.Fatalf("%d launches", n)
	}
}

func TestNoSlimRestartRightBeforeSleep(t *testing.T) {
	r := newRig(sleepy) // 15 idle minutes; the WebView goes unused after 10
	rel, _ := r.m.Acquire(ctx(t), Ask{Wake: true, Touch: true, WebView: true})
	rel()
	for i := 0; i < 14; i++ {
		r.c.Add(time.Minute)
		r.m.Tick()
		if r.m.State() != Running {
			t.Fatalf("minute %d: state %s", i+1, r.m.State())
		}
	}
	r.c.Add(time.Minute)
	r.m.Tick()
	waitState(t, r.m, Asleep)
	if got := r.l.started(); len(got) != 1 {
		t.Fatalf("launches %v: restarted without Chromium only to sleep", got)
	}
}

func TestHealthURL(t *testing.T) {
	for listen, want := range map[string]string{
		"0.0.0.0:4567":    "http://127.0.0.1:4567/__supervisor/health",
		"[::]:4567":       "http://127.0.0.1:4567/__supervisor/health",
		":4600":           "http://127.0.0.1:4600/__supervisor/health",
		"10.1.2.3:4567":   "http://10.1.2.3:4567/__supervisor/health",
		"127.0.0.1:14567": "http://127.0.0.1:14567/__supervisor/health",
		"[fd00::5]:4567":  "http://[fd00::5]:4567/__supervisor/health",
	} {
		if got := healthURL(listen); got != want {
			t.Errorf("healthURL(%q) = %q, want %q", listen, got, want)
		}
	}
}

func TestShutdownStopsServer(t *testing.T) {
	r := newRig(Settings{Sleep: false, IdleMinutes: 15, WebView: WebViewOnDemand})
	r.m.Tick()
	waitState(t, r.m, Running)
	r.m.Shutdown(time.Second)
	if !r.l.last().termed.Load() {
		t.Fatal("not stopped")
	}
	if _, err := r.m.Acquire(ctx(t), Ask{Wake: true}); err == nil {
		t.Fatal("woke during shutdown")
	}
}

// ---- HTTP front --------------------------------------------------------------------------------------------------

func newTestServer(r *rig, auth *AuthConfig) (*httptest.Server, *atomic.Int32, *atomic.Value) {
	hits := &atomic.Int32{}
	seen := &atomic.Value{}
	backend := http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		hits.Add(1)
		seen.Store(req.Header.Clone())
		_, _ = io.WriteString(w, "ok")
	})
	store := NewStore("", *r.settings)
	r.m.Settings = store.Effective
	s := &Server{M: r.m, Store: store, Proxy: backend, Auth: auth, Version: "test", WakeTimeout: 2 * time.Second}
	return httptest.NewServer(s), hits, seen
}

func TestHTTPHealthNeverWakes(t *testing.T) {
	r := newRig(sleepy)
	ts, _, _ := newTestServer(r, nil)
	defer ts.Close()
	res, err := http.Get(ts.URL + "/__supervisor/health")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 200 || len(r.l.started()) != 0 {
		t.Fatalf("status %d, launches %d", res.StatusCode, len(r.l.started()))
	}
}

func TestHTTPNoWakeAnswers503(t *testing.T) {
	r := newRig(sleepy)
	ts, hits, _ := newTestServer(r, nil)
	defer ts.Close()
	req, _ := http.NewRequest("POST", ts.URL+"/api/graphql", strings.NewReader("{}"))
	req.Header.Set(HeaderWake, "0")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 503 || res.Header.Get(HeaderState) != "asleep" || hits.Load() != 0 {
		t.Fatalf("status %d state %q hits %d", res.StatusCode, res.Header.Get(HeaderState), hits.Load())
	}
}

func TestHTTPWakeProxiesAndStripsHeaders(t *testing.T) {
	r := newRig(sleepy)
	ts, hits, seen := newTestServer(r, nil)
	defer ts.Close()
	req, _ := http.NewRequest("GET", ts.URL+"/api/v1/settings/about", nil)
	req.Header.Set(HeaderReason, "test")
	req.Header.Set(HeaderTouch, "1")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 200 || hits.Load() != 1 || res.Header.Get(HeaderSupervisor) != "test" {
		t.Fatalf("status %d hits %d", res.StatusCode, hits.Load())
	}
	h := seen.Load().(http.Header)
	if h.Get(HeaderReason) != "" || h.Get(HeaderTouch) != "" {
		t.Fatal("control headers reached the server")
	}
}

func TestHTTPConfigNeedsServerLogin(t *testing.T) {
	r := newRig(sleepy)
	auth := &AuthConfig{Read: func() (bool, string, string) { return true, "u", "p" }}
	ts, _, _ := newTestServer(r, auth)
	defer ts.Close()
	post := func(user, pass string) int {
		req, _ := http.NewRequest("POST", ts.URL+"/__supervisor/config", strings.NewReader(`{"idleMinutes":5}`))
		if user != "" {
			req.SetBasicAuth(user, pass)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	if c := post("", ""); c != 401 {
		t.Fatalf("anonymous: %d", c)
	}
	if c := post("u", "wrong"); c != 401 {
		t.Fatalf("wrong password: %d", c)
	}
	if c := post("u", "p"); c != 200 {
		t.Fatalf("right password: %d", c)
	}
	if got := r.m.Settings().IdleMinutes; got != 5 {
		t.Fatalf("idle %d", got)
	}
}

func TestStoreOverridesAndReset(t *testing.T) {
	path := t.TempDir() + "/supervisor.json"
	s := NewStore(path, Settings{Sleep: false, IdleMinutes: 15, WebView: WebViewOnDemand})
	yes := true
	if err := s.Update(Overrides{Sleep: &yes}, false); err != nil {
		t.Fatal(err)
	}
	if !NewStore(path, Settings{IdleMinutes: 15, WebView: WebViewOnDemand}).Effective().Sleep {
		t.Fatal("override not saved")
	}
	bad := 0
	if err := s.Update(Overrides{IdleMinutes: &bad}, false); err == nil {
		t.Fatal("accepted 0 minutes")
	}
	if err := s.Update(Overrides{}, true); err != nil {
		t.Fatal(err)
	}
	if s.Effective().Sleep {
		t.Fatal("reset kept the override")
	}
}

func TestServerConfAuth(t *testing.T) {
	path := t.TempDir() + "/server.conf"
	write := func(s string) {
		if err := writeFile(path, s); err != nil {
			t.Fatal(err)
		}
	}
	read := serverConfAuth(path)
	write("server.authMode = NONE #\nserver.authUsername = \"\" #\n")
	if on, _, _ := read(); on {
		t.Fatal("auth on with NONE")
	}
	write("server.authMode = basic_auth # comment\nserver.authUsername = \"manga\" #\nserver.authPassword = \"p#a\\\"ss\" #\n")
	on, u, p := read()
	if !on || u != "manga" || p != `p#a"ss` {
		t.Fatalf("got %t %q %q", on, u, p)
	}
}

func writeFile(path, s string) error { return os.WriteFile(path, []byte(s), 0o644) }
