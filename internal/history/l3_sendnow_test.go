package history_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
	"github.com/sxh-io/sxh/pkg/client"
)

// Send now (COMP-30, docs/protocol/turns.md "Send now"; Claude Code's
// Ctrl+X Ctrl+S): a long shell is running; turn.send_now moves it to the
// background without stopping it, so the tool round ends at once and the
// queued prompt reaches the model inside the same turn.
func TestL3SendNowMovesShellToBackground(t *testing.T) {
	e := setup(t, daemontest.Options{Configure: func(c *config.Config) {
		c.Permissions.Rules = []config.RuleConfig{{Tools: []string{"execute_shell"}, Effect: "allow"}}
	}})
	f := e.d.Fake()
	f.SetSteps(
		fake.ToolCallStep{CallID: "sh", Tool: "execute_shell", Args: json.RawMessage(`{"command":": ; sleep 60; echo sendnow-bg-done","timeout":120000}`)},
		fake.TextStep{Chunks: []string{"read it"}},
	)
	turnID := e.submit(t, "run the long build")
	pm := application.ProcsOf(e.d.App)
	if pm == nil {
		t.Fatal("no process manager")
	}
	deadline := time.Now().Add(20 * time.Second)
	for len(pm.ForegroundCalls(e.sid)) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the shell never started")
		}
		time.Sleep(20 * time.Millisecond)
	}
	// Nothing queued: nothing to send.
	if r, err := e.c.TurnSendNow(ctx(t), e.sid, false); err != nil || r.Outcome != "nothing_to_send" {
		t.Fatalf("send now with an empty queue = %+v, %v", r, err)
	}
	q, err := e.c.TurnSubmitWith(ctx(t), e.sid, "spawn 7 reviewers later", client.SubmitOptions{Queue: true})
	if err != nil || q.Status != "QUEUED" {
		t.Fatalf("queued turn = %+v, %v", q, err)
	}
	start := time.Now()
	r, err := e.c.TurnSendNow(ctx(t), e.sid, false)
	if err != nil {
		t.Fatal(err)
	}
	if r.Outcome != "delivering" || r.TurnID != turnID || len(r.Queued) != 1 || r.Queued[0] != q.ID {
		t.Fatalf("send now = %+v", r)
	}
	e.wait(t, q.ID, "CANCELLED")
	took := time.Since(start)
	t.Logf("delivered %v after send now", took)
	if took > 8*time.Second {
		t.Fatalf("delivery took %v (the shell sleeps 60 s)", took)
	}
	got, err := e.c.TurnGet(ctx(t), e.sid, q.ID)
	if err != nil || got.Error != "delivered_mid_turn" {
		t.Fatalf("queued turn = %+v, %v", got, err)
	}
	e.wait(t, turnID, "COMPLETED")
	reqs := f.Requests()
	if len(reqs) != 2 {
		t.Fatalf("requests = %d, want 2", len(reqs))
	}
	text := requestText(reqs[1])
	if !strings.Contains(text, "The user sent a new message while you were working:\nspawn 7 reviewers later\n") {
		t.Fatalf("queued prompt not in the second request:\n%s", text)
	}
	// Claude Code 2.1.337's result for a command moved by send now
	// (BG-33): the model is told that it was not interrupted and that
	// it will be notified.
	for _, want := range []string{
		") so that a message that arrived while it was running can reach you; it was not interrupted. Output is being written to: ",
		" You will be notified when it completes. It is running now: do not start a second copy while it runs. If it is no longer needed, stop it with process_stop. To check interim output, use read_file on that file path.",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("the shell result lacks %q:\n%s", want, text)
		}
	}
	// The shell keeps running, now as a managed process.
	procsList, err := e.c.ProcessList(ctx(t), client.ProcessListOptions{SessionID: e.sid})
	if err != nil {
		t.Fatal(err)
	}
	var bg *client.Process
	for i := range procsList {
		if procsList[i].CallID == "sh" {
			bg = &procsList[i]
		}
	}
	if bg == nil || !bg.Running() || !bg.Promoted {
		t.Fatalf("background process = %+v (all %+v)", bg, procsList)
	}
	if _, err := e.c.ProcessStop(ctx(t), bg.ID, "KILL"); err != nil {
		t.Fatal(err)
	}
}

// Send now while the model is answering (nothing can move): the turn is
// interrupted and the queued prompt runs at once as the next turn.
func TestL3SendNowFallsBackToCancel(t *testing.T) {
	e := setup(t, daemontest.Options{})
	f := e.d.Fake()
	f.SetSteps(
		fake.ScriptStep{Hold: "g1", HoldAt: 1, Text: []string{"thinking about it", " at length"}},
		fake.TextStep{Chunks: []string{"on it"}},
	)
	turnID := e.submit(t, "explain everything")
	if err := f.WaitHeld(ctx(t), "g1"); err != nil {
		t.Fatal(err)
	}
	q, err := e.c.TurnSubmitWith(ctx(t), e.sid, "stop and do this instead", client.SubmitOptions{Queue: true})
	if err != nil {
		t.Fatal(err)
	}
	r, err := e.c.TurnSendNow(ctx(t), e.sid, false)
	if err != nil || r.Outcome != "delivering" {
		t.Fatalf("send now = %+v, %v", r, err)
	}
	e.wait(t, turnID, "CANCELLED")
	e.wait(t, q.ID, "COMPLETED")
	reqs := f.Requests()
	if len(reqs) != 2 {
		t.Fatalf("requests = %d, want 2", len(reqs))
	}
	if text := requestText(reqs[1]); !strings.Contains(text, "stop and do this instead") || strings.Contains(text, "while you were working") {
		t.Fatalf("the queued prompt must run as its own turn:\n%s", text)
	}
}

// interrupt=true (empty Enter): cancel at once, the queue runs next.
func TestL3SendNowInterrupt(t *testing.T) {
	e := setup(t, daemontest.Options{})
	f := e.d.Fake()
	f.SetSteps(
		fake.ScriptStep{Hold: "g1", HoldAt: 1, Text: []string{"a", "b"}},
		fake.TextStep{Chunks: []string{"next"}},
	)
	turnID := e.submit(t, "first")
	if err := f.WaitHeld(ctx(t), "g1"); err != nil {
		t.Fatal(err)
	}
	q, err := e.c.TurnSubmitWith(ctx(t), e.sid, "second", client.SubmitOptions{Queue: true})
	if err != nil {
		t.Fatal(err)
	}
	r, err := e.c.TurnSendNow(ctx(t), e.sid, true)
	if err != nil || r.Outcome != "interrupted" {
		t.Fatalf("send now = %+v, %v", r, err)
	}
	e.wait(t, turnID, "CANCELLED")
	e.wait(t, q.ID, "COMPLETED")
}
