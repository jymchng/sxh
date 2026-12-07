package agent

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
)

// roles renders the messages of a request as role:first-line.
func roles(msgs []providers.Message) string {
	var out []string
	for _, m := range msgs {
		line := string(m.Role)
		if m.Role == providers.RoleSystem {
			line += ":" + m.Text()
		}
		out = append(out, line)
	}
	return strings.Join(out, " | ")
}

// CACHE-12: notices go in one mid-conversation system message after the
// message they follow, in their order, stored as api_system items; what
// is unchanged is not announced again; what the history view no longer
// holds (a compaction) is.
func TestNoticesAsMidConversationSystemMessages(t *testing.T) {
	env := newP0Env(t)
	f := fake.New("fake-1")
	f.SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "one", Match: "first", Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{{ID: "a", Name: "list_directory", Args: json.RawMessage(`{"path":"."}`)}}},
			{Text: []string{"done one"}},
		}},
		{Name: "two", Match: "second", Steps: []fake.ScriptStep{{Text: []string{"done two"}}}},
		{Name: "three", Match: "third", Steps: []fake.ScriptStep{{Text: []string{"done three"}}}},
	}})
	date := "2026-12-07"
	compacted := false
	notice := func(kind string, order int, value func() string) Notice {
		return Notice{Kind: kind, Order: order, Build: func(_ context.Context, _ TurnInfo, announced string) (string, string, error) {
			if v := value(); v != announced {
				return kind + " " + v, v, nil
			}
			return "", announced, nil
		}}
	}
	hooks := &Hooks{
		// Registered out of order: Order places them.
		Notices: []Notice{
			notice("date", NoticeOrderDate, func() string { return date }),
			notice("env", NoticeOrderEnvironment, func() string { return "linux" }),
		},
		HistoryViews: []HistoryView{func(_ context.Context, _ string, items []conversation.Item) ([]conversation.Item, error) {
			if !compacted {
				return items, nil
			}
			var out []conversation.Item
			for _, it := range items {
				if it.Type == conversation.UserMessage {
					out = append(out, it)
				}
			}
			return out, nil
		}},
	}
	loop := env.loop(f, Config{Hooks: hooks, MaxIterations: 8})

	env.store.addUser(t, "trn_1", "first")
	if _, err := loop.Run(context.Background(), env.turn("trn_1")); err != nil {
		t.Fatal(err)
	}
	reqs := f.Requests()
	if got := roles(reqs[0].Messages); got != "user | system:env linux\n\ndate 2026-12-07" {
		t.Fatalf("first request: %s", got)
	}
	if got := roles(reqs[1].Messages); got != "user | system:env linux\n\ndate 2026-12-07 | assistant | tool" {
		t.Fatalf("tool loop: %s", got)
	}

	date = "2026-12-08"
	env.store.addUser(t, "trn_2", "second")
	if _, err := loop.Run(context.Background(), env.turn("trn_2")); err != nil {
		t.Fatal(err)
	}
	reqs = f.Requests()
	if got := roles(reqs[2].Messages); !strings.HasSuffix(got, "| assistant | user | system:date 2026-12-08") {
		t.Fatalf("changed date: %s", got)
	}
	var stored []string
	for _, it := range env.store.snapshot() {
		if it.Type == conversation.APISystem {
			var c struct{ Kind, Text, State string }
			_ = it.Decode(&c)
			stored = append(stored, c.Kind+"="+c.State)
		}
	}
	if strings.Join(stored, ",") != "env=linux,date=2026-12-07,date=2026-12-08" {
		t.Fatalf("api_system items = %v", stored)
	}

	compacted = true
	env.store.addUser(t, "trn_3", "third")
	if _, err := loop.Run(context.Background(), env.turn("trn_3")); err != nil {
		t.Fatal(err)
	}
	reqs = f.Requests()
	if got := roles(reqs[3].Messages); got != "user | user | user | system:env linux\n\ndate 2026-12-08" {
		t.Fatalf("after compaction: %s", got)
	}
}
