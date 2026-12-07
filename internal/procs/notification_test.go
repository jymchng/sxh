package procs

import (
	"strings"
	"testing"
)

func intp(v int) *int { return &v }

// BG-29: the exit notice of a background command is Claude Code
// 2.1.336's <task-notification>, field for field.
func TestExitNotificationIsClaudeCodeXML(t *testing.T) {
	for name, tc := range map[string]struct {
		rec  Process
		want string
	}{
		"model call, completed": {
			Process{ID: "prc_1", CallID: "toolu_1", StartedBy: StartedByAgent, Name: "build it", Command: "make", LogPath: "/d/prc_1.log", ExitCode: intp(0)},
			"<task-notification>\n<task-id>prc_1</task-id>\n<tool-use-id>toolu_1</tool-use-id>\n<output-file>/d/prc_1.log</output-file>\n" +
				"<status>completed</status>\n<summary>Background command \"build it\" completed (exit code 0)</summary>\n</task-notification>",
		},
		"bang command: no tool use, the command as description": {
			Process{ID: "prc_2", CallID: "shl_9", StartedBy: StartedByUser, Promoted: true, Name: "sleep 25; echo BGDONE", Command: "sleep 25; echo BGDONE", LogPath: "/d/prc_2.log", ExitCode: intp(0)},
			"<task-notification>\n<task-id>prc_2</task-id>\n<output-file>/d/prc_2.log</output-file>\n" +
				"<status>completed</status>\n<summary>Background command \"sleep 25; echo BGDONE\" completed (exit code 0)</summary>\n</task-notification>",
		},
		"failure, escaped": {
			Process{ID: "prc_3", StartedBy: StartedByUser, Command: "a && b > c", LogPath: "/d/prc_3.log", ExitCode: intp(2)},
			"<task-notification>\n<task-id>prc_3</task-id>\n<output-file>/d/prc_3.log</output-file>\n" +
				"<status>failed</status>\n<summary>Background command \"a &amp;&amp; b &gt; c\" failed with exit code 2</summary>\n</task-notification>",
		},
		"grep without a match is no failure": {
			Process{ID: "prc_4", StartedBy: StartedByAgent, Command: "cat x | grep foo", LogPath: "/d/prc_4.log", ExitCode: intp(1)},
			"<task-notification>\n<task-id>prc_4</task-id>\n<output-file>/d/prc_4.log</output-file>\n" +
				"<status>completed</status>\n<summary>Background command \"cat x | grep foo\" completed (exit code 1: No matches found)</summary>\n</task-notification>",
		},
		"ended by a signal": {
			Process{ID: "prc_5", StartedBy: StartedByAgent, Command: "server", LogPath: "/d/prc_5.log", ExitCode: intp(143), Signal: "SIGTERM"},
			"<task-notification>\n<task-id>prc_5</task-id>\n<output-file>/d/prc_5.log</output-file>\n" +
				"<status>failed</status>\n<summary>Background command \"server\" failed with exit code 143</summary>\n</task-notification>",
		},
	} {
		if got := exitNotification(tc.rec).XML(); got != tc.want {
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
