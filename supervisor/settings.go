package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

// WebView modes: whether the server runs Chromium (KCEF) and the Xvfb display it needs.
const (
	WebViewOff      = "off"       // never: the server runs slim, a WebView request fails inside the server
	WebViewOnDemand = "on-demand" // slim until something asks for a WebView, then restarted with it
	WebViewAlways   = "always"    // always with it, as the upstream image does
)

// Settings are what the supervisor does; every field can be changed while it runs.
type Settings struct {
	// Sleep stops the server after IdleMinutes without a request and starts it again on the next one.
	Sleep       bool   `json:"sleep"`
	IdleMinutes int    `json:"idleMinutes"`
	WebView     string `json:"webview"`
}

// Overrides are the settings changed over the control API. They are saved in the data volume and win over the
// environment, so a change made in a client survives a restart; a reset deletes them.
type Overrides struct {
	Sleep       *bool   `json:"sleep,omitempty"`
	IdleMinutes *int    `json:"idleMinutes,omitempty"`
	WebView     *string `json:"webview,omitempty"`
}

func (o Overrides) empty() bool { return o.Sleep == nil && o.IdleMinutes == nil && o.WebView == nil }

func (o Overrides) apply(s Settings) Settings {
	if o.Sleep != nil {
		s.Sleep = *o.Sleep
	}
	if o.IdleMinutes != nil {
		s.IdleMinutes = *o.IdleMinutes
	}
	if o.WebView != nil {
		s.WebView = *o.WebView
	}
	return s
}

func (o Overrides) validate() error {
	if o.IdleMinutes != nil && (*o.IdleMinutes < 1 || *o.IdleMinutes > 1440) {
		return errors.New("idleMinutes must be between 1 and 1440")
	}
	if o.WebView != nil && !validWebView(*o.WebView) {
		return fmt.Errorf("webview must be %q, %q or %q", WebViewOff, WebViewOnDemand, WebViewAlways)
	}
	return nil
}

func validWebView(v string) bool {
	return v == WebViewOff || v == WebViewOnDemand || v == WebViewAlways
}

func envBool(name string, fallback bool) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(name))) {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	}
	return fallback
}

func envInt(name string, fallback, min, max int) int {
	n, err := strconv.Atoi(strings.TrimSpace(os.Getenv(name)))
	if err != nil {
		return fallback
	}
	if n < min {
		return min
	}
	if n > max {
		return max
	}
	return n
}

// DefaultsFromEnv reads ENGINE_SLEEP, ENGINE_IDLE_MINUTES and ENGINE_WEBVIEW.
func DefaultsFromEnv() Settings {
	webview := strings.ToLower(strings.TrimSpace(os.Getenv("ENGINE_WEBVIEW")))
	// KCEF_ENABLED=false is the upstream image's switch for the same thing: honour it.
	if webview == "" && strings.EqualFold(strings.TrimSpace(os.Getenv("KCEF_ENABLED")), "false") {
		webview = WebViewOff
	}
	if !validWebView(webview) {
		webview = WebViewOnDemand
	}
	return Settings{
		Sleep:       envBool("ENGINE_SLEEP", false),
		IdleMinutes: envInt("ENGINE_IDLE_MINUTES", 15, 1, 1440),
		WebView:     webview,
	}
}

// Store holds the defaults and the saved overrides.
type Store struct {
	mu        sync.RWMutex
	path      string
	defaults  Settings
	overrides Overrides
}

func NewStore(path string, defaults Settings) *Store {
	s := &Store{path: path, defaults: defaults}
	if path == "" {
		return s
	}
	if b, err := os.ReadFile(path); err == nil {
		var o Overrides
		if json.Unmarshal(b, &o) == nil && o.validate() == nil {
			s.overrides = o
		}
	}
	return s
}

func (s *Store) Effective() Settings {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.overrides.apply(s.defaults)
}

func (s *Store) Snapshot() (effective, defaults Settings, overrides Overrides) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.overrides.apply(s.defaults), s.defaults, s.overrides
}

// Update merges a change into the overrides and saves them. reset first drops every override.
func (s *Store) Update(change Overrides, reset bool) error {
	if err := change.validate(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	next := s.overrides
	if reset {
		next = Overrides{}
	}
	if change.Sleep != nil {
		next.Sleep = change.Sleep
	}
	if change.IdleMinutes != nil {
		next.IdleMinutes = change.IdleMinutes
	}
	if change.WebView != nil {
		next.WebView = change.WebView
	}
	if err := s.save(next); err != nil {
		return err
	}
	s.overrides = next
	return nil
}

func (s *Store) save(o Overrides) error {
	if s.path == "" {
		return nil
	}
	if o.empty() {
		if err := os.Remove(s.path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	b, err := json.MarshalIndent(o, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(tmp, append(b, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}
