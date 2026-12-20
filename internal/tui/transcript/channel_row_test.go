package transcript

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// Claude Code 2.1.351, signed in
// (docs/cc-parity/captures/cc-2.1.351/signedin 27): a channel message is
// one row, "← <server>: <content>", the content on one line and cut to
// 60 cells; it is not drawn as a prompt.
func TestChannelMessageRow(t *testing.T) {
	m := New()
	f := newFx(t).withModel(m)
	f.seq++
	at := f.at
	text := "<channel source=\"chan\" probe=\"early\">\nearly note: the channel probe says hello before the tool list\n</channel>"
	f.apply(state.Event{
		Envelope: events.Envelope{Type: "turn.started", Sequence: f.seq, Payload: mustJSON(t, map[string]any{"turn_id": "T1"})},
		Turn: &state.Turn{ID: "T1", SessionID: "S1", Input: text, Status: state.TurnRunning, StartedAt: &at, CreatedAt: at, UpdatedAt: at,
			Metadata: map[string]string{"source": "system", "trigger": "mcp_channel", "mcp_server": "chan"}},
	})
	f.item("T1", state.ItemUser, map[string]any{"text": text})
	f.finish("T1", "COMPLETED", "")
	scr := screenText(m, f.s, 120, 12, opts())
	want := "← chan: early note: the channel probe says hello before the tool li…\n"
	if !strings.Contains(scr, want) || strings.Contains(scr, "<channel") || strings.Contains(scr, "❯") {
		t.Fatalf("channel row:\n%s\nwant %q", scr, want)
	}
	// A short message is whole; a prompt that only quotes the tag is a
	// prompt.
	f.seq++
	short := "<channel source=\"chan\">\nbuild   passed\n</channel>"
	f.apply(state.Event{
		Envelope: events.Envelope{Type: "turn.started", Sequence: f.seq, Payload: mustJSON(t, map[string]any{"turn_id": "T2"})},
		Turn: &state.Turn{ID: "T2", SessionID: "S1", Input: short, Status: state.TurnRunning, StartedAt: &at, CreatedAt: at, UpdatedAt: at,
			Metadata: map[string]string{"source": "system", "trigger": "mcp_channel", "mcp_server": "chan"}},
	})
	f.item("T2", state.ItemUser, map[string]any{"text": short})
	f.finish("T2", "COMPLETED", "")
	f.startTurn("T3", short)
	f.finish("T3", "COMPLETED", "")
	scr = screenText(m, f.s, 120, 20, opts())
	if !strings.Contains(scr, "← chan: build passed\n") || !strings.Contains(scr, "❯ <channel source=\"chan\">") {
		t.Fatalf("short message and typed prompt:\n%s", scr)
	}
}

// Claude Code 2.1.351, signed in (capture 27): a launch with channels
// says so under the header, behind a dim bar; an entry that names no
// configured server gets a warning row.
func TestChannelsStartupNotice(t *testing.T) {
	m := New()
	f := newFx(t).withModel(m)
	o := opts()
	o.Header = testHeader
	o.Header.Channels, o.Header.ChannelsFlag = "server:chan", "--dangerously-load-development-channels"
	scr := screenText(m, f.s, 120, 20, o)
	want := "▎ Channels (experimental) messages from server:chan inject directly in this session · restart without\n" +
		"▎ --dangerously-load-development-channels to stop\n"
	if !strings.Contains(scr, want) || strings.Contains(scr, "no MCP server configured") {
		t.Fatalf("channels notice:\n%s", scr)
	}
	o.Header.ChannelsFlag, o.Header.ChannelsMissing = "", "server:chan"
	scr = screenText(m, f.s, 120, 20, o)
	if !strings.Contains(scr, "restart without --channels to stop\n▎ server:chan · no MCP server configured with that name\n") {
		t.Fatalf("channels notice with a missing server:\n%s", scr)
	}
}
