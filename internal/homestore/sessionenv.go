package homestore

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/sxh-io/sxh/internal/hooks"
)

// session-env/<session>/<event>-hook-<n>.sh: the file a SessionStart
// hook is given in SXH_ENV_FILE / CLAUDE_ENV_FILE. What the hook writes
// there ("export NAME=value" lines, or any shell) decides variables of
// the session's later shell commands, as in Claude Code.

// envFileEvents are the hook events that get an environment file.
var envFileEvents = map[string]bool{hooks.SessionStart: true, hooks.Setup: true, hooks.CwdChanged: true, hooks.FileChanged: true}

// HookEnvFile returns the environment file of the n-th hook of an event
// for a session ("" for an event without one). The directory is made;
// an earlier file of the same hook is emptied, so a session that starts
// again (resume) exports what its hooks say now.
func (m *Module) HookEnvFile(sessionID, event string, n int) string {
	if m == nil || !m.layout.Valid() || !envFileEvents[event] || sessionID == "" {
		return ""
	}
	dir := m.layout.SessionEnv(sessionID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return ""
	}
	path := filepath.Join(dir, fmt.Sprintf("%s-hook-%d.sh", strings.ToLower(event), n))
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		return ""
	}
	return path
}

// envCache remembers what a session's environment files export, until
// one of them changes.
type envCache struct {
	mu   sync.Mutex
	byID map[string]envEntry
}

type envEntry struct {
	stamp string
	env   []string
}

// sessionEnv is the application.ShellEnvProvider of the module: the
// variables the session's environment files export that differ from the
// daemon's own environment. A subagent runs with the files of the
// session it works for as well as its own.
func (m *Module) sessionEnv(ctx context.Context, sessionID string) []string {
	var out []string
	for _, id := range m.envSessions(ctx, sessionID) {
		out = append(out, m.envOf(ctx, id)...)
	}
	return out
}

// envSessions lists the session and its ancestors, outermost first.
func (m *Module) envSessions(ctx context.Context, sessionID string) []string {
	ids := []string{sessionID}
	cur := sessionID
	for i := 0; i < 16; i++ {
		sess, err := m.app.SessionGet(ctx, cur)
		if err != nil || sess.ParentSessionID == "" {
			break
		}
		cur = sess.ParentSessionID
		ids = append([]string{cur}, ids...)
	}
	return ids
}

func (m *Module) envOf(ctx context.Context, sessionID string) []string {
	dir := m.layout.SessionEnv(sessionID)
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var files []string
	var stamp strings.Builder
	for _, e := range ents {
		fi, err := e.Info()
		if err != nil || e.IsDir() || !strings.HasSuffix(e.Name(), ".sh") || fi.Size() == 0 {
			continue
		}
		files = append(files, e.Name())
		fmt.Fprintf(&stamp, "%s:%d:%d;", e.Name(), fi.Size(), fi.ModTime().UnixNano())
	}
	if len(files) == 0 {
		return nil
	}
	sort.Slice(files, func(i, j int) bool { return hookFileLess(files[i], files[j]) })
	m.env.mu.Lock()
	if c, ok := m.env.byID[sessionID]; ok && c.stamp == stamp.String() {
		m.env.mu.Unlock()
		return c.env
	}
	m.env.mu.Unlock()
	env := evalEnvFiles(ctx, dir, files)
	m.env.mu.Lock()
	if m.env.byID == nil {
		m.env.byID = map[string]envEntry{}
	}
	m.env.byID[sessionID] = envEntry{stamp: stamp.String(), env: env}
	m.env.mu.Unlock()
	return env
}

// hookFileLess orders <event>-hook-<n>.sh by event then by number.
func hookFileLess(a, b string) bool {
	ea, na := splitHookFile(a)
	eb, nb := splitHookFile(b)
	if ea != eb {
		return ea < eb
	}
	return na < nb
}

func splitHookFile(name string) (string, int) {
	base := strings.TrimSuffix(name, ".sh")
	i := strings.LastIndex(base, "-hook-")
	if i < 0 {
		return base, 0
	}
	n, _ := strconv.Atoi(base[i+len("-hook-"):])
	return base[:i], n
}

// evalEnvFiles sources the files in order in a shell and returns the
// variables that are new or changed against the daemon's environment.
// A file that fails is skipped by the shell; a shell that cannot run
// exports nothing.
func evalEnvFiles(ctx context.Context, dir string, files []string) []string {
	var script strings.Builder
	script.WriteString("set -a\n")
	for _, f := range files {
		script.WriteString(". ./" + shellQuote(f) + " >/dev/null 2>&1 </dev/null\n")
	}
	script.WriteString("env -0 2>/dev/null || env\n")
	runCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(runCtx, "sh", "-c", script.String())
	cmd.Dir = dir
	cmd.Env = os.Environ()
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if err != nil && len(out) == 0 {
		return nil
	}
	base := map[string]string{}
	for _, kv := range os.Environ() {
		if k, v, ok := strings.Cut(kv, "="); ok {
			base[k] = v
		}
	}
	sep := []byte{0}
	if !bytes.Contains(out, sep) {
		sep = []byte{'\n'}
	}
	var env []string
	for _, rec := range bytes.Split(out, sep) {
		k, v, ok := strings.Cut(string(rec), "=")
		if !ok || k == "" || k == "_" || k == "PWD" || k == "OLDPWD" || k == "SHLVL" {
			continue
		}
		if old, had := base[k]; had && old == v {
			continue
		}
		env = append(env, k+"="+v)
	}
	sort.Strings(env)
	return env
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
