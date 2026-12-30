package settingskeys_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
	"github.com/sxh-io/sxh/pkg/client"
)

// reminderEnv is a daemon with one session for the total tokens
// reminder tests.
type reminderEnv struct {
	d   *daemontest.Daemon
	c   *client.Client
	sid string
}

func startReminder(t *testing.T, settings string) *reminderEnv {
	t.Helper()
	d := daemontest.Start(t, daemontest.Options{Configure: func(c *config.Config) {
		c.History.DefaultContextWindow = 200000
		c.SystemSettings = []byte(settings)
	}})
	ws := filepath.Join(d.Dir, "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	c := d.Client(t)
	ctx := context.Background()
	created, err := c.SessionCreate(ctx, "tokens", ws, "")
	if err != nil {
		t.Fatal(err)
	}
	sid := created["id"].(string)
	if _, err := c.SessionAttach(ctx, sid, "controller"); err != nil {
		t.Fatal(err)
	}
	return &reminderEnv{d: d, c: c, sid: sid}
}

func (e *reminderEnv) run(t *testing.T, input string) {
	t.Helper()
	tr, err := e.c.TurnSubmitWith(context.Background(), e.sid, input, client.SubmitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		got, err := e.d.App.TurnGet(context.Background(), e.sid, tr.ID)
		if err == nil && got.Status.String() == "COMPLETED" {
			return
		}
		if err == nil && (got.Status.String() == "FAILED" || got.Status.String() == "CANCELLED") {
			t.Fatalf("turn %s: %s %s", input, got.Status, got.Error)
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("turn %q did not complete", input)
}

// reminders returns the reminders of a request's messages, in order:
// "system:" and the line for one in a mid-conversation system message
// (the prompt's reminder, and the one after a tool batch).
func reminders(req providers.Request) []string {
	var out []string
	for _, m := range req.Messages {
		for _, b := range m.Blocks {
			tb, ok := b.(providers.TextBlock)
			if !ok || !strings.Contains(tb.Text, "<total_tokens>") {
				continue
			}
			if m.Role == providers.RoleSystem {
				for _, l := range strings.Split(tb.Text, "\n") {
					if strings.HasPrefix(l, "<total_tokens>") {
						out = append(out, "system:"+l)
					}
				}
				continue
			}
			out = append(out, tb.Text)
		}
	}
	return out
}

// reminderText is the reminder after a batch of tool results: in the
// system message that follows them (Claude Code 2.1.351, live
// 2026-12-20; before, sxh sent a <system-reminder> block after the
// results).
func reminderText(n string) string {
	return "system:<total_tokens>" + n + " tokens left</total_tokens>"
}

// promptReminder is the prompt's reminder, in the turn's system message
// (Claude Code 2.1.339, parity harness model/haiku).
func promptReminder(n string) string {
	return "system:<total_tokens>" + n + " tokens left</total_tokens>"
}

func toolThenText(textUsage providers.Usage) []fake.Step {
	return []fake.Step{
		fake.ToolCallStep{CallID: "c1", Tool: "Read", Args: json.RawMessage(`{"file_path":"missing.txt"}`),
			Usage: providers.Usage{InputTokens: 1000, OutputTokens: 10}},
		fake.TextStep{Chunks: []string{"done"}, Usage: textUsage},
	}
}

// padded-countdown: the system prompt shows the budget; the reminder
// after the prompt starts the countdown again from the budget, the one
// after a tool batch deducts the context grown since (input, cache and
// output tokens of the last call).
func TestTokensReminderPaddedCountdown(t *testing.T) {
	e := startReminder(t, `{"totalTokensReminder": "padded-countdown", "totalTokensReminderBudget": 1000000}`)
	f := e.d.Fake()
	f.SetSteps(toolThenText(providers.Usage{InputTokens: 1500})...)
	e.run(t, "first task")
	reqs := f.Requests()
	if len(reqs) != 2 {
		t.Fatalf("requests = %d", len(reqs))
	}
	if !strings.HasSuffix(strings.TrimSpace(reqs[0].System), "<total_tokens>1000000 tokens left</total_tokens>") {
		t.Fatalf("system prompt ends %q", reqs[0].System[max(0, len(reqs[0].System)-120):])
	}
	if got := reminders(reqs[0]); len(got) != 1 || got[0] != promptReminder("1000000") {
		t.Fatalf("after the prompt: %q", got)
	}
	if got := reminders(reqs[1]); len(got) != 2 || got[1] != reminderText("998990") {
		t.Fatalf("after the tool batch: %q", got)
	}
	// The next prompt starts the countdown again.
	f.SetSteps(toolThenText(providers.Usage{InputTokens: 3000})...)
	e.run(t, "second task")
	reqs = f.Requests()
	if got := reminders(reqs[len(reqs)-2]); got[len(got)-1] != promptReminder("1000000") {
		t.Fatalf("after the second prompt: %q", got)
	}
	// 1500 at the prompt, 1010 after the tool call: never more than the
	// last figure shown.
	if got := reminders(reqs[len(reqs)-1]); got[len(got)-1] != reminderText("1000000") {
		t.Fatalf("after the second tool batch: %q", got)
	}
}

// A call made again because the provider refused it as too long gets no
// second reminder after the tool results: with everything summarized the
// request has none (Claude Code 2.1.358, live, probes x1t and rf8 of
// 2026-12-30). A prompt's reminder is told again (probe ksr).
func TestTokensReminderOfACallMadeAgain(t *testing.T) {
	refused := fake.ErrorStep{Err: &providers.Error{Provider: "fake", Kind: providers.ErrBadRequest, StatusCode: 400,
		Msg: "prompt is too long: 210000 tokens > 200000 maximum"}}
	e := startReminder(t, `{"totalTokensReminder": "padded-countdown", "totalTokensReminderBudget": 1000000}`)
	f := e.d.Fake()
	steps := toolThenText(providers.Usage{InputTokens: 1500})
	f.SetSteps(steps[0], refused, fake.TextStep{Chunks: []string{"<summary>S</summary>"}}, steps[1])
	e.run(t, "first task")
	reqs := f.Requests()
	if got := reminders(reqs[len(reqs)-1]); len(reqs) != 4 || len(got) != 0 {
		t.Fatalf("%d requests; the call made again has %q", len(reqs), got)
	}
	f.SetSteps(refused, fake.TextStep{Chunks: []string{"<summary>S</summary>"}}, fake.TextStep{Chunks: []string{"done"}})
	e.run(t, "second task")
	reqs = f.Requests()
	if got := reminders(reqs[len(reqs)-1]); len(got) != 1 || got[0] != promptReminder("1000000") {
		t.Fatalf("after a prompt refused as too long: %q", got)
	}
}

// totalTokensReminderAfterUserTurn false: no reminder after the prompt,
// and the padded countdown runs over the whole session.
func TestTokensReminderAfterUserTurnOff(t *testing.T) {
	e := startReminder(t, `{"totalTokensReminder": "padded-countdown", "totalTokensReminderBudget": 1000000, "totalTokensReminderAfterUserTurn": false}`)
	f := e.d.Fake()
	f.SetSteps(toolThenText(providers.Usage{InputTokens: 1500})...)
	e.run(t, "first task")
	reqs := f.Requests()
	if got := reminders(reqs[0]); len(got) != 0 {
		t.Fatalf("reminder after the prompt: %q", got)
	}
	if got := reminders(reqs[1]); len(got) != 1 || got[0] != reminderText("998990") {
		t.Fatalf("after the tool batch: %q", got)
	}
	f.SetSteps(fake.ToolCallStep{CallID: "c2", Tool: "Read", Args: json.RawMessage(`{"file_path":"missing.txt"}`),
		Usage: providers.Usage{InputTokens: 5000, OutputTokens: 10}}, fake.TextStep{Chunks: []string{"done"}})
	e.run(t, "second task")
	reqs = f.Requests()
	if got := reminders(reqs[len(reqs)-1]); got[len(got)-1] != reminderText("994990") {
		t.Fatalf("after the second tool batch: %q", got)
	}
}

// countdown counts down the context window; infinite and fixed show
// their figure; the environment wins over the settings; a model other
// than Claude has no reminder by default.
func TestTokensReminderModes(t *testing.T) {
	e := startReminder(t, `{"totalTokensReminder": "countdown"}`)
	f := e.d.Fake()
	f.SetSteps(toolThenText(providers.Usage{})...)
	e.run(t, "count")
	reqs := f.Requests()
	if !strings.HasSuffix(strings.TrimSpace(reqs[0].System), "<total_tokens>200000 tokens left</total_tokens>") {
		t.Fatal("countdown: system prompt has no window")
	}
	if got := reminders(reqs[1]); got[len(got)-1] != reminderText("198990") {
		t.Fatalf("countdown after the tool batch: %q", got)
	}

	plain := startReminder(t, `{}`)
	pf := plain.d.Fake()
	pf.SetSteps(toolThenText(providers.Usage{})...)
	plain.run(t, "plain")
	for _, r := range pf.Requests() {
		if strings.Contains(r.System, "<total_tokens>") || len(reminders(r)) > 0 {
			t.Fatal("reminder sent to a model other than Claude by default")
		}
	}
	t.Setenv("SXH_TOTAL_TOKENS_REMINDER", "infinite")
	f.SetSteps(fake.TextStep{Chunks: []string{"ok"}})
	e.run(t, "inf")
	if got := reminders(f.Requests()[len(f.Requests())-1]); got[len(got)-1] != promptReminder("Infinite") {
		t.Fatalf("infinite: %q", got)
	}
	t.Setenv("SXH_TOTAL_TOKENS_REMINDER", "fixed")
	f.SetSteps(fake.TextStep{Chunks: []string{"ok"}})
	e.run(t, "fixed")
	if got := reminders(f.Requests()[len(f.Requests())-1]); got[len(got)-1] != promptReminder("5000000") {
		t.Fatalf("fixed: %q", got)
	}

	if application.TokensReminderText("padded-countdown", -4) != "<total_tokens>0 tokens left</total_tokens>" {
		t.Fatal("a negative figure is not shown as 0")
	}
}
