package app

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/term"
)

// The Auto mode tab of /permissions (PERM-28): the dialog decides the new
// value of a list; this file writes it to the user settings
// (settings.update, scope user, key autoMode.<section>), opens the editor
// on the built-in rules or the environment document, and records what
// changed under "/permissions" when the dialog closes, as Claude Code
// 2.1.337 does:
//
//	❯ /permissions
//	  ⎿  Added auto mode soft deny rule Never touch files under /srv/prod
//	     Disabled the built-in auto mode soft deny rules

func init() {
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		switch msg.(type) {
		case dialogs.AutoRuleIntent:
			return func(m *Model, msg tea.Msg) tea.Cmd { return m.autoRuleEdit(msg.(dialogs.AutoRuleIntent)) }
		case dialogs.AutoEditorIntent:
			return func(m *Model, msg tea.Msg) tea.Cmd { return m.autoEditor(msg.(dialogs.AutoEditorIntent)) }
		case dialogs.AutoOutcomesIntent:
			return func(m *Model, msg tea.Msg) tea.Cmd {
				var lines []string
				for _, o := range msg.(dialogs.AutoOutcomesIntent).Outcomes {
					lines = append(lines, o.Text+o.Bold+o.Tail)
				}
				text := strings.Join(lines, "\n")
				return m.record("permissions", "", text, recUser, noticeFallback(text))
			}
		}
		return nil
	})
}

// autoRuleEdit writes one list of the user's autoMode settings.
func (m *Model) autoRuleEdit(in dialogs.AutoRuleIntent) tea.Cmd {
	params := map[string]any{"session_id": m.sid(), "scope": "user", "key": "autoMode." + in.Section, "op": "set", "value": in.List}
	if in.Unset {
		params["op"] = "unset"
		delete(params, "value")
	}
	return call(m, "settings.update", params, func(m *Model, _ json.RawMessage, err error) tea.Cmd {
		d, ok := m.dlg.Get("permissions").(*dialogs.Permissions)
		if !ok {
			return nil
		}
		out := dialogs.AutoOutcome{Text: in.Done, Bold: in.Bold}
		if err != nil {
			out = dialogs.AutoOutcome{Text: in.Failed, Bold: in.Bold, Tail: " — " + errText(err)}
		}
		d.AutoDone(out)
		return m.loadRules()
	})
}

// autoEditorFile is the working file the editor opens; purpose is
// "auto-view" (the built-in rules, read only) or "auto-env".
type autoEditorFile struct {
	lines     []string
	own       bool // the user's list keeps "$defaults"
	replacing bool
}

// autoEditor opens the editor on the built-in rules of a section or on
// the environment document.
func (m *Model) autoEditor(in dialogs.AutoEditorIntent) tea.Cmd {
	d, _ := m.dlg.Get("permissions").(*dialogs.Permissions)
	note := func(s string) tea.Cmd {
		if d != nil {
			d.AutoNote(s)
		}
		return nil
	}
	name, text := "sxh-auto-mode-"+in.Section+"-*.md", strings.Join(in.Lines, "\n")+"\n"
	if in.View {
		var b strings.Builder
		for _, l := range in.Lines {
			b.WriteString("- " + l + "\n")
		}
		text = b.String()
	}
	f, err := os.CreateTemp("", name)
	if err != nil {
		return note("Couldn't write the file: " + err.Error())
	}
	_, werr := f.WriteString(text)
	if err := errors.Join(werr, f.Close()); err != nil {
		_ = os.Remove(f.Name())
		return note("Couldn't write the file: " + err.Error())
	}
	if in.View {
		note("Opening " + f.Name())
		return m.openEditor(f.Name(), "auto-view", "")
	}
	st := feature[autoEditorFile](m, "auto_editor")
	*st = autoEditorFile{lines: in.Lines, replacing: in.Replacing}
	return m.openEditor(f.Name(), "auto-env", text)
}

// autoEditorDone handles the editor's exit: a viewed file is removed; a
// saved environment document becomes the user's autoMode.environment.
func (m *Model) autoEditorDone(r editorDoneMsg) tea.Cmd {
	defer os.Remove(r.path)
	d, _ := m.dlg.Get("permissions").(*dialogs.Permissions)
	if r.purpose == "auto-view" {
		if r.err != nil && d != nil {
			d.AutoNote("Wrote " + filepath.Base(r.path) + " · couldn't open the editor")
		}
		return nil
	}
	if d == nil {
		return nil
	}
	if r.err != nil {
		d.AutoNote("The editor exited with an error; the environment is unchanged: " + r.err.Error())
		return nil
	}
	data, err := os.ReadFile(r.path)
	if err != nil {
		d.AutoNote("Couldn't read the file: " + err.Error())
		return nil
	}
	st := feature[autoEditorFile](m, "auto_editor")
	var lines []string
	for _, l := range strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n") {
		if l = strings.TrimSpace(term.Sanitize(l, term.Inline)); l != "" && l != dialogs.AutoDefaultsToken {
			lines = append(lines, l)
		}
	}
	if !st.replacing && strings.Join(lines, "\n") == strings.Join(st.lines, "\n") {
		return nil // nothing changed
	}
	in := dialogs.AutoRuleIntent{Section: "environment", List: lines, Unset: len(lines) == 0,
		Done: "Saved your auto mode environment document", Failed: "Couldn't save the environment"}
	if st.replacing && len(lines) > 0 {
		in.Done = "Replaced the built-in auto mode environment with your own document"
	}
	return m.autoRuleEdit(in)
}

// autoEditorName is the editor's program name, for "View in editor (vi)".
func autoEditorName() string {
	f := strings.Fields(editorCommand())
	if len(f) == 0 {
		return ""
	}
	return filepath.Base(f[0])
}
