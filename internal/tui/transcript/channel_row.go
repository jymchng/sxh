package transcript

import (
	"strings"

	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// A message an MCP server pushed on its channel
// (notifications/claude/channel) starts a turn whose input is
// <channel source="server" k="v">content</channel>. Claude Code 2.1.351
// (signed in: channels need a sign-in there;
// docs/cc-parity/captures/cc-2.1.351/signedin 27) draws it as one row,
// not as a prompt:
//
//	← chan: early note: the channel probe says hello before the tool li…
//
// the arrow in the suggestion colour, the server's name dim, the content
// on one line, cut to 60 cells.

// channelRowMax is the width of the content on a channel row.
const channelRowMax = 60

// channelTrigger is the turn metadata "trigger" of a channel message
// (the extensions module's mcp_channel), channelServer the key of its
// server.
const (
	channelTrigger = "mcp_channel"
	channelServer  = "mcp_server"
)

// channelOfUser reports a user item that is a channel message, with its
// server and its content.
func channelOfUser(s *state.Session, it *state.Item) (server, content string, ok bool) {
	if s == nil {
		return "", "", false
	}
	t := s.ItemOrigin(it)
	if t == nil || t.Metadata["trigger"] != channelTrigger {
		return "", "", false
	}
	text := strings.TrimSpace(it.Text())
	if !strings.HasPrefix(text, "<channel ") {
		return "", "", false
	}
	server = t.Metadata[channelServer]
	if open := strings.IndexByte(text, '>'); open >= 0 {
		text = text[open+1:]
	}
	text = strings.TrimSuffix(strings.TrimSpace(text), "</channel>")
	return server, strings.Join(strings.Fields(text), " "), true
}

// channelRow renders the row of a channel message.
func channelRow(server, content string, c RenderCtx) []string {
	o := c.O.withDefaults()
	th, g := o.Theme, o.Glyphs
	content = term.Sanitize(content, term.Inline)
	content = term.TruncateWith(content, channelRowMax, g.Ellipsis)
	l := sline{tokSpan(th, theme.Suggestion, g.Left+" ")}
	if server = term.Sanitize(server, term.Inline); server != "" {
		l = append(l, tokSpan(th, theme.Subtle, server+": "))
	}
	l = append(l, plainSpan(content))
	return fitLines([]sline{l}, c.W)
}

// channelsNoticeRows renders the start-up notice of a launch with
// channels (Header.Channels): Claude Code 2.1.351's sentence, dimmed,
// behind a dim ▎ bar.
func channelsNoticeRows(h Header, c RenderCtx) []string {
	th, g := c.O.Theme, c.O.Glyphs
	bar := "▎"
	if g.ASCII {
		bar = "|"
	}
	flag := h.ChannelsFlag
	if flag == "" {
		flag = "--channels"
	}
	text := "Channels (experimental) messages from " + term.Sanitize(h.Channels, term.Inline) +
		" inject directly in this session " + g.Sep + " restart without " + flag + " to stop"
	lead := sline{{text: bar, sp: theme.Spec{Faint: true}}, plainSpan(" ")}
	bw := term.Width(bar) + 1
	var out []sline
	// Rows break at spaces only: Claude Code keeps the flag whole on
	// the second row.
	for _, l := range wrapAtSpaces(text, max(c.W-bw, 1)) {
		out = append(out, append(append(sline{}, lead...), tokSpan(th, theme.Subtle, l)))
	}
	for _, e := range strings.Fields(h.ChannelsMissing) {
		for _, l := range term.Wrap(term.Sanitize(e, term.Inline)+" "+g.Sep+" no MCP server configured with that name", max(c.W-bw, 1)) {
			out = append(out, append(append(sline{}, lead...), tokSpan(th, theme.Warning, l)))
		}
	}
	return fitLines(out, c.W)
}

// wrapAtSpaces wraps text to w cells, breaking between words only (a
// word wider than w gets a row of its own).
func wrapAtSpaces(text string, w int) []string {
	var out []string
	row := ""
	for _, word := range strings.Fields(text) {
		switch {
		case row == "":
			row = word
		case term.Width(row)+1+term.Width(word) <= w:
			row += " " + word
		default:
			out = append(out, row)
			row = word
		}
	}
	if row != "" {
		out = append(out, row)
	}
	return out
}
