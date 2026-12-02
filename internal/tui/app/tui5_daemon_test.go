package app

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
)

// TUI-5 against a real sxhd (daemontest, BE-E1): /tasks with live output
// and stop, Ctrl+B promotion, and /loop.

func startTUI5Live(t *testing.T) *live {
	t.Helper()
	l := startLive(t, func(c *config.Config) {
		c.Permissions.Rules = []config.RuleConfig{{Tools: []string{"execute_shell"}, Effect: "allow"}}
		c.Schedules.Tick = config.Duration(50 * time.Millisecond)
		c.Schedules.MinInterval = config.Duration(200 * time.Millisecond)
		c.Processes.StopGrace = config.Duration(time.Second)
	})
	l.open(filepath.Join(l.d.Dir, "ws"))
	for _, g := range []daemonlink.Gate{daemonlink.GateProcesses, daemonlink.GateProcessLogs, daemonlink.GateToolBackground, daemonlink.GateSchedules, daemonlink.GateGoals} {
		if !l.m.o.Caps.Gate(g) {
			t.Fatalf("sxhd does not advertise %s", g)
		}
	}
	return l
}

func shellCall(id string, args map[string]any) fake.ToolCall {
	b, _ := json.Marshal(args)
	return fake.ToolCall{ID: id, Name: "execute_shell", Args: b}
}

// TestLiveTUI5BackgroundShellTasks: the agent starts a background shell;
// the row and the footer say so, /tasks lists it, the detail tails its
// log (process.logs), and x stops it (process.stop) (BG-01..04, BG-18).
func TestLiveTUI5BackgroundShellTasks(t *testing.T) {
	l := startTUI5Live(t)
	l.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{{
		Name: "bg", Match: "^start the ticker",
		Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{shellCall("call_t1", map[string]any{
				"command": "for i in 1 2 3; do echo tick $i; done; sleep 30", "run_in_background": true})}},
			{Text: []string{"The ticker runs in the background."}},
		},
	}}})
	l.typeText("start the ticker")
	l.key("enter")
	l.waitText("The ticker runs in the background.")
	l.waitText("Running in the background (↓ to manage)")
	l.waitText("1 shell")
	l.key("down")
	l.waitText("enter to view tasks")
	l.key("enter")
	l.waitText("for i in 1 2 3")
	l.key("enter")
	l.waitText("tick 3")
	l.waitText("Status:")
	l.key("x")
	s := l.waitFor("the process to stop", func(s string) bool {
		for _, p := range l.m.s.Background().Processes() {
			if !p.Running() {
				return true
			}
		}
		return false
	})
	if !l.m.s.Background().UserStopped(l.m.s.Background().Processes()[0].ID) {
		t.Fatalf("the stop was not recorded as the user's:\n%s", s)
	}
	l.key("esc")
	l.waitFor("the pill to go", func(s string) bool { return !strings.Contains(s, "1 shell") })
}

// TestLiveTUI5CtrlBPromotes: Ctrl+B moves the running foreground shell
// call to the background (tool.background) and the turn goes on (BG-06).
func TestLiveTUI5CtrlBPromotes(t *testing.T) {
	l := startTUI5Live(t)
	l.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{{
		Name: "fg", Match: "^long job",
		Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{shellCall("call_fg1", map[string]any{"command": "echo started; sleep 20; echo finished"})}},
			{Text: []string{"Moved on while it runs."}},
		},
	}}})
	l.typeText("long job")
	l.key("enter")
	l.waitFor("the shell call to run", func(string) bool { return l.m.runningShellCall() == "call_fg1" })
	l.key("ctrl+b")
	l.waitText("Moved on while it runs.")
	s := l.waitText("Moved to the background (↓ to manage)")
	p := l.m.s.Background().ProcessForCall("call_fg1")
	if p == nil || !p.Running() {
		t.Fatalf("no running promoted process: %+v\n%s", p, s)
	}
	l.waitText("1 shell")
}

// TestLiveTUI5Loop: /loop creates a schedule that runs now (BG-22); the
// run shows as a scheduled-run row, /loop lists it, x deletes it.
func TestLiveTUI5Loop(t *testing.T) {
	l := startTUI5Live(t)
	l.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{{
		Name: "loop", Match: "check the build",
		Steps: []fake.ScriptStep{{Text: []string{"The build is green."}}},
		Then:  "repeat_last",
	}}})
	l.typeText("/loop 1h check the build")
	l.key("enter")
	l.waitText("The build is green.")
	l.waitText("Scheduled run")
	l.waitFor("the schedule mirror", func(string) bool { return len(l.m.s.Background().Schedules()) == 1 })
	l.typeText("/loop")
	l.key("enter")
	l.waitText("check the build")
	l.waitText("every 1h")
	if _, ok := l.m.dlg.Get(dialogs.SchedulesID).(*dialogs.Schedules); !ok {
		t.Fatal("/loop did not open the loops pane")
	}
	l.key("x")
	l.waitFor("the schedule to end", func(string) bool {
		sc := l.m.s.Background().Schedules()
		return len(sc) == 1 && !sc[0].Live()
	})
	// /goal against the daemon: set, then clear.
	l.key("esc")
	l.typeText("/goal clear")
	l.key("enter")
	l.waitText("No goal is set")
}
