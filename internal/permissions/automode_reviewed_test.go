package permissions

import (
	"testing"

	"github.com/sxh-io/sxh/internal/tools"
)

// Which calls auto mode reviews, tool by tool, as Claude Code 2.1.358
// (live: a print run in auto mode whose response has no verdict; the
// table is in docs/cc-parity/knowledge/04-permissions-and-modes.md).
// sxh ran CronCreate, ScheduleWakeup and a forked skill unreviewed.
func TestAutoModeReviewsPerTool(t *testing.T) {
	rs := defaultRules()
	cases := []struct {
		tool   string
		fx     []string
		res    string
		forks  bool
		review bool
	}{
		{"CronCreate", agentFx, "", false, true},
		{"ScheduleWakeup", agentFx, "", false, true},
		{"Workflow", agentFx, "", false, true},
		{"Agent", agentFx, "", false, true},
		{"SendMessage", agentFx, "", false, true},
		{"WebFetch", netFx, "https://example.com", false, true},
		{"WebSearch", netFx, "", false, true},
		{"mcp__srv__poke", agentFx, "", false, true},
		{"mcp__srv__peek", readFx, "", false, true},
		{"Skill", agentFx, "forked", true, true},
		{"Bash", shellFx, "python3 -c 'print(1)'", false, true},
		{"Monitor", shellFx, "python3 -c 'print(1)'", false, true},
		// Claude Code runs these without a verdict.
		{"Skill", agentFx, "plain", false, false},
		{"CronList", readFx, "", false, false},
		{"CronDelete", agentFx, "", false, false},
		{"ListAgents", agentFx, "", false, false},
		{"ReportFindings", agentFx, "", false, false},
		{"EnterWorktree", agentFx, "", false, false},
		{"ExitWorktree", agentFx, "", false, false},
		{"ListMcpResourcesTool", readFx, "", false, false},
		{"ReadMcpResourceTool", readFx, "", false, false},
		{"Read", readFx, "a.go", false, false},
		{"Edit", writeFx, "a.go", false, false},
		{"Bash", shellFx, "ls", false, false},
		{"Monitor", shellFx, "echo hi; sleep 1", false, false},
	}
	for _, c := range cases {
		name := c.tool
		if c.res != "" {
			name += " " + c.res
		}
		t.Run(name, func(t *testing.T) {
			query := q(ModeAuto, c.tool, c.fx, c.res)
			query.SkillForks = c.forks
			v := Evaluate(query, rs)
			if c.review && (v.Effect != Ask || !v.Classify) {
				t.Fatalf("not reviewed: %s classify=%v (%s)", v.Effect, v.Classify, v.Reason)
			}
			if !c.review && v.Effect != Allow {
				t.Fatalf("does not run: %s classify=%v (%s)", v.Effect, v.Classify, v.Reason)
			}
			// Outside auto mode nothing changes for the call.
			query.Mode = ModeDefault
			if v := Evaluate(query, rs); v.Classify {
				t.Fatalf("default mode asks the classifier: %+v", v)
			}
		})
	}
	// A rule that allows the tool answers, in auto mode too (live: an
	// allowed CronCreate ran with no verdict).
	rs.Settings = append(rs.Settings, mustParse(t, "CronCreate", Allow)...)
	if v := Evaluate(q(ModeAuto, "CronCreate", agentFx, ""), rs); v.Effect != Allow {
		t.Fatalf("allow rule: %+v", v)
	}
}

// Plan mode refuses a Write and an Edit in Claude Code 2.1.358's words
// (live, auto-plan-refusals); the refusal itself is unchanged.
func TestPlanModeWriteDenial(t *testing.T) {
	rs := defaultRules()
	for _, tool := range []string{"Write", "Edit"} {
		query := q(ModePlan, tool, writeFx, "/w/a.go")
		query.Path = &tools.PathInfo{Given: "/w/a.go", Abs: "/w/a.go", Real: "/w/a.go", Write: true}
		v := Evaluate(query, rs)
		if v.Effect != Deny || v.Reason != PlanDenyReason(tool) || v.Denial != "Cannot write to /w/a.go while in plan mode." {
			t.Fatalf("%s: %s %q %q", tool, v.Effect, v.Reason, v.Denial)
		}
	}
	if v := Evaluate(q(ModePlan, "Bash", shellFx, "make install"), rs); v.Effect != Deny || v.Denial != "" {
		t.Fatalf("Bash: %s %q", v.Effect, v.Denial)
	}
}
