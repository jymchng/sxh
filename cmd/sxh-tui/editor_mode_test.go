package main

import (
	"os"
	"path/filepath"
	"testing"
)

// tui.json editorMode (or editor_mode) "vim" starts the composer in vim
// mode; vimInsertModeRemaps is read with it (COMP-27).
func TestTUIConfigEditorMode(t *testing.T) {
	dir := t.TempDir()
	load := func(js string) tuiConfig {
		t.Helper()
		p := filepath.Join(dir, "tui.json")
		if err := os.WriteFile(p, []byte(js), 0o600); err != nil {
			t.Fatal(err)
		}
		tc, err := loadTUIConfig(p)
		if err != nil {
			t.Fatal(err)
		}
		return tc
	}
	tc := load(`{"editorMode": "vim", "vimInsertModeRemaps": {"jj": "esc"}}`)
	if tc.editorMode() != "vim" || tc.VimInsertModeRemaps["jj"] != "esc" {
		t.Errorf("editorMode = %q, remaps = %v", tc.editorMode(), tc.VimInsertModeRemaps)
	}
	for js, want := range map[string]string{
		`{"editor_mode": "VIM"}`:                         "vim",
		`{"editorMode": "normal", "editor_mode": "vim"}`: "",
		`{}`: "",
	} {
		if got := load(js).editorMode(); got != want {
			t.Errorf("%s: editorMode = %q, want %q", js, got, want)
		}
	}
}
