package history_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
	"github.com/sxh-io/sxh/pkg/client"
)

// lastUserTexts returns the text blocks of the request's last user
// message.
func lastUserTexts(r providers.Request) []string {
	for i := len(r.Messages) - 1; i >= 0; i-- {
		m := r.Messages[i]
		if m.Role != providers.RoleUser && m.Role != providers.RoleTool {
			continue
		}
		var out []string
		for _, b := range m.Blocks {
			if tb, ok := b.(providers.TextBlock); ok {
				out = append(out, tb.Text)
			}
		}
		return out
	}
	return nil
}

// D353-21 (Claude Code 2.1.353, live, captures cc-2.1.353/stop-reminders):
// the user stops a turn (Esc) while a prompt waits in the queue. The
// prompt runs next, and the model is told that it was written before the
// stop and does not answer it: after "[Request interrupted by user]" and
// the prompt, whose text ends in a newline, comes the reminder. A prompt
// written after that gets none.
func TestL3QueuedPromptAfterAStopCarriesTheReminder(t *testing.T) {
	e := setup(t, daemontest.Options{})
	f := e.d.Fake()
	f.SetSteps(
		fake.ScriptStep{Hold: "g1", HoldAt: 1, Text: []string{"working on it", " at length"}},
		fake.TextStep{Chunks: []string{"read the queued one"}},
		fake.TextStep{Chunks: []string{"and the next"}},
	)
	turnID := e.submit(t, "do the long work")
	if err := f.WaitHeld(ctx(t), "g1"); err != nil {
		t.Fatal(err)
	}
	q, err := e.c.TurnSubmitWith(ctx(t), e.sid, "also do the other thing", client.SubmitOptions{Queue: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.c.TurnCancel(ctx(t), e.sid, turnID); err != nil { // the user's Esc
		t.Fatal(err)
	}
	e.wait(t, turnID, "CANCELLED")
	e.wait(t, q.ID, "COMPLETED")
	reqs := f.Requests()
	if len(reqs) != 2 {
		t.Fatalf("requests = %d, want 2", len(reqs))
	}
	texts := lastUserTexts(reqs[1])
	want := agent.StopReminderText(agent.StopReminderQueued)
	if !strings.HasPrefix(want, "<system-reminder>\nThe user sent their latest message while you were working, before they stopped you, and it waited until now. People press Stop both to end the work and to get a waiting message read at once, so let the message decide.") ||
		!strings.HasSuffix(want, "and offer to go on with it, once.\n</system-reminder>") {
		t.Fatalf("reminder text %q", want)
	}
	n := len(texts)
	if n < 3 || texts[n-1] != want || texts[n-2] != "also do the other thing\n" || texts[n-3] != "[Request interrupted by user]\n" {
		t.Fatalf("last user message = %q", texts)
	}
	// A prompt written after the stop answers it: no reminder of its own.
	next := e.submit(t, "now this")
	e.wait(t, next, "COMPLETED")
	reqs = f.Requests()
	if got := lastUserTexts(reqs[len(reqs)-1]); len(got) != 1 || got[0] != "now this" {
		t.Fatalf("the next prompt = %q", got)
	}
	if c := strings.Count(requestText(reqs[len(reqs)-1]), "before they stopped you"); c != 1 {
		t.Fatalf("the reminder is in the conversation %d times, want 1", c)
	}
}

// D353-21: a background command's report starts a turn after the user's
// stop. The model is told that it was stopped and that the user has not
// written since, so the report does not restart the stopped work.
func TestL3BackgroundReportAfterAStopCarriesTheReminder(t *testing.T) {
	e := setup(t, daemontest.Options{Configure: func(c *config.Config) {
		c.Permissions.Rules = []config.RuleConfig{{Tools: []string{"Bash"}, Effect: "allow"}}
	}})
	f := e.d.Fake()
	f.SetSteps(
		fake.ToolCallStep{CallID: "bg", Tool: "Bash", Args: json.RawMessage(`{"command":"sleep 2; echo bg-finished","run_in_background":true}`)},
		fake.ScriptStep{Hold: "g1", HoldAt: 1, Text: []string{"going on", " with the work"}},
		fake.TextStep{Chunks: []string{"noted the report"}},
	)
	turnID := e.submit(t, "start it and go on")
	if err := f.WaitHeld(ctx(t), "g1"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.c.TurnCancel(ctx(t), e.sid, turnID); err != nil { // the user's Esc
		t.Fatal(err)
	}
	e.wait(t, turnID, "CANCELLED")
	deadline := time.Now().Add(30 * time.Second)
	for len(f.Requests()) < 3 {
		if time.Now().After(deadline) {
			t.Fatalf("the report started no turn (%d requests)", len(f.Requests()))
		}
		time.Sleep(50 * time.Millisecond)
	}
	texts := lastUserTexts(f.Requests()[2])
	want := "<system-reminder>\nYou were stopped before you had finished, and the user has not written since. Do not start or go on with the stopped work in this turn; offer to, once. What their last message says about them, their limits and how they want replies still holds. If it shows that they are struggling or in danger, respond to that first, in full, and do not offer to do anything that could hurt them.\n</system-reminder>"
	if n := len(texts); n < 2 || texts[n-1] != want || !strings.Contains(texts[n-2], "<task-notification>") {
		t.Fatalf("last user message = %q", texts)
	}
}
