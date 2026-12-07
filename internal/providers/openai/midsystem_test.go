package openai

import (
	"encoding/json"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
)

// CACHE-12: a mid-conversation system message goes to an
// OpenAI-compatible server as a system reminder in the user message
// before it, as Claude Code sends it to a model that does not take
// system messages inside the conversation; the system prompt stays the
// only system message.
func TestMidConversationSystemAsReminder(t *testing.T) {
	var got map[string]any
	srv := serveSSE(t, "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n", &got)
	text := func(r providers.Role, s string) providers.Message {
		return providers.Message{Role: r, Blocks: []providers.ContentBlock{providers.TextBlock{Text: s}}}
	}
	req := providers.Request{System: "You are sxh.", Messages: []providers.Message{
		text(providers.RoleUser, "go"), text(providers.RoleSystem, "# Environment"),
	}}
	runStream(t, srv, req)
	raw, _ := json.Marshal(got["messages"])
	want, _ := json.Marshal([]map[string]string{
		{"content": "You are sxh.", "role": "system"},
		{"content": "go\n" + providers.SystemReminder("# Environment"), "role": "user"},
	})
	if string(raw) != string(want) {
		t.Fatalf("messages:\n%s\nwant\n%s", raw, want)
	}
}
