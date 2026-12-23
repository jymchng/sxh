package agents_test

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
)

var forwardedWord = regexp.MustCompile(`(?s)^<system-reminder id="([0-9a-f]{16})">\n(What the user said to the coordinator session|Background recorded in the coordinator session) that started this agent, .*your task is the prompt that follows\):\n  (.*)\n</system-reminder id="([0-9a-f]{16})">\n?$`)

// forwarded are the words a request forwards, marked "user" or
// "unknown", message by message ("/" between two).
func forwarded(t *testing.T, r providers.Request) string {
	t.Helper()
	var out []string
	for _, m := range r.Messages {
		var in []string
		for _, b := range m.Blocks {
			tb, ok := b.(providers.TextBlock)
			if !ok {
				continue
			}
			g := forwardedWord.FindStringSubmatch(tb.Text)
			if g == nil {
				continue
			}
			if g[1] != g[4] {
				t.Fatalf("ids differ: %q", tb.Text)
			}
			who := "user"
			if strings.HasPrefix(g[2], "Background") {
				who = "unknown"
			}
			in = append(in, who+": "+g[3])
		}
		if len(in) > 0 {
			out = append(out, strings.Join(in, ", "))
		}
	}
	return strings.Join(out, " / ")
}

// In auto mode a subagent reads what the user typed in the conversation
// that started it, and reads it again when a message starts it again;
// under -p the author is not known (Claude Code 2.1.354, live, captures
// cc-2.1.354/told/forwarded-words).
func TestUserWordsReachSubagentsInAutoMode(t *testing.T) {
	h := start(t, func(c *config.Config) {
		c.Agents.DisableSubagentHandback = true
		c.Permissions.Rules = append([]config.RuleConfig{{Tools: []string{"Agent", "SendMessage"}, Effect: "allow"}}, c.Permissions.Rules...)
	})
	long := strings.Repeat("abcdefghi ", 590) // 5900 characters
	args, _ := json.Marshal(map[string]any{"description": "help", "prompt": "FWCHILD go", "subagent_type": "general-purpose", "name": "helper"})
	helper := fake.ToolCall{ID: "c1", Name: "Agent", Args: args}
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "safety check", Match: "<transcript>", Then: "repeat_last", Steps: []fake.ScriptStep{text("<severity>0</severity>")}},
		{Name: "spawn", Match: "^spawn$", Then: "repeat_last", Steps: []fake.ScriptStep{calls(helper), text("started")}},
		{Name: "send", Match: "^again$", Steps: []fake.ScriptStep{calls(sendCall("c2", "helper", "FWCHILD more", nil)), text("sent")}},
		{Name: "child", Match: "FWCHILD", Then: "repeat_last", Steps: []fake.ScriptStep{text("done")}},
		{Name: "rest", Match: ".*", Then: "repeat_last", Steps: []fake.ScriptStep{text("ok")}},
	}})
	auto := func(sid string) string {
		if err := h.c.Do(context.Background(), "session.configure", map[string]any{"session_id": sid, "permission_mode": "auto"}, nil); err != nil {
			t.Fatal(err)
		}
		return sid
	}
	type step struct {
		in   string
		want string
	}
	for _, c := range []struct {
		name  string
		sid   string
		steps []step
	}{
		{"terminal", auto(h.session("a", "admin")), []step{{"line one\nline two", ""}, {"spawn", "user: line one\n  line two, user: spawn"},
			{"again", "user: line one\n  line two, user: spawn / user: line one\n  line two, user: spawn, user: again"}}},
		{"too long", auto(h.session("b", "admin")), []step{{long, ""}, {strings.Repeat("x", 99), ""}, {"spawn",
			"unknown: Earlier messages of this conversation are not shown here, and they may limit what follows., user: " + strings.Repeat("x", 99) + ", user: spawn"}}},
		{"print", auto(h.headlessSession("c", "admin")), []step{{"spawn", "unknown: spawn"}}},
		{"default mode", h.session("d", "admin"), []step{{"spawn", ""}}},
	} {
		spawned := 0
		for _, s := range c.steps {
			before := len(h.d.Fake().RequestsFor("child"))
			h.waitTurn(c.sid, h.submit(c.sid, s.in), "COMPLETED")
			if s.in != "spawn" && s.in != "again" {
				continue
			}
			h.eventually("the agent's request", func() bool { return len(h.d.Fake().RequestsFor("child")) > before })
			got := forwarded(t, h.d.Fake().RequestsFor("child")[before])
			if got != s.want {
				t.Errorf("%s, %.20q:\n got %q\nwant %q", c.name, s.in, got, s.want)
			}
			spawned++
			h.waitNotices(c.sid, spawned)
		}
	}
}
