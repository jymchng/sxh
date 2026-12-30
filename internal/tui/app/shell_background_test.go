package app

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/sxh-io/sxh/internal/tui/transcript"
)

// "!" commands moved to the background and large outputs, as Claude Code
// 2.1.336 shows them (docs/cc-parity/midturn-queue.md §7).

func bangBgFixture(t *testing.T, features ...string) (*fixture, *scriptLink) {
	t.Helper()
	link := newScriptLink(append([]string{"user_shell", "shell_respond"}, features...)...)
	link.on("session.shell_background", ok(map[string]any{"moved": true}))
	return newFixtureWith(t, fixtureOpts{link: link}), link
}

// COMP-19, BG-06: Ctrl+B while a "!" command runs moves it to the
// background (session.shell_background, by the call's idempotency key);
// the hint shows under the command from 2 s on; the command's rows then
// show the report the model gets, and no answer is waited for.
func TestBangCtrlBMovesToBackground(t *testing.T) {
	f, link := bangBgFixture(t, "shell_background")
	st := feature[shellRuns](f.m, "shell")
	st.runs = append(st.runs, &shellRun{key: "k-bg", command: "sleep 25; echo BGDONE", started: f.m.now.Add(-time.Second)})
	if scr := f.screen(); strings.Contains(scr, "to run in background") || !strings.Contains(scr, "Running"+f.m.g.Ellipsis+" (1s)") {
		t.Fatalf("at 1 s: the hint is early or the timer is missing:\n%s", scr)
	}
	st.runs[0].started = f.m.now.Add(-3 * time.Second)
	if scr := f.screen(); !strings.Contains(scr, "(ctrl+b to run in background)") {
		t.Fatalf("no hint under a command running for 3 s:\n%s", scr)
	}
	f.key("ctrl+b")
	calls := link.callsTo("session.shell_background")
	if len(calls) != 1 || calls[0].params["idempotency_key"] != "k-bg" {
		t.Fatalf("session.shell_background = %+v", calls)
	}
	if n := len(link.callsTo("tool.background")); n != 0 {
		t.Fatalf("tool.background called for a ! command (%d)", n)
	}
	report := "Command was manually backgrounded by user with ID: prc_7. Output is being written to: /d/procs/prc_7.log."
	f.send(shellDoneMsg{key: "k-bg", res: shellResult{ShellID: "sh-bg", ItemID: "it-bg", Stdout: report, Background: "user"}})
	scr := ansi.Strip(f.screen())
	if !strings.Contains(scr, "! sleep 25; echo BGDONE") || !strings.Contains(scr, "Command was manually backgrounded by user with ID: prc_7.") {
		t.Fatalf("rows after Ctrl+B:\n%s", scr)
	}
	if f.m.shellPending() {
		t.Fatal("a command moved to the background holds the queue: no answer follows it")
	}
}

// The hint needs the daemon's shell_background feature; without it
// Ctrl+B says so and nothing is called.
func TestBangCtrlBNeedsFeature(t *testing.T) {
	f, link := bangBgFixture(t)
	st := feature[shellRuns](f.m, "shell")
	st.runs = append(st.runs, &shellRun{key: "k-x", command: "sleep 9", started: f.m.now.Add(-5 * time.Second)})
	if scr := f.screen(); strings.Contains(scr, "to run in background") {
		t.Fatalf("hint without shell_background:\n%s", scr)
	}
	f.key("ctrl+b")
	if n := len(link.callsTo("session.shell_background")); n != 0 {
		t.Fatalf("session.shell_background called without the feature (%d)", n)
	}
	f.has("needs daemon support (shell_background)")
}

// Inside tmux Ctrl+B is the prefix: the hint asks for two presses and
// the first one only arms.
func TestBangCtrlBTwiceInTmux(t *testing.T) {
	f, link := bangBgFixture(t, "shell_background")
	f.m.o.Term.InTmux = true
	st := feature[shellRuns](f.m, "shell")
	st.runs = append(st.runs, &shellRun{key: "k-t", command: "sleep 9", started: f.m.now.Add(-3 * time.Second)})
	f.has("(ctrl+b ctrl+b (twice) to run in background)")
	f.key("ctrl+b")
	if n := len(link.callsTo("session.shell_background")); n != 0 {
		t.Fatal("one ctrl+b in tmux moved the command")
	}
	f.key("ctrl+b")
	if n := len(link.callsTo("session.shell_background")); n != 1 {
		t.Fatalf("second ctrl+b: %d calls", n)
	}
}

// COMP-19: a saved output shows Claude Code's "Output too large" row with
// the path, then the preview and "..."; a running command with output
// shows only "(Ns)" under it.
func TestShellBlockPersistedOutput(t *testing.T) {
	f, _ := bangBgFixture(t)
	c := transcript.RenderCtx{S: f.m.s, W: 200, O: f.m.trOptions()}
	rows := shellBlock(userShell{Command: "seq 1 20000", Stdout: "1\n2\n3", OutputFile: "/x/out/shl_1.txt",
		OutputSize: 108893, PreviewMore: true}, c, false)
	got := trimRows(ansi.Strip(strings.Join(rows, "\n")))
	for _, want := range []string{"  ⎿ \u00a0\n     Output too large (106.3KB). Full output saved to: /x/out/shl_1.txt\n\n     Preview (first 2KB):\n     1\n", "     3\n     ..."} {
		if !strings.Contains(got, want) {
			t.Fatalf("persisted rows lack %q:\n%s", want, got)
		}
	}
	for n, want := range map[int64]string{1023: "1023 bytes", 1024: "1KB", 46893: "45.8KB", 108894: "106.3KB", 1 << 20: "1MB", 1 << 30: "1GB"} {
		if got := formatFileSize(n); got != want {
			t.Errorf("formatFileSize(%d) = %q, want %q", n, got, want)
		}
	}
}

// COMP-19: Claude Code 2.1.336 shows only the latest "!" output whole; an
// older one keeps its first 3 rows of terminal width - 10 cells (a long
// line cut hard) and "… +N lines". Live (120 columns, `! seq 1 20000`
// then `! seq 1 30000`): the older block read
//
//	⎿
//	   Output too large (106.3KB). Full output saved to: /home/ai-slave3/.claude/projects/-tmp-ccl/cdbdda82-b058-4c5a
//	   -a188-5852c0048227/tool-results/br7lvz2g3.txt
//	   … +529 lines
func TestShellBlockCollapsesOlderOutput(t *testing.T) {
	var nums []string
	for i := 1; i <= 527; i++ {
		nums = append(nums, strconv.Itoa(i))
	}
	u := userShell{Command: "seq 1 20000", Stdout: strings.Join(nums, "\n"), PreviewMore: true, OutputSize: 108894,
		OutputFile: "/home/ai-slave3/.claude/projects/-tmp-ccl/cdbdda82-b058-4c5a-a188-5852c0048227/tool-results/br7lvz2g3.txt"}
	f, _ := bangBgFixture(t)
	c := transcript.RenderCtx{S: f.m.s, W: 120, O: f.m.trOptions()}
	got := trimRows(ansi.Strip(strings.Join(shellBlock(u, c, true), "\n")))
	want := "  ⎿ \u00a0\n" +
		"     Output too large (106.3KB). Full output saved to: /home/ai-slave3/.claude/projects/-tmp-ccl/cdbdda82-b058-4c5a\n" +
		"     -a188-5852c0048227/tool-results/br7lvz2g3.txt\n" +
		"     … +529 lines"
	if !strings.HasSuffix(got, want) {
		t.Fatalf("collapsed:\n%s\nwant suffix:\n%s", got, want)
	}
	// Short outputs: 4 rows stay whole, 5 collapse to 3 and "… +2 lines".
	if above, more := collapseOutput("a\nb\nc\nd", 80); len(above) != 4 || more != 0 {
		t.Fatalf("4 rows: %q %d", above, more)
	}
	if above, more := collapseOutput("a\nb\nc\nd\ne\n", 80); strings.Join(above, ",") != "a,b,c" || more != 2 {
		t.Fatalf("5 rows: %q %d", above, more)
	}
	// ctrl+o (Detailed) shows every output whole.
	c.O.Detailed = true
	if rows := shellBlock(u, c, false); len(rows) < 500 {
		t.Fatalf("expanded: %d rows", len(rows))
	}
}

// trimRows drops the trailing spaces of each row.
func trimRows(s string) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight(l, " ")
	}
	return strings.Join(lines, "\n")
}

// Claude Code 2.1.358 (live, probe bg-off of 2026-12-30): no hint, under
// a "!" command or a tool's, with background tasks off.
func TestNoBackgroundHintWithBackgroundTasksOff(t *testing.T) {
	f, _ := bangBgFixture(t, "shell_background", "background_tools")
	env := map[string]string{}
	f.m.o.Term.Env = func(k string) (string, bool) { v, ok := env[k]; return v, ok }
	st := feature[shellRuns](f.m, "shell")
	st.runs = append(st.runs, &shellRun{key: "k-off", command: "sleep 9", started: f.m.now.Add(-5 * time.Second)})
	f.has("(ctrl+b to run in background)")
	if f.m.backgroundHint() == "" {
		t.Fatal("no hint for a tool's command")
	}
	env["CLAUDE_CODE_DISABLE_BACKGROUND_TASKS"] = "1"
	if scr := f.screen(); strings.Contains(scr, "to run in background") || f.m.backgroundHint() != "" {
		t.Fatalf("a hint with background tasks off:\n%s", scr)
	}
}
