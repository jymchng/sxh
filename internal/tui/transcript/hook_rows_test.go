package transcript

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// TestHookRows (EXT-01): the hook rows read as Claude Code 2.1.337's.
func TestHookRows(t *testing.T) {
	render := func(detailed bool, content map[string]any) string {
		raw, _ := json.Marshal(content)
		c := RenderCtx{W: 100, O: Options{Theme: theme.Default(), Glyphs: term.Unicode, Detailed: detailed}}
		return plainView(renderItem(&state.Item{ID: "it", Type: state.ItemSystem, Content: raw}, c))
	}
	for _, tc := range []struct {
		name     string
		detailed bool
		content  map[string]any
		want     string
	}{
		{"error", false, map[string]any{"subtype": "hook_non_blocking_error", "hook_name": "PostToolUse:Bash", "hook_event": "PostToolUse",
			"stderr": "Failed with non-blocking status code: boom", "exit_code": 1},
			"∷ PostToolUse:Bash hook error\n  Failed with non-blocking status code: boom"},
		{"error, detailed", true, map[string]any{"subtype": "hook_non_blocking_error", "hook_name": "PostToolUse:Bash", "hook_event": "PostToolUse",
			"stderr": "Failed with non-blocking status code: boom", "exit_code": 1},
			"∷ PostToolUse:Bash hook failed\n  boom"},
		{"missing program", false, map[string]any{"subtype": "hook_non_blocking_error", "hook_name": "PreToolUse:Bash", "hook_event": "PreToolUse",
			"stderr": "Failed with non-blocking status code: sh: 1: nope: not found", "exit_code": 127},
			"∷ PreToolUse:Bash hook error\n  Failed with non-blocking status code: sh: 1: nope: not found\n  Exit 127, likely a missing program: The check may not have run. See /hooks."},
		{"blocking", false, map[string]any{"subtype": "hook_blocking_error", "hook_name": "PostToolUse:Edit", "blocking_error": "[fmt.sh]: not formatted"},
			"∷ PostToolUse:Edit hook returned blocking error\n  [fmt.sh]: not formatted"},
		{"blocking, detailed", true, map[string]any{"subtype": "hook_blocking_error", "hook_name": "PostToolUse:Edit", "blocking_error": "[fmt.sh]: not formatted"},
			"∷ PostToolUse:Edit hook reported a problem\n  [fmt.sh]: not formatted"},
		{"stopped", false, map[string]any{"subtype": "hook_stopped_continuation", "hook_name": "PostToolUse:Bash", "message": "Execution stopped by PostToolUse hook"},
			"∷ PostToolUse:Bash hook stopped Claude\n  Execution stopped by PostToolUse hook"},
		{"timed out", false, map[string]any{"subtype": "hook_cancelled", "hook_name": "UserPromptSubmit", "command": "slow.sh", "timeout_ms": 5000},
			"∷ UserPromptSubmit hook [slow.sh] timed out after 5s\n  Its output was discarded. Raise the hook's \"timeout\" to allow more time."},
		{"says", false, map[string]any{"subtype": "hook_system_message", "hook_name": "SessionStart:startup", "content": "heads up"},
			"  ⎿ \u00a0SessionStart:startup says: heads up"},
		{"summary", false, map[string]any{"subtype": "stop_hook_summary", "hook_count": 2, "hook_errors": []string{"[check.sh]: tests fail"},
			"hook_additional_context": []string{"remember the changelog"}},
			"∷ Ran 2 stop hooks\n  Stop hook error: [check.sh]: tests fail\n  Stop hook feedback: remember the changelog"},
		{"summary, stopped", false, map[string]any{"subtype": "stop_hook_summary", "hook_count": 1, "prevented_continuation": true, "stop_reason": "enough"},
			"∷ Ran 1 stop hook\n  enough"},
		{"async, detailed", true, map[string]any{"subtype": "async_hook_response", "hook_event": "PostToolUse", "text": ""},
			"  ⎿ \u00a0Async hook PostToolUse completed"},
		{"async", false, map[string]any{"subtype": "async_hook_response", "hook_event": "PostToolUse", "text": ""}, ""},
		// D345-08: a failed background hook's row (async: true) has the
		// longer headline in the ordinary transcript (live 2.1.346,
		// captures/cc-2.1.346/hooks-p1/tui-async-notices.txt).
		{"background hook failed", false, map[string]any{"subtype": "hook_non_blocking_error", "hook_name": "PostToolUse:Bash", "hook_event": "PostToolUse",
			"stderr": "FAIL1-STDERR", "exit_code": 1, "async": true},
			"∷ PostToolUse:Bash hook failed\n  FAIL1-STDERR"},
		{"background hook exit 2", false, map[string]any{"subtype": "hook_blocking_error", "hook_name": "PostToolUse:Bash", "blocking_error": "ASYNC2-STDERR", "async": true},
			"∷ PostToolUse:Bash hook reported a problem\n  ASYNC2-STDERR"},
		{"quiet summary", false, map[string]any{"subtype": "stop_hook_summary", "hook_count": 3, "text": ""}, ""},
	} {
		if got := strings.TrimRight(render(tc.detailed, tc.content), "\n"); got != tc.want {
			t.Errorf("%s:\n got %q\nwant %q", tc.name, got, tc.want)
		}
	}
	// A long reason keeps Claude Code's five lines and says how many more.
	long := render(false, map[string]any{"subtype": "hook_blocking_error", "hook_name": "PostToolBatch", "blocking_error": "a\nb\nc\nd\ne\nf\ng"})
	if !strings.HasSuffix(strings.TrimRight(long, "\n"), "  e\n  … +2 more lines") {
		t.Errorf("long reason = %q", long)
	}
	// Other system items keep their rendering.
	if got := render(false, map[string]any{"text": "plain note"}); !strings.Contains(got, "plain note") {
		t.Errorf("plain system item = %q", got)
	}
}

// Claude Code 2.1.339's detailed transcript counts a call's PreToolUse
// and PostToolUse hooks under it ("⎿  1 PostToolUse hook ran"), and
// stamps an answer "10:31 AM <model>"; the plain view shows neither.
func TestHookRanRowsAndStamp(t *testing.T) {
	m := New()
	f := newFx(t).withModel(m)
	f.startTurn("T1", "read it")
	f.runTool("T1", "c1", "Read", map[string]any{"file_path": "/w/log.txt"}, "hello log\n", false)
	for i := 0; i < 2; i++ {
		f.item("T1", state.ItemSystem, map[string]any{"subtype": "hook_success", "hook_name": "PostToolUse:Read", "hook_event": "PostToolUse", "tool_use_id": "c1"})
	}
	f.assistant("T1", "It says hello log.")
	f.finish("T1", state.TurnCompleted, "")
	o := opts()
	if scr := screenText(m, f.s, 100, 30, o); strings.Contains(scr, "hook") {
		t.Fatalf("plain view counts hooks:\n%s", scr)
	}
	o.Detailed = true
	scr := screenText(m, f.s, 100, 30, o)
	if !strings.Contains(scr, "  ⎿ \u00a0Read 1 line\n  ⎿ \u00a02 PostToolUse hooks ran\n") || strings.Count(scr, "hooks ran") != 1 {
		t.Fatalf("hook count:\n%s", scr)
	}
	if !regexp.MustCompile(`\d+:\d\d [AP]M claude-sonnet-4-5\n● It says`).MatchString(scr) {
		t.Fatalf("stamp:\n%s", scr)
	}
}
