package app

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// Claude Code 2.1.358, live (OWN-122): a draft that gets its second
// line shows "ctrl+g to edit in Vim" at the right of the notifications
// row for five seconds: after a typed newline and after a paste of two
// lines, each time a one-line draft becomes longer, not for a third
// line; it goes when the draft is cleared. sxh had no such notice.
func TestEditorNoticeOfAMultiLineDraft(t *testing.T) {
	old := editorLookPath
	t.Cleanup(func() { editorLookPath = old })
	editorLookPath = func(n string) (string, error) {
		if n == "vi" {
			return "/usr/bin/vi", nil
		}
		return "", errors.New("not found")
	}
	const notice = "ctrl+g to edit in Vim"
	f := newFixture(t, daemonlink.RoleApprover)
	f.typeText("line one")
	if strings.Contains(f.screen(), notice) {
		t.Fatalf("notice on a one-line draft:\n%s", f.screen())
	}
	f.key("shift+enter")
	if row := f.noticeRow(); !strings.HasSuffix(strings.TrimRight(row, " "), notice) {
		t.Fatalf("no notice after the second line began: %q\n%s", row, f.screen())
	}
	f.advance(4900 * time.Millisecond)
	if !strings.Contains(f.screen(), notice) {
		t.Fatalf("notice gone before 5 s:\n%s", f.screen())
	}
	f.advance(200 * time.Millisecond)
	if strings.Contains(f.screen(), notice) {
		t.Fatalf("notice still shown after 5 s:\n%s", f.screen())
	}
	f.typeText("line two")
	f.key("shift+enter") // a third line
	if strings.Contains(f.screen(), notice) {
		t.Fatalf("notice for a third line:\n%s", f.screen())
	}
	f.key("ctrl+c") // clears the draft
	f.typeText("again")
	f.key("shift+enter")
	if !strings.Contains(f.screen(), notice) {
		t.Fatalf("no notice for the next draft:\n%s", f.screen())
	}
	f.key("ctrl+c")
	if strings.Contains(f.screen(), notice) {
		t.Fatalf("notice kept after the draft was cleared:\n%s", f.screen())
	}
	f.paste("pasted one\npasted two")
	if !strings.Contains(f.screen(), notice) {
		t.Fatalf("no notice after a paste of two lines:\n%s", f.screen())
	}
}
