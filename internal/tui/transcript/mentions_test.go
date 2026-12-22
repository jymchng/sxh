package transcript

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// COMP-17: what a prompt's "@" mentions read shows right under it, as
// Claude Code 2.1.339 draws it (captured 2026-12-10): one dim row each,
// the path or resource name bold, files and directories in mention order,
// then the MCP resources.
func TestPromptMentionRows(t *testing.T) {
	raw, _ := json.Marshal(map[string]any{"text": "look @README.md", "mentions": []map[string]string{
		{"type": "file", "path": "README.md", "detail": "5 lines"},
		{"type": "file", "path": "pic.png", "detail": "73 bytes"},
		{"type": "directory", "path": "src/sub/"},
		{"type": "too_large", "path": "huge.txt", "detail": "394.5KB"},
		{"type": "file", "path": "../outside.txt", "detail": "1 line"},
		{"type": "mcp_resource", "server": "docs", "name": "todo"},
		{"type": "mcp_resource", "server": "docs", "name": "todo", "detail": "denied"},
	}})
	it := &state.Item{ID: "i1", Type: state.ItemUser, Content: raw}
	c := RenderCtx{W: 80, O: Options{Theme: theme.Default(), Glyphs: term.Unicode}}
	out := renderUser(it, c)
	var got []string
	for _, l := range out {
		got = append(got, strings.TrimRight(term.StripANSI(l), " "))
	}
	want := []string{
		"❯ look @README.md",
		"  ⎿ \u00a0Read README.md (5 lines)",
		"  ⎿ \u00a0Read pic.png (73 bytes)",
		"  ⎿ \u00a0Listed directory src/sub/",
		"  ⎿ \u00a0Referenced huge.txt (not read: too large, 394.5KB)",
		"  ⎿ \u00a0Read ../outside.txt (1 line)",
		"  ⎿ \u00a0Read MCP resource todo from docs",
		"  ⎿ \u00a0Did not read MCP resource todo from docs (blocked by permission settings)",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if !strings.Contains(out[1], "\x1b[1") && !strings.Contains(out[1], ";1m") && !strings.Contains(out[1], ";1;") {
		t.Errorf("the path is not bold: %q", out[1])
	}
}

// 01:104: the editor selection a prompt was sent with shows Claude Code
// 2.1.346's row under it: "⧉ Selected 2 lines from a.txt in Visual
// Studio Code", the count and the path bold.
func TestPromptIDESelectionRow(t *testing.T) {
	raw, _ := json.Marshal(map[string]any{"text": "explain", "mentions": []map[string]string{
		{"type": "ide_selection", "path": "a.txt", "detail": "2 lines", "name": "Visual Studio Code"},
		{"type": "ide_selection", "path": "b.go", "detail": "1 line", "name": "IDE"},
	}})
	it := &state.Item{ID: "i1", Type: state.ItemUser, Content: raw}
	c := RenderCtx{W: 80, O: Options{Theme: theme.Default(), Glyphs: term.Unicode}}
	out := renderUser(it, c)
	var got []string
	for _, l := range out {
		got = append(got, strings.TrimRight(term.StripANSI(l), " "))
	}
	want := []string{
		"❯ explain",
		"  ⎿ \u00a0⧉ Selected 2 lines from a.txt in Visual Studio Code",
		"  ⎿ \u00a0⧉ Selected 1 line from b.go in IDE",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// COMP-10: a prompt sent with images shows one "⎿  [Image #N]" row per
// image right under it, before the mention rows, as Claude Code 2.1.351
// (live 2026-12-17, captures cc-2.1.351/r3-tui), the chip a link to the
// saved image file when links are on.
func TestPromptImageRows(t *testing.T) {
	raw, _ := json.Marshal(map[string]any{
		"text":     "[Image #2] two [Image #3] end",
		"images":   []map[string]string{{"media_type": "image/png", "data": "x", "path": "/tmp/sxh-1/p/s/images/2.png"}, {"media_type": "image/png", "data": "y"}},
		"mentions": []map[string]string{{"type": "file", "path": "a.txt", "detail": "1 line"}},
	})
	it := &state.Item{ID: "i1", Type: state.ItemUser, Content: raw}
	c := RenderCtx{W: 80, O: Options{Theme: theme.Default(), Glyphs: term.Unicode, Hyperlinks: true}}
	out := renderUser(it, c)
	var got []string
	for _, l := range out {
		got = append(got, strings.TrimRight(term.StripANSI(l), " "))
	}
	want := []string{
		"❯ [Image #2] two [Image #3] end",
		"  ⎿ \u00a0[Image #2]",
		"  ⎿ \u00a0[Image #3]",
		"  ⎿ \u00a0Read a.txt (1 line)",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if !strings.Contains(out[1], "file:///tmp/sxh-1/p/s/images/2.png") {
		t.Errorf("the chip does not link to the image file: %q", out[1])
	}
	if strings.Contains(out[2], "\x1b]8;;file") {
		t.Errorf("an image without a file has a link: %q", out[2])
	}
}

// D354-64: an image the model did not get is a prompt row that says why,
// and has no chip (Claude Code 2.1.354, captures cc-2.1.354/damaged-images).
func TestPromptDamagedImageRows(t *testing.T) {
	raw, _ := json.Marshal(map[string]any{
		"text":   "[Image #1] [Image #2] look",
		"images": []map[string]string{{"media_type": "image/png", "error": "It is damaged."}, {"media_type": "image/png", "data": "y"}},
	})
	it := &state.Item{ID: "i1", Type: state.ItemUser, Content: raw}
	var got []string
	for _, l := range renderUser(it, RenderCtx{W: 80, O: Options{Theme: theme.Default(), Glyphs: term.Unicode}}) {
		got = append(got, strings.TrimRight(term.StripANSI(l), " "))
	}
	want := "\u276f [Image #1] [Image #2] look\n\n\u276f [Image could not be processed: It is damaged.]\n  \u23bf \u00a0[Image #2]"
	if strings.Join(got, "\n") != want {
		t.Fatalf("got\n%s", strings.Join(got, "\n"))
	}
}

// PERM-05: the note given with a "Yes" shows as the user's prompt after
// the call, as Claude Code 2.1.351 draws it ("❯ and be careful").
func TestApprovalNoteRow(t *testing.T) {
	raw, _ := json.Marshal(map[string]any{"text": "and be careful", "source": "approval_note"})
	it := &state.Item{ID: "i1", Type: ItemContext, Content: raw}
	c := RenderCtx{W: 80, O: Options{Theme: theme.Default(), Glyphs: term.Unicode}}
	out := renderItem(it, c)
	if len(out) != 1 || strings.TrimRight(term.StripANSI(out[0]), " ") != "❯ and be careful" {
		t.Fatalf("rows %q", out)
	}
	raw, _ = json.Marshal(map[string]any{"text": "[Request interrupted by user]\n", "source": "interrupt"})
	if out := renderItem(&state.Item{ID: "i2", Type: ItemContext, Content: raw}, c); len(out) != 0 {
		t.Fatalf("the stop record is drawn: %q", out)
	}
	// hubfollow: the prompt of a turn resumed after a crash is Claude
	// Code's isMeta message, which its transcript does not draw.
	raw, _ = json.Marshal(map[string]any{"text": "Continue from where you left off. Note: …", "source": "resume"})
	if out := renderItem(&state.Item{ID: "i3", Type: ItemContext, Content: raw}, c); len(out) != 0 {
		t.Fatalf("the resume prompt is drawn: %q", out)
	}
}
