package app

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
)

// /vim toggles vim mode (COMP-27) and stores the choice as editorMode in
// tui.json ("vim" or "normal"), keeping every other key of the file.

func init() {
	commands.Register(&commands.Command{
		Name:        "vim",
		Description: "Toggle between vim and normal editing modes",
		Run: func(h commands.Host, _ string) tea.Cmd {
			m := h.(host).m
			on := !m.comp.VimEnabled()
			m.comp.SetVim(on, m.o.VimRemaps)
			mode, msg := "normal", "Editor mode set to normal"
			if on {
				mode, msg = "vim", "Editor mode set to vim · Esc for NORMAL, i for INSERT"
			}
			if err := saveEditorMode(m.o.ConfigPath, mode); err != nil {
				msg += " · not saved: " + err.Error()
			}
			m.toasts.Show(msg, m.now, 5*time.Second)
			return nil
		},
	})
}

// saveEditorMode writes editorMode into tui.json (atomically; a broken
// file is left alone and reported).
func saveEditorMode(path, mode string) error {
	if path == "" {
		return nil
	}
	cfg := map[string]any{}
	raw, err := os.ReadFile(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return err
	default:
		if err := json.Unmarshal(raw, &cfg); err != nil {
			return errors.New(filepath.Base(path) + " is not valid JSON")
		}
	}
	delete(cfg, "editor_mode")
	cfg["editorMode"] = mode
	out, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(out, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
