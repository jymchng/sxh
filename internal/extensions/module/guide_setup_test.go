package extmodule

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/ccprompt"
)

// The guide's "Available custom skills" list follows Claude Code
// 2.1.351's command list (parity harness guide.tui sub#1): its bundled
// skills in its order (verify and debug before code-review,
// run-skill-generator before plugin-authoring), the user's own, then
// the built-in prompt commands init, statusline, security-review,
// insights and team-onboarding.
func TestGuideOrder(t *testing.T) {
	var in []ccprompt.GuideCommand
	for _, n := range []string{"init", "mine", "dataviz", "keybindings-help", "code-review", "verify", "debug", "run", "plugin-authoring", "run-skill-generator", "security-review", "deep-research", "other"} {
		in = append(in, ccprompt.GuideCommand{Name: n, Description: "d " + n})
	}
	var got []string
	for _, c := range guideOrder(in) {
		got = append(got, c.Name+"="+c.Description)
	}
	want := "deep-research=d deep-research dataviz=d dataviz keybindings-help=d keybindings-help verify=d verify debug=d debug code-review=d code-review " +
		"run=d run run-skill-generator=d run-skill-generator plugin-authoring=d plugin-authoring mine=d mine other=d other " +
		"init=d init statusline=Set up the status line security-review=d security-review " +
		"insights=Generate a report analyzing your sxh sessions team-onboarding=Help teammates ramp on sxh with a guide from your usage"
	if s := strings.Join(got, " "); s != want || len(got) != 16 {
		t.Fatalf("order:\n%s\nwant\n%s", s, want)
	}
	if guideOrder(nil) != nil {
		t.Fatal("an empty list gains commands")
	}
}
