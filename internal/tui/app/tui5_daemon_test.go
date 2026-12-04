package app

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/pkg/client"
)

// TUI-5 against a real sxh-daemon (daemontest, BE-E1): /tasks with live output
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
			t.Fatalf("sxh-daemon does not advertise %s", g)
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
	// /loop is not an immediate command: typed while the scheduled run is
	// still going it would be queued to the turn's end (CMD-51).
	l.waitFor("the scheduled run to end", func(string) bool { return !l.m.busy() })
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

// TestLiveTUI5Hub: the hub against sxh-daemon. Another client's session waits
// for an approval; the hub lists it under "Needs input" (session.list +
// permission.list, polled), the peek approves it (TUI-3's decideEx:
// attach as approver), a reply starts a turn there (attach as
// controller), and Ctrl+X twice deletes the completed session (attach as admin).
func TestLiveTUI5Hub(t *testing.T) {
	l := startLive(t, nil) // execute_shell asks
	l.open(filepath.Join(l.d.Dir, "ws"))
	ctx := context.Background()
	other := l.d.Client(t)
	created, err := other.SessionCreate(ctx, "refactor parser", filepath.Join(l.d.Dir, "ws"), "")
	if err != nil {
		t.Fatal(err)
	}
	sid := created["id"].(string)
	if _, err := other.SessionAttach(ctx, sid, "controller"); err != nil {
		t.Fatal(err)
	}
	l.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "ask", Match: "^run the tests", Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{shellCall("call_h1", map[string]any{"command": "echo hub-approved"})}},
			{Text: []string{"Tests ran."}},
		}},
		{Name: "reply", Match: "^thanks", Steps: []fake.ScriptStep{{Text: []string{"You are welcome."}}}, Then: "repeat_last"},
	}})
	if _, err := other.TurnSubmitWith(ctx, sid, "run the tests", client.SubmitOptions{}); err != nil {
		t.Fatal(err)
	}
	waitFor := func(what string, ok func() bool) {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for !ok() {
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for %s:\n%s", what, l.screen())
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	waitFor("the approval", func() bool {
		as, _ := other.PermissionList(ctx, client.ApprovalListOptions{SessionID: sid, State: "PENDING"})
		return len(as) > 0
	})
	completed := func(n int) func() bool {
		return func() bool {
			ts, _ := other.TurnList(ctx, sid, 10)
			c := 0
			for _, tr := range ts {
				if tr.Status == "COMPLETED" {
					c++
				}
			}
			return c >= n
		}
	}
	poll := func(want string) string {
		t.Helper()
		var s string
		waitFor("the hub to show "+want, func() bool {
			l.run(l.m.pollHub(), 0)
			s = l.screen()
			return strings.Contains(s, want)
		})
		return s
	}

	l.m.openHub(false)
	if s := poll("Needs input"); !strings.Contains(s, "refactor parser") {
		t.Fatalf("hub:\n%s", s)
	}
	// The hub selects the session it came from; "Needs input" sorts first.
	for _, k := range []string{"up", "down"} {
		for i := 0; i < 10 && l.m.hub().Selected() != sid; i++ {
			l.key(k)
		}
	}
	if l.m.hub().Selected() != sid {
		t.Fatalf("cannot select %s:\n%s", sid, l.screen())
	}
	l.key("space")
	l.waitText("echo hub-approved")
	l.key("a")
	l.waitText("approved")
	waitFor("the approved turn", completed(1))

	// A reply from the peek starts a turn in the idle session.
	poll("Completed")
	l.typeText("thanks")
	l.key("enter")
	l.waitText("a new turn started")
	waitFor("the reply turn", completed(2))

	// Ctrl+X on a completed session asks for a second press, which
	// deletes it (session.archive, then session.delete), as Claude Code's
	// agents view.
	l.key("esc")
	poll("Completed")
	l.key("ctrl+x")
	l.waitText("ctrl+x again to remove")
	l.key("ctrl+x")
	waitFor("the removal", func() bool {
		_, err := other.SessionGet(ctx, sid)
		return err != nil // deleted
	})
}

// TestLiveTUI5Goal: /goal against sxh-daemon (BE-E1). The goal turn and the
// evaluator report real usage; the transcript line and the /goal panel
// show the daemon's turns and the summed tokens (800+150 turn + 40+9
// evaluator = 999), as in cc capture 23.
func TestLiveTUI5Goal(t *testing.T) {
	l := startTUI5Live(t)
	verdict, _ := json.Marshal(map[string]any{"met": true, "reason": "notes.txt exists"})
	l.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "judge", MatchSystem: "strict completion checker", Then: "repeat_last",
			Steps: []fake.ScriptStep{{Text: []string{string(verdict)}, Usage: &fake.UsageSpec{Input: 40, Output: 9}}}},
		{Name: "work", Match: "Work toward this goal", Then: "repeat_last",
			Steps: []fake.ScriptStep{{Text: []string{"Created notes.txt."}, Usage: &fake.UsageSpec{Input: 800, Output: 150}}}},
	}})
	l.typeText("/goal the file notes.txt exists")
	l.key("enter")
	l.waitText("Goal set: the file notes.txt exists")
	l.waitText("Created notes.txt.")
	l.waitText("1 turn · 999 tokens)")
	if !strings.Contains(l.screen(), "Goal achieved (") {
		t.Fatalf("no achieved line:\n%s", l.screen())
	}
	l.typeText("/goal")
	l.key("enter")
	l.waitText("/goal <condition> to set another goal")
	s := l.screen()
	for _, want := range []string{"1 turn · 999 tokens", "Goal achieved", "the file notes.txt exists", "Esc to close"} {
		if !strings.Contains(s, want) {
			t.Fatalf("goal panel lacks %q:\n%s", want, s)
		}
	}
}

// TestLiveTUI5Subagents: subagents and messaging against sxh-daemon (BE-E2).
// The model starts a background agent with the task tool: the spawn
// block, the mirror and the finished notice come from subagent.* events;
// /agents lists it from session.tree; the child view shows its own
// transcript; /msg relays a message to it (controller inherited from the
// parent attachment) and /peers lists it.
func TestLiveTUI5Subagents(t *testing.T) {
	l := startTUI5Live(t)
	for _, g := range []daemonlink.Gate{daemonlink.GateSubAgents, daemonlink.GateSessionTree, daemonlink.GateAgentCancel,
		daemonlink.GateMessaging, daemonlink.GatePeers, daemonlink.GateOverview, daemonlink.GateAgentDefinitions} {
		if !l.m.o.Caps.Gate(g) {
			t.Fatalf("sxh-daemon does not advertise %s", g)
		}
	}
	args, _ := json.Marshal(map[string]any{"description": "Inspect long file", "prompt": "BGCHILD inspect long.txt", "run_in_background": true})
	l.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "parent", Match: "^spawn an agent$", Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{{ID: "c1", Name: "task", Args: args}}},
			{Text: []string{"Started a background agent."}},
		}},
		{Name: "child", Match: "^BGCHILD", Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{shellCall("k1", map[string]any{"command": "sleep 0.5; echo 400"})}},
			{Text: []string{"long.txt has 400 lines."}, Usage: &fake.UsageSpec{Input: 30, Output: 12}},
		}},
		{Name: "notified", Match: "task_notification", Then: "repeat_last", Steps: []fake.ScriptStep{{Text: []string{"The agent reported 400 lines."}}}},
	}})
	l.typeText("spawn an agent")
	l.key("enter")
	l.waitText("Backgrounded agent")
	l.waitFor("the child in the mirror", func(string) bool { return len(l.m.s.Agents().All()) == 1 })
	child := l.m.s.Agents().All()[0].ChildID
	l.waitText(`Agent "Inspect long file" finished`)
	l.waitText("The agent reported 400 lines.")

	// /agents: the running tree (session.tree) and the definitions.
	l.typeText("/agents")
	l.key("enter")
	l.waitText("general-purpose")
	l.waitText("Inspect long file")
	l.key("esc")

	// The child's own transcript; /back returns (Esc does not, as in
	// Claude Code).
	l.run(l.m.viewChild(child), 0)
	l.waitText("long.txt has 400 lines.")
	l.waitText("Message @general-purpose")
	l.typeText("/back")
	l.key("enter")
	l.waitFor("the parent view", func(string) bool { return l.m.s.ID() != child })
	l.waitText("The agent reported 400 lines.")

	// /msg relays a message to the idle child: queued (wake is off for
	// the method), no attach needed (inherited controller).
	l.typeText("/msg " + child + " also count short.txt")
	l.key("enter")
	l.waitText("Message to @inspect-long-file queued")

	// /peers lists the child.
	l.typeText("/peers")
	l.key("enter")
	l.waitText("Inspect long file")
}
