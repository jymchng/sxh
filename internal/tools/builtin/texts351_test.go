package builtin

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tools/ccdefs"
)

// The tool texts Claude Code 2.1.351 changed (parity harness,
// 2026-12-17): Read's PDF line, Workflow's example, Monitor's 10-minute
// cap, ExitWorktree's branch sentence, the -p run_in_background text.
func TestToolTexts351(t *testing.T) {
	for _, c := range []struct{ tool, want string }{
		{"Read", `max 20 pages/request; not needed up to 10 pages)`},
		{"Workflow", "// One verifier per reviewer, not per finding, so more findings don't mean more agents."},
		{"Monitor", "(default 5 minutes, at most 10 minutes)"},
		{"ExitWorktree", "; the result says if the branch could not be deleted."},
	} {
		if d := ClaudeCodeDescription(c.tool); !strings.Contains(d, c.want) {
			t.Errorf("%s description lacks %q", c.tool, c.want)
		}
	}
	if s := string(ClaudeCodeSchema("Monitor")); !strings.Contains(s, "Deadlines above 600000ms are capped to 600000ms.") {
		t.Errorf("Monitor schema: %s", s)
	}
	for _, headless := range []bool{true, false} {
		if d, _ := ccdefs.LegacyDescription("Read", headless); strings.Contains(d, "you MUST provide the pages parameter") || !strings.Contains(d, "provide the pages parameter to read specific page ranges") {
			t.Errorf("legacy Read (headless %v): %s", headless, d)
		}
	}
	if p := BackgroundParamText(600000e6, 7200000e6); p != "Set to true to run this command in the background. With it, `timeout` limits how long the command may run in the background before it is stopped (default 600000 ms, max 7200000 ms). If a command needs longer, split it or first tell the user, who can raise the max with BASH_MAX_TIMEOUT_MS." {
		t.Errorf("run_in_background text: %s", p)
	}
}
