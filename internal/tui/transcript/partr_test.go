package transcript

import (
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/state"
)

func finishedTurn(t *testing.T) (*Model, *fx) {
	t.Helper()
	m := New()
	f := newFx(t).withModel(m)
	f.at = t0.Add(-time.Minute)
	f.startTurn("T1", "start the dev server")
	f.assistant("T1", "Started.")
	return m, f
}

// REND-13 (side-by-side 10.1): the summary row itself names the
// background work still running, on one line, and a row that only repeats
// it (a summary extra written before) is dropped.
func TestSummaryStillRunningOnTheSummaryRow(t *testing.T) {
	m, f := finishedTurn(t)
	f.durable("process.started", map[string]any{"process_id": "p1", "command": "npm run dev"})
	f.tick(10 * time.Second)
	f.finish("T1", state.TurnCompleted, "")
	scr := screenText(m, f.s, 100, 14, opts())
	var row string
	for _, l := range strings.Split(scr, "\n") {
		if strings.Contains(l, "still running") {
			if row != "" {
				t.Fatalf("still running shown twice:\n%s", scr)
			}
			row = l
		}
	}
	if !strings.HasPrefix(row, "✻ ") || !strings.Contains(row, " · done ") || !strings.HasSuffix(row, " · 1 shell still running") {
		t.Fatalf("summary row = %q:\n%s", row, scr)
	}
	// A second shell and a monitor, started later.
	f.tick(time.Second)
	f.durable("process.started", map[string]any{"process_id": "p2", "command": "gh run watch"})
	f.durable("process.started", map[string]any{"process_id": "p3", "command": "tail -f log"})
	f.durable("monitor.started", map[string]any{"monitor_id": "m1", "process_id": "p3", "description": "log"})
	if got := stillRunning(f.s, f.s.Turn("T1")); got != "1 shell still running" {
		// Work started after the turn ended is not the turn's.
		t.Fatalf("after the turn: %q", got)
	}
	// When the shell exits the suffix goes.
	f.sync(f.durable("process.exited", map[string]any{"process_id": "p1", "exit_code": 0}))
	if scr := screenText(m, f.s, 100, 14, opts()); strings.Contains(scr, "still running") || !strings.Contains(scr, " · done ") {
		t.Fatalf("after the shell exited:\n%s", scr)
	}
}

func TestSummaryStillRunningPlural(t *testing.T) {
	m, f := finishedTurn(t)
	f.durable("process.started", map[string]any{"process_id": "p1", "command": "a"})
	f.durable("process.started", map[string]any{"process_id": "p2", "command": "b"})
	f.durable("process.started", map[string]any{"process_id": "p3", "command": "c"})
	f.durable("monitor.started", map[string]any{"monitor_id": "m1", "process_id": "p3", "description": "CI"})
	f.tick(time.Second)
	f.finish("T1", state.TurnCompleted, "")
	if scr := screenText(m, f.s, 100, 14, opts()); !strings.Contains(scr, " · 2 shells, 1 monitor still running") {
		t.Fatalf("plural suffix:\n%s", scr)
	}
}

// REND-13: while background agents the session started still run, the
// summary row gives way to the app's "Waiting for N background agents to
// finish"; it returns when they finish.
func TestSummaryYieldsToWaitingForAgents(t *testing.T) {
	m, f := finishedTurn(t)
	f.call("T1", "k1", "Agent", map[string]any{"description": "Count lines", "run_in_background": true})
	f.durable("subagent.started", map[string]any{"child_session_id": "ch", "call_id": "k1", "turn_id": "T1", "description": "Count lines", "background": true})
	f.tick(5 * time.Second)
	f.finish("T1", state.TurnCompleted, "")
	if f.s.Agents().RunningBackground() != 1 {
		t.Fatalf("fixture: %d background agents", f.s.Agents().RunningBackground())
	}
	if scr := screenText(m, f.s, 100, 14, opts()); strings.Contains(scr, " · done ") {
		t.Fatalf("summary shown while a background agent runs:\n%s", scr)
	}
	f.sync(f.durable("subagent.completed", map[string]any{"child_session_id": "ch", "status": "completed"}))
	if f.s.Agents().RunningBackground() != 0 {
		t.Fatal("the child did not finish")
	}
	if scr := screenText(m, f.s, 100, 14, opts()); !strings.Contains(scr, " · done ") {
		t.Fatalf("summary missing after the agent finished:\n%s", scr)
	}
}

// REND-19: showTurnDuration off hides the duration row; failures,
// interruptions and still-running work still show.
func TestHideTurnDuration(t *testing.T) {
	o := opts()
	o.HideTurnDuration = true
	m, f := finishedTurn(t)
	f.tick(3 * time.Second)
	f.finish("T1", state.TurnCompleted, "")
	if scr := screenText(m, f.s, 100, 14, opts()); !strings.Contains(scr, " · done ") {
		t.Fatalf("shown by default:\n%s", scr)
	}
	if scr := screenText(m, f.s, 100, 14, o); strings.Contains(scr, "✻") || strings.Contains(scr, "done") {
		t.Fatalf("hidden when off:\n%s", scr)
	}

	m, f = finishedTurn(t)
	f.durable("process.started", map[string]any{"process_id": "p1", "command": "a"})
	f.tick(time.Second)
	f.finish("T1", state.TurnCompleted, "")
	scr := screenText(m, f.s, 100, 14, o)
	if !strings.Contains(scr, "✻ · 1 shell still running") || strings.Contains(scr, "done") {
		t.Fatalf("still-running work without the duration:\n%s", scr)
	}

	m, f = finishedTurn(t)
	f.finish("T1", state.TurnFailed, "boom")
	if scr := screenText(m, f.s, 100, 14, o); !strings.Contains(scr, "Error: boom") || !strings.Contains(scr, "✻ Failed") {
		t.Fatalf("a failure always shows:\n%s", scr)
	}
}

// REND-17: provider failures, context overflow and other errors are
// distinct notices; a failure never reads as success.
func TestFailureNotices(t *testing.T) {
	cases := []struct {
		name, err string
		want      []string
		not       []string
	}{
		{"rate limit after retries",
			"agent: provider openai exhausted retries: provider openai: rate_limit: 429 Too Many Requests",
			[]string{"⎿ \u00a0Rate limited by provider openai: 429 Too Many Requests", "Retries ran out · press up then enter to send the prompt again", "✻ Failed"},
			[]string{"Error:", "agent:", "done"}},
		{"overloaded",
			"agent: stream: provider anthropic: overloaded: Overloaded",
			[]string{"⎿ \u00a0Provider anthropic is overloaded: Overloaded", "Press up then enter to send the prompt again"},
			[]string{"Retries ran out"}},
		{"network",
			"agent: provider local exhausted retries: provider local: network: dial tcp 127.0.0.1:4000: connect: connection refused",
			[]string{"⎿ \u00a0Could not reach provider local: dial tcp 127.0.0.1:4000: connect: connection refused", "Retries ran out"}, nil},
		{"timeout", "agent: provider p: provider p: timeout: request timed out",
			[]string{"⎿ \u00a0Provider p timed out: request timed out", "Press up then enter"}, nil},
		{"server", "agent: provider p: provider p: server: 500 internal",
			[]string{"⎿ \u00a0Provider p failed: 500 internal"}, nil},
		{"auth",
			"agent: provider openai: provider openai: auth: 401 invalid api key",
			[]string{"⎿ \u00a0Authentication failed for provider openai: 401 invalid api key", "Check the provider's API key (/doctor), then send the prompt again"},
			[]string{"press up"}},
		{"bad request",
			"agent: provider openai: provider openai: bad_request: 400 unknown parameter",
			[]string{"⎿ \u00a0Provider openai rejected the request: 400 unknown parameter"},
			[]string{"send the prompt again"}},
		{"context limit",
			"agent: provider openai: provider openai: bad_request: 400 This model's maximum context length is 128000 tokens",
			[]string{"⎿ \u00a0Context limit reached · /compact or /clear to continue"},
			[]string{"rejected the request", "maximum context length"}},
		{"context limit, anthropic wording",
			"agent: provider anthropic: provider anthropic: bad_request: prompt is too long: 210000 tokens > 200000 maximum",
			[]string{"⎿ \u00a0Context limit reached · /compact or /clear to continue"}, nil},
		{"other", "agent: max iterations (25) reached",
			[]string{"⎿ \u00a0Error: agent: max iterations (25) reached", "✻ Failed"}, []string{"provider"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m, f := finishedTurn(t)
			f.tick(4 * time.Second)
			f.finish("T1", state.TurnFailed, tc.err)
			scr := screenText(m, f.s, 110, 16, opts())
			for _, w := range tc.want {
				if !strings.Contains(scr, w) {
					t.Errorf("missing %q:\n%s", w, scr)
				}
			}
			for _, n := range append(tc.not, "Worked for") {
				if strings.Contains(scr, n) {
					t.Errorf("unexpected %q:\n%s", n, scr)
				}
			}
		})
	}
	// The detailed view keeps the provider's own words under a context
	// limit notice.
	m, f := finishedTurn(t)
	f.finish("T1", state.TurnFailed, "agent: provider openai: provider openai: bad_request: 400 maximum context length is 128000 tokens")
	o := opts()
	o.Detailed = true
	if scr := screenText(m, f.s, 110, 20, o); !strings.Contains(scr, "Context limit reached") || !strings.Contains(scr, "maximum context length is 128000 tokens") {
		t.Errorf("detailed context limit:\n%s", scr)
	}
	if f := ClassifyFailure("agent: provider x exhausted retries: provider x: rate_limit: slow"); f.Kind != FailureRateLimit || !f.Retryable() || !f.Retries || f.Provider != "x" || f.Message != "slow" {
		t.Errorf("classified = %+v", f)
	}
}

// REND-10 (tui/21): after about 3 s (Claude Code 2.1.339, research
// working-line.md) a running command shows the hint to
// move it to the background on its own row; the text is the caller's (the
// key comes from the keymap). Claude Code draws the hint outside the tool
// row, so a command folded into a group (REND-24) shows it under the
// group's hint line; the call's own row (detailed view, expanded group)
// shows it under "Running…".
func TestBackgroundHintAfterThreeSeconds(t *testing.T) {
	m := New()
	f := newFx(t).withModel(m)
	f.at = t0.Add(-2 * time.Second)
	f.startTurn("T1", "wait")
	f.call("T1", "c1", "Bash", map[string]any{"command": "sleep 20 && echo finished", "timeout": 30})
	f.toolStarted("T1", "c1", "Bash")
	collapsed := opts()
	collapsed.BackgroundHint = "ctrl+b ctrl+b (twice) to run in background"
	// Claude Code 2.1.358 (live, OWN-122): at two seconds the group reads
	// "· 2s" and the command's row has no "(2s)"; "(3s)" comes with the
	// hint.
	if scr := screenText(m, f.s, 80, 10, collapsed); strings.Contains(scr, "run in background") || !strings.Contains(scr, "Running sleep 20 && echo finished · 2s\n  ⎿  $ sleep 20 && echo finished\n") {
		t.Fatalf("collapsed, no hint before 3 s:\n%s", scr)
	}
	collapsed.Now = t0.Add(time.Second)
	if scr := screenText(m, f.s, 80, 10, collapsed); !strings.Contains(scr, "Running sleep 20 && echo finished · 3s\n  ⎿  $ sleep 20 && echo finished (3s)\n     (ctrl+b ctrl+b (twice) to run in background)") {
		t.Fatalf("collapsed tui/21 hint rows:\n%s", scr)
	}
	o := opts()
	o.Detailed = true
	o.BackgroundHint = "ctrl+b ctrl+b (twice) to run in background"
	if scr := screenText(m, f.s, 80, 10, o); strings.Contains(scr, "run in background") || !strings.Contains(scr, "Running… (2s · timeout 30s)") {
		t.Fatalf("no hint before 3 s:\n%s", scr)
	}
	o.Now = t0.Add(time.Second) // 3 s after the start
	scr := screenText(m, f.s, 80, 10, o)
	if !strings.Contains(scr, "  ⎿ \u00a0Running… (3s · timeout 30s)\n     (ctrl+b ctrl+b (twice) to run in background)") {
		t.Fatalf("tui/21 hint rows:\n%s", scr)
	}
	// Another key, outside tmux.
	o.BackgroundHint = "ctrl+b to run in background"
	if scr := screenText(m, f.s, 80, 10, o); !strings.Contains(scr, "     (ctrl+b to run in background)") || strings.Contains(scr, "twice") {
		t.Fatalf("single-key hint:\n%s", scr)
	}
	// No hint without one (action unbound, daemon cannot background).
	o.BackgroundHint = ""
	if scr := screenText(m, f.s, 80, 10, o); strings.Contains(scr, "run in background") {
		t.Fatalf("hint without a key:\n%s", scr)
	}
	// The hint keeps its place above the live tail and goes when the
	// command ends.
	o.BackgroundHint = "ctrl+b to run in background"
	f.toolOutput("c1", "tick 1\n")
	if scr := screenText(m, f.s, 80, 10, o); !strings.Contains(scr, "(ctrl+b to run in background)\n     tick 1") {
		t.Fatalf("hint above the tail:\n%s", scr)
	}
	collapsed.BackgroundHint = o.BackgroundHint
	if scr := screenText(m, f.s, 80, 10, collapsed); !strings.Contains(scr, "  ⎿  $ sleep 20 && echo finished (3s · 1 line)\n     (ctrl+b to run in background)") || strings.Contains(scr, "tick 1") {
		t.Fatalf("collapsed hint with output (the tail shows expanded):\n%s", scr)
	}
	f.result("T1", "c1", "finished", false)
	f.toolEnded("T1", "c1", "Bash", false)
	if scr := screenText(m, f.s, 80, 10, o); strings.Contains(scr, "run in background") {
		t.Fatalf("hint after the command ended:\n%s", scr)
	}
	if scr := screenText(m, f.s, 80, 10, collapsed); strings.Contains(scr, "run in background") {
		t.Fatalf("collapsed hint after the command ended:\n%s", scr)
	}
	// Only shell commands can move to the background.
	f.call("T1", "c2", "Read", map[string]any{"path": "a"})
	f.toolStarted("T1", "c2", "Read")
	o.Now = o.Now.Add(time.Minute)
	if scr := screenText(m, f.s, 80, 14, o); strings.Contains(scr, "run in background") {
		t.Fatalf("hint under a tool that is not a shell command:\n%s", scr)
	}
	collapsed.Now = o.Now
	if scr := screenText(m, f.s, 80, 14, collapsed); strings.Contains(scr, "run in background") {
		t.Fatalf("collapsed hint under a tool that is not a shell command:\n%s", scr)
	}
}

// REND-10: the detailed view names what a running command is for and
// where it runs (description and cwd of the call's tool.output events).
func TestRunningCommandDescriptionAndCwd(t *testing.T) {
	m := New()
	f := newFx(t).withModel(m)
	f.at = t0.Add(-3 * time.Second)
	f.startTurn("T1", "wait")
	f.call("T1", "c1", "Bash", map[string]any{"command": "make test", "description": "Run the tests"})
	f.toolStarted("T1", "c1", "Bash")
	f.sync(f.live("tool.output", map[string]any{"call_id": "c1", "stream": "stdout", "chunk": "", "started": true,
		"timeout_ms": 120000, "cwd": "/home/dev/src/calc", "description": "Run the tests"}))
	o := opts()
	if scr := screenText(m, f.s, 80, 10, o); strings.Contains(scr, "Run the tests") {
		t.Fatalf("collapsed view stays as Claude Code's:\n%s", scr)
	}
	o.Detailed = true
	if scr := screenText(m, f.s, 80, 10, o); !strings.Contains(scr, "  ⎿ \u00a0Running… (3s)\n     Run the tests · in /home/dev/src/calc") {
		t.Fatalf("detailed running row:\n%s", scr)
	}
}

// shell.md "Client rendering of shell calls": a running command outside
// the primary root says where it runs in every view, and the timeout is
// the one that applies. Collapsed, the command is a group (REND-24): its
// hint line carries Claude Code's "(<elapsed>)" and the directory follows
// it; the timeout shows on the call's own row (detailed view, expanded
// group), as in Claude Code.
func TestRunningCommandOutsideRootAndAppliedTimeout(t *testing.T) {
	m := New()
	f := newFx(t).withModel(m)
	f.at = t0.Add(-3 * time.Second)
	f.startTurn("T1", "wait")
	f.call("T1", "c1", "Bash", map[string]any{"command": "make", "timeout": 3600000})
	f.toolStarted("T1", "c1", "Bash")
	f.sync(f.live("tool.output", map[string]any{"call_id": "c1", "stream": "stdout", "chunk": "", "started": true,
		"timeout_ms": 600000, "cwd": "/home/dev/src/calc/sub"}))
	if scr := screenText(m, f.s, 80, 10, opts()); !strings.Contains(scr, "  ⎿  $ make (3s)\n     in /home/dev/src/calc/sub") {
		t.Fatalf("collapsed, running outside the root:\n%s", scr)
	}
	o := opts()
	o.Detailed = true
	if scr := screenText(m, f.s, 80, 10, o); !strings.Contains(scr, "  ⎿ \u00a0Running… (3s · timeout 10m)\n     in /home/dev/src/calc/sub") {
		t.Fatalf("running outside the root:\n%s", scr)
	}
	// Inside the root, collapsed: no directory row.
	f.sync(f.live("tool.output", map[string]any{"call_id": "c1", "stream": "stdout", "chunk": "", "cwd": f.s.Info().WorkspacePath}))
	if scr := screenText(m, f.s, 80, 10, opts()); strings.Contains(scr, "     in ") {
		t.Fatalf("collapsed, running in the root:\n%s", scr)
	}
}

// A finished command's shell data render as rows under the result, in
// place of the bracketed notes of the model-visible output. They belong
// to the call's own row (detailed view, expanded group); collapsed, the
// failed command counts in its group's "· 1 failed" (REND-24).
func TestShellResultNotes(t *testing.T) {
	m := New()
	f := newFx(t).withModel(m)
	f.at = t0.Add(-time.Minute)
	f.startTurn("T1", "x")
	f.call("T1", "c1", "Bash", map[string]any{"command": "cd / && sleep 99", "timeout": 3600000})
	f.toolStarted("T1", "c1", "Bash")
	out := "hi\n[command timed out]\n[the requested timeout was reduced to the maximum of 10m0s]\n[cwd reset to /home/dev/src/calc: the command ended outside the session's workspace roots]"
	f.resultWith("T1", "c1", out, true, map[string]any{"exit_code": 124, "cwd": "/home/dev/src/calc", "cwd_reset": true,
		"timed_out": true, "timeout_ms": 600000, "timeout_clamped": true, "sandbox_note": "bubblewrap is not installed",
		"sandbox_blocked_hosts": []string{"example.com"}, "output_bytes": 2 << 20, "output_file": "/tmp/out.txt"})
	f.toolEnded("T1", "c1", "Bash", true)
	if scr := screenText(m, f.s, 100, 30, opts()); !strings.Contains(scr, "  Ran 1 shell command · 1 failed") || strings.Contains(scr, "[") {
		t.Fatalf("collapsed:\n%s", scr)
	}
	o := opts()
	o.Detailed = true
	scr := screenText(m, f.s, 100, 30, o)
	for _, want := range []string{
		"  ⎿ \u00a0Error: Exit code 124\n     hi\n",
		"  ⎿ \u00a0(timeout 10m)\n",
		"  ⎿ \u00a0Timed out after 10m\n",
		"  ⎿ \u00a0Timeout reduced to the maximum of 10m\n",
		"  ⎿ \u00a0… 2 MiB, full output in /tmp/out.txt\n",
		"  ⎿ \u00a0Not sandboxed: bubblewrap is not installed\n",
		"  ⎿ \u00a0Shell cwd was reset to /home/dev/src/calc\n",
		"  ⎿ \u00a0Blocked example.com",
	} {
		if !strings.Contains(scr, want) {
			t.Fatalf("missing %q:\n%s", want, scr)
		}
	}
	if strings.Contains(scr, "[cwd reset") || strings.Contains(scr, "[command timed out]") {
		t.Fatalf("bracketed notes kept:\n%s", scr)
	}
}

// TOOL-87: Claude Code's notes at the end of a command's text ("Shell
// cwd was reset to …", the <sandbox_violations> block) render as the
// rows of the result data, once.
func TestShellResultClaudeCodeNotes(t *testing.T) {
	m := New()
	f := newFx(t).withModel(m)
	f.at = t0.Add(-time.Minute)
	f.startTurn("T1", "x")
	f.call("T1", "c1", "Bash", map[string]any{"command": "cd / && curl -s example.com"})
	f.toolStarted("T1", "c1", "Bash")
	out := "hi\nShell cwd was reset to /home/dev/src/calc\n<sandbox_violations>\ndeny network-outbound example.com:80 (host is not on the allow list)\n</sandbox_violations>"
	f.resultWith("T1", "c1", out, false, map[string]any{"exit_code": 0, "cwd": "/home/dev/src/calc", "cwd_reset": true,
		"sandboxed": true, "sandbox_blocked_hosts": []string{"example.com:80"}})
	f.toolEnded("T1", "c1", "Bash", false)
	o := opts()
	o.Detailed = true
	scr := screenText(m, f.s, 100, 30, o)
	for _, want := range []string{
		"  ⎿ \u00a0hi\n",
		"  ⎿ \u00a0Shell cwd was reset to /home/dev/src/calc\n",
		"  ⎿ \u00a0Blocked example.com",
	} {
		if !strings.Contains(scr, want) {
			t.Fatalf("missing %q:\n%s", want, scr)
		}
	}
	if strings.Count(scr, "Shell cwd was reset") != 1 || strings.Contains(scr, "sandbox_violations") || strings.Contains(scr, "deny network-outbound") {
		t.Fatalf("notes shown twice:\n%s", scr)
	}
}

// Without the shell data (an older daemon) the output is shown as is.
func TestShellNotesNeedData(t *testing.T) {
	m := New()
	f := newFx(t).withModel(m)
	f.at = t0.Add(-time.Minute)
	f.startTurn("T1", "x")
	f.call("T1", "c1", "Bash", map[string]any{"command": "cd /"})
	f.toolStarted("T1", "c1", "Bash")
	f.resultWith("T1", "c1", "[cwd reset to /x: gone]", false, nil)
	f.toolEnded("T1", "c1", "Bash", false)
	o := opts()
	o.Detailed = true
	if scr := screenText(m, f.s, 100, 20, o); !strings.Contains(scr, "[cwd reset to /x: gone]") || strings.Contains(scr, "Shell cwd") {
		t.Fatalf("no data:\n%s", scr)
	}
}

// TOOL-86: a failed command's result carries Claude Code's lines itself
// ("Exit code N", "Command timed out after …"), so the rows repeat
// neither; exit code 1 of grep is no failure and a quiet one reads `No
// matches found` in place of `(No output)`.
func TestShellResultExitCodeLines(t *testing.T) {
	m := New()
	f := newFx(t).withModel(m)
	f.at = t0.Add(-time.Minute)
	f.startTurn("T1", "x")
	f.call("T1", "c1", "Bash", map[string]any{"command": "sleep 99", "timeout": 90000})
	f.resultWith("T1", "c1", "Exit code 137\nCommand timed out after 1m 30s\nbegun", true, map[string]any{
		"exit_code": 137, "cwd": "/w", "timed_out": true, "timeout_ms": 90000})
	f.call("T1", "c2", "Bash", map[string]any{"command": "pkill -f daemon"})
	f.resultWith("T1", "c2", "Exit code 143", true, map[string]any{"exit_code": 143, "cwd": "/w", "timed_out": false, "timeout_ms": 120000})
	f.call("T1", "c3", "Bash", map[string]any{"command": "grep nothing f"})
	f.resultWith("T1", "c3", "", false, map[string]any{"exit_code": 1, "cwd": "/w", "timeout_ms": 120000, "return_code_interpretation": "No matches found"})
	f.call("T1", "c4", "Bash", map[string]any{"command": "diff a b"})
	f.resultWith("T1", "c4", "1c1\n< a", false, map[string]any{"exit_code": 1, "cwd": "/w", "timeout_ms": 120000, "return_code_interpretation": "Files differ"})
	o := opts()
	o.Detailed = true
	scr := screenText(m, f.s, 100, 40, o)
	for _, want := range []string{
		"  ⎿ \u00a0Error: Exit code 137\n     Command timed out after 1m 30s\n     begun\n  ⎿ \u00a0(timeout 1m 30s)\n",
		"  ⎿ \u00a0Error: Exit code 143\n",
		"  ⎿ \u00a0No matches found\n",
		"  ⎿ \u00a01c1\n     < a\n",
	} {
		if !strings.Contains(scr, want) {
			t.Fatalf("missing %q:\n%s", want, scr)
		}
	}
	for _, not := range []string{"Timed out after", "(No output)", "Files differ", "Error: Exit code 1\n"} {
		if strings.Contains(scr, not) {
			t.Fatalf("unexpected %q:\n%s", not, scr)
		}
	}
}

// With motion off nothing ticks a running group, but its background hint
// still shows at 3 s: HintDeadline asks the app for that one frame and
// the cached group is drawn again then.
func TestBackgroundHintWithMotionOff(t *testing.T) {
	m := New()
	f := newFx(t).withModel(m)
	f.at = t0.Add(-2 * time.Second)
	f.startTurn("T1", "wait")
	f.call("T1", "c1", "Bash", map[string]any{"command": "sleep 20", "description": "Wait a while"})
	f.toolStarted("T1", "c1", "Bash")
	o := opts()
	o.Motion = anim.MotionOff
	o.BackgroundHint = "ctrl+b to run in background"
	if scr := screenText(m, f.s, 80, 10, o); strings.Contains(scr, "run in background") {
		t.Fatalf("hint before 3 s:\n%s", scr)
	}
	if m.Animating(f.s, o) {
		t.Fatal("a group animates with motion off")
	}
	if got, want := m.HintDeadline(f.s, o), t0.Add(time.Second); !got.Equal(want) {
		t.Fatalf("HintDeadline = %v, want %v", got, want)
	}
	o.Now = t0.Add(time.Second)
	if scr := screenText(m, f.s, 80, 10, o); !strings.Contains(scr, "(ctrl+b to run in background)") {
		t.Fatalf("no hint at 3 s with motion off:\n%s", scr)
	}
	if got := m.HintDeadline(f.s, o); !got.IsZero() {
		t.Fatalf("HintDeadline after the hint = %v", got)
	}
}

// The app arms its frames in Update, before the View that follows: a
// command that starts in the last batch before a quiet wait (`sleep 6`,
// with motion off) is not on the last drawn screen yet. HintDeadline must
// still see it, or no frame is ever asked for and the hint never shows
// (the intermittent TestWorkingLineHintWithMotionOff).
func TestBackgroundHintDeadlineBeforeTheNextView(t *testing.T) {
	m := New()
	f := newFx(t).withModel(m)
	f.at = t0.Add(-2 * time.Second)
	f.startTurn("T1", "wait")
	o := opts()
	o.Motion = anim.MotionOff
	o.BackgroundHint = "ctrl+b to run in background"
	o.Now = f.at
	_ = screenText(m, f.s, 80, 10, o) // the screen before the call
	f.call("T1", "c1", "Bash", map[string]any{"command": "sleep 20", "description": "Wait a while"})
	f.toolStarted("T1", "c1", "Bash")
	if got, want := m.HintDeadline(f.s, o), t0.Add(time.Second); !got.Equal(want) {
		t.Fatalf("HintDeadline before the next View = %v, want %v", got, want)
	}
}
