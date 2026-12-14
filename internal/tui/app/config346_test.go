package app

import (
	"strings"
	"testing"

	cfgdlg "github.com/sxh-io/sxh/internal/tui/dialogs/config"
)

// OWN-060: /config as Claude Code 2.1.346, live 2026-12-14
// (docs/cc-parity/config-2.1.346.md, captures cc-2.1.346/config).

// The Messaging group holds "Messages from your other sessions" and
// "Always deliver in this session" ("Messaging  2 settings ›", after
// Dialog expiry).
func TestConfig346MessagingGroup(t *testing.T) {
	f := cfgFixture(t, nil, nil, "session_always_deliver")
	f.command("/config")
	d := f.m.dlg.Get(cfgdlg.ID).(*cfgdlg.Dialog)
	var ids []string
	for _, r := range d.Tab(ConfigTabName).(*cfgdlg.Settings).Rows() {
		ids = append(ids, r.Key+":"+r.Group)
	}
	got := strings.Join(ids, " ")
	if !strings.Contains(got, "dialogExpiry: crossSessionInbound:messaging alwaysDeliverInSession:messaging cc-plugin-agents-md") {
		t.Fatalf("rows: %s", got)
	}
	f.key("esc") // to the list
	for i := 0; i < 60 && !strings.Contains(f.screen(), "❯ Messaging"); i++ {
		f.key("down")
	}
	f.mustContain("❯ Messaging", "2 settings ›")
	f.key("enter")
	// The group's name field is its longest name and two cells.
	f.mustContain("Messages from your other sessions  default ›", "Always deliver in this session     off ›")

	// sxh keeps it listed with hold, the one value it acts on (D13;
	// Claude Code 2.1.346 drops it once the row is set).
	f = cfgFixture(t, map[string]string{"settings.json": `{"crossSessionInbound":"hold"}`}, nil, "session_always_deliver")
	f.command("/config")
	found := false
	for _, r := range f.m.dlg.Get(cfgdlg.ID).(*cfgdlg.Dialog).Tab(ConfigTabName).(*cfgdlg.Settings).Rows() {
		found = found || r.Key == "alwaysDeliverInSession"
	}
	if !found {
		t.Fatal("Always deliver not listed with hold")
	}
}

// The search matches ids, option values, search text and group names,
// puts the names that start with the query first, and words a miss as
// Claude Code does.
func TestConfig346Search(t *testing.T) {
	f := plainCfg(t)
	f.command("/config")
	f.typeText("vim")
	f.mustContain("Editor mode") // an option value
	f.key("esc")
	f.typeText("autocompact")
	f.mustContain("Auto-compact window") // searchText
	f.key("esc")
	f.typeText("messag")
	f.mustContain("Messages from your other sessions") // the group
	f.key("esc")
	f.typeText("auto")
	scr := f.screen()
	if a, b := strings.Index(scr, "Auto-update channel"), strings.Index(scr, "Use auto mode during plan"); a < 0 || b < 0 || a > b {
		t.Fatalf("label prefixes first:\n%s", scr)
	}
	f.mustContain("Time format", "Question auto-continue timeout")
	var keys []string
	for _, r := range cfgdlg.Search(f.m.settingRows(), "auto") {
		keys = append(keys, r.Key)
	}
	// The plugin option matches by its description ("auto-memory"), last.
	if len(keys) == 0 || keys[len(keys)-1] != "cc-plugin-agents-md.instructionFiles" {
		t.Fatalf("auto: %v", keys)
	}
	f.key("esc")
	f.typeText("acw")
	f.mustContain(`  No settings match "acw"`)
}

// Esc on the empty search line goes to the list, Esc there closes; Tab
// switches tabs only from the tab row.
func TestConfig346EscAndTab(t *testing.T) {
	f := plainCfg(t)
	f.command("/config")
	f.key("tab")
	f.mustContain("⌕ Search settings…", "↑ to switch tabs")
	f.key("esc")
	f.mustContain("❯ Auto-compact", "space to toggle")
	f.key("tab")
	f.mustContain("❯ Auto-compact", "space to toggle")
	f.key("esc")
	if f.topID() != "" {
		t.Fatalf("Esc in the list did not close: %q", f.topID())
	}
	f.command("/config")
	f.key("up")
	f.key("tab")
	if d := f.m.dlg.Get(cfgdlg.ID).(*cfgdlg.Dialog); d.Current() == ConfigTabName {
		t.Fatal("Tab on the tab row did not switch tabs")
	}
}

// The close record: values bold, the Auto-compact window line worded
// for the model and last; picking the window in use says "unchanged".
func TestConfig346Record(t *testing.T) {
	f := cfgFixture(t, nil, withRecords(nil), recFeatures...)
	f.command("/config")
	f.key("down") // Auto-compact
	f.key("down") // Auto-compact window
	f.key("enter")
	f.mustContain("❯ ✔ auto")
	f.key("down")
	f.key("enter") // 100k tokens
	f.key("up")
	f.key("space") // Auto-compact off
	f.key("esc")
	var p recParams
	lastParams(t, f.link, "session.record_local_command", &p)
	if got := p.out(); got != "Set Auto-compact to **off**\nAuto-compact window for gpt-6-luna set to 100k tokens" {
		t.Fatalf("record %q", got)
	}
	f.command("/config")
	f.key("down")
	f.key("down")
	f.key("enter")
	f.key("enter") // the window in use
	f.key("esc")
	p = recParams{}
	lastParams(t, f.link, "session.record_local_command", &p)
	if got := p.out(); got != "Auto-compact window for gpt-6-luna unchanged" {
		t.Fatalf("record %q", got)
	}
}

// Submenus drawn as Claude Code 2.1.346's: Switch to stable channel is
// a confirmation; Auto-compact window says when auto-compact is off.
func TestConfig346Submenus(t *testing.T) {
	f := plainCfg(t)
	f.m.o.Version = "0.1.40"
	f.command("/config")
	f.typeText("auto-update")
	f.key("down")
	f.key("enter")
	f.mustContain("Switch to stable channel", "The stable channel may be older than the version you're running (0.1.40).",
		"Which version do you want?", "❯ 1. Use the stable version, even if older", "2. Stay on 0.1.40 until stable catches up",
		"enter to confirm · esc to cancel")
	if strings.Contains(f.screen(), "✔") {
		t.Fatal("the confirmation shows a check mark")
	}
	f.key("esc")

	g := cfgFixture(t, map[string]string{"settings.json": `{"autoCompactEnabled":false}`}, nil)
	g.command("/config")
	g.typeText("window")
	g.key("down")
	g.key("enter")
	g.mustContain("Auto-compact is off, so the window has no effect. Applies to gpt-6-luna.")
}
