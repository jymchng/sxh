package agents_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
	"github.com/sxh-io/sxh/pkg/client"
)

// harness bundles a test daemon, an admin client and a workspace.
type harness struct {
	t       *testing.T
	d       *daemontest.Daemon
	c       *client.Client
	ws      string
	userDir string
	ctx     context.Context
}

func start(t *testing.T, configure ...func(*config.Config)) *harness {
	t.Helper()
	userDir := t.TempDir() // hermetic: never read ~/.config/sxh/agents
	d := daemontest.Start(t, daemontest.Options{Configure: func(c *config.Config) {
		c.Agents.UserDir = userDir
		for _, f := range configure {
			f(c)
		}
	}})
	ws := filepath.Join(d.Dir, "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	h := &harness{t: t, d: d, ws: ws, userDir: userDir, ctx: context.Background()}
	h.c = d.Client(t, client.Options{ClientID: "owner"})
	return h
}

// session creates a session and attaches the harness client with role.
func (h *harness) session(name, role string) string {
	h.t.Helper()
	created, err := h.c.SessionCreate(h.ctx, name, h.ws, "")
	if err != nil {
		h.t.Fatal(err)
	}
	id := created["id"].(string)
	if _, err := h.c.SessionAttach(h.ctx, id, role); err != nil {
		h.t.Fatal(err)
	}
	return id
}

// headlessSession creates a session driven as by -p (entrypoint
// sdk-cli): Claude Code 2.1.337 offers run_in_background there, and a
// call may run a subagent in the foreground. In an interactive session
// every subagent runs in the background.
func (h *harness) headlessSession(name, role string) string {
	h.t.Helper()
	id := h.session(name, role)
	if err := h.c.Do(h.ctx, "session.configure", map[string]any{"session_id": id, "entrypoint": "sdk-cli"}, nil); err != nil {
		h.t.Fatal(err)
	}
	return id
}

func (h *harness) submit(sessionID, input string) string {
	h.t.Helper()
	tr, err := h.c.TurnSubmitWith(h.ctx, sessionID, input, client.SubmitOptions{})
	if err != nil {
		h.t.Fatal(err)
	}
	return tr.ID
}

// waitTurn waits for a turn to reach one of the statuses.
func (h *harness) waitTurn(sessionID, turnID string, want ...string) string {
	h.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	last := ""
	for time.Now().Before(deadline) {
		tr, err := h.d.App.TurnGet(h.ctx, sessionID, turnID)
		if err == nil {
			last = tr.Status.String()
			for _, w := range want {
				if last == w {
					return last
				}
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	h.t.Fatalf("turn %s of %s: status %s, want %v", turnID, sessionID, last, want)
	return ""
}

// eventually polls cond until it holds.
func (h *harness) eventually(what string, cond func() bool) {
	h.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	h.t.Fatalf("timed out waiting for %s", what)
}

// req waits for the fake's i-th request of a rule and returns it:
// subagents of an interactive session run in the background (Claude
// Code 2.1.337), so a child's request may follow the parent's turn.
func (h *harness) req(rule string, i int) providers.Request {
	h.t.Helper()
	h.eventually(fmt.Sprintf("request %d of %s", i, rule), func() bool { return len(h.d.Fake().RequestsFor(rule)) > i })
	return h.d.Fake().RequestsFor(rule)[i]
}

// events returns the durable events of a session of the given types.
func (h *harness) events(sessionID string, types ...string) []events.Envelope {
	h.t.Helper()
	envs, err := h.d.App.EventsReplay(h.ctx, sessionID, 0, 10000, types)
	if err != nil {
		h.t.Fatal(err)
	}
	return envs
}

func payload(env events.Envelope) map[string]any {
	var m map[string]any
	_ = json.Unmarshal(env.Payload, &m)
	return m
}

// children returns the subagent children of a session.
func (h *harness) children(sessionID string) []string {
	h.t.Helper()
	list, err := h.d.App.SessionListFiltered(h.ctx, sessionListFilter(sessionID))
	if err != nil {
		h.t.Fatal(err)
	}
	out := make([]string, 0, len(list))
	for _, s := range list {
		out = append(out, s.ID)
	}
	return out
}

func taskCall(id, description, prompt string, background bool) fake.ToolCall {
	args, _ := json.Marshal(map[string]any{"description": description, "prompt": prompt, "run_in_background": background})
	return fake.ToolCall{ID: id, Name: "Agent", Args: args}
}

func sendCall(id, to, text string, wake *bool) fake.ToolCall {
	m := map[string]any{"to": to, "text": text}
	if wake != nil {
		m["wake"] = *wake
	}
	args, _ := json.Marshal(m)
	return fake.ToolCall{ID: id, Name: "SendMessage", Args: args}
}

func text(s ...string) fake.ScriptStep { return fake.ScriptStep{Text: s} }

func calls(c ...fake.ToolCall) fake.ScriptStep { return fake.ScriptStep{ToolCalls: c} }

// requestsContaining returns the fake's requests whose last user text
// contains s.
func requestsWithText(f *fake.Fake, s string) []providers.Request {
	var out []providers.Request
	for _, r := range f.Requests() {
		for _, m := range r.Messages {
			if strings.Contains(m.Text(), s) {
				out = append(out, r)
				break
			}
		}
	}
	return out
}

func boolp(b bool) *bool { return &b }

func sessionListFilter(parent string) application.SessionFilter {
	return application.SessionFilter{ParentSessionID: parent, Kind: "subagent"}
}

// toolResultText concatenates the tool results of a message.
func toolResultText(m providers.Message) string {
	var b strings.Builder
	for _, bl := range m.Blocks {
		if r, ok := bl.(providers.ToolResultBlock); ok {
			b.WriteString(r.Content)
			b.WriteString("\n")
		}
	}
	return b.String()
}

// lastTurn returns the id of a session's most recent turn.
func (h *harness) lastTurn(sessionID string) string {
	h.t.Helper()
	list, err := h.d.App.TurnList(h.ctx, sessionID, 1)
	if err != nil || len(list) == 0 {
		h.t.Fatalf("turns of %s: %v", sessionID, err)
	}
	return list[0].ID
}

// items returns a session's conversation items.
func (h *harness) items(sessionID string) []*conversation.Item {
	h.t.Helper()
	list, err := h.d.App.ConversationList(h.ctx, sessionID, 0, 10000)
	if err != nil {
		h.t.Fatal(err)
	}
	return list
}

// waitNotices waits until the session has n subagent completion notices
// and nothing queued or running: the notices were delivered.
func (h *harness) waitNotices(sessionID string, n int) {
	h.t.Helper()
	h.eventually("notices delivered", func() bool {
		if q, err := h.d.App.TurnQueueList(h.ctx, sessionID); err != nil || len(q) > 0 {
			return false
		}
		got := 0
		turns, _ := h.d.App.TurnList(h.ctx, sessionID, 50)
		for _, t := range turns {
			if t.Metadata[application.MetaTrigger] == application.TriggerTaskNotification {
				got++
			}
			if !t.Status.Terminal() {
				return false
			}
		}
		return got == n
	})
}

// conversationOf is a request's messages without the mid-conversation
// system messages (the environment, model and date notices).
func conversationOf(req providers.Request) []providers.Message {
	var out []providers.Message
	for _, m := range req.Messages {
		if m.Role != providers.RoleSystem {
			out = append(out, m)
		}
	}
	return out
}

// requestText is the text of a request: its system prompt and the text
// of every message.
func requestText(r providers.Request) string {
	var b strings.Builder
	b.WriteString(r.System)
	for _, m := range r.Messages {
		b.WriteString("\n" + m.Text())
	}
	return b.String()
}
