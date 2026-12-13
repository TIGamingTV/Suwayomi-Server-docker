// engine-supervisor runs in front of Suwayomi-Server in the container. It keeps the server's memory down:
//
//   - Slim mode: the server runs without Chromium (KCEF) and the Xvfb display it needs until something asks for a
//     WebView, then it is restarted with them (ENGINE_WEBVIEW=on-demand, the default), and goes back to slim once
//     the WebView went unused for ENGINE_WEBVIEW_IDLE_MINUTES.
//   - Sleep: with ENGINE_SLEEP=true the server is stopped after ENGINE_IDLE_MINUTES without a request, and started
//     again by the next request, which waits for it.
//
// It listens on Suwayomi's port and proxies to the server on a loopback port. Its own API is under /__supervisor/
// (health, state, wake, webview, config); see the repository README, "Supervisor".
package main

import (
	"context"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"
	"time"
)

var version = "dev"

func envStr(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "health" {
		os.Exit(healthCommand())
	}
	if len(os.Args) > 1 && os.Args[1] == "version" {
		fmt.Println(version)
		return
	}

	logger := log.New(os.Stdout, "[supervisor] ", log.LstdFlags)
	dataDir := envStr("ENGINE_DATA_DIR", "/home/suwayomi/.local/share/Tachidesk")
	tmpRoot := envStr("ENGINE_TMP_DIR", filepath.Join(os.TempDir(), "Tachidesk"))
	internalPort := envInt("ENGINE_INTERNAL_PORT", 4568, 1, 65535)
	listen := listenAddr()

	store := NewStore(filepath.Join(dataDir, "supervisor.json"), DefaultsFromEnv())
	pageCache := filepath.Join(tmpRoot, "manga-cache")
	removeStaleTrash(pageCache)

	m := &Manager{
		Settings:     store.Effective,
		Launcher:     &execLauncher{command: envStr("ENGINE_COMMAND", "/home/suwayomi/start_engine.sh"), internalPort: internalPort},
		Ready:        readyProbe(internalPort, logger.Printf),
		Now:          time.Now,
		Log:          logger,
		StartTimeout: time.Duration(envInt("ENGINE_START_TIMEOUT", 300, 30, 3600)) * time.Second,
		StopTimeout:  time.Duration(envInt("ENGINE_STOP_TIMEOUT", 30, 5, 600)) * time.Second,
		DrainTimeout: 60 * time.Second,
		WebViewIdle:  time.Duration(envInt("ENGINE_WEBVIEW_IDLE_MINUTES", 10, 1, 1440)) * time.Minute,
		Stopped:      pageCacheClearer(pageCache, logger.Printf),
	}
	target, _ := url.Parse("http://127.0.0.1:" + strconv.Itoa(internalPort))
	srv := &Server{
		M:           m,
		Store:       store,
		Proxy:       NewProxy(target),
		Auth:        &AuthConfig{Read: serverConfAuth(filepath.Join(dataDir, "server.conf"))},
		Memory:      readMemory,
		Version:     version,
		WakeTimeout: m.StartTimeout + 30*time.Second,
	}
	httpServer := &http.Server{Addr: listen, Handler: srv, ReadHeaderTimeout: 30 * time.Second}

	s := store.Effective()
	logger.Printf("engine-supervisor %s on %s -> 127.0.0.1:%d; sleep=%t idle=%dm webview=%s", version, listen, internalPort, s.Sleep, s.IdleMinutes, s.WebView)

	ln, err := net.Listen("tcp", listen)
	if err != nil {
		logger.Fatalf("listen %s: %v", listen, err)
	}
	go func() {
		if err := httpServer.Serve(ln); err != nil && err != http.ErrServerClosed {
			logger.Fatalf("serve: %v", err)
		}
	}()

	m.Tick() // always on: start now
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, syscall.SIGTERM, syscall.SIGINT)
	for {
		select {
		case <-ticker.C:
			m.Tick()
		case sig := <-sigs:
			logger.Printf("%s: stopping the server", sig)
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			_ = httpServer.Shutdown(ctx)
			cancel()
			m.Shutdown(m.StopTimeout + 5*time.Second)
			return
		}
	}
}

// listenAddr is where the supervisor answers: ENGINE_LISTEN, else Suwayomi's own BIND_IP:BIND_PORT.
func listenAddr() string {
	return envStr("ENGINE_LISTEN", net.JoinHostPort(envStr("BIND_IP", "0.0.0.0"), envStr("BIND_PORT", "4567")))
}

// healthURL is the supervisor's health endpoint as seen from inside the container: the address it listens on, or
// the loopback when it listens on every address.
func healthURL(listen string) string {
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		host, port = "", envStr("BIND_PORT", "4567")
	}
	if ip := net.ParseIP(host); host == "" || (ip != nil && ip.IsUnspecified()) {
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port) + "/__supervisor/health"
}

// healthCommand is the container's HEALTHCHECK: the supervisor answers, and the server has not failed for good.
func healthCommand() int {
	c := &http.Client{Timeout: 5 * time.Second}
	res, err := c.Get(healthURL(listenAddr()))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		fmt.Fprintln(os.Stderr, res.Status)
		return 1
	}
	return 0
}
