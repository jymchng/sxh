package app

import (
	"os"
	"os/exec"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	memdlg "github.com/sxh-io/sxh/internal/tui/dialogs/memory"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// /memory (CMD-35, MEM-11; the TUI viewer part of MEM-17). Data:
// instructions.list, memory.list, memory.get and memory.delete (BE-D1,
// docs/protocol/workspace.md and docs/protocol/memory.md). Files open in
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

func init() {
	commands.Register(&commands.Command{
		Name:        "memory",
		Description: "View and edit instruction and memory files",
		Gate:        string(daemonlink.GateMemoryView),
		Requires:    "needs daemon instructions or memory support",
		Run: func(h commands.Host, args string) tea.Cmd {
			m := modelOf(h)
			if m == nil {
				return nil
			}
			return m.loadMemory(func(m *Model, data memdlg.Data) tea.Cmd {
				if data.Instructions == nil && data.Memory == nil {
					var lines []string
					for _, l := range []string{data.InstructionsNote, data.MemoryNote} {
						if l != "" {
							lines = append(lines, l)
						}
					}
					return m.record("memory", args, strings.Join(lines, "\n"), recSystem, noticeLines(theme.Error, lines...))
				}
				m.openedBy(memdlg.ID, "memory", args)
				return m.Push(memdlg.New(data))
			})
		},
	})
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		switch msg.(type) {
		case memdlg.Refresh, memdlg.Get, memdlg.Delete, memdlg.Edit:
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

// /memory keeps its outcome as a system record when the pane closes, as
// Claude Code 2.1.336 does: "Closed memory", or the files opened in the
// editor ("Opened ./AGENTS.md"; Claude Code closes the pane when it opens
// one, sxh keeps it open and lists them all).
func init() {
	recordOnClose(memdlg.ID, func(_ *Model, o *dialogOpener, _ string) (string, recOpts, bool) {
		if len(o.changes) == 0 {
			return "Closed memory", recSystem, true
		}
		return strings.Join(o.changes, "\n"), recSystem, true
	})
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
// is open) and checks which files exist on this machine. A failing list
// leaves its tab out with the daemon's reason; -32005 from memory.list
// means memory is disabled.
func (m *Model) loadMemory(done func(m *Model, data memdlg.Data) tea.Cmd) tea.Cmd {
	link, ctx := m.o.Link, m.ctx
	p := map[string]any{"session_id": m.sid()}
	instr, mem := m.gate(string(daemonlink.GateInstructions)), m.gate(string(daemonlink.GateMemory))
	data := memdlg.Data{Workspace: m.workspacePath(), Home: m.o.Term.Home, Local: map[string]bool{}}
	return func() tea.Msg {
		if instr {
			var in memdlg.Instructions
			if err := link.Call(ctx, "instructions.list", p, &in); err != nil {
				data.InstructionsNote = "instructions.list failed: " + err.Error()
			} else {
				data.Instructions = &in
			}
		} else {
			data.InstructionsNote = "Listing instruction files needs daemon support (instructions)."
		}
		if mem {
			var l memdlg.List
			switch err := link.Call(ctx, "memory.list", p, &l); {
			case daemonlink.IsCode(err, daemonlink.CodeUnavailable):
				data.MemoryNote = memoryDisabledNote
			case err != nil:
				data.MemoryNote = "memory.list failed: " + err.Error()
			default:
				data.Memory = &l
			}
		} else {
			data.MemoryNote = "Listing memory files needs daemon support (memory)."
		}
		if data.Instructions != nil {
			for _, f := range data.Instructions.Files {
				data.Local[f.Path] = statLocal(f.Path)
			}
		}
		if data.Memory != nil {
			for _, e := range data.Memory.Entries {
				if abs := data.Memory.AbsPath(e.Scope, e.Path); abs != "" {
					data.Local[abs] = statLocal(abs)
				}
			}
		}
		return later(func(m *Model) tea.Cmd { return done(m, data) })
	}
}

// refreshMemory reloads an open /memory pane; a memory file whose detail
// view is open is read again too.
func (m *Model) refreshMemory() tea.Cmd {
	return m.loadMemory(func(m *Model, data memdlg.Data) tea.Cmd {
		d := m.memoryDialog()
		if d == nil {
			return nil
		}
		d.Set(data)
		if scope, path, ok := d.OpenedMemory(); ok && data.Memory != nil {
			return m.getMemory(scope, path)
		}
		return nil
	})
}

func (m *Model) getMemory(scope, path string) tea.Cmd {
	p := map[string]any{"session_id": m.sid(), "scope": scope, "path": path}
	return call(m, "memory.get", p, func(m *Model, c memdlg.Content, err error) tea.Cmd {
		d := m.memoryDialog()
		if d == nil {
			return nil
		}
		if err != nil {
			d.Back()
			d.Flash("memory.get failed: "+err.Error(), theme.Error)
			return nil
		}
		c.Scope, c.Path = scope, path
		d.Show(c)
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
	case memdlg.Get:
		return m.getMemory(msg.Scope, msg.Path)
	case memdlg.Delete:
		p := map[string]any{"session_id": m.sid(), "scope": msg.Scope, "path": msg.Path}
		return call(m, "memory.delete", p, func(m *Model, r struct {
			Deleted []string `json:"deleted"`
		}, err error) tea.Cmd {
			d := m.memoryDialog()
			if d == nil {
				if err != nil {
					return m.failed("memory.delete", err)
				}
				return nil
			}
			if err != nil {
				d.Flash("memory.delete failed: "+err.Error(), theme.Error)
				return nil
			}
			d.Back()
			d.Flash("Deleted "+msg.Scope+" memory "+strings.Join(r.Deleted, ", "), theme.Success)
			return m.refreshMemory()
		})
	case memdlg.Edit:
		return m.editFile(msg.Path)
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

// editFile opens a file of this machine in the editor and reads the lists
// again when the editor exits. A path that is not here is on the sxh-daemon
// host: that is said instead.
func (m *Model) editFile(path string) tea.Cmd {
	d := m.memoryDialog()
	if !statLocal(path) {
		if d != nil {
			d.Flash(term.HomeRel(path, m.o.Term.Home)+" is not on this machine: it lives on the sxh-daemon host", theme.Warning)
		}
		return nil
	}
	return execEditor(memoryEditorCmd(path), func(err error) tea.Msg {
		return later(func(m *Model) tea.Cmd {
			if d := m.memoryDialog(); d != nil && err != nil {
				d.Flash("editor failed: "+err.Error(), theme.Error)
			}
			if o := m.opener(memdlg.ID); o != nil {
				shown := term.HomeRel(path, m.o.Term.Home)
				if err != nil {
					o.changes = append(o.changes, "Couldn't open "+shown+": "+err.Error())
				} else {
					o.changes = append(o.changes, "Opened "+shown)
				}
			}
			return m.refreshMemory()
		})
	})
}
