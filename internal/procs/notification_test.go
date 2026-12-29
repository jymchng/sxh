package procs

import (
	"strings"
	"testing"
	"time"
)

func intp(v int) *int { return &v }

// BG-29: the exit notice of a background command is Claude Code
// 2.1.336's <task-notification>, field for field.
func TestExitNotificationIsClaudeCodeXML(t *testing.T) {
	for name, tc := range map[string]struct {
		rec   Process
		extra ExitNote
		want  string
	}{
		"model call, completed": {
			Process{ID: "prc_1", CallID: "toolu_1", StartedBy: StartedByAgent, Name: "build it", Command: "make", LogPath: "/d/prc_1.log", ExitCode: intp(0)}, ExitNote{},
			"<task-notification>\n<task-id>prc_1</task-id>\n<tool-use-id>toolu_1</tool-use-id>\n<output-file>/d/prc_1.log</output-file>\n" +
				"<status>completed</status>\n<summary>Background command \"build it\" completed (exit code 0)</summary>\n</task-notification>",
		},
		"bang command: no tool use, the command as description": {
			Process{ID: "prc_2", CallID: "shl_9", StartedBy: StartedByUser, Promoted: true, Name: "sleep 25; echo BGDONE", Command: "sleep 25; echo BGDONE", LogPath: "/d/prc_2.log", ExitCode: intp(0)}, ExitNote{},
			"<task-notification>\n<task-id>prc_2</task-id>\n<output-file>/d/prc_2.log</output-file>\n" +
				"<status>completed</status>\n<summary>Background command \"sleep 25; echo BGDONE\" completed (exit code 0)</summary>\n</task-notification>",
		},
		"failure, escaped": {
			Process{ID: "prc_3", StartedBy: StartedByUser, Command: "a && b > c", LogPath: "/d/prc_3.log", ExitCode: intp(2)}, ExitNote{},
			"<task-notification>\n<task-id>prc_3</task-id>\n<output-file>/d/prc_3.log</output-file>\n" +
				"<status>failed</status>\n<summary>Background command \"a &amp;&amp; b &gt; c\" failed with exit code 2</summary>\n</task-notification>",
		},
		"grep without a match is no failure": {
			Process{ID: "prc_4", StartedBy: StartedByAgent, Command: "cat x | grep foo", LogPath: "/d/prc_4.log", ExitCode: intp(1)}, ExitNote{},
			"<task-notification>\n<task-id>prc_4</task-id>\n<output-file>/d/prc_4.log</output-file>\n" +
				"<status>completed</status>\n<summary>Background command \"cat x | grep foo\" completed (exit code 1: No matches found)</summary>\n</task-notification>",
		},
		"ended by a signal": {
			Process{ID: "prc_5", StartedBy: StartedByAgent, Command: "server", LogPath: "/d/prc_5.log", ExitCode: intp(143), Signal: "SIGTERM"}, ExitNote{},
			"<task-notification>\n<task-id>prc_5</task-id>\n<output-file>/d/prc_5.log</output-file>\n" +
				"<status>failed</status>\n<summary>Background command \"server\" failed with exit code 143</summary>\n</task-notification>",
		},
		"one site blocked": {
			Process{ID: "prc_6", StartedBy: StartedByAgent, Name: "Fetch", Command: "x", LogPath: "/d/prc_6.log", ExitCode: intp(3)}, ExitNote{BlockedSites: 1},
			"<task-notification>\n<task-id>prc_6</task-id>\n<output-file>/d/prc_6.log</output-file>\n" +
				"<status>failed</status>\n<summary>Background command \"Fetch\" failed with exit code 3; the sandbox blocked 1 site</summary>\n</task-notification>",
		},
		"two sites blocked, and a closed path": {
			Process{ID: "prc_7", StartedBy: StartedByAgent, Name: "Fetch", Command: "x", LogPath: "/d/prc_7.log", ExitCode: intp(0)}, ExitNote{BlockedSites: 2, Note: "closed <p>"},
			"<task-notification>\n<task-id>prc_7</task-id>\n<output-file>/d/prc_7.log</output-file>\n" +
				"<status>completed</status>\n<summary>Background command \"Fetch\" completed (exit code 0); the sandbox blocked 2 sites</summary>\n<note>closed &lt;p&gt;</note>\n</task-notification>",
		},
	} {
		if got := exitNotification(tc.rec, tc.extra).XML(); got != tc.want {
			t.Errorf("%s:\n%s\nwant:\n%s", name, got, tc.want)
		}
	}
}

func TestExitSemantics(t *testing.T) {
	for cmd, want := range map[string]string{
		"grep x f": "No matches found", "FOO=1 rg x": "No matches found", "diff a b": "Files differ",
		"git diff --quiet": "Files differ", "git -C d grep x": "No matches found", "test -f x": "Condition is false",
		"find / -name x": "Some directories were inaccessible", "make": "", "grep x f; false": "",
	} {
		note, ok := exitSemantics(cmd, 1)
		if note != want || ok != (want != "") {
			t.Errorf("%q: %q %v, want %q", cmd, note, ok, want)
		}
	}
	if _, ok := exitSemantics("grep x", 2); ok {
		t.Error("exit code 2 of grep is a failure")
	}
	// TOOL-86: the last command is found as Claude Code 2.1.337 finds
	// it (captured for each of these lines): quotes, redirections and
	// comments separate nothing.
	for cmd, want := range map[string]string{
		"grep zzzqqq fa 2>&1":         "No matches found",
		"grep 'x;y' fa":               "No matches found",
		`grep "x|y" fa`:               "No matches found",
		"grep zzzqqq fa &> /dev/null": "No matches found",
		"grep zzzqqq fa # false":      "No matches found",
		"false || grep zzzqqq fa":     "No matches found",
		"echo 'a; false' | grep zzz":  "No matches found",
		"echo a |& grep zzz":          "No matches found",
		"sleep 1 & grep zzz f":        "No matches found",
		"grep x f\n":                  "No matches found",
		`grep "a\"; false" f`:         "No matches found",
		"(grep zzzqqq fa)":            "",
		"grep zzzqqq fa && true":      "",
		"grep x f; echo t; false":     "",
		"grep x f\nfalse":             "",
		"":                            "",
	} {
		if note, ok := ExitSemantics(cmd, 1); note != want || ok != (want != "") {
			t.Errorf("%q: %q %v, want %q", cmd, note, ok, want)
		}
	}
}

// A summary past 1000 characters keeps its first 500 and last 300 around
// Claude Code's marker.
func TestCutSummary(t *testing.T) {
	s := strings.Repeat("a", 600) + strings.Repeat("b", 600)
	got := cutSummary(s)
	want := strings.Repeat("a", 500) + "\n\n... [400 characters truncated] ...\n\n" + strings.Repeat("b", 300)
	if got != want {
		t.Fatalf("cut: %q", got)
	}
	if short := strings.Repeat("x", 1000); cutSummary(short) != short {
		t.Fatal("1000 characters are kept whole")
	}
}

// A monitor's notices as Claude Code 2.1.337 queues them (BG-33): the
// event, the end of its command (Uhn), the expiry (Qci) and the user's
// stop (pno).
func TestMonitorNotificationsAreClaudeCodeXML(t *testing.T) {
	ev := MonitorEventNotification("mon_1", "tick & tock", "a<1>\nb").XML()
	if want := "<task-notification>\n<task-id>mon_1</task-id>\n<summary>Monitor event: \"tick &amp; tock\"</summary>\n<event>a&lt;1&gt;\nb</event>\n</task-notification>"; ev != want {
		t.Fatalf("event:\n%s\nwant:\n%s", ev, want)
	}
	three, zero := 3, 0
	for _, c := range []struct {
		status string
		code   *int
		out    bool
		want   string
	}{
		{TaskFailed, &three, true, `Monitor "w" script failed (exit 3)`},
		{TaskKilled, nil, true, `Monitor "w" stopped`},
		{TaskCompleted, &zero, false, `Monitor "w" ended without producing output (exit 0)`},
		{TaskCompleted, &zero, true, `Monitor "w" stream ended`},
		{TaskCompleted, nil, false, `Monitor "w" stream ended`},
	} {
		if got := monitorSummary("w", c.status, c.code, c.out); got != c.want {
			t.Errorf("monitorSummary(%s) = %q, want %q", c.status, got, c.want)
		}
	}
	for _, c := range []struct {
		events int
		stderr string
		want   string
	}{
		{0, "", "[Monitor expired after 5m with no events delivered. Re-arm it if you still need the watch — and widen the filter if silence was unexpected.]"},
		{0, "/tmp/x.log", "[Monitor expired after 5m with no events delivered. Its command wrote to stderr, which isn't delivered as events and may mean it failed: see `/tmp/x.log`. Re-arm it if you still need the watch — and widen the filter if silence was unexpected.]"},
		{1, "", "[Monitor expired after 5m with 1 event delivered. Re-arm it if you still need the watch.]"},
		{4, "", "[Monitor expired after 5m with 4 events delivered. Re-arm it if you still need the watch.]"},
	} {
		if got := MonitorExpiredText(5*time.Minute, c.events, c.stderr); got != c.want {
			t.Errorf("MonitorExpiredText(%d, %q) =\n%s\nwant\n%s", c.events, c.stderr, got, c.want)
		}
	}
	stop := userStopNotification("prc_1", "call_1", "/tmp/p.log", "make slow").XML()
	if want := "<task-notification>\n<task-id>prc_1</task-id>\n<tool-use-id>call_1</tool-use-id>\n<output-file>/tmp/p.log</output-file>\n<status>killed</status>\n<summary>Task \"make slow\" was stopped by the user</summary>\n</task-notification>"; stop != want {
		t.Fatalf("user stop:\n%s\nwant:\n%s", stop, want)
	}
}

// Claude Code 2.1.358's noOutputExpected (live, parity runs oddbash2
// and oddbg7).
func TestNoOutputExpected(t *testing.T) {
	for _, c := range []string{"mv a b", "cp a b", "mkdir d", "rmdir d", "chmod 644 a", "touch t", "ln -s a l", "cd sub", "export A=1", "unset A", "wait",
		"rm t && touch t", "touch t 2>/dev/null", "touch t > log", "touch t >> log", "rm -f t &", "  touch t  ", "touch t;", "touch t\nrm t",
		"mkdir d && cd .", "touch 'a b.txt'", "touch t # note", "export A=1 &"} {
		if !NoOutputExpected(c) {
			t.Errorf("%q: want true", c)
		}
	}
	for _, c := range []string{"", "true", ":", "sleep 0", "rm t; echo x", "echo x > f", "mkdir -p d || true", "mkdir -p d || echo failed", "touch t | cat",
		"FOO=1 touch t", "umask 022", "cat /dev/null", "/bin/touch t", "git init -q g", "touch t || ls", "ls > /dev/null", "(touch t)", "cd /tmp & ls", "A=1 &"} {
		if NoOutputExpected(c) {
			t.Errorf("%q: want false", c)
		}
	}
}
