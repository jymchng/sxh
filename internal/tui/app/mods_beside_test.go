package app

import (
	"strconv"
	"strings"
	"testing"
	"time"
)

// besideTree is the probe of captures cc-2.1.346/mod-floating-boxes: a
// cell `[fp]` with a floating Box of 34 columns by 5 rows.
func besideTree(p map[string]any) any {
	props, _ := p["props"].(map[string]any)
	num := func(k string) string {
		f, _ := props[k].(float64)
		return strconv.Itoa(int(f))
	}
	return map[string]any{"type": "Box", "children": []any{
		map[string]any{"type": "Text", "props": map[string]any{"dimColor": true}, "children": []any{"[fp]"}},
		map[string]any{"type": "Box", "props": map[string]any{"position": "absolute", "anchor": "above", "bottom": 0, "right": 0,
			"width": 34, "height": 5, "borderStyle": "round"}, "children": []any{
			map[string]any{"type": "Text", "children": []any{"FLOAT rows=" + num("floatRows") + " cols=" + num("floatColumns") + " max=" + num("maxColumns")}},
		}},
	}}
}

func besideFixture(t *testing.T) *fixture {
	return modsFixture(t, 100, 18, map[string]any{
		"mods":  []any{map[string]any{"name": "fp", "state": "loaded"}},
		"sites": []any{map[string]any{"component": "BesidePrompt", "plugin": "fp", "hook": "fp"}},
	}, func(p map[string]any) any {
		if p["component"] == "BesidePrompt" && p["request_id"] == "site:beside-prompt" {
			return besideTree(p)
		}
		return nil
	})
}

// D346-32 (captures cc-2.1.346/mod-floating-boxes, float-working): the
// BesidePrompt cell stands at the right end of the footer row; the
// prompt's two rules give up its width and one column (95 of 100); the
// cell's floating Box is drawn flush right over the rows above the
// prompt, its bottom border on the row above the blank row.
func TestModsBesidePromptCellAndFloat(t *testing.T) {
	f := besideFixture(t)
	lines := screenLines(f)
	var rules []int
	for i, l := range lines {
		if strings.HasPrefix(l, "────") {
			rules = append(rules, i)
		}
	}
	if len(rules) != 2 {
		t.Fatalf("rules = %v\n%s", rules, f.screen())
	}
	for _, i := range rules {
		if n := len([]rune(strings.TrimRight(lines[i], " "))); n != 95 {
			t.Fatalf("rule of %d columns, want 95:\n%s", n, f.screen())
		}
	}
	foot := lines[rules[1]+1]
	if !strings.HasSuffix(foot, "[fp]") || len([]rune(foot)) != 100 {
		t.Fatalf("footer row = %q", foot)
	}
	// The Box: 5 rows ending two rows above the upper rule, columns
	// 67 to 100; its props are Claude Code's (hZ: 33 of 100 columns).
	bottom := rules[0] - 2
	box := lines[bottom-4 : bottom+1]
	want := []string{
		"╭" + strings.Repeat("─", 32) + "╮",
		"│" + "FLOAT rows=6 cols=40 max=33" + strings.Repeat(" ", 5) + "│",
		"│" + strings.Repeat(" ", 32) + "│",
		"│" + strings.Repeat(" ", 32) + "│",
		"╰" + strings.Repeat("─", 32) + "╯",
	}
	for i, w := range want {
		r := []rune(box[i])
		if len(r) != 100 || string(r[66:]) != w {
			t.Fatalf("float row %d = %q, want %q at column 67\n%s", i, box[i], w, f.screen())
		}
	}
}

// D346-32: the floating Box is cut at the rows of a queued message
// (float-queued-2.1.346): the message shows whole, the `Queued` row
// under it is painted over.
func TestModsBesideFloatCutAtQueuedMessage(t *testing.T) {
	f := besideFixture(t)
	tips(f.m).next = &builtinTips[0] // as after an earlier turn
	f.turnStarted("t1", "work")
	f.typeText("queued message that is long enough to run under the box of the float at the right of this screen x")
	f.key("enter")
	f.send(nil)
	lines := screenLines(f)
	at := -1
	for i, l := range lines {
		if strings.Contains(l, "queued message that is long enough") {
			at = i
		}
	}
	if at < 0 {
		t.Fatalf("no queued message:\n%s", f.screen())
	}
	if strings.ContainsAny(lines[at], "│╭╮") || !strings.HasSuffix(strings.TrimRight(lines[at], " "), "at the right of this screen x") {
		t.Fatalf("the float covers the queued message:\n%s", f.screen())
	}
	if !strings.Contains(lines[at+1], "Queued") || !strings.HasSuffix(lines[at+1], "│") || !strings.Contains(lines[at+1], "│FLOAT rows=6") {
		t.Fatalf("the Queued row is not painted over:\n%s", f.screen())
	}
}

// The site is not raised while a picker or the help is open.
func TestModsBesideGoneUnderHelp(t *testing.T) {
	f := besideFixture(t)
	if !strings.Contains(f.screen(), "[fp]") {
		t.Fatalf("no cell:\n%s", f.screen())
	}
	f.key("?")
	if strings.Contains(f.screen(), "[fp]") || strings.Contains(f.screen(), "FLOAT") {
		t.Fatalf("the cell stands over the help:\n%s", f.screen())
	}
}

// D346-32, the warnings half (changelog 2.1.346 "Fixed mods' floating
// boxes covering warnings and queued messages"): the floating Box ends
// on the row above the notifications row (a notice right above the
// prompt) and never reaches the rows under the prompt, where the warning
// row stands, so neither is painted over.
func TestModsBesideFloatSparesNotices(t *testing.T) {
	f := besideFixture(t)
	f.m.toasts.Show("ctrl+y to paste deleted text", f.m.now, time.Minute)
	lines := screenLines(f)
	note, rule := -1, -1
	for i, l := range lines {
		if strings.Contains(l, "ctrl+y to paste deleted text") {
			note = i
		}
		if rule < 0 && strings.HasPrefix(l, "────") {
			rule = i
		}
	}
	if note < 0 || rule < 0 || note >= rule {
		t.Fatalf("notice row %d, rule %d:\n%s", note, rule, f.screen())
	}
	if strings.ContainsAny(lines[note], "│╭╮╰╯") {
		t.Fatalf("the float covers the notice row:\n%s", f.screen())
	}
	if !strings.Contains(lines[note-1], "╰") {
		t.Fatalf("the float does not end on the row above the notice:\n%s", f.screen())
	}
	for _, l := range lines[rule:] {
		if strings.Contains(l, "FLOAT") || strings.ContainsAny(l, "╭╮╰╯") {
			t.Fatalf("the float reaches under the prompt:\n%s", f.screen())
		}
	}
}
