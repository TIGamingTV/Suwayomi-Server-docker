package main

import (
	"context"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"time"
)

// Request headers a client sends to say how a request may treat a sleeping server. Removed before the request
// reaches Suwayomi.
const (
	HeaderWake   = "X-Engine-Wake"   // "0": do not start the server for this request; answer 503 instead
	HeaderTouch  = "X-Engine-Touch"  // "0": this request does not postpone the next sleep (polling, housekeeping)
	HeaderReason = "X-Engine-Reason" // why it is woken, for the log
	// Response headers.
	HeaderState      = "X-Engine-State"      // the server's state
	HeaderSupervisor = "X-Engine-Supervisor" // this supervisor's version: present on every answer
)

// Server is the HTTP front: Suwayomi's own API proxied, and the supervisor's control API under /__supervisor/.
type Server struct {
	M       *Manager
	Store   *Store
	Proxy   http.Handler
	Auth    *AuthConfig
	Memory  func(pid int) MemoryInfo
	Version string
	// WakeTimeout bounds how long a request waits for the server to start.
	WakeTimeout time.Duration
}

// NewProxy proxies to Suwayomi on the loopback port, keeping the client's Host header (the login form checks it).
func NewProxy(target *url.URL) *httputil.ReverseProxy {
	return &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(target)
			r.Out.Host = r.In.Host
		},
		FlushInterval: -1,
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			if errors.Is(err, context.Canceled) {
				return
			}
			writeJSON(w, http.StatusBadGateway, map[string]any{"error": "unreachable", "message": err.Error()})
		},
	}
}

func isWebViewPath(p string) bool {
	return p == "/api/v1/webview" || strings.HasPrefix(p, "/api/v1/webview/")
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set(HeaderSupervisor, s.Version)
	if strings.HasPrefix(r.URL.Path, "/__supervisor/") {
		s.control(w, r)
		return
	}
	ask := Ask{
		Wake:    r.Header.Get(HeaderWake) != "0",
		Touch:   r.Header.Get(HeaderTouch) != "0",
		WebView: isWebViewPath(r.URL.Path),
		Reason:  strings.TrimSpace(r.Header.Get(HeaderReason)),
	}
	if ask.Reason == "" {
		ask.Reason = r.Method + " " + r.URL.Path
	}
	r.Header.Del(HeaderWake)
	r.Header.Del(HeaderTouch)
	r.Header.Del(HeaderReason)

	ctx, cancel := context.WithTimeout(r.Context(), s.WakeTimeout)
	release, err := s.M.Acquire(ctx, ask)
	cancel()
	if err != nil {
		s.notAvailable(w, err)
		return
	}
	defer release()
	w.Header().Set(HeaderState, string(Running))
	s.Proxy.ServeHTTP(w, r)
}

func (s *Server) notAvailable(w http.ResponseWriter, err error) {
	st := s.M.State()
	w.Header().Set(HeaderState, string(st))
	w.Header().Set("Retry-After", "30")
	var na ErrNotAwake
	code := "unavailable"
	switch {
	case errors.As(err, &na):
		code = "asleep"
	case errors.Is(err, context.DeadlineExceeded):
		code = "start_timeout"
	case st == Failed:
		code = "failed"
	}
	writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": code, "state": st, "message": err.Error()})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	if b, ok := v.(statusBody); ok && w.Header().Get(HeaderState) == "" {
		w.Header().Set(HeaderState, string(b.State))
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// ---- control API ------------------------------------------------------------------------------------------------

type statusBody struct {
	Supervisor string `json:"supervisor"`
	Status
	Settings  Settings   `json:"settings"`
	Defaults  Settings   `json:"defaults"`
	Overrides Overrides  `json:"overrides"`
	Memory    MemoryInfo `json:"memory"`
}

func (s *Server) status() statusBody {
	st := s.M.Status()
	eff, def, ov := s.Store.Snapshot()
	mem := MemoryInfo{}
	if s.Memory != nil {
		mem = s.Memory(st.Pid)
	}
	return statusBody{Supervisor: s.Version, Status: st, Settings: eff, Defaults: def, Overrides: ov, Memory: mem}
}

func (s *Server) control(w http.ResponseWriter, r *http.Request) {
	switch strings.TrimPrefix(r.URL.Path, "/__supervisor/") {
	case "health":
		// Never wakes the server and never counts as activity: what a container healthcheck calls.
		st := s.M.State()
		code := http.StatusOK
		if st == Failed && !s.Store.Effective().Sleep {
			code = http.StatusServiceUnavailable
		}
		w.Header().Set(HeaderState, string(st))
		writeJSON(w, code, map[string]any{"ok": code == http.StatusOK, "state": st})
	case "state":
		if r.Method != http.MethodGet {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method"})
			return
		}
		writeJSON(w, http.StatusOK, s.status())
	case "wake":
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method"})
			return
		}
		s.wake(w, r, false)
	case "webview":
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method"})
			return
		}
		if !s.Auth.Allows(r) {
			unauthorized(w)
			return
		}
		if s.Store.Effective().WebView == WebViewOff {
			writeJSON(w, http.StatusConflict, map[string]any{"error": "webview_off", "message": "The WebView is switched off."})
			return
		}
		s.wake(w, r, true)
	case "config":
		switch r.Method {
		case http.MethodGet:
			writeJSON(w, http.StatusOK, s.status())
		case http.MethodPost, http.MethodPut:
			if !s.Auth.Allows(r) {
				unauthorized(w)
				return
			}
			var body struct {
				Overrides
				Reset bool `json:"reset"`
			}
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&body); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": "bad_json", "message": err.Error()})
				return
			}
			if err := s.Store.Update(body.Overrides, body.Reset); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid", "message": err.Error()})
				return
			}
			s.M.Tick()
			writeJSON(w, http.StatusOK, s.status())
		default:
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method"})
		}
	default:
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found"})
	}
}

// wake starts the server (with Chromium when webview) and answers once it is up. A client calls this before a
// request of its own, so its own request timeout does not have to cover the JVM's start.
func (s *Server) wake(w http.ResponseWriter, r *http.Request, webview bool) {
	reason := strings.TrimSpace(r.Header.Get(HeaderReason))
	if reason == "" {
		reason = "woken over the control API"
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.WakeTimeout)
	defer cancel()
	release, err := s.M.Acquire(ctx, Ask{Wake: true, Touch: r.Header.Get(HeaderTouch) != "0", WebView: webview, Reason: reason})
	if err != nil {
		s.notAvailable(w, err)
		return
	}
	release()
	writeJSON(w, http.StatusOK, s.status())
}

func unauthorized(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", `Basic realm="Suwayomi supervisor"`)
	writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthorized"})
}

// AuthConfig checks the control API's writes against the Suwayomi server's own login (server.conf). With
// authentication off in Suwayomi, anyone who can reach the server could change it anyway, so anyone may.
type AuthConfig struct {
	Read func() (enabled bool, user, pass string)
}

func (a *AuthConfig) Allows(r *http.Request) bool {
	if a == nil || a.Read == nil {
		return true
	}
	enabled, user, pass := a.Read()
	if !enabled {
		return true
	}
	h := r.Header.Get("Authorization")
	if !strings.HasPrefix(h, "Basic ") {
		return false
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(h, "Basic "))
	if err != nil {
		return false
	}
	u, p, ok := strings.Cut(string(raw), ":")
	if !ok {
		return false
	}
	okUser := subtle.ConstantTimeCompare([]byte(u), []byte(user)) == 1
	okPass := subtle.ConstantTimeCompare([]byte(p), []byte(pass)) == 1
	return okUser && okPass
}
