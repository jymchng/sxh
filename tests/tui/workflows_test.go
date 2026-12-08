package tui

import (
	"testing"

	"github.com/sxh-io/sxh/tests/tui/harness"
)

const workflowScript = "testdata/scripts/workflow.json"

// WF-13, WF-14: a Workflow call's row says it runs in the background,
// then "✔ Completed in …· 1 agent"; /workflows opens the only run's
// detail with its phase and agent; Esc closes it.
func TestWorkflowsDialog(t *testing.T) {
	atSizes(t, []size{normal}, func(t *testing.T, sz size) {
		if !harness.FakeScriptsSupported() {
			t.Skip("this checkout's fake provider has no JSON scripts")
		}
		f := newFixture(t, harness.DaemonOptions{Provider: harness.FakeScript(workflowScript)})
		term := f.start(sz)

		submit(term, "run the demo workflow")
		s := term.WaitFor("Workflow-done-marker.")
		if !s.Contains("Workflow(Demo run)") {
			t.Fatalf("tool row:\n%s", s.Framed())
		}
		term.WaitFor("Completed in")
		term.WaitFor("1 agent")
		term.Checkpoint("workflow-row")

		submit(term, "/workflows")
		s = term.WaitFor("esc close")
		for _, want := range []string{"demo", "Completed", "Ask", "greeter", "Demo run"} {
			if !s.Contains(want) {
				t.Fatalf("detail lacks %q:\n%s", want, s.Framed())
			}
		}
		term.Checkpoint("workflows-detail")
		term.Send(harness.KeyEnter)
		term.Send(harness.KeyEnter)
		s = term.WaitFor("Outcome")
		if !s.Contains("hello") || !s.Contains("TASK-A say hi") {
			t.Fatalf("agent card:\n%s", s.Framed())
		}
		term.Checkpoint("workflows-agent")
		term.Send(harness.KeyEsc)
		term.Send(harness.KeyEsc)
		term.Send(harness.KeyEsc)
		term.WaitFor("Dynamic workflows dialog dismissed")
	})
}
