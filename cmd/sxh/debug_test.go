package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// HEAD-11: `--debug=a,b` logs only those categories, `--debug=!a`
// everything but them, a bare --debug everything.
func TestDebugFilter(t *testing.T) {
	for v, want := range map[string]map[string]bool{
		"":             {"cli": true, "api": true, "hooks": true},
		"api,hooks":    {"cli": false, "api": true, "hooks": true},
		" API , Hooks": {"api": true, "hooks": true, "mcp": false},
		"!events":      {"events": false, "api": true, "cli": true},
		"api,!api":     {"api": false, "cli": false},
	} {
		f := parseDebugFilter(v)
		for cat, ok := range want {
			if f.allows(cat) != ok {
				t.Errorf("--debug=%q: %s allowed=%v, want %v", v, cat, f.allows(cat), ok)
			}
		}
	}
}

// HEAD-11: the log goes to ~/.sxh/debug/<time>-<pid>.txt with a latest
// link (or the file CLAUDE_CODE_DEBUG_LOGS_DIR names, or the
// --debug-file path, which wins), one `<time> [DEBUG] [category] text` line per
// entry, and the session's daemon events arrive in their categories.
func TestDebugLogFileAndDaemonCategories(t *testing.T) {
	conf := t.TempDir()
	t.Setenv("CLAUDE_CODE_DEBUG_LOGS_DIR", "")
	t.Setenv("SXH_DEBUG_LOGS_DIR", "")
	d := &debugLog{filter: parseDebugFilter("!cli")}
	if err := d.open(conf); err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(d.path) != filepath.Join(conf, "debug") {
		t.Fatalf("log at %s", d.path)
	}
	if target, err := os.Readlink(filepath.Join(conf, "debug", "latest")); err != nil || target != d.path {
		t.Fatalf("latest -> %q (%v)", target, err)
	}
	d.logf("cli", "left out")
	d.logf("session", "kept %d", 1)
	link := daemonlink.NewFake()
	evs := []state.Event{
		link.Event("provider.retrying", map[string]any{"attempt": 1}),
		link.Event("hook.executed", map[string]any{"event": "PreToolUse"}),
		link.Event("mcp.server.status", map[string]any{"name": "fs"}),
		link.Event("tool.started", map[string]any{"tool": "Bash"}),
		link.Event("permission.blocked", map[string]any{"tool": "Bash"}),
		link.Event("message.delta", map[string]any{"delta": "tok"}),
	}
	d.logDebugEvents(daemonlink.EventsMsg{SessionID: "ses-1", Events: evs})
	d.logDebugEvents(daemonlink.EventsMsg{SessionID: "ses-1", Events: evs[:1], Replay: true})
	_ = d.f.Close()
	raw, err := os.ReadFile(d.path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	for _, want := range []string{"[DEBUG] [session] kept 1", "[api] provider.retrying #", "[hooks] hook.executed", "[mcp] mcp.server.status",
		"[tools] tool.started", "[permissions] permission.blocked"} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q in\n%s", want, text)
		}
	}
	if strings.Contains(text, "left out") || strings.Contains(text, "message.delta") || strings.Count(text, "provider.retrying") != 1 {
		t.Errorf("filtered lines logged:\n%s", text)
	}

	// CLAUDE_CODE_DEBUG_LOGS_DIR names the log file, despite its name
	// (knowledge 09:216); --debug-file wins over it.
	envFile := filepath.Join(t.TempDir(), "logs", "run.log")
	t.Setenv("CLAUDE_CODE_DEBUG_LOGS_DIR", envFile)
	d2 := &debugLog{}
	if err := d2.open(conf); err != nil || d2.path != envFile {
		t.Fatalf("log file from the variable: %s %v", d2.path, err)
	}
	_ = d2.f.Close()
	if st, err := os.Stat(envFile); err != nil || st.IsDir() {
		t.Fatalf("the variable's path is not a file: %v", err)
	}
	if target, err := os.Readlink(filepath.Join(filepath.Dir(envFile), "latest")); err != nil || target != envFile {
		t.Fatalf("latest -> %q (%v)", target, err)
	}
	// A folder that exists gets the log inside it (2.1.337
	// resolveDirToFile).
	envDir := t.TempDir()
	t.Setenv("CLAUDE_CODE_DEBUG_LOGS_DIR", envDir)
	d4 := &debugLog{}
	if err := d4.open(conf); err != nil || filepath.Dir(d4.path) != envDir || !strings.HasSuffix(d4.path, ".txt") {
		t.Fatalf("log in the variable's folder: %s %v", d4.path, err)
	}
	_ = d4.f.Close()
	if target, err := os.Readlink(filepath.Join(envDir, "latest")); err != nil || target != d4.path {
		t.Fatalf("latest -> %q (%v)", target, err)
	}
	file := filepath.Join(t.TempDir(), "my.log")
	d3 := &debugLog{path: file}
	if err := d3.open(conf); err != nil || d3.path != file {
		t.Fatalf("--debug-file: %s %v", d3.path, err)
	}
	_ = d3.f.Close()
}
