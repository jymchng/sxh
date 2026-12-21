package anthropic

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
)

// Claude Code 2.1.353 never sends two user messages in a row: the
// prompt of a turn that failed before any answer and the next prompt go
// as one message, the earlier texts ending in a newline (harness runs
// step5/ok-then-403: [{"parity sdk bad: two\n"}, {"parity sdk bad:
// three"}]).
func TestAdjacentUserMessagesJoin(t *testing.T) {
	var got struct {
		Messages []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &got)
		writeJSON(w, 200, nsMessage)
	}))
	defer srv.Close()
	text := func(role providers.Role, s string) providers.Message {
		return providers.Message{Role: role, Blocks: []providers.ContentBlock{providers.TextBlock{Text: s}}}
	}
	a := New(Options{BaseURL: srv.URL, APIKey: "ak-test", Model: "claude-opus-5-5", Client: srv.Client()})
	st, err := a.CreateResponse(context.Background(), providers.Request{NonStreaming: true, Messages: []providers.Message{
		text(providers.RoleUser, "quick: one"), text(providers.RoleAssistant, "Quick answer."),
		text(providers.RoleUser, "bad: two"), text(providers.RoleUser, "bad: three"),
	}})
	if err != nil {
		t.Fatal(err)
	}
	st.Close()
	if len(got.Messages) != 3 || got.Messages[2].Role != "user" {
		t.Fatalf("messages = %+v", got.Messages)
	}
	var last []struct {
		Text string `json:"text"`
	}
	_ = json.Unmarshal(got.Messages[2].Content, &last)
	if len(last) != 2 || last[0].Text != "bad: two\n" || last[1].Text != "bad: three" {
		t.Errorf("last message = %s", got.Messages[2].Content)
	}
	var first any
	_ = json.Unmarshal(got.Messages[0].Content, &first)
	if s, ok := first.(string); !ok || s != "quick: one" {
		t.Errorf("first message = %s", got.Messages[0].Content)
	}
}

// No newline at a seam before a <system-reminder> block (Claude Code
// 2.1.353's last repair request: ["parity sdk bad: two",
// "<system-reminder>\n…", "parity sdk bad: three"], harness run
// step5/ok-then-400).
func TestAdjacentUserMessagesJoinBeforeAReminder(t *testing.T) {
	var got struct {
		Messages []struct {
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &got)
		writeJSON(w, 200, nsMessage)
	}))
	defer srv.Close()
	a := New(Options{BaseURL: srv.URL, APIKey: "ak-test", Model: "claude-opus-5-5", Client: srv.Client()})
	st, err := a.CreateResponse(context.Background(), providers.Request{NonStreaming: true, Messages: []providers.Message{
		{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.TextBlock{Text: "bad: two"}}},
		{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.TextBlock{Text: "<system-reminder>\nnote\n</system-reminder>\n"}, providers.TextBlock{Text: "bad: three"}}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	st.Close()
	var blocks []struct {
		Text string `json:"text"`
	}
	if len(got.Messages) != 1 || json.Unmarshal(got.Messages[0].Content, &blocks) != nil || len(blocks) != 3 || blocks[0].Text != "bad: two" {
		t.Fatalf("messages = %+v", got.Messages)
	}
}
