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
			return m.record("compact", args, compactedText, recUser, nil)
		}
		text := "Compaction failed"
		if e := p.Error; e != "" {
			text += ": " + e
		} else if t := m.s.Turn(p.TurnID); t != nil && t.Error != "" {
			text += ": " + t.Error
		} else {
			text += " (" + strings.TrimPrefix(ev.Type, "turn.") + ")"
		}
		return m.record("compact", args, text, recStderr, nil)
	})
	transcript.RegisterItemRenderer(ItemCompaction, renderCompaction)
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
	return m.compactThen(map[string]any{"instructions": args}, "Compacting conversation", func(m *Model, t state.Turn, err error) tea.Cmd {
		if !m.gate(string(GateLocalCommands)) {
			return nil
		}
		if err != nil {
			return m.record("compact", args, compactError(err), recStderr, nil)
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
			m.toast(compactError(err), 6*time.Second)
			return nil
		}
		m.toast(what+m.g.Ellipsis, 3*time.Second)
		if then != nil {
			return then(m, t, nil)
		}
		return nil
	})
}

// compactError explains the daemon's compaction refusals.
func compactError(err error) string {
	var re *daemonlink.RPCError
	if errors.As(err, &re) && re.Code == daemonlink.CodeConflict {
		switch re.Message {
		case "session_busy":
			return "Can't compact while a turn is running · wait for it to finish or press Esc to interrupt"
		case "nothing_to_compact":
			return "Nothing to compact yet"
		}
	}
	return "Compaction failed: " + err.Error()
}

// renderCompaction renders a compaction item: one summary row, and the
// summary text when the transcript is expanded (ctrl+o).
func renderCompaction(it *state.Item, c transcript.RenderCtx) []string {
	var cc state.CompactionContent
	_ = json.Unmarshal(it.Content, &cc)
	th, g := c.O.Theme, c.O.Glyphs
	text := "Conversation compacted"
	if cc.Automatic {
		text += " automatically"
	}
	if cc.TokensBefore > 0 || cc.TokensAfter > 0 {
		text += " · " + kit.Tokens(cc.TokensBefore) + " → " + kit.Tokens(cc.TokensAfter) + " tokens"
		if cc.TokensEstimated {
			text += " (estimated)"
		}
	}
	switch cc.Scope {
	case "from":
		text += " · summarised from a turn on"
	case "up_to":
		text += " · summarised up to a turn"
	}
	out := []string{th.Render(theme.Subtle, term.Truncate(g.Summary+" "+text, c.W))}
	if !c.O.Detailed {
		if cc.Summary != "" {
			out = append(out, th.Render(theme.Subtle, term.Truncate("  "+g.Gutter+"  ctrl+o to see the summary", c.W)))
		}
		return out
	}
	if cc.Instructions != "" {
		out = append(out, th.Render(theme.Subtle, term.Truncate("  "+g.Gutter+"  instructions: "+kit.Clean(cc.Instructions), c.W)))
	}
	for i, l := range term.Wrap(term.Sanitize(cc.Summary, term.Prose), max(c.W-5, 10)) {
		lead := "     "
		if i == 0 {
			lead = "  " + g.Gutter + "  "
		}
		out = append(out, th.Render(theme.Subtle, lead+l))
	}
	return out
}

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
	case st.Error != "" && (st.At.IsZero() || c.Now.Sub(st.At) < 10*time.Second):
		return "Auto-compaction failed: " + kit.Clean(st.Error) + " · the turn continues uncompacted"
	}
	return ""
}
