package app

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
)

// fakeNativeCopy replaces the native copy for a test.
func fakeNativeCopy(t *testing.T, err error) *[]string {
	var got []string
	saved := nativeCopy
	nativeCopy = func(s string) error { got = append(got, s); return err }
	t.Cleanup(func() { nativeCopy = saved })
	return &got
}

func exportFixture(t *testing.T) *fixture {
	return newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		l.Respond("session.export", map[string]any{"format": "text", "content": "> write a calculator\n\nDone: calc.go\n", "items": 2})
	}, "session_export")
}

func TestExportToFile(t *testing.T) {
	f := exportFixture(t)
	dir := t.TempDir()
	f.m.o.Workspace = dir
	f.command("/export notes.md")
	var p struct {
		SessionID string `json:"session_id"`
		Format    string `json:"format"`
	}
	lastParams(t, f.link, "session.export", &p)
	if p.SessionID != "ses-1" || p.Format != "markdown" {
		t.Fatalf("params %+v", p)
	}
	b, err := os.ReadFile(filepath.Join(dir, "notes.md"))
	if err != nil || !strings.Contains(string(b), "write a calculator") {
		t.Fatalf("file %q %v", b, err)
	}
	f.mustContain("Conversation exported to:", "notes.md (2", "items, text)")
}

func TestGoldenExportMenu(t *testing.T) {
	goldens(t, "export-menu", exportFixture, func(f *fixture) { f.command("/export") })
}

func TestExportMenuClipboardAndFile(t *testing.T) {
	got := fakeNativeCopy(t, nil)
	f := exportFixture(t)
	f.command("/export")
	f.mustContain("Export conversation", "1. Copy to clipboard", "2. Save to file")
	f.key("enter")
	if len(*got) != 1 || !strings.Contains((*got)[0], "write a calculator") {
		t.Fatalf("clipboard %q", *got)
	}
	if f.toastText() != "Conversation copied to clipboard" {
		t.Fatalf("toast %q", f.toastText())
	}
	dir := t.TempDir()
	f.m.o.Workspace = dir
	f.command("/export")
	f.key("2")
	f.mustContain("Save conversation", "File: 2026-12-02-calc-mod.txt")
	f.key("enter")
	if _, err := os.Stat(filepath.Join(dir, "2026-12-02-calc-mod.txt")); err != nil {
		t.Fatal(err)
	}
	g := newTUI4Fixture(t, nil)
	g.command("/export x.txt")
	if !strings.Contains(g.toastText(), "export") {
		t.Fatalf("closed gate toast %q", g.toastText())
	}
}

func TestExportError(t *testing.T) {
	f := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		l.Handle("session.export", func(any) (any, error) { return nil, errors.New("boom") })
	}, "session_export")
	f.command("/export a.txt")
	if f.toastText() != "export failed: boom" {
		t.Fatalf("toast %q", f.toastText())
	}
}

func reply(f *fixture, id string, seq int64, text string) {
	ev := f.ev("message.created", map[string]any{"item_id": id, "turn_id": "t1", "type": state.ItemAssistant})
	ev.Item = item(id, "t1", state.ItemAssistant, seq, map[string]any{"text": text})
	f.emit(ev)
}

func TestCopyLastAndNthReply(t *testing.T) {
	got := fakeNativeCopy(t, nil)
	f := newTUI4Fixture(t, nil)
	f.command("/copy")
	if f.toastText() != "No reply to copy yet" {
		t.Fatalf("toast %q", f.toastText())
	}
	reply(f, "a1", 1, "first **reply**")
	reply(f, "a2", 2, "second reply")
	f.command("/copy")
	f.command("/copy 2")
	if len(*got) != 2 || (*got)[0] != "second reply" || (*got)[1] != "first **reply**" {
		t.Fatalf("clipboard %q", *got)
	}
	f.command("/copy 5")
	if f.toastText() != "Only 2 replies in this session" {
		t.Fatalf("toast %q", f.toastText())
	}
}

func TestCopyCodeBlockPicker(t *testing.T) {
	got := fakeNativeCopy(t, term.ErrNoClipboardTool)
	f := newTUI4Fixture(t, nil)
	reply(f, "a1", 1, "Here:\n\n```go\nfunc main() {}\n```\n\nand\n\n```sh\ngo run .\n```\n")
	f.command("/copy")
	f.mustContain("Copy to clipboard", "1. Full response", "2. Code block 1 · go · 1 line", "3. Code block 2 · sh · 1 line")
	f.key("3")
	if len(*got) != 1 || (*got)[0] != "go run ." {
		t.Fatalf("clipboard %q", *got)
	}
	if !strings.Contains(f.toastText(), "OSC 52") {
		t.Fatalf("toast %q", f.toastText())
	}
}

func TestGoldenCopyPicker(t *testing.T) {
	goldens(t, "copy-picker", func(t *testing.T) *fixture { return newTUI4Fixture(t, nil) }, func(f *fixture) {
		reply(f, "a1", 1, "Here:\n\n```go\nfunc main() {}\n```\n")
		f.command("/copy")
	})
}

// CMD-21: the picker's last entry, like CC's "always" option, copies the
// full reply and saves copyFullResponse; with it set (or set in /config)
// /copy no longer asks.
func TestCopySkipPickerSetting(t *testing.T) {
	got := fakeNativeCopy(t, term.ErrNoClipboardTool)
	f := newTUI4Fixture(t, nil)
	f.m.o.ConfigDir = t.TempDir()
	text := "Here:\n\n```go\nfunc main() {}\n```\n"
	reply(f, "a1", 1, text)
	f.command("/copy")
	f.mustContain("3. Always copy the full response")
	f.key("3")
	if len(*got) != 1 || (*got)[0] != strings.TrimRight(text, "\n") && (*got)[0] != text {
		t.Fatalf("clipboard %q", *got)
	}
	if !f.m.loadSettings().Bool("copyFullResponse", false) {
		t.Fatal("copyFullResponse not saved")
	}
	f.command("/copy")
	if f.topID() == "copy" || len(*got) != 2 {
		t.Fatalf("picker shown with copyFullResponse on (top %q, copies %d)", f.topID(), len(*got))
	}
	f.command("/config copyFullResponse=off")
	f.command("/copy")
	if f.topID() != "copy" {
		t.Fatalf("picker not shown after copyFullResponse=off (top %q)", f.topID())
	}
}
