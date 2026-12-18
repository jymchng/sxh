package app

import (
	"encoding/json"
	"errors"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/statusline"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
	"github.com/sxh-io/sxh/internal/tui/transcript"
)

// /compact [instructions] (SESS-10, SESS-11, CMD-11): session.compact runs
// a compaction turn in sxh-daemon; its `compaction` item renders as
// `✻ Conversation compacted · <before> → <after> tokens`. Automatic
// compactions announce themselves in the footer while they run.

// ItemCompaction is the item type of a compaction summary.
const ItemCompaction = "compaction"

func init() {
	commands.Register(&commands.Command{
		Name: "compact", ArgHint: "<optional custom summarization instructions>",
		Description: "Free up context by summarizing the conversation so far",
		Gate:        string(daemonlink.GateCompaction),
		Run: func(h commands.Host, args string) tea.Cmd {
			m := modelOf(h)
			if m == nil {
				return nil
			}
			return m.compactCommand(strings.TrimSpace(args))
		},
	})
	// The end of a /compact turn is kept as Claude Code keeps it.
	RegisterEventHook(func(m *Model, ev state.Event) tea.Cmd {
		switch ev.Type {
		case "turn.completed", "turn.failed", "turn.cancelled", "turn.interrupted":
		default:
			return nil
		}
		var p struct {
			TurnID string `json:"turn_id"`
			Error  string `json:"error"`
		}
		if ev.Decode(&p) != nil {
			return nil
		}
		st := feature[compactRuns](m, "compact_runs")
		args, ok := st.byTurn[p.TurnID]
		if !ok {
			return nil
		}
		delete(st.byTurn, p.TurnID)
		if ev.Type == "turn.completed" {
			// Claude Code 2.1.341 shows only the record (live: no notice
			// on the notifications row).
			return m.record("compact", args, compactedText, recUser, nil)
		}
		if ev.Type == "turn.cancelled" || ev.Type == "turn.interrupted" {
			// Claude Code 2.1.346 keeps nothing of a /compact the user
			// stopped with Esc: the command is back in the composer and
			// the next message is answered (live, D346-04).
			return nil
		}
		var text string
		switch {
		case p.Error != "":
			text = compactFailure(p.Error)
		default:
			text = "Error during compaction: unknown error"
			if t := m.s.Turn(p.TurnID); t != nil && t.Error != "" {
				text = compactFailure(t.Error)
			}
		}
		return m.record("compact", args, text, recStderr, nil)
	})
	transcript.RegisterItemRenderer(ItemCompaction, renderCompaction)
	// Claude Code's success output is dim (Fe.dim).
	dimRecords["compact"] = func(text string) bool { return strings.HasPrefix(text, "Compacted ") }
	statusline.RegisterWarning(statusline.Warning{Name: "compaction", Priority: 30, Render: compactionWarning})
}

// compactedText is Claude Code's /compact output ("Compacted (ctrl+o to
// see full summary)"), in sxh's words for its compaction row.
const compactedText = "Compacted (ctrl+o to see full summary)"

// compactRuns are the /compact turns this client started: turn id → the
// command's arguments.
type compactRuns struct{ byTurn map[string]string }

// compactCommand is /compact [instructions]. Claude Code 2.1.336 keeps
// "❯ /compact" "⎿  Compacted (ctrl+o to see full summary)" after the
// compaction, and a failure as the command's stderr
// (docs/cc-parity/local-command-records.md). The daemon runs the
// compaction as a turn: the record is sent when that turn ends.
func (m *Model) compactCommand(args string) tea.Cmd {
	return m.compactThen(map[string]any{"instructions": args}, "", func(m *Model, t state.Turn, err error) tea.Cmd {
		if !m.gate(string(GateLocalCommands)) {
			return nil
		}
		if err != nil {
			return m.record("compact", args, m.compactError(err), recStderr, nil)
		}
		if t.ID != "" {
			st := feature[compactRuns](m, "compact_runs")
			if st.byTurn == nil {
				st.byTurn = map[string]string{}
			}
			st.byTurn[t.ID] = args
		}
		return nil
	})
}

// compact sends session.compact; extra carries instructions or a range
// (from_turn_id / up_to_turn_id).
func (m *Model) compact(extra map[string]any, what string) tea.Cmd {
	return m.compactThen(extra, what, nil)
}

// compactThen is compact; then (when set) sees the outcome. With the
// local_commands feature a refusal is left to then (no toast).
func (m *Model) compactThen(extra map[string]any, what string, then func(m *Model, t state.Turn, err error) tea.Cmd) tea.Cmd {
	p := map[string]any{"session_id": m.sid(), "idempotency_key": newIdemKey()}
	for k, v := range extra {
		if s, ok := v.(string); ok && s == "" {
			continue
		}
		p[k] = v
	}
	return call(m, "session.compact", p, func(m *Model, t state.Turn, err error) tea.Cmd {
		if err != nil {
			if then != nil && m.gate(string(GateLocalCommands)) {
				return then(m, t, err)
			}
			m.toast(m.compactError(err), 6*time.Second)
			return nil
		}
		if what != "" {
			m.toast(what+m.g.Ellipsis, 3*time.Second)
		}
		if then != nil {
			return then(m, t, nil)
		}
		return nil
	})
}

// compactError explains the daemon's compaction refusals in Claude
// Code's words.
func (m *Model) compactError(err error) string {
	var re *daemonlink.RPCError
	if errors.As(err, &re) && re.Code == daemonlink.CodeConflict {
		switch re.Message {
		case "session_busy":
			return "Can't compact while a turn is running · wait for it to finish or press Esc to interrupt"
		case "nothing_to_compact":
			for _, it := range m.s.Items() {
				if it.Type == state.ItemUser || it.Type == state.ItemAssistant {
					return "Not enough messages to compact."
				}
			}
			return "No messages to compact"
		}
	}
	return compactFailure(errText(err))
}

// compactFailure is the line of a failed requested compaction: Claude
// Code 2.1.346's "Claude didn't write a summary. Your conversation is
// unchanged. Try again." when the model returned no summary (strings
// S346-12), else "Error during compaction: <error>".
func compactFailure(msg string) string {
	if noSummary(msg) {
		return CompactNoSummaryText
	}
	return "Error during compaction: " + msg
}

// noSummary reports the daemon's empty-summary error
// (history.ErrEmptySummary, "the model returned an empty summary").
func noSummary(msg string) bool { return strings.Contains(msg, "empty summary") }

// renderCompaction renders a compaction item as Claude Code's boundary:
// italic dim "✻ Conversation compacted (ctrl+o for the summary)", and
// the summary text when the transcript is expanded (ctrl+o).
func renderCompaction(it *state.Item, c transcript.RenderCtx) []string {
	var cc state.CompactionContent
	_ = json.Unmarshal(it.Content, &cc)
	th, g := c.O.Theme, c.O.Glyphs
	text := "Conversation compacted"
	if cc.Summary != "" && !c.O.Detailed {
		text += " (ctrl+o for the summary)"
	}
	italic := th.Spec(theme.Subtle).Merge(theme.Spec{Italic: true})
	out := []string{th.Render(theme.Subtle, g.Summary+" ") + italic.Render(term.Truncate(text, max(c.W-2, 1)))}
	if !c.O.Detailed {
		return out
	}
	for i, l := range term.Wrap(term.Sanitize(cc.Summary, term.Prose), max(c.W-5, 10)) {
		lead := "     "
		if i == 0 {
			lead = "  " + g.Gutter + " " + transcript.Gap(g)
		}
		out = append(out, th.Render(theme.Subtle, lead+l))
	}
	return out
}

// CompactNoSummaryText is Claude Code 2.1.346's "Claude didn't write a
// summary. Your conversation is unchanged. Try again." (OWN-019 wording).
const CompactNoSummaryText = "sxh didn't write a summary. Your conversation is unchanged. Try again."

// compactionWarning shows a running automatic compaction, and a failed
// one for ten seconds.
func compactionWarning(c statusline.Ctx) string {
	if c.S == nil {
		return ""
	}
	st := state.CompactingState(c.S)
	switch {
	case st == nil:
		return ""
	case st.Active && st.Automatic:
		return "Auto-compacting the conversation" + c.Glyphs.Ellipsis
	case st.Active:
		return "Compacting the conversation" + c.Glyphs.Ellipsis
	case st.Error != "" && !st.Automatic && noSummary(st.Error) && (st.At.IsZero() || c.Now.Sub(st.At) < 10*time.Second):
		// Claude Code 2.1.346 (strings S346-12): a requested compaction
		// whose model call returned no summary text.
		return CompactNoSummaryText
	case st.Error != "" && (st.At.IsZero() || c.Now.Sub(st.At) < 10*time.Second):
		return "Auto-compaction failed: " + kit.Clean(st.Error) + " · the turn continues uncompacted"
	}
	return ""
}
