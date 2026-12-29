package anthropic

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"sync"
	"testing"

	"github.com/sxh-io/sxh/internal/netx"
	"github.com/sxh-io/sxh/internal/providers"
)

// OWN-122: CLAUDE_CODE_RETRY_GROUP_HEADER adds anthropic-retry-group-id,
// a UUID that the tries of one request share and that the next request
// changes (Claude Code 2.1.358, live: three tries answered 529 carried
// one value). Off by default.
func TestRetryGroupHeader(t *testing.T) {
	var mu sync.Mutex
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		mu.Lock()
		got = append(got, r.Header.Get(providers.RetryGroupHeader))
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, okSSE)
	}))
	defer srv.Close()
	a := New(Options{BaseURL: srv.URL, Model: "claude-opus-4-7", Client: srv.Client()})
	req := providers.Request{Messages: []providers.Message{{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.TextBlock{Text: "hi"}}}}}
	call := func(ctx context.Context) {
		t.Helper()
		stream, err := a.CreateResponse(ctx, req)
		if err != nil {
			t.Fatal(err)
		}
		stream.Close()
	}
	call(context.Background())
	if got[0] != "" {
		t.Fatalf("header without the variable: %q", got[0])
	}
	e, _ := netx.NewEnvs(netx.Config{}, func(string) (string, bool) { return "", false }, nil).For([]netx.EnvLayer{{Label: "test", Values: map[string]string{providers.EnvRetryGroupHeader: "1"}}})
	on := netx.WithEnv(context.Background(), e)
	try := providers.WithRetryGroup(on)
	call(try)
	call(try) // a retry of the same request
	call(providers.WithRetryGroup(on))
	call(on) // a caller that does not retry
	uuid := regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	for _, id := range got[1:] {
		if !uuid.MatchString(id) {
			t.Fatalf("not a UUID: %q", id)
		}
	}
	if got[1] != got[2] || got[3] == got[1] || got[4] == got[3] || got[4] == got[1] {
		t.Fatalf("groups %q", got[1:])
	}
}

// OWN-122: the first reminder of a prompt's "@" mentions is a user
// message of its own on the wire, a plain string, before the message
// with the rest and the prompt (Claude Code 2.1.358, live, parity runs
// oddcli/at-file and oddcli2/at-two). Other user messages in a row
// still join.
func TestMentionReminderStaysApart(t *testing.T) {
	var body struct {
		Messages []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &body)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, okSSE)
	}))
	defer srv.Close()
	a := New(Options{BaseURL: srv.URL, Model: "claude-opus-4-7", Client: srv.Client()})
	text := func(s string) []providers.ContentBlock { return []providers.ContentBlock{providers.TextBlock{Text: s}} }
	req := providers.Request{Messages: []providers.Message{
		{Role: providers.RoleUser, Blocks: text("<system-reminder>\nCalled the Read tool\n</system-reminder>"), Apart: true},
		{Role: providers.RoleUser, Blocks: text("<system-reminder>\nResult\n</system-reminder>\n")},
		{Role: providers.RoleUser, Blocks: text("read @notes.txt")},
	}}
	stream, err := a.CreateResponse(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	stream.Close()
	if len(body.Messages) != 2 || string(body.Messages[0].Content) != `"\u003csystem-reminder\u003e\nCalled the Read tool\n\u003c/system-reminder\u003e"` && string(body.Messages[0].Content) != `"<system-reminder>\nCalled the Read tool\n</system-reminder>"` {
		t.Fatalf("messages %d: %s", len(body.Messages), body.Messages[0].Content)
	}
	var blocks []struct{ Text string }
	if err := json.Unmarshal(body.Messages[1].Content, &blocks); err != nil || len(blocks) != 2 || blocks[1].Text != "read @notes.txt" {
		t.Fatalf("second message %s (%v)", body.Messages[1].Content, err)
	}
}
