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
// manager the shell tool offers run_in_background.
type stubRunner struct{}

func (stubRunner) RunShell(context.Context, ShellRequest) (execution.Result, *BackgroundProcess, error) {
	return execution.Result{}, nil, nil
}

func (stubRunner) StartBackground(context.Context, ShellRequest) (*BackgroundProcess, error) {
	return &BackgroundProcess{ID: "prc_1", LogPath: "/l/prc_1.log"}, nil
}

// TestLongSleepRuns: Claude Code 2.1.349 runs a foreground command with
// a long sleep instead of refusing it (D349-45, W-05: 2.1.351 answers
// `sleep 30 && echo ok` with "ok"); it moves to the background at its
// timeout or when a person writes, as any waiting command.
func TestLongSleepRuns(t *testing.T) {
	sh := &executeShell{cfg: ShellConfig{Runner: stubRunner{}}}
	v, ok := any(sh).(tools.Validator)
	if !ok {
		return
	}
	in := func(v map[string]any) json.RawMessage { b, _ := json.Marshal(v); return b }
	for _, cmd := range []string{"sleep 30", "sleep 30 && echo ok", "sleep 600"} {
		if got := v.Validate(context.Background(), in(map[string]any{"command": cmd})); got != "" {
			t.Fatalf("%q refused: %q", cmd, got)
		}
	}
}

// TestShellDescriptionBackground: the run_in_background bullet is Claude
// Code 2.1.349's (W-04), and nothing in the description suggests polling (BG-34).
func TestShellDescriptionBackground(t *testing.T) {
	def := (&executeShell{cfg: ShellConfig{Runner: stubRunner{}}}).Definition()
	want := "`run_in_background` runs the command detached: it keeps running across turns and re-invokes you when it exits. No `&` needed. You will be notified when it exits — do not poll its output file while waiting. To wait on a condition, use Monitor with an until-loop, not a long foreground `sleep`."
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
	if got := monitorStartedText(mon, false, false); got != want {
		t.Fatalf("got %q", got)
	}
	// S346-04 (Claude Code 2.1.346, live): the monitor of a synchronous
	// subagent ends with that subagent's final response.
	wantSync := "Monitor started (task mon_1, expires in 20s unless the source ends first; you get one notice at expiry — re-arm if you still need the watch). You will be notified on each event only while you are still working: it is stopped when you give your final response, so do not end your turn to wait for it. If you need its result, wait for it first with a foreground Bash command, such as `until <check>; do sleep 2; done`, and then reply."
	if got := monitorStartedText(mon, false, true); got != wantSync {
		t.Fatalf("got %q", got)
	}
	end = at.Add(5 * time.Minute)
	if got := monitorStartedText(mon, false, false); !strings.Contains(got, "expires in 5m unless") {
		t.Fatalf("got %q", got)
	}
	if d := monitorStartedData(mon); d["timeout_ms"] != int64(300000) {
		t.Fatalf("data = %v", d)
	}
	mon.DeadlineAt = nil
	if got := monitorStartedText(mon, false, false); !strings.Contains(got, "(task mon_1, persistent — runs until TaskStop or session end)") {
		t.Fatalf("got %q", got)
	}
	mon.ProcessID, mon.Pattern = "prc_3", "ERR"
	if got := monitorStartedText(mon, true, false); !strings.HasSuffix(got, ` It watches the new output of process prc_3. Only lines matching "ERR" are delivered.`) {
		t.Fatalf("got %q", got)
	}
}

// TestMonitorDescription: Monitor's description is Claude Code
// 2.1.337's (TOOL-61), with the limit of a session that is not a -p
// prompt (2.1.354).
func TestMonitorDescription(t *testing.T) {
	if d := (&monitorTool{}).Definition().Description; d != strings.Replace(ClaudeCodeDescription("Monitor"), "at most 10 minutes", "at most 30 minutes", 1) {
		t.Fatalf("description = %q", d)
	}
}
