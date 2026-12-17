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

// D348-32 (Claude Code 2.1.351, live 2026-12-17, capture
// cc-2.1.351/r2-probe-dmn/branch-message-agent.txt): after /branch, a
// SendMessage to an agent the session started before the branch, by the
// id in the conversation, resumes the branch's own copy of that agent:
// no "No transcript found for agent ID", the answer comes back to the
// branch, and the original session and agent are left as they were.
func TestL3ForkMessagesItsCopyOfAnEarlierAgent(t *testing.T) {
	e := setup(t, daemontest.Options{Configure: func(c *config.Config) {
		c.Agents.UserDir = t.TempDir()
	}})
	f := e.d.Fake()
	task, _ := json.Marshal(map[string]any{"description": "alpha", "prompt": "KID", "run_in_background": true})
	rules := func(kid string) *fake.Script {
		send, _ := json.Marshal(map[string]any{"to": kid, "message": "hi again", "summary": "ping alpha"})
		return &fake.Script{Rules: []fake.Rule{
			{Name: "parent", Match: "^spawn$", Steps: []fake.ScriptStep{
				{ToolCalls: []fake.ToolCall{{ID: "c1", Name: "Agent", Args: task}}}, {Text: []string{"ok"}},
			}},
			{Name: "kid", Match: "^KID$", Steps: []fake.ScriptStep{{Text: []string{"kid first"}}}},
			{Name: "kid again", Match: "hi again", Steps: []fake.ScriptStep{{Text: []string{"kid second"}}}},
			{Name: "again", Match: "^again$", Steps: []fake.ScriptStep{
				{ToolCalls: []fake.ToolCall{{ID: "s1", Name: "SendMessage", Args: send}}}, {Text: []string{"sent"}},
			}},
			{Name: "notice", Match: "<task-notification>", Steps: []fake.ScriptStep{{Text: []string{"noted"}}}, Then: "repeat_last"},
		}}
	}
	f.SetScript(rules(""))
	e.wait(t, e.submit(t, "spawn"), "COMPLETED")
	app := e.d.App
	kids, err := app.SessionListFiltered(context.Background(), application.SessionFilter{ParentSessionID: e.sid, Kind: "subagent"})
	if err != nil || len(kids) != 1 {
		t.Fatalf("children = %+v, %v", kids, err)
	}
	kid := kids[0].ID
	waitFor(t, "the first notice", func() bool {
		for _, r := range f.Requests() {
			if strings.Contains(requestText(r), "kid first") && !strings.Contains(requestText(r), "KID\n") {
				return true
			}
		}
		return false
	})
	waitIdle(t, e, e.sid)
	f.SetScript(rules(kid))
	orig := e.sid
	fork, err := e.c.SessionFork(ctx(t), orig, client.ForkOptions{})
	if err != nil {
		t.Fatal(err)
	}
	copies, err := app.SessionListFiltered(context.Background(), application.SessionFilter{ParentSessionID: fork.ID, Kind: "subagent"})
	if err != nil || len(copies) != 1 || copies[0].ID == kid || copies[0].Metadata[application.MetaForkedFromAgent] != kid {
		t.Fatalf("the fork's agents = %+v, %v", copies, err)
	}
	e.sid = fork.ID
	e.attach(t)
	e.wait(t, e.submit(t, "again"), "COMPLETED")
	waitFor(t, "the answer in the fork", func() bool {
		for _, r := range f.Requests() {
			if s := requestText(r); strings.Contains(s, "kid second") && strings.Contains(s, "again") {
				return true
			}
		}
		return false
	})
	for _, r := range f.Requests() {
		s := requestText(r)
		if strings.Contains(s, "No transcript found") {
			t.Fatalf("SendMessage failed:\n%s", s)
		}
		if strings.Contains(s, "kid second") && !strings.Contains(s, "again") && !strings.Contains(s, "hi again") {
			t.Fatalf("the original session got the copy's answer:\n%s", s)
		}
	}
	// The original agent did not run again.
	var asked int
	for _, r := range f.Requests() {
		if strings.Contains(requestText(r), "hi again") && !strings.Contains(requestText(r), "kid second") {
			asked++
		}
	}
	if kidNow, err := app.SessionGet(context.Background(), kid); err != nil || kidNow.ParentSessionID != orig {
		t.Fatalf("original agent: %+v %v", kidNow, err)
	}
	if asked == 0 {
		t.Fatal("no agent got the message")
	}
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func waitIdle(t *testing.T, e *env, sid string) {
	t.Helper()
	waitFor(t, "an idle session", func() bool {
		s, err := e.d.App.SessionGet(context.Background(), sid)
		return err == nil && s.CurrentTurnID == ""
	})
}
