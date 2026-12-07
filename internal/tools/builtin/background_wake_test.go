package builtin

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/execution"
	"github.com/sxh-io/sxh/internal/procs"
	"github.com/sxh-io/sxh/internal/tools"
)

// stubRunner is a ShellRunner that only has to exist: with a process
// manager the shell tool offers run_in_background and blocks a
// foreground sleep.
type stubRunner struct{}

func (stubRunner) RunShell(context.Context, ShellRequest) (execution.Result, *BackgroundProcess, error) {
	return execution.Result{}, nil, nil
}

func (stubRunner) StartBackground(context.Context, ShellRequest) (*BackgroundProcess, error) {
	return &BackgroundProcess{ID: "prc_1", LogPath: "/l/prc_1.log"}, nil
}

// TestBlockedSleep: Claude Code 2.1.337 refuses a foreground command
// whose first simple command is `sleep N` with N >= 25, whatever its
// timeout (bundle: u8i, l8i, Ioi = 25; background-wakeup.md §2.3).
func TestBlockedSleep(t *testing.T) {
	for cmd, want := range map[string]string{
		"sleep 30":                      "standalone sleep 30",
		"  sleep 25  ":                  "standalone sleep 25",
		"sleep 30.5":                    "standalone sleep 30.5",
		"sleep 60 && make test":         "sleep 60 followed by: make test",
		"sleep 90; echo a | grep a":     "sleep 90 followed by: echo a grep a",
		"sleep 24":                      "",
		"sleep 2; sleep 40":             "",
		"sleep 30s":                     "",
		"until test -f x; do sleep 30;": "",
		"echo sleep 30":                 "",
		"exec sleep 30":                 "",
		"":                              "",
	} {
		if got := blockedSleep(cmd); got != want {
			t.Errorf("blockedSleep(%q) = %q, want %q", cmd, got, want)
		}
	}
}

func TestShellValidateBlocksForegroundSleep(t *testing.T) {
	sh := &executeShell{cfg: ShellConfig{Runner: stubRunner{}}}
	in := func(v map[string]any) json.RawMessage { b, _ := json.Marshal(v); return b }
	want := "Blocked: standalone sleep 30. To wait for a condition, use monitor with an until-loop (e.g. `until <check>; do sleep 2; done`). To wait for a command you started, use run_in_background: true. Do not chain shorter sleeps to work around this block."
	if got := sh.Validate(context.Background(), in(map[string]any{"command": "sleep 30"})); got != want {
		t.Fatalf("refusal = %q", got)
	}
	if got := sh.Validate(context.Background(), in(map[string]any{"command": "sleep 30", "timeout": 300})); got != want {
		t.Fatalf("a timeout does not lift the block: %q", got)
	}
	if got := sh.Validate(context.Background(), in(map[string]any{"command": "sleep 30", "run_in_background": true})); got != "" {
		t.Fatalf("a background sleep is not blocked: %q", got)
	}
	if got := sh.Validate(context.Background(), in(map[string]any{"command": "sleep 5"})); got != "" {
		t.Fatalf("a short sleep is not blocked: %q", got)
	}
	// Without a process manager there is no background to use instead.
	if got := (&executeShell{}).Validate(context.Background(), in(map[string]any{"command": "sleep 30"})); got != "" {
		t.Fatalf("no runner: %q", got)
	}
	var _ tools.Validator = sh
}

// TestShellDescriptionBackground: the run_in_background bullet is Claude
// Code 2.1.337's, and nothing in the description suggests polling (BG-34).
func TestShellDescriptionBackground(t *testing.T) {
	def := (&executeShell{cfg: ShellConfig{Runner: stubRunner{}}}).Definition()
	want := "`run_in_background` runs the command detached: it keeps running across turns and re-invokes you when it exits. No `&` needed. You will be notified when it exits — do not poll its output file while waiting. Foreground `sleep` is blocked; use monitor with an until-loop to wait on a condition."
	if !strings.Contains(def.Description, want) {
		t.Fatalf("description = %q", def.Description)
	}
	if !strings.Contains(string(def.InputSchema), `"Set to true to run this command in the background."`) {
		t.Fatalf("schema = %s", def.InputSchema)
	}
	if strings.Contains(def.Description, "process_output") {
		t.Fatalf("the description still points at process_output: %q", def.Description)
	}
	if d := (&executeShell{}).Definition(); strings.Contains(d.Description, "run_in_background") {
		t.Fatalf("no runner, no background: %q", d.Description)
	}
}

// TestMonitorStartedText is Claude Code 2.1.337's Monitor result (BG-36).
func TestMonitorStartedText(t *testing.T) {
	at := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	end := at.Add(20 * time.Second)
	mon := &procs.Monitor{ID: "mon_1", State: procs.MonitorActive, CreatedAt: at, DeadlineAt: &end}
	want := "Monitor started (task mon_1, expires in 20s unless the source ends first; you get one notice at expiry — re-arm if you still need the watch). You will be notified on each event. Keep working — do not poll or sleep. Events may arrive while you are waiting for the user — an event is not their reply."
	if got := monitorStartedText(mon, false); got != want {
		t.Fatalf("got %q", got)
	}
	end = at.Add(5 * time.Minute)
	if got := monitorStartedText(mon, false); !strings.Contains(got, "expires in 5m unless") {
		t.Fatalf("got %q", got)
	}
	if d := monitorStartedData(mon); d["timeout_ms"] != int64(300000) {
		t.Fatalf("data = %v", d)
	}
	mon.DeadlineAt = nil
	if got := monitorStartedText(mon, false); !strings.Contains(got, "(task mon_1, persistent — runs until process_stop or session end)") {
		t.Fatalf("got %q", got)
	}
	mon.ProcessID, mon.Pattern = "prc_3", "ERR"
	if got := monitorStartedText(mon, true); !strings.HasSuffix(got, ` It watches the new output of process prc_3. Only lines matching "ERR" are delivered.`) {
		t.Fatalf("got %q", got)
	}
}

// TestMonitorDescription: Claude Code's Monitor guide with sxh tool
// names; it sends single waits to a background command (BG-34).
func TestMonitorDescription(t *testing.T) {
	d := (&monitorTool{}).Definition().Description
	for _, want := range []string{
		"Start a background monitor that streams events from a long-running script. Each stdout line is an event — you keep working and notifications arrive in the chat.",
		"use **execute_shell with `run_in_background`** and a command that exits when the condition is true, e.g. `until grep -q \"Ready in\" dev.log; do sleep 0.5; done`. You get a single completion notification when it exits.",
		"**Coverage — silence is not success.**",
		"Every monitor expires after `timeout_ms` (default 5 minutes, at most 30 minutes): it is killed and you get one notice with the event count.",
		"Use process_stop to cancel early.",
		"**sxh extras**",
	} {
		if !strings.Contains(d, want) {
			t.Errorf("description lacks %q", want)
		}
	}
	for _, not := range []string{"Bash", "TaskStop", "via Read", "Monitor({"} {
		if strings.Contains(d, not) {
			t.Errorf("description names Claude Code's %q", not)
		}
	}
}
