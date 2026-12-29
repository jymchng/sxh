package transcript

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// REND-16: skill, wake-up, monitor and MCP calls have their own lines.
func TestOtherToolLines(t *testing.T) {
	RegisterTool("monitor_test", ToolRenderer{Title: "Monitor", Arg: func(a json.RawMessage) string { return argString(a, "description") }, Body: MonitorBody})
	m := New()
	f := newFx(t).withModel(m)
	f.at = t0.Add(-time.Minute)
	f.startTurn("T1", "x")
	run := func(id, name string, args map[string]any, out string, extra ...map[string]any) {
		var more map[string]any
		if len(extra) > 0 {
			more = extra[0]
		}
		f.call("T1", id, name, args)
		f.toolStarted("T1", id, name)
		f.resultWith("T1", id, out, false, more)
		f.toolEnded("T1", id, name, false)
	}
	run("c1", "skill", map[string]any{"name": "review"}, "Skill: review\n...")
	at := time.Date(2026, 12, 3, 12, 58, 0, 0, time.Local)
	run("c2", "ScheduleWakeup", map[string]any{"delay_seconds": 300, "prompt": "check the build"},
		"Wake-up sch_1 scheduled for "+at.Format(time.RFC3339)+" (in 5m0s). End your turn now; the prompt will come back to you then.")
	run("c3", "monitor_test", map[string]any{"description": "build log"},
		"Monitor mon_1 started on process proc_2, deadline 5m0s. New stdout lines will come back to you as automatic turns; you do not need to poll. Stop it with monitor_stop.")
	run("c5", "monitor_test", map[string]any{"description": "test log"},
		"Monitor started (task mon_2, timeout 600000ms). You will be notified on each event. Keep working \u2014 do not poll or sleep.")
	run("c7", "monitor_test", map[string]any{"description": "tick watcher"},
		"Monitor started (task mon_3, expires in 20s unless the source ends first; you get one notice at expiry \u2014 re-arm if you still need the watch). You will be notified on each event. Keep working \u2014 do not poll or sleep.")
	run("c8", "monitor_test", map[string]any{"description": "ci"},
		"Monitor started (task mon_4, expires in 1m 30s unless the source ends first; you get one notice at expiry \u2014 re-arm if you still need the watch). You will be notified on each event.")
	run("c6", "EnterPlanMode", map[string]any{}, "Entered plan mode. You should now focus on exploring the codebase and designing an implementation approach.")
	run("c4", "mcp__github__create_issue", map[string]any{"title": "Crash", "labels": []string{"bug"}}, "created #12")
	// A skill that allows tools says how many (2.1.354, live, zskt).
	for i, n := range []int{1, 3} {
		id := fmt.Sprintf("cs%d", i)
		run(id, "Skill", map[string]any{"skill": id}, "Launching skill: "+id, map[string]any{"skill_tools": n})
	}
	// A custom command has its slash; a skill does not (2.1.358, live).
	run("cc1", "Skill", map[string]any{"skill": "latecmd"}, "Launching skill: latecmd", map[string]any{"skill_command": true})
	run("cc2", "Skill", map[string]any{"skill": "two"}, "Launching skill: two")
	o := opts()
	o.Clock = anim.Clock24()
	scr := screenText(m, f.s, 100, 40, o)
	for _, want := range []string{
		"● Skill(/latecmd)\n  ⎿ \u00a0Loaded skill",
		"● Skill(two)\n  ⎿ \u00a0Loaded skill",
		"● Skill(review)\n  ⎿ \u00a0Loaded skill",
		"● Skill(cs0)\n  ⎿ \u00a0Loaded skill · 1 tool allowed",
		"● Skill(cs1)\n  ⎿ \u00a0Loaded skill · 3 tools allowed",
		"● Monitor(build log)\n  ⎿ \u00a0Monitor started · task mon_1 · timeout 5m",
		"● Monitor(test log)\n  ⎿ \u00a0Monitor started · task mon_2 · timeout 10m",
		// Claude Code 2.1.337's result text (BG-36); the row is as before.
		"● Monitor(tick watcher)\n  ⎿ \u00a0Monitor started · task mon_3 · timeout 20s",
		"● Monitor(ci)\n  ⎿ \u00a0Monitor started · task mon_4 · timeout 1m 30s",
		"● EnterPlanMode\n  ⎿ \u00a0Entered plan mode",
		// An MCP call folds into the activity group (REND-24, Claude
		// Code's "Called <server>"); its own row shows expanded.
		"  Called github",
	} {
		if !strings.Contains(scr, want) {
			t.Fatalf("missing %q:\n%s", want, scr)
		}
	}
	// Claude Code 2.1.337 draws no row for ScheduleWakeup, in the
	// detailed view either (BG-32).
	if strings.Contains(scr, "ScheduleWakeup") || strings.Contains(scr, "sch_1") {
		t.Fatalf("the ScheduleWakeup call is drawn:\n%s", scr)
	}
	o.Detailed = true
	if scr := screenText(m, f.s, 100, 40, o); strings.Contains(scr, "ScheduleWakeup") || strings.Contains(scr, "sch_1") {
		t.Fatalf("the ScheduleWakeup call is drawn in the detailed view:\n%s", scr)
	}
	if scr := screenText(m, f.s, 100, 40, o); !strings.Contains(scr, `● github - create_issue (MCP)(labels: ["bug"], title: "Crash")`+"\n  ⎿ \u00a0created #12") {
		t.Fatalf("expanded MCP row:\n%s", scr)
	}
	if ToolDisplayName("mcp__github__create_issue") != "github - create_issue (MCP)" {
		t.Fatal(ToolDisplayName("mcp__github__create_issue"))
	}
	_ = state.ItemToolCall
}
