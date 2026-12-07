package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/prefs"
	"github.com/sxh-io/sxh/internal/tui/prefs/prefstest"
	"github.com/sxh-io/sxh/internal/tui/term"
)

// prefsOf is the preference snapshot of a user settings file holding js.
func prefsOf(t *testing.T, js string) *prefs.Values {
	t.Helper()
	d := prefstest.New(t, filepath.Join(t.TempDir(), "home"), filepath.Join(t.TempDir(), "ws"))
	if js != "" {
		if !json.Valid([]byte(js)) {
			t.Fatalf("test JSON: %s", js)
		}
		if err := os.WriteFile(d.UserFile(), []byte(js), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s := &prefs.Store{Link: d, Workspace: d.Workspace, SessionID: "ses-1", Home: d.Layout()}
	v, err := s.Load(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func noEnv(string) string { return "" }

// editorMode "vim" in the user settings starts the composer in vim mode;
// vimInsertModeRemaps is read with it, Claude Code's "<Esc>" target as
// the composer's esc key (COMP-27, CONF-121).
func TestTUIConfigEditorMode(t *testing.T) {
	tc := configFrom(prefsOf(t, `{"editorMode": "vim", "vimInsertModeRemaps": {"jj": "<Esc>"}}`), noEnv)
	if tc.editorMode() != "vim" || tc.VimInsertModeRemaps["jj"] != "esc" {
		t.Errorf("editorMode = %q, remaps = %v", tc.editorMode(), tc.VimInsertModeRemaps)
	}
	for js, want := range map[string]string{`{"editorMode": "normal"}`: "", `{}`: ""} {
		if got := configFrom(prefsOf(t, js), noEnv).editorMode(); got != want {
			t.Errorf("%s: editorMode = %q, want %q", js, got, want)
		}
	}
	_ = term.Caps{}
}
