package app

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	memdlg "github.com/sxh-io/sxh/internal/tui/dialogs/memory"
	"github.com/sxh-io/sxh/internal/tui/prefs"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// /memory (CMD-35, MEM-11) as Claude Code 2.1.337. Data:
// instructions.list and memory.list (BE-D1, docs/protocol/workspace.md
// and docs/protocol/memory.md); Auto-memory writes autoMemoryEnabled
// (settings.update). Files open in
// $EDITOR only when they exist on this machine; sxh-daemon may run elsewhere.

// memoryDisabledNote is shown when memory.list answers -32005.
const memoryDisabledNote = "Memory is disabled in sxh-daemon (memory.disabled): there are no memory files to show."

// execEditor suspends the TUI and runs the editor (a seam for tests).
var execEditor = func(c *exec.Cmd, done func(err error) tea.Msg) tea.Cmd {
	return tea.ExecProcess(c, done)
}

// statLocal reports whether path exists on this machine (a seam for
// tests).
var statLocal = func(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// autoMemoryPref is the autoMemoryEnabled setting (default on).
var autoMemoryPref = prefs.U("autoMemoryEnabled")

// ensureLocal creates a missing file (and its directory) before the
// editor opens it, as Claude Code does; a folder path is created as a
// directory. It reports whether the file is read-only (a seam for tests).
var ensureLocal = func(path string, dir bool) (readOnly bool, err error) {
	if dir {
		return false, os.MkdirAll(path, 0o755)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return false, err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE, 0o644)
	if err != nil {
		if os.IsPermission(err) {
			return true, nil
		}
		return false, err
	}
	return false, f.Close()
}

func init() {
	commands.Register(&commands.Command{
		Name:        "memory",
		Description: "Edit AGENTS.md files and memory settings",
		Gate:        string(daemonlink.GateMemoryView),
		Requires:    "needs daemon instructions or memory support",
		Run: func(h commands.Host, args string) tea.Cmd {
			m := modelOf(h)
			if m == nil {
				return nil
			}
			// Claude Code opens the pane at once with "Loading memory
			// files…" and fills it when the lists arrive.
			m.openedBy(memdlg.ID, "memory", args)
			push := m.Push(memdlg.New(memdlg.Data{Loading: true}))
			return tea.Batch(push, m.loadMemory(func(m *Model, data memdlg.Data, notes []string) tea.Cmd {
				if data.Instructions == nil && data.Memory == nil {
					m.takeOpener(memdlg.ID)
					return tea.Batch(dialogs.Close(memdlg.ID, ""), m.record("memory", args, strings.Join(notes, "\n"), recSystem, noticeLines(theme.Error, notes...)))
				}
				data.LastPath = feature[memoryState](m, "memory").lastPath[m.sid()]
				if d := m.memoryDialog(); d != nil {
					d.Set(data)
				}
				return nil
			}))
		},
	})
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		switch msg.(type) {
		case memdlg.Refresh, memdlg.Open, memdlg.SetAutoMemory:
			return func(m *Model, msg tea.Msg) tea.Cmd { return m.memoryIntent(msg) }
		}
		return nil
	})
	// A memory file changed (the model's memory tool, another client): an
	// open /memory pane reads the lists again.
	RegisterEventHook(func(m *Model, ev state.Event) tea.Cmd {
		if ev.Type != "memory.updated" || m.memoryDialog() == nil {
			return nil
		}
		return m.refreshMemory()
	})
}

// Esc keeps Claude Code's "Closed memory" (system); opening a file
// closes the pane with the "Opened <path>" record instead.
func init() {
	recordOnClose(memdlg.ID, func(_ *Model, o *dialogOpener, _ string) (string, recOpts, bool) {
		return "Closed memory", recSystem, true
	})
}

// memoryState remembers, per session, the file /memory opened last
// (Claude Code's memorySelectorLastPath): the file list starts on it.
type memoryState struct{ lastPath map[string]string }

func (m *Model) rememberMemoryPath(p string) {
	st := feature[memoryState](m, "memory")
	if st.lastPath == nil {
		st.lastPath = map[string]string{}
	}
	st.lastPath[m.sid()] = p
}

func (m *Model) memoryDialog() *memdlg.Dialog {
	d, _ := m.dlg.Get(memdlg.ID).(*memdlg.Dialog)
	return d
}

// workspacePath is the attached session's workspace (the daemon's view),
// falling back to the directory the TUI was started in.
func (m *Model) workspacePath() string {
	if ws := m.s.Info().WorkspacePath; ws != "" {
		return ws
	}
	return m.o.Workspace
}

// loadMemory reads instructions.list and memory.list (each when its gate
// is open). notes say why a list is missing.
func (m *Model) loadMemory(done func(m *Model, data memdlg.Data, notes []string) tea.Cmd) tea.Cmd {
	link, ctx := m.o.Link, m.ctx
	p := map[string]any{"session_id": m.sid()}
	instr, mem := m.gate(string(daemonlink.GateInstructions)), m.gate(string(daemonlink.GateMemory))
	ws := m.workspacePath()
	data := memdlg.Data{Workspace: ws, Home: m.o.Term.Home, Git: statLocal(filepath.Join(ws, ".git")),
		AutoMemory: m.prefs.Bool(autoMemoryPref, true),
		// Claude Code 2.1.346: a background session cannot turn
		// Auto-memory on (knowledge 02 "/memory dialog").
		Background: m.s.Info().Metadata["background"] == "1"}
	return func() tea.Msg {
		var notes []string
		if instr {
			var in memdlg.Instructions
			if err := link.Call(ctx, "instructions.list", p, &in); err != nil {
				notes = append(notes, "instructions.list failed: "+err.Error())
			} else {
				data.Instructions = &in
			}
		} else {
			notes = append(notes, "Listing instruction files needs daemon support (instructions).")
		}
		if mem {
			var l memdlg.List
			switch err := link.Call(ctx, "memory.list", p, &l); {
			case daemonlink.IsCode(err, daemonlink.CodeUnavailable):
				notes = append(notes, memoryDisabledNote)
				data.AutoMemory, data.AutoMemoryOff = false, "disabled in sxh-daemon"
			case err != nil:
				notes = append(notes, "memory.list failed: "+err.Error())
			default:
				data.Memory = &l
			}
		} else {
			notes = append(notes, "Listing memory files needs daemon support (memory).")
		}
		return later(func(m *Model) tea.Cmd { return done(m, data, notes) })
	}
}

// refreshMemory reloads an open /memory pane.
func (m *Model) refreshMemory() tea.Cmd {
	return m.loadMemory(func(m *Model, data memdlg.Data, _ []string) tea.Cmd {
		if d := m.memoryDialog(); d != nil {
			data.LastPath = feature[memoryState](m, "memory").lastPath[m.sid()]
			d.Set(data)
		}
		return nil
	})
}

func (m *Model) memoryIntent(msg tea.Msg) tea.Cmd {
	if m.memoryDialog() == nil {
		return nil
	}
	switch msg := msg.(type) {
	case memdlg.Refresh:
		return m.refreshMemory()
	case memdlg.SetAutoMemory:
		if msg.On && m.s.Info().Metadata["background"] == "1" {
			return nil // a background session cannot turn it on
		}
		params := map[string]any{"session_id": m.sid(), "scope": "user", "key": "autoMemoryEnabled", "op": "set", "value": msg.On}
		return call(m, "settings.update", params, func(m *Model, _ json.RawMessage, err error) tea.Cmd {
			d := m.memoryDialog()
			if err != nil {
				if d != nil {
					d.Flash("Couldn't save Auto-memory: "+errText(err), theme.Error)
				}
				return nil
			}
			m.prefs = m.prefs.With(autoMemoryPref, msg.On)
			if d != nil {
				d.AutoMemory(msg.On)
			}
			return nil
		})
	case memdlg.Open:
		if msg.Dir {
			return m.openMemoryFolder(msg)
		}
		m.rememberMemoryPath(msg.Path)
		return m.openMemoryFile(msg)
	}
	return nil
}

// memoryEditorCmd builds the editor invocation for path from main's
// editorArgv ($VISUAL, then $EDITOR, then vi; the variable may carry
// arguments such as "code -w").
func memoryEditorCmd(path string) *exec.Cmd {
	ed := editorArgv()
	return exec.Command(ed[0], append(ed[1:], path)...)
}

// editorHint is Claude Code's line under "Opened <path>".
func editorHint() string {
	for _, v := range []string{"VISUAL", "EDITOR"} {
		if val := os.Getenv(v); strings.TrimSpace(val) != "" {
			return "> Using $" + v + "=\"" + val + "\". To change editor, set $EDITOR or $VISUAL environment variable."
		}
	}
	return "> To use a different editor, set the $EDITOR or $VISUAL environment variable."
}

// openMemoryFolder opens a memory folder as Claude Code does: it is
// created if missing and handed to the system's file manager (xdg-open,
// open); the pane stays open and nothing is recorded. A folder that is
// not on this machine cannot be opened from here.
func (m *Model) openMemoryFolder(o memdlg.Open) tea.Cmd {
	return func() tea.Msg {
		if _, err := ensureLocal(o.Path, true); err == nil {
			_ = openTarget(o.Path)
		}
		return nil
	}
}

// openMemoryFile closes the pane and opens the file in the editor, as
// Claude Code does; the record (system) says what happened: "Opened
// <path>" and the editor hint, or why it could not open. A path that is
// not on this machine lives on the sxh-daemon host.
func (m *Model) openMemoryFile(o memdlg.Open) tea.Cmd {
	opener := m.takeOpener(memdlg.ID)
	command, args := "memory", ""
	if opener != nil {
		command, args = opener.command, opener.args
	}
	closeCmd := dialogs.Close(memdlg.ID, "")
	rec := func(m *Model, text string) tea.Cmd {
		if opener == nil {
			return noticeFallback(text)(m)
		}
		return m.record(command, args, text, recSystem, noticeFallback(text))
	}
	dir := o.Dir
	if p := filepath.Dir(o.Path); !statLocal(o.Path) && !statLocal(p) && !statLocal(filepath.Dir(p)) {
		return tea.Batch(closeCmd, rec(m, "Couldn't open "+o.Shown+": it is not on this machine (it lives on the sxh-daemon host)"))
	}
	readOnly, err := ensureLocal(o.Path, dir)
	if err != nil {
		return tea.Batch(closeCmd, rec(m, "Couldn't open "+o.Shown+": "+err.Error()))
	}
	note := ""
	if readOnly {
		note = "\n\n> This file is read-only, so your changes may not save. Check its permissions."
	}
	return tea.Batch(closeCmd, execEditor(memoryEditorCmd(o.Path), func(err error) tea.Msg {
		return later(func(m *Model) tea.Cmd {
			var ee *exec.Error
			switch {
			case errors.As(err, &ee):
				return rec(m, "Couldn't open "+o.Shown+" in an editor. If no editor is configured, set $EDITOR or $VISUAL, then run /memory again."+note)
			case err != nil:
				return rec(m, "Couldn't open "+o.Shown+": "+err.Error())
			}
			return rec(m, "Opened "+o.Shown+note+"\n\n"+editorHint())
		})
	}))
}
