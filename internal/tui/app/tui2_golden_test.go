package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/composer"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// tui2Scenarios are the composer surfaces (TUI-2) rendered at the four
// reference sizes, like TestGoldenScreens.
var tui2Scenarios = []struct {
	name     string
	features []string
	opts     func(t *testing.T, o *Options)
	setup    func(f *fixture, link *scriptLink)
}{
	{name: "history-search", setup: func(f *fixture, _ *scriptLink) {
		h := f.m.comp.History()
		for i, p := range []string{"run the unit tests", "fix the flaky test in calc_test.py", "write the README"} {
			_ = h.Append(composer.HistoryEntry{TS: fixedNow.Add(time.Duration(i-10) * time.Minute), Workspace: "/home/dev/src/calc", SessionID: "ses-1", Text: p})
		}
		f.typeText("my draft")
		f.key("ctrl+r")
		f.typeText("test")
	}},
	{name: "shell", features: []string{"user_shell"}, setup: func(f *fixture, _ *scriptLink) {
		ev := f.ev("message.created", map[string]any{"item_id": "it-1", "type": state.ItemUserShell})
		ev.Item = item("it-1", "", state.ItemUserShell, 1, map[string]any{
			"shell_id": "sh1", "command": "git status --short", "stdout": " M calc.py\n?? notes.txt\n", "exit_code": 0,
		})
		f.emit(ev)
		f.typeText("!")
		f.typeText("ls -la")
	}},
	{name: "mentions", features: []string{"workspace_files"}, setup: func(f *fixture, link *scriptLink) {
		link.on("workspace.files", func(map[string]any) (any, error) {
			return map[string]any{"files": []map[string]any{
				{"path": "src", "kind": "dir"}, {"path": "src/calc.py", "kind": "file"},
				{"path": "src/calc_test.py", "kind": "file"}, {"path": "docs/calc.md", "kind": "file"},
			}, "total": 4}, nil
		})
		f.typeText("explain @calc")
	}},
	{name: "vim-normal", opts: func(_ *testing.T, o *Options) { o.EditorMode = "vim" }, setup: func(f *fixture, _ *scriptLink) {
		f.typeText("refactor div() to raise on zero")
		f.key("esc")
	}},
	{name: "keybindings-warning", opts: func(t *testing.T, o *Options) {
		path := filepath.Join(t.TempDir(), "keybindings.json")
		if err := os.WriteFile(path, []byte(`{"bindings": [{"context": "Global", "bindings": {"ctrl+q": "no:such"}}]}`), 0o644); err != nil {
			t.Fatal(err)
		}
		o.KeysPath = path
		_, o.KeyDiagnostics = keymap.LoadFile(path) // as cmd/sxh-tui does at start
	}, setup: func(f *fixture, _ *scriptLink) {
		f.advance(10 * time.Second)
	}},
}

func TestGoldenTUI2Screens(t *testing.T) {
	for _, sc := range tui2Scenarios {
		for _, sz := range goldenSizes {
			t.Run(fmt.Sprintf("%s/%dx%d", sc.name, sz[0], sz[1]), func(t *testing.T) {
				link := newScriptLink(sc.features...)
				f := newFixtureWith(t, fixtureOpts{link: link, opts: func(o *Options) {
					if sc.opts != nil {
						sc.opts(t, o)
					}
				}})
				f.send(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
				sc.setup(f, link)
				f.checkFrame()
				lines, _ := f.m.Render(sz[0], sz[1])
				base := fmt.Sprintf("%s_%dx%d", sc.name, sz[0], sz[1])
				golden(t, base+".plain", f.screen()+"\n")
				golden(t, base+".ansi", strings.Join(lines, "\n")+"\n")
			})
		}
	}
}
