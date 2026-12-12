package main

import (
	"bufio"
	"context"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// ---- launching the JVM ---------------------------------------------------------------------------------------------

type execLauncher struct {
	command      string
	internalPort int
}

type execProc struct{ cmd *exec.Cmd }

func (p *execProc) Pid() int                        { return p.cmd.Process.Pid }
func (p *execProc) Wait() error                     { return p.cmd.Wait() }
func (p *execProc) Signal(sig syscall.Signal) error { return p.cmd.Process.Signal(sig) }
func (p *execProc) KillGroup()                      { _ = syscall.Kill(-p.cmd.Process.Pid, syscall.SIGKILL) }

// Start runs the launch script, which execs java: the process is the JVM itself, in a process group of its own
// together with the Xvfb a WebView start runs beside it.
func (l *execLauncher) Start(mode Mode) (Proc, error) {
	cmd := exec.Command(l.command)
	cmd.Env = append(os.Environ(),
		"ENGINE_MODE="+string(mode),
		"ENGINE_INTERNAL_PORT="+strconv.Itoa(l.internalPort),
	)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return &execProc{cmd: cmd}, nil
}

// readyProbe: Suwayomi is up once Javalin answers at all. Its about endpoint says 200, or 401 with basic auth on, and a
// login mode or a newer server can answer it with a redirect instead: any answer under 500 is a server that is up.
func readyProbe(port int, logf func(string, ...any)) func(ctx context.Context) bool {
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	u := fmt.Sprintf("http://127.0.0.1:%d/api/v1/settings/about", port)
	last := ""
	note := func(s string) {
		// Each new kind of answer once, so a start that never becomes ready says why in the log.
		if s != last {
			last = s
			logf("readiness probe: %s", s)
		}
	}
	return func(ctx context.Context) bool {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return false
		}
		res, err := client.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				note("no answer in time")
			}
			return false
		}
		res.Body.Close()
		if res.StatusCode >= 500 {
			note(res.Status)
			return false
		}
		last = ""
		return true
	}
}

// ---- memory ----------------------------------------------------------------------------------------------------

// MemoryInfo: what the JVM's process group holds, and what the whole container is charged.
type MemoryInfo struct {
	// ServerBytes is the resident memory of the JVM and everything in its process group (Xvfb, Chromium).
	ServerBytes int64 `json:"serverBytes"`
	// ContainerBytes is the cgroup's charge (memory.current), the number `docker stats` shows. 0 when unknown.
	ContainerBytes int64 `json:"containerBytes"`
	// ContainerAnonBytes leaves out the page cache the kernel can drop at any time. 0 when unknown.
	ContainerAnonBytes int64 `json:"containerAnonBytes"`
}

func readMemory(pid int) MemoryInfo {
	mi := MemoryInfo{}
	if pid > 0 {
		mi.ServerBytes = groupRSS(pid)
	}
	if b, err := os.ReadFile("/sys/fs/cgroup/memory.current"); err == nil {
		mi.ContainerBytes, _ = strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
	} else if b, err := os.ReadFile("/sys/fs/cgroup/memory/memory.usage_in_bytes"); err == nil {
		mi.ContainerBytes, _ = strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
	}
	if f, err := os.Open("/sys/fs/cgroup/memory.stat"); err == nil {
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			if k, v, ok := strings.Cut(sc.Text(), " "); ok && k == "anon" {
				mi.ContainerAnonBytes, _ = strconv.ParseInt(v, 10, 64)
			}
		}
		f.Close()
	}
	return mi
}

// groupRSS sums the resident memory of every process in pgid's process group.
func groupRSS(pgid int) int64 {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return 0
	}
	page := int64(os.Getpagesize())
	var total int64
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		stat, err := os.ReadFile(filepath.Join("/proc", e.Name(), "stat"))
		if err != nil {
			continue
		}
		// pid (comm) state ppid pgrp ...; comm may hold spaces and parentheses, so read after the last ')'.
		s := string(stat)
		i := strings.LastIndexByte(s, ')')
		if i < 0 {
			continue
		}
		f := strings.Fields(s[i+1:])
		if len(f) < 3 {
			continue
		}
		if g, _ := strconv.Atoi(f[2]); g != pgid && pid != pgid {
			continue
		}
		statm, err := os.ReadFile(filepath.Join("/proc", e.Name(), "statm"))
		if err != nil {
			continue
		}
		if sf := strings.Fields(string(statm)); len(sf) > 1 {
			n, _ := strconv.ParseInt(sf[1], 10, 64)
			total += n * page
		}
	}
	return total
}

// ---- Suwayomi's login, read from server.conf ---------------------------------------------------------------------

var confLine = regexp.MustCompile(`^\s*server\.(\w+)\s*[=:]\s*(?:"((?:[^"\\]|\\.)*)"|([^#\s]+))`)

// serverConfAuth reads the login Suwayomi itself uses. Re-read on each check: it can change through Suwayomi's
// own settings while the supervisor runs.
func serverConfAuth(path string) func() (bool, string, string) {
	return func() (bool, string, string) {
		f, err := os.Open(path)
		if err != nil {
			// No config yet: fall back to the environment the startup script would have written into it.
			mode := strings.ToLower(os.Getenv("AUTH_MODE"))
			user, pass := os.Getenv("AUTH_USERNAME"), os.Getenv("AUTH_PASSWORD")
			if os.Getenv("BASIC_AUTH_ENABLED") == "true" {
				mode = "basic_auth"
				user, pass = os.Getenv("BASIC_AUTH_USERNAME"), os.Getenv("BASIC_AUTH_PASSWORD")
			}
			return mode != "" && mode != "none", user, pass
		}
		defer f.Close()
		v := map[string]string{}
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			m := confLine.FindStringSubmatch(sc.Text())
			if m == nil {
				continue
			}
			val := m[3]
			if m[3] == "" {
				val = strings.NewReplacer(`\"`, `"`, `\\`, `\`).Replace(m[2])
			}
			v[m[1]] = val
		}
		if mode := strings.ToLower(v["authMode"]); mode != "" && mode != "none" {
			return true, v["authUsername"], v["authPassword"]
		}
		if strings.EqualFold(v["basicAuthEnabled"], "true") {
			return true, v["basicAuthUsername"], v["basicAuthPassword"]
		}
		return false, "", ""
	}
}

// ---- the page cache ------------------------------------------------------------------------------------------------

// pageCacheClearer empties Suwayomi's page cache (<tmp>/Tachidesk/manga-cache) once the JVM has exited: it keeps a
// copy of every page it served, never deletes one, and nothing reads them after a restart. Renamed under the lock
// (instant), deleted in the background, so a server woken right away starts with an empty directory.
func pageCacheClearer(dir string, logf func(string, ...any)) func() {
	return func() {
		if _, err := os.Stat(dir); err != nil {
			return
		}
		trash := fmt.Sprintf("%s.old-%d", dir, time.Now().UnixNano())
		if err := os.Rename(dir, trash); err != nil {
			logf("could not clear the page cache: %v", err)
			return
		}
		go func() { _ = os.RemoveAll(trash) }()
	}
}

// removeStaleTrash deletes page caches a previous run renamed but did not finish deleting.
func removeStaleTrash(dir string) {
	matches, _ := filepath.Glob(dir + ".old-*")
	for _, m := range matches {
		_ = os.RemoveAll(m)
	}
}
