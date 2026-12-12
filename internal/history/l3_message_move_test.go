package history_test

import (
	"context"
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

const movedForMessage = ") so that a message that arrived while it was running can reach you; it was not interrupted. Output is being written to: "

func waitForeground(t *testing.T, e *env, sid string) {
	t.Helper()
	pm := application.ProcsOf(e.d.App)
	deadline := time.Now().Add(20 * time.Second)
	for len(pm.ForegroundCalls(sid)) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the shell never started")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// MSG-03 (Claude Code 2.1.337's sleeping-command rule, behind
// processes.move_sleeping_for_message as behind Claude Code's flag): a
// person's message queued behind a command that waits by sleeping moves
// that command to the background, so the turn reads the message.
func TestL3SleepingCommandMovesForMessage(t *testing.T) {
	e := setup(t, daemontest.Options{Configure: func(c *config.Config) {
		c.Permissions.Rules = []config.RuleConfig{{Tools: []string{"Bash"}, Effect: "allow"}}
		c.Processes.MoveSleepingForMessage = true
	}})
	f := e.d.Fake()
	f.SetSteps(
		fake.ToolCallStep{CallID: "sh", Tool: "Bash", Args: json.RawMessage(`{"command":": ; sleep 60; echo done","timeout":120000}`)},
		fake.TextStep{Chunks: []string{"read it"}},
	)
	turnID := e.submit(t, "wait for the build")
	waitForeground(t, e, e.sid)
	start := time.Now()
	q, err := e.c.TurnSubmitWith(ctx(t), e.sid, "what is the status?", client.SubmitOptions{Queue: true})
	if err != nil || q.Status != "QUEUED" {
		t.Fatalf("queued turn = %+v, %v", q, err)
	}
	e.wait(t, q.ID, "CANCELLED") // delivered inside the running turn
	if took := time.Since(start); took > 15*time.Second {
		t.Fatalf("delivery took %v (the shell sleeps 60 s)", took)
	}
	e.wait(t, turnID, "COMPLETED")
	reqs := f.Requests()
	text := requestText(reqs[len(reqs)-1])
	if !strings.Contains(text, movedForMessage) || !strings.Contains(text, "what is the status?") {
		t.Fatalf("the second request lacks the moved result or the message:\n%s", text)
	}
	list, err := e.c.ProcessList(ctx(t), client.ProcessListOptions{SessionID: e.sid})
	if err != nil || len(list) != 1 || !list[0].Promoted || !list[0].Running() {
		t.Fatalf("processes = %+v, %v", list, err)
	}
	_, _ = e.c.ProcessStop(ctx(t), list[0].ID, "")
}

// By default (Claude Code's flags without its server) a queued message
// moves nothing: the command keeps the turn until it ends.
func TestL3QueuedMessageMovesNothingByDefault(t *testing.T) {
	e := setup(t, daemontest.Options{Configure: func(c *config.Config) {
		c.Permissions.Rules = []config.RuleConfig{{Tools: []string{"Bash"}, Effect: "allow"}}
	}})
	f := e.d.Fake()
	f.SetSteps(
		fake.ToolCallStep{CallID: "sh", Tool: "Bash", Args: json.RawMessage(`{"command":": ; sleep 4; echo done","timeout":120000}`)},
		fake.TextStep{Chunks: []string{"read it"}},
	)
	turnID := e.submit(t, "wait for the build")
	waitForeground(t, e, e.sid)
	if _, err := e.c.TurnSubmitWith(ctx(t), e.sid, "what is the status?", client.SubmitOptions{Queue: true}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2500 * time.Millisecond)
	if n := len(application.ProcsOf(e.d.App).ForegroundCalls(e.sid)); n != 1 {
		t.Fatalf("foreground calls after a queued message = %d, want 1 (nothing moves by default)", n)
	}
	e.wait(t, turnID, "COMPLETED")
	if text := requestText(f.Requests()[1]); strings.Contains(text, movedForMessage) {
		t.Fatalf("the command was moved:\n%s", text)
	}
}

// MSG-03 (Claude Code 2.1.337's SendMessage to a running background
// subagent): the recipient's running command moves to the background
// at once, without an interrupt, the sender is told so with Claude
// Code's sentences, and the subagent reads the message at that round.
func TestL3SendMessageMovesBackgroundAgentCommand(t *testing.T) {
	e := setup(t, daemontest.Options{Configure: func(c *config.Config) {
		c.Agents.UserDir = t.TempDir()
		c.Permissions.Rules = []config.RuleConfig{{Tools: []string{"Bash"}, Effect: "allow"}}
	}})
	f := e.d.Fake()
	task, _ := json.Marshal(map[string]any{"description": "alpha", "prompt": "KID", "run_in_background": true})
	send := func(text string) json.RawMessage {
		raw, _ := json.Marshal(map[string]any{"to": "alpha", "text": text, "wake": false})
		return raw
	}
	f.SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "parent", Match: "^spawn$", Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{{ID: "c1", Name: "Agent", Args: task}}}, {Text: []string{"ok"}},
		}},
		{Name: "kid", Match: "^KID$", Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{{ID: "k1", Name: "Bash", Args: json.RawMessage(`{"command":": ; sleep 60; echo kid-done","timeout":120000}`)}}},
			{Text: []string{"kid read it"}},
		}},
		{Name: "tell", Match: "^tell$", Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{{ID: "s1", Name: "SendMessage", Args: send("change of plan")}}}, {Text: []string{"told"}},
		}},
		{Name: "notice", Match: "<task-notification>", Steps: []fake.ScriptStep{{Text: []string{"noted"}}}},
	}})
	e.wait(t, e.submit(t, "spawn"), "COMPLETED")
	kids, err := e.d.App.SessionListFiltered(context.Background(), application.SessionFilter{ParentSessionID: e.sid, Kind: "subagent"})
	if err != nil || len(kids) != 1 {
		t.Fatalf("children = %+v, %v", kids, err)
	}
	kid := kids[0].ID
	waitForeground(t, e, kid)
	start := time.Now()
	tell := e.submit(t, "tell")
	e.wait(t, tell, "COMPLETED")
	var got string
	for _, r := range f.Requests() {
		if s := requestText(r); strings.Contains(s, "Message queued for delivery to ") {
			got = s
		}
	}
	want := " at its next tool round. Moved 1 running tool call to the background without stopping it, so that round no longer waits for it." +
		" If it finishes first, it is resumed with the message and notifies again, so wait for that notification before resending."
	if !strings.Contains(got, "Message queued for delivery to ") || !strings.Contains(got, want) {
		t.Fatalf("SendMessage result:\n%s", got)
	}
	// The subagent reads the message at the round the move ended.
	deadline := time.Now().Add(20 * time.Second)
	for {
		var kidText string
		for _, r := range f.Requests() {
			if s := requestText(r); strings.Contains(s, "change of plan") && strings.Contains(s, movedForMessage) {
				kidText = s
			}
		}
		if kidText != "" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the subagent never read the message behind its moved command")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if took := time.Since(start); took > 20*time.Second {
		t.Fatalf("the message took %v (the command sleeps 60 s)", took)
	}
	list, err := e.c.ProcessList(ctx(t), client.ProcessListOptions{SessionID: kid})
	if err != nil || len(list) != 1 || !list[0].Promoted {
		t.Fatalf("the subagent's processes = %+v, %v", list, err)
	}
	_, _ = e.c.ProcessStop(ctx(t), list[0].ID, "")
}

func bashTool(t *testing.T, f *fake.Fake) (desc, schema string) {
	t.Helper()
	reqs := f.Requests()
	for _, tl := range reqs[len(reqs)-1].Tools {
		if tl.Name == "Bash" {
			return tl.Description, string(tl.InputSchema)
		}
	}
	t.Fatal("no Bash tool in the request")
	return "", ""
}

// BG-07, BG-08: in a session nobody watches (-p, the SDK: entrypoint sdk-cli)
// Bash states Claude Code's background time limit (30 minutes, 10 for a
// single-prompt -p run, at most 2 hours); a watched session states none.
func TestL3BackgroundTimeLimitOfUnattendedSession(t *testing.T) {
	e := setup(t, daemontest.Options{})
	f := e.d.Fake()
	f.SetSteps(fake.TextStep{Chunks: []string{"a"}}, fake.TextStep{Chunks: []string{"b"}}, fake.TextStep{Chunks: []string{"c"}})
	e.run(t, "one")
	if desc, _ := bashTool(t, f); strings.Contains(desc, "how long the command may run in the background") {
		t.Fatalf("a watched session states a background time limit:\n%s", desc)
	}
	if err := e.c.Do(ctx(t), "session.configure", map[string]any{"session_id": e.sid, "entrypoint": "sdk-cli"}, nil); err != nil {
		t.Fatal(err)
	}
	e.run(t, "two")
	desc, schema := bashTool(t, f)
	if !strings.Contains(desc, "`timeout` is how long the command may run in the background (default 1800000, max 7200000); at that limit it is stopped and you are re-invoked.") ||
		!strings.Contains(schema, "before it is stopped (default 1800000 ms, max 7200000 ms).") {
		t.Fatalf("unattended session:\n%s\n%s", desc, schema)
	}
	if err := e.c.Do(ctx(t), "session.configure", map[string]any{"session_id": e.sid, "print_single_shot": "true"}, nil); err != nil {
		t.Fatal(err)
	}
	e.run(t, "three")
	if desc, _ := bashTool(t, f); !strings.Contains(desc, "(default 600000, max 7200000)") {
		t.Fatalf("single-prompt -p session:\n%s", desc)
	}
}

// CLAUDE_CODE_DISABLE_BACKGROUND_TASKS (agents.disable_background_tasks):
// Bash offers no run_in_background and tool.background answers Claude
// Code's "Background tasks are disabled in this session."
func TestL3BackgroundTasksDisabled(t *testing.T) {
	e := setup(t, daemontest.Options{Configure: func(c *config.Config) {
		c.Permissions.Rules = []config.RuleConfig{{Tools: []string{"Bash"}, Effect: "allow"}}
		c.Agents.DisableBackgroundTasks = true
	}})
	f := e.d.Fake()
	f.SetSteps(
		fake.ToolCallStep{CallID: "sh", Tool: "Bash", Args: json.RawMessage(`{"command":"sleep 2; echo fg-done","run_in_background":true}`)},
		fake.TextStep{Chunks: []string{"done"}},
	)
	turnID := e.submit(t, "run it")
	waitForeground(t, e, e.sid) // run_in_background is ignored: a foreground run
	err := e.c.Do(ctx(t), "tool.background", map[string]any{"session_id": e.sid, "call_id": "sh"}, nil)
	if err == nil || !strings.Contains(err.Error(), "Background tasks are disabled in this session.") {
		t.Fatalf("tool.background = %v", err)
	}
	e.wait(t, turnID, "COMPLETED")
	desc, schema := bashTool(t, f)
	if strings.Contains(desc, "run_in_background") || strings.Contains(schema, "run_in_background") {
		t.Fatalf("run_in_background is offered:\n%s\n%s", desc, schema)
	}
	if text := requestText(f.Requests()[1]); !strings.Contains(text, "fg-done") {
		t.Fatalf("the command did not run in the foreground:\n%s", text)
	}
}

// moveExclusion runs SendMessage to a running subagent alpha whose
// command sleeps, in a case where Claude Code moves nothing: the
// answer has the plain queued sentence (no "Moved …", no "moved
// nothing …") and the command stays in the foreground. background
// starts alpha with run_in_background; otherwise it starts in the
// foreground and agent.background (Ctrl+B) moves it.
func moveExclusion(t *testing.T, background bool) {
	e := setup(t, daemontest.Options{Configure: func(c *config.Config) {
		c.Agents.UserDir = t.TempDir()
		c.Agents.DisableFork = true // run_in_background is honoured
		c.Permissions.Rules = []config.RuleConfig{{Tools: []string{"Bash"}, Effect: "allow"}}
	}})
	f := e.d.Fake()
	task, _ := json.Marshal(map[string]any{"description": "alpha", "prompt": "KID", "run_in_background": background})
	send, _ := json.Marshal(map[string]any{"to": "alpha", "text": "change of plan", "wake": false})
	f.SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "parent", Match: "^spawn$", Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{{ID: "c1", Name: "Agent", Args: task}}}, {Text: []string{"ok"}},
		}},
		{Name: "kid", Match: "^KID$", Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{{ID: "k1", Name: "Bash", Args: json.RawMessage(`{"command":": ; sleep 60; echo kid-done","timeout":120000}`)}}},
			{Text: []string{"kid read it"}},
		}},
		{Name: "tell", Match: "^tell$", Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{{ID: "s1", Name: "SendMessage", Args: send}}}, {Text: []string{"told"}},
		}},
		{Name: "notice", Match: "<task-notification>", Steps: []fake.ScriptStep{{Text: []string{"noted"}}}},
	}})
	spawn := e.submit(t, "spawn")
	var kid string
	deadline := time.Now().Add(20 * time.Second)
	for kid == "" {
		kids, err := e.d.App.SessionListFiltered(context.Background(), application.SessionFilter{ParentSessionID: e.sid, Kind: "subagent"})
		if err == nil && len(kids) == 1 {
			kid = kids[0].ID
		} else if time.Now().After(deadline) {
			t.Fatalf("children = %+v, %v", kids, err)
		} else {
			time.Sleep(20 * time.Millisecond)
		}
	}
	waitForeground(t, e, kid)
	if !background {
		if r, err := e.c.AgentBackground(ctx(t), kid); err != nil || !r.Moved {
			t.Fatalf("agent.background = %+v, %v", r, err)
		}
	}
	e.wait(t, spawn, "COMPLETED")
	e.wait(t, e.submit(t, "tell"), "COMPLETED")
	var got string
	for _, r := range f.Requests() {
		if s := requestText(r); strings.Contains(s, "Message queued for delivery to ") {
			got = s
		}
	}
	want := " at its next tool round. If it finishes first, it is resumed with the message and notifies again, so wait for that notification before resending."
	if !strings.Contains(got, want) || strings.Contains(got, "Moved 1") || strings.Contains(got, "moved nothing") {
		t.Fatalf("SendMessage result:\n%s", got)
	}
	time.Sleep(time.Second)
	if n := len(application.ProcsOf(e.d.App).ForegroundCalls(kid)); n != 1 {
		t.Fatalf("the subagent's foreground calls = %d, want 1 (nothing moves)", n)
	}
	_ = e.c.Do(ctx(t), "agent.cancel", map[string]any{"session_id": kid}, nil)
}

// MSG-03 exclusions, as Claude Code 2.1.339: a subagent that started in
// the foreground (moved to the background later) is not a target, and
// CLAUDE_CODE_SIMPLE or CLAUDE_CODE_DISABLE_ATTACHMENTS (any value;
// alias SXH_DISABLE_ATTACHMENTS) turns the move off.
func TestL3SendMessageMoveExclusions(t *testing.T) {
	t.Run("started in the foreground", func(t *testing.T) { moveExclusion(t, false) })
	t.Run("CLAUDE_CODE_SIMPLE", func(t *testing.T) {
		t.Setenv("CLAUDE_CODE_SIMPLE", "1")
		moveExclusion(t, true)
	})
	t.Run("CLAUDE_CODE_DISABLE_ATTACHMENTS", func(t *testing.T) {
		t.Setenv("CLAUDE_CODE_DISABLE_ATTACHMENTS", "1")
		moveExclusion(t, true)
	})
	t.Run("SXH_DISABLE_ATTACHMENTS", func(t *testing.T) {
		t.Setenv("SXH_DISABLE_ATTACHMENTS", "0") // Boolean("0") is true in Claude Code
		moveExclusion(t, true)
	})
}
