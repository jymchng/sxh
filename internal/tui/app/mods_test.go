package app

import (
	"encoding/json"
	"github.com/sxh-io/sxh/internal/tui/state"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/prefs"
)

// modsFixture is a session whose daemon has mods: mods.list answers
// list, mods.render answers draw (by component).
func modsFixture(t *testing.T, w, h int, list map[string]any, draw func(p map[string]any) any) *fixture {
	t.Helper()
	f := newFixture(t, daemonlink.RoleApprover)
	for _, g := range []string{"mods", "mods_render", "mods_client"} {
		f.m.o.Caps.Features[g] = true
	}
	if list == nil {
		list = map[string]any{}
	}
	list["loaded"] = true
	f.link.Respond("mods.list", list)
	f.link.Handle("mods.render", func(params any) (any, error) {
		b, _ := json.Marshal(params)
		var p map[string]any
		_ = json.Unmarshal(b, &p)
		if draw == nil {
			return map[string]any{"engine": true}, nil
		}
		if v := draw(p); v != nil {
			return map[string]any{"tree": v, "version": 1}, nil
		}
		return map[string]any{"engine": true}, nil
	})
	f.send(tea.WindowSizeMsg{Width: w, Height: h})
	f.run(f.m.modsList(), 0)
	f.send(nil) // the update hook asks for the drawings
	return f
}

func modsEvent(f *fixture, typ string, payload any) {
	f.emit(f.eph(typ, payload))
}

// screenLines are the plain rows.
func screenLines(f *fixture) []string { return strings.Split(f.screen(), "\n") }

// MOD-101: a toast is a rounded box at the top right of the transcript,
// the plugin's name over the text (capture 04-probe-toast).
func TestModsToastBoxTopRight(t *testing.T) {
	f := modsFixture(t, 120, 40, map[string]any{"mods": []any{map[string]any{"name": "probe", "state": "loaded"}}}, nil)
	modsEvent(f, "mods.toast", map[string]any{"session_id": "ses-1", "plugin": "probe", "text": "probe: a toast", "timeout_ms": 4000})
	lines := screenLines(f)
	want := []string{"╭────────────────╮", "│ probe          │", "│ probe: a toast │", "╰────────────────╯"}
	for i, w := range want {
		if !strings.HasSuffix(lines[i], w) || len([]rune(lines[i])) != 120 {
			t.Fatalf("row %d = %q, want it to end at column 119 with %q", i, lines[i], w)
		}
	}
	f.advance(4100 * time.Millisecond)
	if strings.Contains(f.screen(), "probe: a toast") {
		t.Fatal("the toast outlived its 4000 ms")
	}
}

// MOD-101: `place: 'bar'` is one right-aligned grey line above the
// prompt, ending at column 118 of 120 (capture 05-probe-bar).
func TestModsBarToast(t *testing.T) {
	f := modsFixture(t, 120, 40, nil, nil)
	modsEvent(f, "mods.toast", map[string]any{"session_id": "ses-1", "plugin": "probe", "text": "probe: a bar line", "place": "bar", "timeout_ms": 4000})
	lines := screenLines(f)
	rule := -1
	for i, l := range lines {
		if strings.HasPrefix(l, "────") {
			rule = i
			break
		}
	}
	if rule < 1 || lines[rule-1] != strings.Repeat(" ", 101)+"probe: a bar line" {
		t.Fatalf("bar row = %q", lines[max(rule-1, 0)])
	}
	modsEvent(f, "mods.toast", map[string]any{"session_id": "ses-1", "plugin": "probe", "remove": true, "place": "bar"})
	if strings.Contains(f.screen(), "a bar line") {
		t.Fatal("remove left the bar line")
	}
}

// MOD-102: each mod's status line under the prompt, yellow, in load
// order (capture 06-probe-status).
func TestModsStatusRows(t *testing.T) {
	f := modsFixture(t, 120, 40, map[string]any{"mods": []any{
		map[string]any{"name": "hello", "state": "loaded"}, map[string]any{"name": "probe", "state": "loaded"}}}, nil)
	modsEvent(f, "mods.status", map[string]any{"session_id": "ses-1", "plugin": "probe", "text": "probe status line"})
	modsEvent(f, "mods.status", map[string]any{"session_id": "ses-1", "plugin": "hello", "text": "hello status"})
	lines := screenLines(f)
	n := len(lines)
	if lines[n-3] != "  ⚠ hello: hello status" || lines[n-2] != "  ⚠ probe: probe status line" {
		t.Fatalf("status rows:\n%s", strings.Join(lines[n-5:], "\n"))
	}
	raw, _ := f.m.Render(120, 40)
	if !strings.Contains(raw[len(raw)-3], "\x1b[38;5;220m⚠ hello: hello status") {
		t.Fatalf("status colour: %q", raw[len(raw)-3])
	}
	modsEvent(f, "mods.status", map[string]any{"session_id": "ses-1", "plugin": "hello", "remove": true})
	if strings.Contains(f.screen(), "hello status") {
		t.Fatal("remove left the row")
	}
}

func bandTree() any {
	return map[string]any{"type": "Box", "props": map[string]any{"flexDirection": "row", "gap": 1}, "children": []any{
		map[string]any{"type": "Text", "props": map[string]any{"dimColor": true}, "children": []any{"Last turn: 0s, 1 tool calls"}},
		map[string]any{"type": "Button", "props": map[string]any{"label": "Hide", "key": "hide"}, "plugin": "turn-band"},
	}}
}

// MOD-103: the band: the mod's row, `[-]` at columns 117-119 (1-based)
// of 120, a blank row
// before the prompt; ctrl+x tab focuses its Button (bold, reversed);
// Enter presses it; ctrl+x ctrl+a folds it.
func TestModsBand(t *testing.T) {
	f := modsFixture(t, 120, 40, map[string]any{
		"mods":  []any{map[string]any{"name": "turn-band", "state": "loaded"}},
		"sites": []any{map[string]any{"component": "AbovePrompt", "plugin": "turn-band", "hook": "turn-band"}},
	}, func(p map[string]any) any {
		if p["component"] == "AbovePrompt" {
			return bandTree()
		}
		return nil
	})
	lines := screenLines(f)
	rule := -1
	for i, l := range lines {
		if strings.HasPrefix(l, "────") {
			rule = i
			break
		}
	}
	if rule < 2 || lines[rule-1] != "" || !strings.HasPrefix(lines[rule-2], "Last turn: 0s, 1 tool calls [ Hide ]") ||
		!strings.HasSuffix(lines[rule-2], " [-]") || len([]rune(lines[rule-2])) != 119 {
		t.Fatalf("band rows:\n%q\n%q", lines[max(rule-2, 0)], lines[max(rule-1, 0)])
	}
	f.key("ctrl+x")
	f.key("tab")
	raw, _ := f.m.Render(120, 40)
	if !strings.Contains(strings.Join(raw, "\n"), "\x1b[1;7m[ Hide ]") {
		t.Fatal("the focused Button is not bold and reversed")
	}
	f.key("enter")
	var press *daemonlink.ModsUIEvent
	for _, c := range f.link.CallsTo("mods.ui_event") {
		b, _ := json.Marshal(c.Args[0])
		var ev daemonlink.ModsUIEvent
		_ = json.Unmarshal(b, &ev)
		if ev.Kind == "press" {
			press = &ev
		}
	}
	if press == nil || press.Element != "hide" || press.Plugin != "turn-band" || press.Component != "AbovePrompt" {
		t.Fatalf("press = %+v", press)
	}
	f.key("esc")
	f.key("ctrl+x")
	f.key("ctrl+a")
	if !strings.Contains(f.screen(), "plugin panel hidden") {
		t.Fatalf("folded band:\n%s", f.screen())
	}
}

// Claude Code's claude-code.d.ts (AbovePrompt props): isFocused is true
// while the person has given the band the keyboard, false otherwise.
func TestModsBandIsFocusedProp(t *testing.T) {
	var seen []any
	f := modsFixture(t, 120, 40, map[string]any{
		"mods":  []any{map[string]any{"name": "turn-band", "state": "loaded"}},
		"sites": []any{map[string]any{"component": "AbovePrompt", "plugin": "turn-band", "hook": "turn-band"}},
	}, func(p map[string]any) any {
		if p["component"] != "AbovePrompt" {
			return nil
		}
		props, _ := p["props"].(map[string]any)
		seen = append(seen, props["isFocused"])
		return bandTree()
	})
	f.screen()
	if len(seen) == 0 || seen[len(seen)-1] != false {
		t.Fatalf("isFocused before the band has the keys: %v", seen)
	}
	f.key("ctrl+x")
	f.key("tab")
	f.screen()
	if seen[len(seen)-1] != true {
		t.Fatalf("isFocused with the keys in the band: %v", seen)
	}
	f.key("esc")
	f.screen()
	if seen[len(seen)-1] != false {
		t.Fatalf("isFocused after esc: %v", seen)
	}
}

// MOD-103: a click on the `[-]` mark folds the band and a click on the
// folded row unfolds it (live capture 57).
func TestModsBandClick(t *testing.T) {
	f := modsFixture(t, 120, 40, map[string]any{
		"mods":  []any{map[string]any{"name": "turn-band", "state": "loaded"}},
		"sites": []any{map[string]any{"component": "AbovePrompt", "plugin": "turn-band", "hook": "turn-band"}},
	}, func(p map[string]any) any {
		if p["component"] == "AbovePrompt" {
			return bandTree()
		}
		return nil
	})
	f.m.o.Term.Mouse, f.m.o.Term.MouseClicks = true, true
	find := func(sub string) (int, int) {
		for y, l := range screenLines(f) {
			if x := strings.Index(l, sub); x >= 0 {
				return len([]rune(l[:x])), y
			}
		}
		t.Fatalf("no %q on screen:\n%s", sub, f.screen())
		return 0, 0
	}
	x, y := find("[-]")
	f.send(tea.MouseClickMsg{X: x + 1, Y: y, Button: tea.MouseLeft})
	x, y = find("▸ plugin panel hidden · ctrl+x ctrl+a or click to show")
	f.send(tea.MouseClickMsg{X: x + 3, Y: y, Button: tea.MouseLeft})
	find("Last turn: 0s")
	x, y = find("[ Hide ]")
	f.send(tea.MouseClickMsg{X: x + 2, Y: y, Button: tea.MouseLeft})
	if len(f.link.CallsTo("mods.ui_event")) == 0 {
		t.Fatal("a click on the Button sent no press")
	}
}

// MOD-114 (O4, live capture 58): with a band hook that draws nothing and
// no pane, ctrl+x tab focuses nothing: the next key goes to the prompt.
func TestModsFocusNothingDrawn(t *testing.T) {
	f := modsFixture(t, 120, 40, map[string]any{
		"mods":  []any{map[string]any{"name": "turn-band", "state": "loaded"}},
		"sites": []any{map[string]any{"component": "AbovePrompt", "plugin": "turn-band", "hook": "turn-band"}},
	}, func(map[string]any) any { return map[string]any{"engine": true} })
	f.key("ctrl+x")
	f.key("tab")
	f.typeText("x")
	if st := modsOf(f.m).st; st.Focus.Area != "" || f.m.comp.Value() != "x" {
		t.Fatalf("focus %+v, prompt %q", st.Focus, f.m.comp.Value())
	}
}

// A bare mods.changed ({session_id}, the mod host's notice) makes the
// TUI read mods.list again instead of wiping what it knows.
func TestModsBareChangedRelists(t *testing.T) {
	f := modsFixture(t, 120, 40, paneList(), paneDraw)
	n := len(f.link.CallsTo("mods.list"))
	modsEvent(f, "mods.changed", map[string]any{"session_id": "ses-1"})
	f.send(nil)
	if len(f.link.CallsTo("mods.list")) == n {
		t.Fatal("no mods.list after a bare mods.changed")
	}
	if !modsOf(f.m).st.Hooked(sitePane) {
		t.Fatal("a bare mods.changed wiped the sites")
	}
}

// MOD-102: a mods.list answer the daemon read before the session's mods
// ran session.start (mods.list runs on the read lane beside the
// turn.submit that loads them) comes after the mods.status that
// session.start sent: the TUI drops that older answer and reads the
// list again, so the status row stays (ci run 49875517232,
// TestModsSamplesToastStatusBand).
func TestModsStaleListKeepsLiveStatus(t *testing.T) {
	hello := map[string]any{"name": "hello", "state": "loaded"}
	f := modsFixture(t, 120, 40, map[string]any{"mods": []any{hello}}, nil)
	// The daemon's state: hello loaded, then its status set.
	status := []any{}
	f.link.Handle("mods.list", func(any) (any, error) {
		return map[string]any{"loaded": true, "mods": []any{hello}, "statuses": status}, nil
	})
	// The list is asked for, and read by the daemon before session.start.
	read := f.m.modsList()
	stale := read()
	// session.start sets the status; its event reaches the TUI first.
	status = []any{map[string]any{"plugin": "hello", "text": "hello status"}}
	modsEvent(f, "mods.status", map[string]any{"session_id": "ses-1", "plugin": "hello", "text": "hello status"})
	n := len(f.link.CallsTo("mods.list"))
	_, next := f.m.Update(stale)
	f.run(next, 0)
	if !strings.Contains(f.screen(), "⚠ hello: hello status") {
		t.Fatalf("an answer older than mods.status wiped the status row:\n%s", f.screen())
	}
	if len(f.link.CallsTo("mods.list")) != n+1 {
		t.Fatalf("mods.list calls after the stale answer = %d, want one more read", len(f.link.CallsTo("mods.list"))-n)
	}
	// A later status change still applies, and a list answer that saw
	// no newer event is applied as it is.
	status = []any{map[string]any{"plugin": "hello", "text": "second"}}
	f.run(f.m.modsList(), 0)
	if !strings.Contains(f.screen(), "⚠ hello: second") {
		t.Fatalf("a current answer was not applied:\n%s", f.screen())
	}
}

func paneList() map[string]any {
	return map[string]any{
		"mods":  []any{map[string]any{"name": "tool-calls", "state": "loaded"}},
		"sites": []any{map[string]any{"component": "Pane", "plugin": "tool-calls", "hook": "tool-calls"}},
	}
}

func paneDraw(p map[string]any) any {
	if p["component"] != "Pane" {
		return nil
	}
	return map[string]any{"type": "Text", "children": []any{"No tool calls yet."}}
}

// MOD-104: from 110 columns a pane docks on the right: 70 columns of
// transcript, a separator, the body (49 at 120); row 0 holds only ✕.
// ctrl+x tab focuses it (separator 153), ctrl+x x closes it.
func TestModsDockedPane(t *testing.T) {
	f := modsFixture(t, 120, 40, paneList(), paneDraw)
	modsEvent(f, "mods.pane", map[string]any{"session_id": "ses-1", "op": "open",
		"pane": map[string]any{"plugin": "tool-calls", "id": "tool-calls", "title": "Tool calls", "is_placed": true, "asked": true}})
	f.send(nil)
	lines := screenLines(f)
	if r := []rune(lines[0]); len(r) != 119 || r[70] != '│' || r[118] != '✕' {
		t.Fatalf("row 0 = %q", lines[0])
	}
	if !strings.HasPrefix(string([]rune(lines[1])[71:]), "No tool calls yet.") {
		t.Fatalf("row 1 = %q", lines[1])
	}
	var req map[string]any
	for _, c := range f.link.CallsTo("mods.render") {
		b, _ := json.Marshal(c.Args[0])
		_ = json.Unmarshal(b, &req)
	}
	props, _ := req["props"].(map[string]any)
	if props["placement"] != "dock" || props["bodyColumns"] != float64(49) {
		t.Fatalf("pane props = %v", props)
	}
	f.key("ctrl+x")
	f.key("tab")
	raw, _ := f.m.Render(120, 40)
	if !strings.Contains(raw[2], "38;5;153") {
		t.Fatalf("the focused separator is not 153: %q", raw[2])
	}
	// The pane reported what the TUI seated (kind pane).
	var seated bool
	for _, c := range f.link.CallsTo("mods.ui_event") {
		b, _ := json.Marshal(c.Args[0])
		var ev daemonlink.ModsUIEvent
		_ = json.Unmarshal(b, &ev)
		seated = seated || (ev.Kind == "pane" && ev.RequestID == "tool-calls" && ev.IsShown != nil && *ev.IsShown && ev.IsFocused != nil && *ev.IsFocused)
	}
	if !seated {
		t.Fatal("no kind pane report of the focused pane")
	}
	// ctrl+x x asks the daemon (kind close); its mods.pane close takes
	// the pane down.
	f.link.Respond("mods.ui_event", map[string]any{"result": map[string]any{}})
	f.key("ctrl+x")
	f.key("x")
	f.send(nil)
	var closeEv *daemonlink.ModsUIEvent
	for _, c := range f.link.CallsTo("mods.ui_event") {
		b, _ := json.Marshal(c.Args[0])
		var ev daemonlink.ModsUIEvent
		_ = json.Unmarshal(b, &ev)
		if ev.Kind == "close" {
			closeEv = &ev
		}
	}
	if closeEv == nil || closeEv.RequestID != "tool-calls" || closeEv.Plugin != "tool-calls" {
		t.Fatalf("close event %+v", closeEv)
	}
	modsEvent(f, "mods.pane", map[string]any{"session_id": "ses-1", "op": "close", "pane": map[string]any{"plugin": "tool-calls", "id": "tool-calls"}})
	if strings.Contains(f.screen(), "No tool calls yet.") {
		t.Fatal("the daemon's close left the pane open")
	}
}

// MOD-114: a mods.pane state event (a client's kind pane report) that
// comes after the pane's close does not open it again; on a pane still
// open it is taken in. Under load the TUI's report of ctrl+x x's focus
// change crossed the close (ci run 49717714231, TestModsSamplesPane).
func TestModsPaneStateAfterCloseStaysClosed(t *testing.T) {
	f := modsFixture(t, 120, 40, paneList(), paneDraw)
	pane := map[string]any{"plugin": "tool-calls", "id": "tool-calls", "is_placed": true, "asked": true}
	modsEvent(f, "mods.pane", map[string]any{"session_id": "ses-1", "op": "open", "pane": pane})
	f.send(nil)
	if !strings.Contains(f.screen(), "No tool calls yet.") {
		t.Fatalf("the pane did not open:\n%s", f.screen())
	}
	modsEvent(f, "mods.pane", map[string]any{"session_id": "ses-1", "op": "state", "pane": pane})
	f.send(nil)
	if !strings.Contains(f.screen(), "No tool calls yet.") {
		t.Fatalf("a state event took the open pane down:\n%s", f.screen())
	}
	modsEvent(f, "mods.pane", map[string]any{"session_id": "ses-1", "op": "close", "pane": pane})
	modsEvent(f, "mods.pane", map[string]any{"session_id": "ses-1", "op": "state", "pane": pane})
	f.send(nil)
	if strings.Contains(f.screen(), "No tool calls yet.") {
		t.Fatalf("a state event after the close opened the pane again:\n%s", f.screen())
	}
}

// MOD-105: below 110 columns a pane is a rounded box above the prompt,
// the ✕ in its top border (capture 22-pane-80x24).
func TestModsInlinePane(t *testing.T) {
	f := modsFixture(t, 80, 24, paneList(), paneDraw)
	modsEvent(f, "mods.pane", map[string]any{"session_id": "ses-1", "op": "open",
		"pane": map[string]any{"plugin": "tool-calls", "id": "tool-calls", "is_placed": true, "asked": true}})
	f.send(nil)
	s := f.screen()
	if !strings.Contains(s, "╭"+strings.Repeat("─", 76)+"✕─╮") || !strings.Contains(s, "│ No tool calls yet.") {
		t.Fatalf("inline pane:\n%s", s)
	}
}

// MOD-106: an unasked pane waits below 144 columns until the person has
// opened one of that plugin's panes once (pluginPanes.asked).
func TestModsUnaskedPaneWaits(t *testing.T) {
	f := modsFixture(t, 120, 40, paneList(), paneDraw)
	modsEvent(f, "mods.pane", map[string]any{"session_id": "ses-1", "op": "open",
		"pane": map[string]any{"plugin": "tool-calls", "id": "tool-calls"}})
	f.send(nil)
	if strings.Contains(f.screen(), "No tool calls yet.") {
		t.Fatal("an unasked pane seated at 120 columns")
	}
	f.send(tea.WindowSizeMsg{Width: 150, Height: 40})
	f.send(nil)
	if !strings.Contains(f.screen(), "No tool calls yet.") {
		t.Fatal("the pane did not seat at 150 columns")
	}
	// An id the person opened before (asked) seats from 110 columns;
	// one the daemon placed seats at any width.
	f.send(tea.WindowSizeMsg{Width: 112, Height: 40})
	modsEvent(f, "mods.pane", map[string]any{"session_id": "ses-1", "op": "open",
		"pane": map[string]any{"plugin": "tool-calls", "id": "again", "asked": true}})
	modsEvent(f, "mods.pane", map[string]any{"session_id": "ses-1", "op": "open",
		"pane": map[string]any{"plugin": "tool-calls", "id": "placed", "is_placed": true}})
	st := modsOf(f.m).st
	if p := st.Pane("again"); p == nil || !p.Seated {
		t.Fatal("an asked-before pane did not seat at 112 columns")
	}
	f.send(tea.WindowSizeMsg{Width: 100, Height: 40})
	modsEvent(f, "mods.pane", map[string]any{"session_id": "ses-1", "op": "open",
		"pane": map[string]any{"plugin": "tool-calls", "id": "again2", "asked": true}})
	if p := st.Pane("again2"); p == nil || p.Seated {
		t.Fatal("an asked-before pane seated at 100 columns")
	}
	if p := st.Pane("placed"); p == nil || !p.Seated {
		t.Fatal("a pane the daemon placed is not seated")
	}
	if _, ok := f.m.prefs.Raw(prefs.G("pluginPanes")); ok {
		t.Fatal("the TUI wrote pluginPanes: the daemon keeps that record")
	}
}

// MOD-110: the hot-reload question in the prompt's place (capture 44);
// "How does this work?" explains (45); "Turn them on" answers the
// daemon with the question's id.
func TestModsHotReloadQuestion(t *testing.T) {
	f := modsFixture(t, 120, 40, nil, nil)
	f.link.Respond("mods.hot_reload_answer", map[string]any{})
	modsEvent(f, "mods.hot_reload_question", map[string]any{"session_id": "ses-1", "question_id": "q1"})
	s := f.screen()
	for _, w := range []string{
		"  Ask · Mods\n\n  │ Turn on the mods Claude writes in this session?\n  │ They'll load now, and they'll reload whenever they change.\n\n" +
			"  ❯ 1. How does this work?\n    2. Turn them on\n    3. Not now\n       New and changed mods load without asking the next time this session starts.\n\n" +
			"  ↑/↓ to navigate · enter to select · esc to cancel",
	} {
		if !strings.Contains(s, w) {
			t.Fatalf("lacks %q:\n%s", w, s)
		}
	}
	f.key("enter")
	if !strings.Contains(f.screen(), "  │ A mod is a small program that changes how Claude looks or behaves here.") {
		t.Fatalf("How does this work?:\n%s", f.screen())
	}
	f.key("2")
	calls := f.link.CallsTo("mods.hot_reload_answer")
	if len(calls) != 1 {
		t.Fatalf("answers = %d", len(calls))
	}
	b, _ := json.Marshal(calls[0].Args[0])
	if !strings.Contains(string(b), `"answer":"on"`) || !strings.Contains(string(b), `"question_id":"q1"`) {
		t.Fatalf("answer = %s", b)
	}
	if strings.Contains(f.screen(), "Ask · Mods") {
		t.Fatal("the question stayed")
	}
}

// MOD-107: a `∷` row for a notice event (load, reload, failure).
func TestModsNoticeRow(t *testing.T) {
	f := modsFixture(t, 120, 40, nil, nil)
	f.emit(f.ev("mods.notice", map[string]any{"session_id": "ses-1", "plugin": "probe", "text": "This mod is now loaded."}))
	if !strings.Contains(f.screen(), "∷ probe: This mod is now loaded.") {
		t.Fatalf("notice:\n%s", f.screen())
	}
}

// MOD-111: a mod's prompt.fill and prompt.read go to the prompt box and
// come back with mods.reply.
func TestModsClientCallsPrompt(t *testing.T) {
	f := modsFixture(t, 120, 40, nil, nil)
	f.link.Respond("mods.reply", map[string]any{})
	modsEvent(f, "mods.client_call", map[string]any{"session_id": "ses-1", "call_id": "c1", "plugin": "probe", "kind": "prompt.fill",
		"args": map[string]any{"text": "hello there"}})
	if got := f.m.comp.Value(); got != "hello there" {
		t.Fatalf("prompt = %q", got)
	}
	modsEvent(f, "mods.client_call", map[string]any{"session_id": "ses-1", "call_id": "c2", "plugin": "probe", "kind": "prompt.read"})
	calls := f.link.CallsTo("mods.reply")
	if len(calls) != 2 {
		t.Fatalf("replies = %d", len(calls))
	}
	b, _ := json.Marshal(calls[1].Args[0])
	if !strings.Contains(string(b), `"text":"hello there"`) || !strings.Contains(string(b), `"call_id":"c2"`) {
		t.Fatalf("read reply = %s", b)
	}
}

// MOD-112: /plugin names the loaded mods over its tabs.
func TestModsPluginHeader(t *testing.T) {
	f := modsFixture(t, 120, 40, map[string]any{"mods": []any{
		map[string]any{"name": "guard", "state": "loaded"}, map[string]any{"name": "hello", "state": "loaded"}}}, nil)
	act, _ := f.m.modsPluginState()
	if strings.Join(act, ",") != "guard,hello" {
		t.Fatalf("active = %v", act)
	}
}

// MOD-139: $.session.load from rows: the daemon's rewind asks this
// client for session.rewind {to_item_id}, the conversation only, with
// the plugin's "rewound the conversation"; its branch switches to the
// fork with /branch's line as the plugin's notice.
func TestModsLoadRowsRewindAndBranch(t *testing.T) {
	f := modsFixture(t, 120, 40, nil, nil)
	for _, g := range []string{"session_fork", "session_rewind"} {
		f.m.o.Caps.Features[g] = true
	}
	f.link.Respond("mods.reply", map[string]any{})
	f.link.Respond("session.rewind", map[string]any{"rewind_id": "rw1", "mode": "conversation"})
	modsEvent(f, "mods.client_call", map[string]any{"session_id": "ses-1", "call_id": "c1", "plugin": "lab", "kind": "session.load",
		"args": map[string]any{"session_id": "ses-1", "rewind_item": "itm_2", "position": "after"}})
	var p map[string]any
	lastParams(t, f.link, "session.rewind", &p)
	if p["to_item_id"] != "itm_2" || p["position"] != "after" || p["mode"] != "conversation" || p["session_id"] != "ses-1" {
		t.Fatalf("rewind params %v", p)
	}
	f.mustContain("lab: rewound the conversation")

	f.link.Snap = state.Snapshot{Session: state.SessionInfo{ID: "ses-fork", Name: "b", WorkspacePath: "/w", Status: "ACTIVE"}}
	modsEvent(f, "mods.client_call", map[string]any{"session_id": "ses-1", "call_id": "c2", "plugin": "lab", "kind": "session.load",
		"args": map[string]any{"branch": "ses-fork", "from": "ses-1"}})
	if f.m.s.ID() != "ses-fork" {
		t.Fatalf("not switched: %s", f.m.s.ID())
	}
	f.mustContain("lab: Branched session. You're now in the new one (ses-fork).", "/resume ses-1, or `sxh -r ses-1`")
}

// MOD-104: the attach's mods.list waits for the event stream. The mods'
// state reaches the TUI only as ephemeral events, which a subscription
// does not replay, and the attach that loads the mods runs their
// session.start (which opens a pane) before the stream is subscribed:
// a list read before the subscription (by the start-up session.open)
// missed the pane, and no event brought it (ci run 50026709949,
// TestModsSamplesPane). The list is read once the stream is live, and
// again after a lost stream comes back; the open does not read it.
func TestModsListWaitsForTheStream(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	for _, g := range []string{"mods", "mods_render", "mods_client"} {
		f.m.o.Caps.Features[g] = true
	}
	list := paneList()
	list["loaded"] = true
	list["panes"] = []any{map[string]any{"plugin": "tool-calls", "id": "tool-calls", "title": "Tool calls"}}
	f.link.Respond("mods.list", list)
	f.link.Handle("mods.render", func(params any) (any, error) {
		b, _ := json.Marshal(params)
		var p map[string]any
		_ = json.Unmarshal(b, &p)
		if v := paneDraw(p); v != nil {
			return map[string]any{"tree": v, "version": 1}, nil
		}
		return map[string]any{"engine": true}, nil
	})
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	// No stream yet (as at Init, before events.subscribe answered).
	f.send(daemonlink.ConnMsg{SessionID: "ses-1", State: state.ConnReconnecting})
	n := len(f.link.CallsTo("mods.list"))
	f.run(f.m.runAttachHooks(), 0)
	if got := len(f.link.CallsTo("mods.list")) - n; got != 0 {
		t.Fatalf("mods.list read %d times before the stream was subscribed", got)
	}
	// The stream is subscribed: the list is read, once.
	f.send(daemonlink.ConnMsg{SessionID: "ses-1", State: state.ConnConnected})
	if got := len(f.link.CallsTo("mods.list")) - n; got != 1 {
		t.Fatalf("mods.list read %d times once the stream was subscribed, want 1", got)
	}
	f.send(nil)
	if modsOf(f.m).st.Pane("tool-calls") == nil {
		t.Fatal("the pane the list names is not known")
	}
	// The unasked pane seats once the terminal is 150 wide.
	f.send(tea.WindowSizeMsg{Width: 150, Height: 40})
	f.send(nil)
	if !strings.Contains(f.screen(), "No tool calls yet.") {
		t.Fatalf("the pane did not seat at 150 columns:\n%s", f.screen())
	}
	// The open's start-up reads leave mods.list to the stream.
	caps := daemonlink.CapabilitiesFrom("0", nil, []string{string(daemonlink.GateMods)})
	for _, c := range StartupReads(caps, daemonlink.RoleApprover, true) {
		if c.Method == "mods.list" {
			t.Fatal("StartupReads lists mods.list: its answer is older than the stream")
		}
	}
}
