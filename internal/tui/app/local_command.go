package app

import (
	"encoding/json"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
	"github.com/sxh-io/sxh/internal/tui/transcript"
)

// Local command records (feature local_commands). Claude Code 2.1.336
// keeps a slash command that runs in the client, and its output, in the
// conversation: the transcript shows
//
//	❯ /export notes
//	  ⎿  Conversation exported to /…/notes.txt
//
// the command on the user-message band and the output under the result
// connector, each run staying in the transcript, after a resume too, and
// the model sees them with the next request. sxh records them with
// session.record_local_command as local_command items; a daemon without
// the feature gets the old temporary notice instead.

// GateLocalCommands opens session.record_local_command.
const GateLocalCommands daemonlink.Gate = "local_commands"

// ItemLocalCommand is the item type of a local command record.
const ItemLocalCommand = "local_command"

func init() {
	daemonlink.RegisterGate(GateLocalCommands, []string{"session.record_local_command"})
	transcript.RegisterItemRenderer(ItemLocalCommand, renderLocalCommand)
	RegisterLiveRows(func(m *Model, w int) []string { return m.localCommandLiveRows(w) })
	RegisterUpdateHook(func(m *Model, _ tea.Msg) tea.Cmd {
		m.pruneLocalCommands()
		return nil
	})
}

// localCommand is the content of a local_command item.
type localCommand struct {
	Command string  `json:"command"`
	Args    string  `json:"args"`
	Stdout  *string `json:"stdout"`
	Stderr  *string `json:"stderr"`
}

func localCommandOf(it *state.Item) localCommand {
	var c localCommand
	_ = json.Unmarshal(it.Content, &c)
	return c
}

// line is the command as typed: "/export notes".
func (c localCommand) line() string {
	return strings.TrimSpace("/" + c.Command + " " + c.Args)
}

// localRecord is a record this client sent and has not seen land yet.
type localRecord struct {
	key    string
	cmd    localCommand
	itemID string // set once the daemon took it
}

type localRecords struct{ recs []*localRecord }

// recordLocalCommand keeps "/command args" and its output in the
// conversation. Without the feature, or when the daemon refuses the
// record, fallback reports the output the old way.
func (m *Model) recordLocalCommand(command, args, output string, isErr bool, fallback func(m *Model) tea.Cmd) tea.Cmd {
	if !m.gate(string(GateLocalCommands)) {
		return fallback(m)
	}
	c := localCommand{Command: command, Args: strings.TrimSpace(args)}
	stream := "stdout"
	if isErr {
		c.Stderr, stream = &output, "stderr"
	} else {
		c.Stdout = &output
	}
	rec := &localRecord{key: newIdemKey(), cmd: c}
	st := feature[localRecords](m, "local_command")
	st.recs = append(st.recs, rec)
	link, ctx := m.o.Link, m.ctx
	params := map[string]any{"session_id": m.sid(), "command": command, "args": c.Args, stream: output, "idempotency_key": rec.key}
	return func() tea.Msg {
		var res struct {
			ItemID   string `json:"item_id"`
			Deferred bool   `json:"deferred"`
		}
		err := link.Call(ctx, "session.record_local_command", params, &res)
		return later(func(m *Model) tea.Cmd {
			st := feature[localRecords](m, "local_command")
			for i, r := range st.recs {
				if r != rec {
					continue
				}
				if err != nil || res.ItemID == "" {
					st.recs = append(st.recs[:i], st.recs[i+1:]...)
					return fallback(m)
				}
				r.itemID = res.ItemID
			}
			m.pruneLocalCommands()
			return nil
		})
	}
}

// noticeFallback is the temporary notice a daemon without the feature
// gets.
func noticeFallback(text string) func(m *Model) tea.Cmd {
	return func(m *Model) tea.Cmd { return m.Push(kit.NewNotice("notice", theme.Text, text)) }
}

// pruneLocalCommands drops the records whose item is in the mirror.
func (m *Model) pruneLocalCommands() {
	st := feature[localRecords](m, "local_command")
	if len(st.recs) == 0 {
		return
	}
	keep := st.recs[:0]
	for _, r := range st.recs {
		if r.itemID != "" && m.s.Item(r.itemID) != nil {
			continue
		}
		keep = append(keep, r)
	}
	st.recs = keep
}

// localCommandLiveRows shows the records not in the transcript yet (sent,
// or deferred until the running turn ends), as they will look there.
func (m *Model) localCommandLiveRows(w int) []string {
	st := feature[localRecords](m, "local_command")
	if len(st.recs) == 0 {
		return nil
	}
	c := transcript.RenderCtx{S: m.s, W: w, O: m.trOptions()}
	var out []string
	for i, r := range st.recs {
		if i > 0 {
			out = append(out, "")
		}
		out = append(out, localCommandBlock(r.cmd, c)...)
	}
	return out
}

func renderLocalCommand(it *state.Item, c transcript.RenderCtx) []string {
	return localCommandBlock(localCommandOf(it), c)
}

// localCommandBlock renders a record as Claude Code 2.1.336 does: the
// command on the user-message band ("❯ /export notes"), then the output
// under "⎿" in the text colour (stderr in the error colour), wrapped.
func localCommandBlock(lc localCommand, c transcript.RenderCtx) []string {
	th := c.O.Theme
	out := transcript.UserPrompt(lc.line(), c.W, c.O, transcript.UserPromptStyle{Glyph: true, Plain: true})
	text, failed := "", false
	switch {
	case lc.Stdout != nil:
		text = *lc.Stdout
	case lc.Stderr != nil:
		text, failed = *lc.Stderr, true
	}
	text = strings.TrimRight(term.Sanitize(text, term.ToolOutput), "\n")
	if strings.TrimSpace(text) == "" {
		return out
	}
	avail := max(c.W-transcript.ResultIndent, 1)
	var rows []string
	for _, ln := range strings.Split(text, "\n") {
		for _, wl := range term.Wrap(ln, avail) {
			if failed {
				wl = th.Render(theme.Error, wl)
			}
			rows = append(rows, wl)
		}
	}
	return append(out, transcript.ResultRows(c, rows)...)
}
