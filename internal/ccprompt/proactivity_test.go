package ccprompt

import (
	"strings"
	"testing"
)

// OWN-120: the proactivity reminder of Claude Code 2.1.337 (bundle
// `g7t`): the heading per level and the tool names only where the
// session has the tools.
func TestProactivityText(t *testing.T) {
	all := ProactivityTools{AskUserQuestion: true, EnterPlanMode: true, ScheduleWakeup: true, CronCreate: true}
	for _, c := range []struct {
		level string
		tools ProactivityTools
		want  []string
	}{
		{ProactivityAsk, all, []string{"## Proactivity: low\n\nThe user has set", "enter plan mode with EnterPlanMode and get the plan agreed before implementing, and use AskUserQuestion whenever", "suggest next steps rather than starting them."}},
		{ProactivityAsk, ProactivityTools{}, []string{"lay out your plan and get it agreed before implementing, and ask whenever"}},
		{ProactivityDefault, all, []string{"## Proactivity: medium", "- Use AskUserQuestion only when you genuinely cannot proceed"}},
		{ProactivityDefault, ProactivityTools{}, []string{"- Ask the user only when you genuinely cannot proceed"}},
		{ProactivityProactive, all, []string{"## Proactivity: high", "schedule a check-in with ScheduleWakeup or a recurring CronCreate job (the /loop skill) \u2014 or a cloud scheduled task via the /schedule skill when it is available and the follow-up should outlive this session \u2014 and pick the work back up when it fires.\n- Work whose"}},
		{ProactivityProactive, ProactivityTools{}, []string{"- Do not stop to ask questions about anything", "schedule a cloud scheduled task via the /schedule skill when it is available and the follow-up should outlive this session, and pick the work back up"}},
	} {
		got := Proactivity(c.level, c.tools)
		for _, w := range c.want {
			if !strings.Contains(got, w) {
				t.Errorf("%s %+v lacks %q:\n%s", c.level, c.tools, w, got)
			}
		}
	}
	if Proactivity("eager", all) != "" {
		t.Error("an unknown level has a text")
	}
}
