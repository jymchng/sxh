package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/tests/tui/harness"
)

// daemonMode returns the session's permission mode as the daemon
// reports it, or "" when the daemon does not expose modes.
func (f *fixture) daemonMode(sessionID string) string {
	sess := f.do("session.get", map[string]any{"session_id": sessionID})
	for _, key := range []string{"permission_mode", "mode"} {
		if m := findString(sess, key); m != "" {
			return m
		}
	}
	return ""
}

// expectDaemonMode checks that the mode shown is the daemon's mode, not
// client-local state. Daemons without modes skip the check (logged).
func (f *fixture) expectDaemonMode(sessionID, want string) {
	f.t.Helper()
	if f.daemonMode(sessionID) == "" {
		f.t.Logf("daemon does not report a permission mode; cannot verify %q daemon-side", want)
		return
	}
	eventually(f.t, "daemon session mode "+want, func() bool {
		return strings.EqualFold(f.daemonMode(sessionID), want)
	})
}

// hasTool reports whether the daemon offers a built-in tool
// (runtime.status "tools").
func (f *fixture) hasTool(name string) bool {
	for _, v := range asList(f.do("runtime.status", map[string]any{})["tools"]) {
		if s, _ := v.(string); s == name {
			return true
		}
	}
	return false
}

// daemonModes returns the permission modes the daemon accepts
// (runtime.capabilities "permission_modes").
func (f *fixture) daemonModes() []string {
	var out []string
	for _, v := range asList(f.do("runtime.capabilities", map[string]any{})["permission_modes"]) {
		if s, ok := v.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// requireModes skips with a TODO unless the daemon supports the modes
// the scenario needs. Before skipping it checks what the TUI does
// without them: Shift+Tab says the daemon lacks support and no mode is
// shown (the TUI never fakes a mode the daemon does not have).
func requireModes(t *testing.T, f *fixture, term *harness.Term, sz size, modes ...string) {
	t.Helper()
	have := map[string]bool{}
	for _, m := range f.daemonModes() {
		have[m] = true
	}
	var missing []string
	for _, m := range modes {
		if !have[m] {
			missing = append(missing, m)
		}
	}
	if f.hasFeature("permission_modes") && len(missing) == 0 {
		// The daemon side exists (BE-A). The TUI side (TUI-3) ships the
		// mode cycle together with the --permission-mode launch flag.
		if !tuiHasFlag(t, "permission-mode") {
			todo(t, "TUI-3 permission mode cycle",
				"sxh-daemon advertises permission_modes %v but this sxh has no --permission-mode flag yet (TUI-3)", f.daemonModes())
		}
		return
	}
	term.Send(harness.KeyShiftTab)
	// At every size: a toast too long for the footer row wraps onto a
	// second row rather than being dropped.
	term.WaitFor(needsSupport)
	if s := term.WaitStable(); anyModeOn.MatchString(s.String()) {
		t.Fatalf("the TUI shows a permission mode the daemon does not have:\n%s", s.Framed())
	}
	todo(t, "TUI-3+BE-A permission_modes",
		"the daemon does not advertise the permission_modes feature or lacks modes %v (accepts %v); "+
			"Shift+Tab correctly reports \"needs daemon support\"", missing, f.daemonModes())
}

// Scenario 4: Shift+Tab cycles default → accept edits → plan → default
// (plan D5).
func TestShiftTabModeCycle(t *testing.T) {
	atSizes(t, []size{normal, classic, small, tiny}, func(t *testing.T, sz size) {
		f := newFixture(t)
		term := f.start(sz)
		id := f.sessionID()
		requireModes(t, f, term, sz, "acceptEdits", "plan")
		if s := term.Screen(); anyModeOn.MatchString(s.String()) {
			t.Fatalf("a non-default mode is shown at start:\n%s", s.Framed())
		}

		term.Send(harness.KeyShiftTab)
		term.WaitFor(modeAcceptEdits)
		f.expectDaemonMode(id, "acceptEdits")
		term.Checkpoint("accept-edits")

		term.Send(harness.KeyShiftTab)
		s := term.WaitFor(modePlan)
		if s.Contains(modeAcceptEdits) {
			t.Fatalf("two modes shown at once:\n%s", s.Framed())
		}
		f.expectDaemonMode(id, "plan")
		term.Checkpoint("plan")

		// Claude Code's cycle: auto follows plan where the daemon has it
		// (PERM-27).
		if f.hasFeature("auto_mode") {
			term.Send(harness.KeyShiftTab)
			term.WaitFor(modeAuto)
			f.expectDaemonMode(id, "auto")
			term.Checkpoint("auto")
		}

		term.Send(harness.KeyShiftTab)
		term.WaitFor(harness.Not(anyModeOn))
		f.expectDaemonMode(id, "default")
		term.Checkpoint("default")

		// The cycle wraps around; bypass is not in it without the flag.
		term.Send(harness.KeyShiftTab)
		term.WaitFor(modeAcceptEdits)
		// The mode is session state: a prompt still works afterwards.
		submit(term, "e2e hello")
		term.WaitFlat("scripted fake provider.")
		// At 40 columns the mode indicator replaces "? for shortcuts", so
		// settle on the daemon's turn state rather than the footer hint.
		f.waitTurnsSettled(id)
		term.WaitFor(modeAcceptEdits)
	})
}

// Scenario 5: plan mode blocks edits, the plan is presented, approving
// it switches the mode and execution proceeds.
func TestPlanModeFlow(t *testing.T) {
	atSizes(t, []size{normal, small}, func(t *testing.T, sz size) {
		f := newFixture(t)
		term := f.start(sz)
		id := f.sessionID()
		requireModes(t, f, term, sz, "acceptEdits", "plan")
		if !f.hasTool("exit_plan_mode") {
			todo(t, "TUI-3+BE-A plan mode", "the daemon has no exit_plan_mode tool (runtime.status tools)")
		}
		target := filepath.Join(f.workspace, "plan-output.txt")

		term.Send(harness.KeyShiftTab)
		term.WaitFor(modeAcceptEdits)
		term.Send(harness.KeyShiftTab)
		term.WaitFor(modePlan)
		f.expectDaemonMode(id, "plan")

		submit(term, "e2e plan")
		// The scripted write is refused in plan mode; the model then
		// presents its plan for approval.
		term.WaitFor(planApproval)
		s := term.WaitFlat("Plan-title-marker")
		term.Checkpoint("plan-approval")
		if _, err := os.Stat(target); err == nil {
			t.Fatalf("plan mode let the model write %s before the plan was approved", target)
		}
		if s.ContainsFlat("Plan-skipped-marker") {
			t.Fatalf("the write was not blocked in plan mode:\n%s", s.Framed())
		}

		// Option 1: "Yes, and auto-accept edits".
		term.Send(harness.KeyEnter)
		term.WaitFlat("Plan-executed-marker.")
		waitIdle(term)
		term.WaitFor(modeAcceptEdits)
		term.Checkpoint("plan-executed")
		b, err := os.ReadFile(target)
		if err != nil || !strings.Contains(string(b), "written after plan approval") {
			t.Fatalf("file not written after plan approval: %v %q", err, b)
		}
		f.expectDaemonMode(id, "acceptEdits")
	})
}
