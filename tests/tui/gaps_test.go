package tui

import (
	"fmt"
	"os"
	"sort"
	"strings"
	"testing"
)

// Known gaps are TUI or daemon defects the scenarios observe today. A
// scenario that hits one logs "KNOWN GAP <id>" and carries on with the
// rest of its checks instead of failing, so the suite stays green while
// the defect is open and still reports it on every run. Set
// SXH_E2E_STRICT=1 to make every known gap a failure (the check the
// owning team runs when fixing one). When a gap is fixed, delete its
// entry: a scenario that still calls knownGap with an unknown id fails.
//
// docs/testing-tui.md lists the same table.
var knownGaps = map[string]string{
	"launch-prompt-ignored": "`sxh-tui \"<prompt>\"` ignores the prompt: cmd/sxh-tui uses " +
		"positional arguments only for -p and -r, although its usage line says " +
		"[prompt] and requirement LAUNCH-01 (P0) says the prompt is submitted",
	"model-at-launch": "the model is not shown before the first turn: session.get has no " +
		"config.model for a session that uses the daemon's default model, and " +
		"runtime.capabilities does not name the default model either, so the header " +
		"and the footer's model segment are empty until a usage event arrives " +
		"(daemon: report the effective model; TUI: header Model, statusline model segment)",
	"no-summary-after-tool-result": "a turn whose last item is a tool result gets no summary " +
		"row: transcript.Model.rebuild appends the summary block after the turn's last " +
		"item only when that item has its own block, and a tool result is folded into " +
		"its tool-call block. So \"No\" on a permission prompt (deny and cancel) leaves " +
		"no \"⎿  Interrupted · What should the agent do instead?\" row " +
		"(internal/tui/transcript/model.go rebuild: compute last over own-block items)",
	"shortcuts-while-busy": "the footer shows the idle-only hint \"? for shortcuts\" while a " +
		"turn runs: app.statusCtx sets Busy=false whenever the spinner row is shown " +
		"(to keep \"esc to interrupt\" out of the footer), and the shortcuts segment " +
		"reads the same flag (internal/tui/app/view.go statusCtx, design §2.1 row 6)",
	"toast-dropped-narrow": "statusline.Footer drops the toast instead of the \"? for " +
		"shortcuts\" hint when both do not fit, so \"Press Ctrl-C again to exit\" is " +
		"invisible at 40 columns and \"permission modes needs sxhd support\" at 60 " +
		"(internal/tui/statusline/statusline.go Footer; design §2.1: toasts replace " +
		"the right status and take precedence)",
}

// strict reports whether known gaps fail the test (SXH_E2E_STRICT=1).
func strict() bool {
	v := os.Getenv("SXH_E2E_STRICT")
	return v != "" && v != "0" && v != "false"
}

// knownGap reports a known defect: logged normally, a failure in strict
// mode. id must be in knownGaps.
func knownGap(t *testing.T, id, format string, args ...any) {
	t.Helper()
	desc, ok := knownGaps[id]
	if !ok {
		t.Fatalf("knownGap(%q): no such gap; add it to knownGaps or remove the call", id)
	}
	msg := fmt.Sprintf("KNOWN GAP %s: %s\n  (%s)", id, fmt.Sprintf(format, args...), desc)
	if strict() {
		t.Error(msg)
		return
	}
	t.Log(msg)
}

// todo skips a scenario for a feature that is not built yet. The reason
// names the work package (TUI-2…6, a BE area or a missing flag) so the
// skip is easy to find and to turn into a real scenario.
func todo(t *testing.T, pkg, format string, args ...any) {
	t.Helper()
	t.Skipf("TODO(%s): %s", pkg, fmt.Sprintf(format, args...))
}

func TestKnownGapsAreDocumented(t *testing.T) {
	// Keeps the documented table and this one easy to diff.
	var ids []string
	for id, desc := range knownGaps {
		if strings.TrimSpace(desc) == "" {
			t.Errorf("gap %q has no description", id)
		}
		ids = append(ids, id)
	}
	sort.Strings(ids)
	b, err := os.ReadFile("../../docs/testing-tui.md")
	if err != nil {
		t.Skipf("docs/testing-tui.md: %v", err)
	}
	for _, id := range ids {
		if !strings.Contains(string(b), "`"+id+"`") {
			t.Errorf("known gap %q is not listed in docs/testing-tui.md", id)
		}
	}
}
