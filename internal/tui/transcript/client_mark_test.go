package transcript

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// SESS-02: a prompt another client of the session sent opens with
// `› from <client>`; this client's own prompts, and prompts that name no
// client, have no mark.
func TestPromptFromAnotherClient(t *testing.T) {
	render := func(client, self string) string {
		raw, _ := json.Marshal(map[string]any{"text": "hello there", "client": client})
		it := &state.Item{ID: "i1", Type: state.ItemUser, Content: raw}
		c := RenderCtx{W: 60, O: Options{Theme: theme.Default(), Glyphs: term.Unicode, ClientID: self}}
		return term.StripANSI(strings.Join(renderUser(it, c), "\n"))
	}
	got := render("unix-other", "unix-me")
	lines := strings.Split(got, "\n")
	if len(lines) != 2 || strings.TrimSpace(lines[0]) != "› from unix-other" || !strings.Contains(lines[1], "hello there") {
		t.Fatalf("another client's prompt:\n%s", got)
	}
	for _, c := range [][2]string{{"unix-me", "unix-me"}, {"", "unix-me"}, {"unix-other", ""}} {
		if got := render(c[0], c[1]); strings.Contains(got, "from") {
			t.Errorf("client %q seen by %q is marked:\n%s", c[0], c[1], got)
		}
	}
	// A hostile client id cannot draw control sequences.
	if got := render("x\x1b[31mred\nline", "unix-me"); strings.Contains(got, "\x1b") || len(strings.Split(got, "\n")) != 2 {
		t.Errorf("hostile client id:\n%q", got)
	}
}
