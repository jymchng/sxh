package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/dialogs/rewind"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// /rewind, /checkpoint, /undo and Esc Esc on an empty idle composer
// (SESS-07, SESS-08, CMD-15): pick a turn from session.checkpoints, then
// restore code and/or conversation (session.rewind, position "before":
// the turn's prompt goes back into the composer), or summarise from / up
// to it (session.compact). Conflicting files are listed and can be
// overwritten (force). `/rewind undo` reverts the last rewind of this
// client (session.unrewind).

const extLastRewind = "tui4.last_rewind"

func init() {
	commands.Register(&commands.Command{
		Name: "rewind", Aliases: []string{"checkpoint", "undo"}, ArgHint: "[undo]",
		Description: "Restore the conversation and/or code to an earlier point",
		Gate:        string(daemonlink.GateRewind),
		Run: func(h commands.Host, args string) tea.Cmd {
			m := modelOf(h)
			if m == nil {
				return nil
			}
			if strings.TrimSpace(args) == "undo" {
				return m.unrewind()
			}
			return m.openRewind()
		},
	})
	RegisterActionHandler(ActionDoubleEscape, func(m *Model, _ string) tea.Cmd {
		if !m.o.Caps.Gate(daemonlink.GateRewind) || !m.o.Role.CanSubmit() {
			return nil // Esc Esc stays a no-op where rewind is unavailable
		}
		return m.openRewind()
	})
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		if _, ok := msg.(rewind.Chosen); ok {
			return func(m *Model, msg tea.Msg) tea.Cmd { return m.rewindMenu(msg.(rewind.Chosen)) }
		}
		return nil
	})
}

func (m *Model) openRewind() tea.Cmd {
	if m.busy() {
		m.toast("Can't rewind while a turn is running · press Esc to interrupt first", 5*time.Second)
		return nil
	}
	if !m.o.Caps.Gate(daemonlink.GateCheckpoints) {
		m.toast("Rewind needs daemon checkpoint support (session.checkpoints)", 5*time.Second)
		return nil
	}
	return call(m, "session.checkpoints", map[string]any{"session_id": m.sid()}, func(m *Model, r struct {
		Checkpoints []rewind.Checkpoint `json:"checkpoints"`
	}, err error) tea.Cmd {
		if err != nil {
			return m.failed("checkpoints", err)
		}
		pts := r.Checkpoints
		m.s.SetExt("tui4.checkpoints", pts)
		return m.Push(rewind.New(pts))
	})
}

// rewindMenu offers the actions for the chosen checkpoint.
func (m *Model) rewindMenu(c rewind.Chosen) tea.Cmd {
	pts, _ := m.s.Ext("tui4.checkpoints").([]rewind.Checkpoint)
	var files []string
	var effects []string
	for i := c.Index; i < len(pts); i++ {
		files = append(files, pts[i].FilesChanged...)
		effects = append(effects, pts[i].UnrestorableSummaries()...)
	}
	if len(pts) == 0 {
		files = c.Point.FilesChanged
		effects = c.Point.UnrestorableSummaries()
	}
	files = uniq(files)
	snap := m.o.Caps.Gate(daemonlink.GateFileSnapshots)
	codeOff := ""
	switch {
	case !snap:
		codeOff = "needs daemon file snapshots"
	case len(files) == 0:
		codeOff = "no code changes since"
	}
	compact := m.o.Caps.Gate(daemonlink.GateCompaction)
	opts := []dialogs.Option{
		{Label: "Restore code and conversation", Value: "both", Disabled: codeOff != "", Detail: codeOff},
		{Label: "Restore conversation", Value: "conversation"},
		{Label: "Restore code", Value: "code", Disabled: codeOff != "", Detail: codeOff},
		{Label: "Summarize from here", Value: "from", Disabled: !compact, Detail: gateDetail(compact, "compaction")},
		{Label: "Summarize up to here", Value: "up_to", Disabled: !compact, Detail: gateDetail(compact, "compaction")},
		{Label: "Never mind", Value: "cancel"},
	}
	sub := []string{"  " + m.th.Render(theme.TextStrong, kit.Clean(c.Point.Prompt()))}
	if len(files) > 0 {
		sub = append(sub, "  "+kit.Dim(m.env(), "Files changed since: "+strings.Join(cleanAll(files), ", ")))
	}
	if len(effects) > 0 {
		sub = append(sub, "  "+m.th.Render(theme.Warning, m.g.Warning+" Not undone by a code restore: "+strings.Join(effects, "; ")))
	}
	menu := &kit.Menu{
		PaneID: "rewind-action", Heading: "Rewind", Subtitle: sub, Sel: dialogs.NewSelect(opts),
		Choose: func(o dialogs.Option) tea.Cmd {
			close := dialogs.Close("rewind-action", "")
			switch o.Value {
			case "cancel":
				return dialogs.Close("rewind-action", "Rewind cancelled")
			case "from":
				return tea.Batch(close, m.compact(map[string]any{"from_turn_id": c.Point.TurnID}, "Summarizing from here"))
			case "up_to":
				return tea.Batch(close, m.compact(map[string]any{"up_to_turn_id": c.Point.TurnID}, "Summarizing up to here"))
			}
			return tea.Batch(close, m.doRewind(c.Point, o.Value, false))
		},
		Cancel: func() tea.Cmd { return dialogs.Close("rewind-action", "Rewind cancelled") },
	}
	return m.Push(menu)
}

func gateDetail(open bool, gate string) string {
	if open {
		return ""
	}
	return "needs daemon " + gate + " support"
}

func uniq(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

func cleanAll(in []string) []string {
	out := make([]string, len(in))
	for i, s := range in {
		out[i] = kit.Clean(s)
	}
	return out
}

// rewindResult is the session.rewind result.
type rewindResult struct {
	RewindID    string `json:"rewind_id"`
	Mode        string `json:"mode"`
	ItemsHidden int    `json:"items_hidden"`
	Prompt      string `json:"prompt"`
	Files       []struct {
		Path   string `json:"path"`
		Action string `json:"action"`
		Reason string `json:"reason"`
	} `json:"files"`
	NotRestorable []json.RawMessage `json:"not_restorable"`
}

// conflictFile is a file the rewind would overwrite.
type conflictFile struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

// doRewind rewinds. A code rewind is first tried with dry_run so
// conflicts are shown before anything changes.
func (m *Model) doRewind(c rewind.Checkpoint, mode string, force bool) tea.Cmd {
	p := map[string]any{"session_id": m.sid(), "to_turn_id": c.TurnID, "mode": mode, "position": "before"}
	if force {
		p["force"] = true
	}
	if mode == "conversation" || force {
		return m.rewindNow(c, mode, p)
	}
	dry := map[string]any{"dry_run": true}
	for k, v := range p {
		dry[k] = v
	}
	return call(m, "session.rewind", dry, func(m *Model, r rewindResult, err error) tea.Cmd {
		if err != nil {
			return m.rewindFailed(c, mode, err)
		}
		var conflicts []conflictFile
		for _, f := range r.Files {
			if f.Action == "conflict" {
				conflicts = append(conflicts, conflictFile{Path: f.Path, Reason: f.Reason})
			}
		}
		if len(conflicts) > 0 {
			return m.rewindConflict(c, mode, conflicts)
		}
		return m.rewindNow(c, mode, p)
	})
}

func (m *Model) rewindNow(c rewind.Checkpoint, mode string, p map[string]any) tea.Cmd {
	return call(m, "session.rewind", p, func(m *Model, r rewindResult, err error) tea.Cmd {
		if err != nil {
			return m.rewindFailed(c, mode, err)
		}
		m.s.SetExt(extLastRewind, r.RewindID)
		if mode != "code" && r.Prompt != "" && m.comp.Empty() {
			m.comp.SetValue(r.Prompt)
		}
		return m.Push(kit.NewNotice("notice", theme.Text, rewindSummary(c, mode, r)...))
	})
}

// rewindSummary is the result panel: what was hidden and restored, and
// what could not be undone.
func rewindSummary(c rewind.Checkpoint, mode string, r rewindResult) []string {
	head := "Rewound to before “" + c.Prompt() + "”"
	var parts []string
	if mode != "code" {
		parts = append(parts, fmt.Sprintf("%d message(s) hidden", r.ItemsHidden))
	}
	counts := map[string]int{}
	var problems []string
	for _, f := range r.Files {
		counts[f.Action]++
		switch f.Action {
		case "conflict", "skipped", "failed":
			msg := kit.Clean(f.Path) + ": " + f.Action
			if f.Reason != "" {
				msg += " (" + kit.Clean(f.Reason) + ")"
			}
			problems = append(problems, msg)
		}
	}
	if mode != "conversation" {
		parts = append(parts, fmt.Sprintf("%d file(s) restored", counts["restored"]+counts["deleted"]))
	}
	out := []string{head + " · " + strings.Join(parts, " · ")}
	out = append(out, problems...)
	if eff := rewind.Summaries(r.NotRestorable); len(eff) > 0 {
		out = append(out, "Not undone: "+strings.Join(eff, "; "))
	}
	if mode != "code" && r.Prompt != "" {
		out = append(out, "The prompt is back in the input · /rewind undo restores the hidden messages")
	} else if mode != "code" {
		out = append(out, "/rewind undo restores the hidden messages")
	}
	return out
}

// rewindFailed explains refusals; a conflict offers to overwrite.
func (m *Model) rewindFailed(c rewind.Checkpoint, mode string, err error) tea.Cmd {
	var re *daemonlink.RPCError
	if !errors.As(err, &re) || re.Code != daemonlink.CodeConflict {
		return m.failed("rewind", err)
	}
	switch re.Message {
	case "session_busy":
		m.toast("Can't rewind while a turn is running · press Esc to interrupt first", 6*time.Second)
		return nil
	case "rewind_conflict":
	default:
		return m.failed("rewind", err)
	}
	var data struct {
		Files []conflictFile `json:"files"`
	}
	// RPCError.Data is the decoded JSON value: encode it again to read
	// the conflict list.
	if raw, err := json.Marshal(re.Data); err == nil {
		_ = json.Unmarshal(raw, &data)
	}
	return m.rewindConflict(c, mode, data.Files)
}

// rewindConflict lists the files a code rewind would overwrite and
// offers to overwrite them, to restore the conversation only, or cancel.
func (m *Model) rewindConflict(c rewind.Checkpoint, mode string, files []conflictFile) tea.Cmd {
	sub := []string{"  These files changed after the agent edited them;", "  restoring the code would overwrite those changes:"}
	for _, f := range files {
		line := "  " + m.g.Bullet + " " + kit.Clean(f.Path)
		if f.Reason != "" {
			line += kit.Dim(m.env(), " · "+kit.Clean(f.Reason))
		}
		sub = append(sub, line)
	}
	opts := []dialogs.Option{
		{Label: "Overwrite my changes and rewind", Value: "force"},
		{Label: "Restore conversation only", Value: "conversation", Disabled: mode == "code"},
		{Label: "Cancel", Value: "cancel"},
	}
	return m.Push(&kit.Menu{
		PaneID: "rewind-conflict", Heading: "Rewind conflict", Subtitle: sub, Sel: dialogs.NewSelect(opts),
		Choose: func(o dialogs.Option) tea.Cmd {
			close := dialogs.Close("rewind-conflict", "")
			switch o.Value {
			case "force":
				return tea.Batch(close, m.doRewind(c, mode, true))
			case "conversation":
				return tea.Batch(close, m.doRewind(c, "conversation", false))
			}
			return dialogs.Close("rewind-conflict", "Rewind cancelled · nothing changed")
		},
		Cancel: func() tea.Cmd { return dialogs.Close("rewind-conflict", "Rewind cancelled · nothing changed") },
	})
}

// unrewind reverts this client's last rewind (session.unrewind).
func (m *Model) unrewind() tea.Cmd {
	id, _ := m.s.Ext(extLastRewind).(string)
	if id == "" {
		m.toast("No rewind to undo in this session", 4*time.Second)
		return nil
	}
	if !m.o.Caps.Gate(daemonlink.GateUnrewind) {
		m.toast("Undoing a rewind needs daemon support (session.unrewind)", 5*time.Second)
		return nil
	}
	return call(m, "session.unrewind", map[string]any{"session_id": m.sid(), "rewind_id": id}, func(m *Model, r struct {
		ItemsRestored int `json:"items_restored"`
	}, err error) tea.Cmd {
		if err != nil {
			var re *daemonlink.RPCError
			if errors.As(err, &re) && re.Message == "history_diverged" {
				m.toast("Can't undo the rewind: new messages were added since", 6*time.Second)
				return nil
			}
			return m.failed("undo rewind", err)
		}
		m.s.SetExt(extLastRewind, "")
		return m.Push(kit.NewNotice("notice", theme.Text, fmt.Sprintf("Rewind undone · %d message(s) restored · files are not changed back", r.ItemsRestored)))
	})
}
