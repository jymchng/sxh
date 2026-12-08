package app

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/ccprompt"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// PROMPT-26: a prompt with a paste is sent as Claude Code 2.1.337 sends
// it, the paste between <pasted_content> tags whose id comes from the
// session id; the transcript shows the text without the tags.
func TestPromptPastesAreTagged(t *testing.T) {
	f := newFixture(t, daemonlink.RoleController)
	f.typeText("review ")
	f.paste("line one\nline two\nline three\nline four")
	f.key("enter")
	calls := f.link.CallsTo("turn.submit")
	if len(calls) != 1 {
		t.Fatalf("turn.submit = %+v", calls)
	}
	id := ccprompt.PasteID(calls[0].Args[0].(string))
	want := "review\n\n<pasted_content id=\"" + id + "\">\nline one\nline two\nline three\nline four\n</pasted_content id=\"" + id + "\">\n"
	if got := calls[0].Args[1].(string); got != want && got != strings.Replace(want, "review\n", "review \n", 1) {
		t.Fatalf("sent %q\nwant %q", got, want)
	}
	it := &state.Item{Type: state.ItemUser, Content: []byte(`{"text":` + jsonQuote(calls[0].Args[1].(string)) + `}`)}
	if got := it.Text(); strings.Contains(got, "pasted_content") || !strings.Contains(got, "line four") {
		t.Fatalf("shown %q", got)
	}
}

func jsonQuote(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}
