package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/dialogs/rewind"
	"github.com/sxh-io/sxh/internal/tui/prefs"
	"github.com/sxh-io/sxh/internal/tui/state"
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
		Name: "rewind", Aliases: []string{"checkpoint", "undo"},
		Description: "Restore earlier code, conversation, or both",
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
		switch msg.(type) {
		case rewind.Chosen:
			return func(m *Model, msg tea.Msg) tea.Cmd { return m.rewindMenu(msg.(rewind.Chosen)) }
		case rewind.Action:
			return func(m *Model, msg tea.Msg) tea.Cmd { return m.rewindAction(msg.(rewind.Action)) }
		case rewind.Back:
			return func(m *Model, msg tea.Msg) tea.Cmd {
				pts, _ := m.s.Ext("tui4.checkpoints").([]rewind.Checkpoint)
				p := m.rewindPicker(pts)
				p.Select(msg.(rewind.Back).Index) // stays on the prompt it was left for
				return m.Push(p)
			}
		}
		return nil
	})
	// A rewind chosen while a turn ran waits for the interrupted turn to
	// end (Claude Code's onPreRestore cancels it first).
	RegisterUpdateHook(func(m *Model, _ tea.Msg) tea.Cmd {
		run, _ := m.s.Ext(extRewindAfterTurn).(func(m *Model) tea.Cmd)
		if run == nil || m.busy() {
			return nil
		}
		m.s.SetExt(extRewindAfterTurn, nil)
		return run(m)
	})
}

const extRewindAfterTurn = "ui.rewind_after_turn"

func (m *Model) openRewind() tea.Cmd {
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
		pts := m.rewindRows(r.Checkpoints)
		m.s.SetExt("tui4.checkpoints", pts)
		return m.Push(m.rewindPicker(pts))
	})
}

// rewindPrevious holds, by session, the session a /clear of this run
// left (process state in Claude Code too: a restart forgets it).
type rewindPrevious struct{ of map[string]string }

// rewindRows adds to the prompts what else Claude Code 2.1.358 lists
// (live, 2026-12-28): the local commands kept as user messages
// (/clear, /export, /effort: those the model reads with the caveat;
// not the system records of /rename, /color or a cancelled /resume),
// and first, after a /clear of this run, the session that was left.
func (m *Model) rewindRows(pts []rewind.Checkpoint) []rewind.Checkpoint {
	var cmds []rewind.Checkpoint
	for _, it := range m.s.Items() {
		// rewind_to_command: session.rewind {to_item_id} takes a local
		// command's record.
		if it.Type != ItemLocalCommand || !m.gate("rewind_to_command") {
			continue
		}
		lc := localCommandOf(it)
		if lc.Display != "" || lc.Retry != nil {
			continue
		}
		var next *rewind.Checkpoint
		for i := range pts {
			if pts[i].FirstSeq > it.Seq {
				next = &pts[i]
				break
			}
		}
		cmds = append(cmds, rewind.Command(it.ID, lc.line(), it.Seq, it.CreatedAt, next))
	}
	if prev := feature[rewindPrevious](m, "rewind.previous").of[m.s.ID()]; prev != "" {
		cmds = append(cmds, rewind.Previous(prev))
	}
	if len(cmds) == 0 {
		return pts
	}
	return rewind.Merge(pts, cmds)
}

// rewindMenu offers the actions for the chosen checkpoint (Claude Code
// 2.1.337's action stage, rewind.Confirm).
func (m *Model) rewindMenu(c rewind.Chosen) tea.Cmd {
	if prev := c.Point.PreviousSession; prev != "" {
		// No question: the session that was left opens at once.
		return m.resumeAttach(prev, func(m *Model, err error) tea.Cmd {
			const text = "Couldn't resume the session. Run /resume to try again"
			return m.record("resume", "", text, recUser, noticeFallback(text))
		})
	}
	pts, _ := m.s.Ext("tui4.checkpoints").([]rewind.Checkpoint)
	var files []string
	var effects, nobackup []string
	add := func(p rewind.Checkpoint) {
		files = append(files, p.FilesChanged...)
		effects = append(effects, rewind.Summaries(p.UnrestorableEffects())...)
		nobackup = append(nobackup, p.NoBackupPaths()...)
	}
	for i := c.Index; i < len(pts); i++ {
		add(pts[i])
	}
	if len(pts) == 0 {
		add(c.Point)
	}
	nobackup = uniq(nobackup)
	files = uniq(files)
	if r := c.Point.Restore; r != nil {
		// The daemon measured what a restore changes now.
		files = r.Files
	}
	if !m.o.Caps.Gate(daemonlink.GateFileSnapshots) {
		files = nil // no code restore
	}
	warn := ""
	switch {
	case len(files) > 0:
		warn = rewind.WarnRestoreWhole
	case len(effects) > 0:
		warn = rewind.WarnCommands
	}
	return m.Push(&rewind.Confirm{Index: c.Index, Point: c.Point, Files: files,
		Compact: m.o.Caps.Gate(daemonlink.GateCompaction), Warning: warn, NoBackup: nobackup,
		ConversationOnly: !m.fileCheckpoints()})
}

// rewindPicker is the list of the points to go back to.
func (m *Model) rewindPicker(pts []rewind.Checkpoint) *rewind.Picker {
	p := rewind.New(pts)
	p.ConversationOnly = !m.fileCheckpoints()
	return p
}

// fileCheckpoints reports whether file changes are kept for a restore.
func (m *Model) fileCheckpoints() bool {
	return m.o.Caps.Gate(daemonlink.GateFileSnapshots) && m.prefs.Bool(prefs.Checkpointing, true) &&
		!m.ccEnvTrue("CLAUDE_CODE_DISABLE_FILE_CHECKPOINTING")
}

// rewindAction runs the chosen option. A running turn is interrupted
// first and the rewind runs once it ended.
func (m *Model) rewindAction(a rewind.Action) tea.Cmd {
	run := func(m *Model) tea.Cmd {
		switch a.Mode {
		case "summarize":
			return m.compact(map[string]any{"from_turn_id": a.Point.TurnID, "instructions": a.Context}, "Summarizing")
		case "summarize_up_to":
			return m.compact(map[string]any{"up_to_turn_id": a.Point.TurnID, "instructions": a.Context}, "Summarizing")
		}
		return m.doRewind(a.Point, a.Mode, false)
	}
	if m.busy() {
		m.s.SetExt(extRewindAfterTurn, run)
		return m.interrupt()
	}
	return run(m)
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
	if c.ItemID != "" {
		// A local command's row: the cut is before its record.
		delete(p, "to_turn_id")
		p["to_item_id"] = c.ItemID
	}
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
		var after tea.Cmd
		if mode != "code" {
			if c.ItemID != "" {
				r.Prompt = c.Input // the command as it was typed
			}
			if r.Prompt != "" && m.comp.Empty() {
				m.comp.SetValue(r.Prompt)
			}
			after = m.rewindPermissionMode(c)
		}
		// Claude Code 2.1.336 shows nothing after a rewind: the cut
		// conversation and the prompt back in the composer are the
		// outcome (docs/cc-parity/local-command-records.md). Only files
		// the restore skipped or failed, and side effects it can't undo,
		// are reported, as Claude Code warns "Restored the code, but
		// skipped …".
		if w := rewindWarnings(r); len(w) > 0 {
			return tea.Batch(after, m.Push(kit.NewNotice("notice", theme.Warning, w...)))
		}
		return after
	})
}

// rewindModes holds the turns that started while this client was
// attached to their session.
type rewindModes struct{ ran map[string]bool }

func init() {
	RegisterEventHook(func(m *Model, ev state.Event) tea.Cmd {
		if ev.Type != "turn.started" {
			return nil
		}
		var p struct {
			TurnID string `json:"turn_id"`
		}
		if ev.Decode(&p) == nil && p.TurnID != "" {
			st := feature[rewindModes](m, "rewind.modes")
			if st.ran == nil {
				st.ran = map[string]bool{}
			}
			st.ran[p.TurnID] = true
		}
		return nil
	})
}

// rewindPermissionMode sets the permission mode after the conversation
// went back to before c's prompt, as Claude Code 2.1.354 does (measured,
// D354-133). A prompt sent in this run brings its own mode back. For one
// from before a resume or a /branch the current mode stays, except that
// plan mode follows the prompt: it is turned on for a prompt sent in plan
// mode, and turned off, back to the mode it was entered from, for
// another one when it was entered in this run.
func (m *Model) rewindPermissionMode(c rewind.Checkpoint) tea.Cmd {
	cur, want := m.s.PermissionMode(), c.PermissionMode
	if want == "" {
		return nil
	}
	if !feature[rewindModes](m, "rewind.modes").ran[c.TurnID] && want != ModePlan {
		if cur != ModePlan {
			return nil
		}
		want = m.s.ModeBeforePlan()
	}
	if want == "" || want == cur || (want == ModeDefault && cur == "") {
		return nil
	}
	return m.setMode(want)
}

// rewindWarnings lists what a rewind could not do: files skipped, in
// conflict or failed, and side effects a code restore does not undo. A
// clean rewind has none.
func rewindWarnings(r rewindResult) []string {
	var out []string
	var skipped []string
	var reasons []string
	var backups []string
	for _, f := range r.Files {
		switch {
		case f.Action == "skipped" && strings.HasPrefix(f.Reason, "no snapshot was kept"):
			// Claude Code 2.1.347's texts for a file whose backup failed.
			backups = append(backups, kit.Clean(filepath.Base(f.Path))+rewind.WarnNoBackup)
			continue
		case f.Action == "failed" && (strings.HasPrefix(f.Reason, "read snapshot") || strings.HasPrefix(f.Reason, "snapshot content")):
			backups = append(backups, kit.Clean(filepath.Base(f.Path))+rewind.WarnBackupFailed)
			continue
		}
		switch f.Action {
		case "conflict", "skipped", "failed":
			skipped = append(skipped, kit.Clean(f.Path))
			if f.Reason != "" {
				reasons = append(reasons, kit.Clean(f.Reason))
			}
		}
	}
	if n := len(skipped); n > 0 {
		// Claude Code 2.1.337's text; sxh lists the paths (Claude Code
		// leaves them to --debug).
		reason := "the files changed since the checkpoint"
		if len(reasons) > 0 {
			reason = strings.Join(uniq(reasons), "; ")
		}
		out = append(out, fmt.Sprintf("Restored the code, but skipped %d %s: %s. Skipped files were left untouched.", n, plural(n, "file"), reason))
		out = append(out, skipped...)
	}
	out = append(out, backups...)
	if eff := rewind.Summaries(r.NotRestorable); len(eff) > 0 {
		out = append(out, "Not undone: "+strings.Join(eff, "; "))
	}
	return out
}

// rewindFailed explains refusals; a conflict offers to overwrite.
func (m *Model) rewindFailed(c rewind.Checkpoint, mode string, err error) tea.Cmd {
	var re *daemonlink.RPCError
	if !errors.As(err, &re) || re.Code != daemonlink.CodeConflict || re.Message != "rewind_conflict" {
		return m.Push(kit.NewNotice("notice", theme.Error, rewindErrorText(mode, err)))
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

// rewindErrorText is Claude Code 2.1.337's failure text of a restore.
func rewindErrorText(mode string, err error) string {
	msg := rpcErrText(err)
	switch mode {
	case "code":
		return "Failed to restore the code:\n" + msg
	case "both":
		return "Failed to restore the conversation and code:\n" + msg
	}
	return "Failed to restore the conversation:\n" + msg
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
			return dialogs.Close("rewind-conflict", "")
		},
		Cancel: func() tea.Cmd { return dialogs.Close("rewind-conflict", "") },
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
