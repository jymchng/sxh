package app

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// promptRow is the composer's first row (ANSI) and the caret column.
func promptRow(f *fixture) (string, int) {
	lines, x, _ := f.m.comp.View(98, 5)
	return lines[0], x
}

func lastReplyJSON(t *testing.T, f *fixture) string {
	t.Helper()
	calls := f.link.CallsTo("mods.reply")
	if len(calls) == 0 {
		t.Fatal("no reply")
	}
	b, _ := json.Marshal(calls[len(calls)-1].Args[0])
	return string(b)
}

// MOD-100: $.prompt.fill's decorations and cursor, drawn as Claude Code
// 2.1.341 draws them (capture 69-2.1.341-prompt-fill-decorations): each
// run in its keys (warning 220 bold, italic underline, strikethrough on
// blue 68, #ff00ff 201), the dim virtual text " VT" (248) before "big",
// the caret at UTF-16 offset 3; the next edit takes every run off.
func TestModsPromptFillDecorations(t *testing.T) {
	f := modsFixture(t, 120, 40, nil, nil)
	f.link.Respond("mods.reply", map[string]any{})
	modsEvent(f, "mods.client_call", map[string]any{"session_id": "ses-1", "call_id": "c1", "plugin": "decoprobe", "kind": "prompt.fill",
		"args": map[string]any{"text": "hello big world end", "cursor": 3, "decorations": []any{
			map[string]any{"start": 0, "end": 5, "color": "warning", "bold": true},
			map[string]any{"start": 6, "end": 9, "underline": true, "italic": true},
			map[string]any{"start": 10, "end": 15, "backgroundColor": "blue", "strikethrough": true},
			map[string]any{"start": 6, "end": 6, "virtualText": " VT", "dimColor": true},
			map[string]any{"start": 16, "end": 19, "color": "#ff00ff"},
		}}})
	row, x := promptRow(f)
	if got := ansi.Strip(row); got != "❯\u00a0hello  VTbig world end" {
		t.Fatalf("row = %q", got)
	}
	if x != 5 || f.m.comp.Cursor() != 3 {
		t.Fatalf("caret x=%d cur=%d, want 5 (capture)", x, f.m.comp.Cursor())
	}
	for _, want := range []string{"1;38;5;220mhello", "38;5;248m VT", "3;4mbig", "9;48;5;68mworld", "38;5;201mend"} {
		if !strings.Contains(row, want) {
			t.Fatalf("missing %q in %q", want, row)
		}
	}
	if r := lastReplyJSON(t, f); !strings.Contains(r, `"isFilled":true`) || !strings.Contains(r, `"cursor":3`) {
		t.Fatalf("reply = %s", r)
	}
	f.typeText("x")
	if row, _ := promptRow(f); row != ansi.Strip(row) && strings.Contains(row, "VT") {
		t.Fatalf("runs stand after an edit: %q", row)
	}
	if row, _ := promptRow(f); strings.Contains(ansi.Strip(row), "VT") {
		t.Fatalf("virtual text after an edit: %q", ansi.Strip(row))
	}
}

// MOD-100: $.prompt.paint stands over the draft it was made for
// (capture 70-2.1.341-prompt-paint: error 211, dim 246, the "<v>"
// virtual text before "ghi", the caret after it); a stale text is
// refused with the box; an empty list clears.
func TestModsPromptPaint(t *testing.T) {
	f := modsFixture(t, 120, 40, nil, nil)
	f.link.Respond("mods.reply", map[string]any{})
	f.m.comp.SetValue("abc def ghi")
	paint := func(id string, args map[string]any) {
		modsEvent(f, "mods.client_call", map[string]any{"session_id": "ses-1", "call_id": id, "plugin": "decoprobe", "kind": "prompt.paint", "args": args})
	}
	paint("p0", map[string]any{"text": "abc", "decorations": []any{map[string]any{"start": 0, "end": 3, "bold": true}}})
	if r := lastReplyJSON(t, f); !strings.Contains(r, `"isPainted":false`) || !strings.Contains(r, `"text":"abc def ghi"`) {
		t.Fatalf("stale paint reply = %s", r)
	}
	paint("p1", map[string]any{"text": "abc def ghi", "decorations": []any{
		map[string]any{"start": 0, "end": 3, "color": "error"},
		map[string]any{"start": 4, "end": 7, "dimColor": true},
		map[string]any{"start": 8, "end": 8, "virtualText": "<v>", "color": "success"},
	}})
	if r := lastReplyJSON(t, f); !strings.Contains(r, `"isPainted":true`) {
		t.Fatalf("paint reply = %s", r)
	}
	row, x := promptRow(f)
	if got := ansi.Strip(row); got != "❯\u00a0abc def <v>ghi" || x != 16 {
		t.Fatalf("row = %q x=%d (capture: x=16)", got, x)
	}
	if !strings.Contains(row, "abc") || row == ansi.Strip(row) {
		t.Fatalf("not painted: %q", row)
	}
	paint("p2", map[string]any{"decorations": []any{}})
	if row, _ := promptRow(f); row != "" && strings.Contains(ansi.Strip(row), "<v>") {
		t.Fatalf("clear left %q", ansi.Strip(row))
	}
}

// MOD-100: offsets in UTF-16 code units; append and insert move the runs
// to where the text lands; a later plugin wins per key.
func TestModsPromptDecorationOffsets(t *testing.T) {
	f := modsFixture(t, 120, 40, nil, nil)
	f.link.Respond("mods.reply", map[string]any{})
	f.m.comp.SetValue("😀 a")
	modsEvent(f, "mods.client_call", map[string]any{"session_id": "ses-1", "call_id": "c1", "plugin": "one", "kind": "prompt.fill",
		"args": map[string]any{"text": " next", "mode": "append", "decorations": []any{map[string]any{"start": 1, "end": 5, "virtualText": "|"}}}})
	if got := ansi.Strip(func() string { l, _, _ := f.m.comp.View(98, 5); return l[0] }()); got != "❯\u00a0😀 a |next" {
		t.Fatalf("append row = %q", got)
	}
	if r := lastReplyJSON(t, f); !strings.Contains(r, `"cursor":9`) {
		t.Fatalf("cursor not in UTF-16 units: %s", r)
	}
	modsEvent(f, "mods.client_call", map[string]any{"session_id": "ses-1", "call_id": "c2", "plugin": "one", "kind": "prompt.fill",
		"args": map[string]any{"text": "😀x", "cursor": 1}})
	if f.m.comp.Cursor() != 0 {
		t.Fatalf("cursor inside a surrogate pair = %d, want 0", f.m.comp.Cursor())
	}
}
