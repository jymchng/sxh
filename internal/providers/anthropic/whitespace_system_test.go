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

// Claude Code 2.1.353 (D353-27): "Every turn failed with a 400 error
// when the system prompt was only whitespace". The API refuses a text
// block of white space; 2.1.353 leaves the block out (capture
// cc-2.1.353/whitespace-system: --system-prompt "   " sends no block
// for it). sxh sent it as it was.
func TestWhitespaceSystemBlockIsNotSent(t *testing.T) {
	for _, c := range []struct {
		name   string
		system string
		blocks []providers.SystemBlock
		want   []string
	}{
		{name: "only white space", system: "   ", want: nil},
		{name: "new lines", system: " \n\t\n", want: nil},
		{name: "white space, then a part", system: "   \n\n# Memory\n\nNotes.",
			blocks: []providers.SystemBlock{{Text: "   ", Cache: true}, {Text: "\n\n# Memory\n\nNotes.", Cache: true}},
			want:   []string{"\n\n# Memory\n\nNotes."}},
		{name: "a part, then white space", system: "Be brief.\n \n",
			blocks: []providers.SystemBlock{{Text: "Be brief.", Cache: true}, {Text: "\n \n", Cache: true}},
			want:   []string{"Be brief."}},
		{name: "text", system: "Be brief.", want: []string{"Be brief."}},
	} {
		t.Run(c.name, func(t *testing.T) {
			var body struct {
				System []struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"system"`
			}
			sent := false
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				b, _ := io.ReadAll(r.Body)
				if !sent {
					sent = true
					if err := json.Unmarshal(b, &body); err != nil {
						t.Errorf("body: %v", err)
					}
				}
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"m\",\"usage\":{\"input_tokens\":1}}}\n\n"+
					"event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":1}}\n\n"+
					"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
			}))
			defer srv.Close()
			a := New(Options{BaseURL: srv.URL, APIKey: "ak-test", Model: "claude-test", Client: srv.Client()})
			stream, err := a.CreateResponse(context.Background(), providers.Request{
				System: c.system, SystemBlocks: c.blocks,
				Cache:    providers.PromptCache{On: true},
				Messages: []providers.Message{{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.TextBlock{Text: "go"}}}},
			})
			if err != nil {
				t.Fatal(err)
			}
			_ = stream.Close()
			var got []string
			for _, b := range body.System {
				got = append(got, b.Text)
			}
			if len(got) != len(c.want) {
				t.Fatalf("system = %q, want %q", got, c.want)
			}
			for i := range got {
				if got[i] != c.want[i] {
					t.Errorf("system[%d] = %q, want %q", i, got[i], c.want[i])
				}
			}
		})
	}
}
