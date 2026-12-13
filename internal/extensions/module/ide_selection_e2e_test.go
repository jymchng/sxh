package extmodule_test

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/mcp/mcptest"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/settings"
	"github.com/sxh-io/sxh/pkg/client"
)

// TestIDESelection (knowledge 01:104; Claude Code 2.1.346 live,
// captures/cc-2.1.346/ide-selection): the "ide" server's
// selection_changed and at_mentioned notifications reach the session's
// clients as ide.selection_changed (1-based line_start; the line count
// one less when the selection ends at character 0) and ide.at_mentioned
// (1-based); a prompt sent with ide_selection gets Claude Code's
// selected_lines_in_ide or opened_file_in_ide as a system note after it,
// and the selection a transcript row; a file a Read deny rule covers
// gives neither.
func TestIDESelection(t *testing.T) {
	user := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(user, []byte(`{"permissions": {"deny": ["Read(**/secret.txt)"]}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv(settings.EnvUserFile, user)
	editor := mcptest.NewServer()
	sse := httptest.NewServer(editor.SSEHandler())
	t.Cleanup(sse.Close)
	e := newEnv(t, envOpts{configure: func(c *config.Config) {
		c.MCP.Servers = map[string]config.MCPServer{"ide": {Type: "sse", URL: sse.URL + "/sse"}}
	}})
	ctx := context.Background()
	caps, err := e.c.Capabilities(ctx)
	if err != nil || !slices.Contains(caps.Features, "ide_selection") {
		t.Fatalf("ide_selection is not advertised: %v", err)
	}
	sid := e.session(e.c, "controller")
	if st, err := e.c.MCPRestart(ctx, sid, "ide"); err != nil || st.Status != "connected" {
		t.Fatalf("ide server = %+v, %v", st, err)
	}
	stream, err := e.c.Subscribe(ctx, sid, 0, 256)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Unsubscribe()
	next := func(typ string) map[string]any {
		t.Helper()
		deadline := time.After(10 * time.Second)
		for {
			select {
			case env, ok := <-stream.C:
				if !ok {
					t.Fatal("stream closed")
				}
				if env.Type != typ {
					continue
				}
				var p map[string]any
				_ = json.Unmarshal(env.Payload, &p)
				return p
			case <-deadline:
				t.Fatalf("no %s event", typ)
			}
		}
	}
	notify := func(method string, params any) {
		t.Helper()
		waitFor(t, "the editor's stream", func() bool { return editor.Notify(method, params) })
	}

	a := filepath.Join(e.ws, "a.txt")
	notify("selection_changed", map[string]any{
		"selection": map[string]any{"start": map[string]int{"line": 1, "character": 0}, "end": map[string]int{"line": 3, "character": 0}},
		"text":      "beta\ngamma\n", "filePath": a,
	})
	p := next("ide.selection_changed")
	if p["file_path"] != a || p["text"] != "beta\ngamma\n" || p["line_start"] != 2.0 || p["line_count"] != 2.0 {
		t.Fatalf("selection event %v", p)
	}
	notify("selection_changed", map[string]any{"selection": map[string]any{"start": map[string]int{"line": 0}}, "text": "x", "filePath": a})
	notify("at_mentioned", map[string]any{"filePath": a, "lineStart": 2, "lineEnd": 4})
	if p := next("ide.at_mentioned"); p["file_path"] != a || p["line_start"] != 3.0 || p["line_end"] != 5.0 {
		t.Fatalf("at_mentioned event %v (a selection without an end must be ignored)", p)
	}

	e.d.Fake().SetScript(&fake.Script{Fallback: &fake.Rule{Steps: []fake.ScriptStep{{Text: []string{"ok"}}}, Then: "repeat_last"}})
	submit := func(prompt string, sel map[string]any) []providers.Message {
		t.Helper()
		var tr client.Turn
		if err := e.c.Do(ctx, "turn.submit", map[string]any{"session_id": sid, "input": prompt, "ide_selection": sel}, &tr); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "the turn", func() bool {
			var got client.Turn
			return e.c.Do(ctx, "turn.get", map[string]any{"session_id": sid, "turn_id": tr.ID}, &got) == nil && got.Status == "COMPLETED"
		})
		reqs := e.d.Fake().Requests()
		return reqs[len(reqs)-1].Messages
	}
	systemAfter := func(msgs []providers.Message, prompt string) string {
		t.Helper()
		for i, m := range msgs {
			if m.Role != providers.RoleUser || !strings.Contains(textOf(m), prompt) {
				continue
			}
			if i+1 < len(msgs) && msgs[i+1].Role == providers.RoleSystem {
				return textOf(msgs[i+1])
			}
			return ""
		}
		t.Fatalf("prompt %q not sent", prompt)
		return ""
	}

	msgs := submit("explain", map[string]any{"file_path": a, "text": "beta\ngamma\n", "line_start": 2, "line_count": 2, "ide_name": "Visual Studio Code"})
	want := "The user selected the lines 2 to 3 from " + a + ":\nbeta\ngamma\n\n\nThis may or may not be related to the current task."
	if got := systemAfter(msgs, "explain"); !strings.Contains(got, want) {
		t.Errorf("selection note %q, want %q", got, want)
	}
	msgs = submit("look", map[string]any{"file_path": a, "ide_name": "Visual Studio Code"})
	want = "The user opened the file " + a + " in the IDE. This may or may not be related to the current task."
	if got := systemAfter(msgs, "look"); !strings.Contains(got, want) {
		t.Errorf("opened note %q, want %q", got, want)
	}
	secret := filepath.Join(e.ws, "secret.txt")
	msgs = submit("hidden", map[string]any{"file_path": secret, "text": "s", "line_start": 1, "line_count": 1})
	if got := systemAfter(msgs, "hidden"); strings.Contains(got, "secret.txt") {
		t.Errorf("a denied file was attached: %q", got)
	}
	big := strings.Repeat("x", 2100)
	msgs = submit("big", map[string]any{"file_path": a, "text": big, "line_start": 1, "line_count": 1})
	if got := systemAfter(msgs, "big"); !strings.Contains(got, strings.Repeat("x", 2000)+"\n... (truncated)\n\n") {
		t.Errorf("long selection not truncated: %q", got)
	}

	// The rows: the selections, not the opened file nor the denied one.
	var rows []string
	var l struct {
		Items []struct {
			Type    string          `json:"type"`
			Content json.RawMessage `json:"content"`
		} `json:"items"`
	}
	if err := e.c.Do(ctx, "conversation.list", map[string]any{"session_id": sid}, &l); err != nil {
		t.Fatal(err)
	}
	for _, it := range l.Items {
		if it.Type != "user_message" {
			continue
		}
		var c struct {
			Mentions []map[string]string `json:"mentions"`
		}
		_ = json.Unmarshal(it.Content, &c)
		for _, r := range c.Mentions {
			rows = append(rows, r["type"]+" "+r["path"]+" "+r["detail"]+" "+r["name"])
		}
	}
	if want := []string{"ide_selection a.txt 2 lines Visual Studio Code", "ide_selection a.txt 1 line IDE"}; !slices.Equal(rows, want) {
		t.Errorf("rows %q, want %q", rows, want)
	}
}

func textOf(m providers.Message) string {
	var b strings.Builder
	for _, bl := range m.Blocks {
		if tb, ok := bl.(providers.TextBlock); ok {
			b.WriteString(tb.Text)
		}
	}
	return b.String()
}
