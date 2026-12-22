package transcript

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/state"
)

// rendered is a block rendered anew, without the cache.
func (m *Model) rendered(b *block) []string {
	ls, sites := m.render(b)
	sites.takeWide(ls)
	return ls
}

func rowOf(t *testing.T, rows []string, part string) int {
	t.Helper()
	for i, r := range rows {
		if strings.Contains(r, part) {
			return i
		}
	}
	t.Fatalf("no row with %q:\n%s", part, strings.Join(rows, "\n"))
	return 0
}

// D354-22: with Sideways a wide table and a wide code block keep one row
// a line, cut at the width; the wheel moves the one under it and stops at
// its ends, and a copy takes whole lines.
func TestWideBlocksScrollSideways(t *testing.T) {
	m := New()
	f := newFx(t).withModel(m)
	f.startTurn("T1", "go")
	long := "abcdefghijklmnopqrstuvwxyz0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	f.assistant("T1", "Look:\n\n```\n"+long+"\nshort\n```\n\n| Name | Text |\n|---|---|\n| a | "+strings.Repeat("word ", 14)+"end |\n\nBye.")
	f.finish("T1", state.TurnCompleted, "")
	o := opts()
	view := func() []string { return strip(m.View(f.s, 40, 30, o)) }
	if n := len(view()); n != 30 || strings.Contains(strings.Join(view(), "\n"), "…") {
		t.Fatalf("wrapped view:\n%s", strings.Join(view(), "\n"))
	}
	o.Sideways = true
	rows := view()
	code := rowOf(t, rows, "abcdefg")
	if rows[code] != "  "+long[:37]+"…" || strings.TrimSpace(rows[code+1]) != "short" {
		t.Fatalf("code at its start:\n%s", strings.Join(rows, "\n"))
	}
	table := rowOf(t, rows, "│ a")
	if !strings.HasSuffix(rows[table], "…") {
		t.Fatalf("the table row is cut: %q", rows[table])
	}
	before := rows[table]
	if !m.ScrollSideways(code+1, 2) {
		t.Fatal("the wheel over the block's short line")
	}
	rows = view()
	if rows[code] != "  …"+long[9:9+36]+"…" || rows[table] != before || strings.TrimSpace(rows[code+1]) != "…" {
		t.Fatalf("code two steps on:\n%s", strings.Join(rows, "\n"))
	}
	if m.ScrollSideways(rowOf(t, rows, "Bye."), 1) {
		t.Fatal("prose does not scroll")
	}
	m.ScrollSideways(code, 100)
	m.ScrollSideways(table, 100)
	rows = view()
	if rows[code] != "  …"+long[len(long)-37:] || !strings.HasSuffix(strings.TrimRight(rows[table], " "), "end │") {
		t.Fatalf("both at their ends:\n%s", strings.Join(rows, "\n"))
	}
	a, _ := m.PointAt(2, code)
	b, _ := m.PointAt(39, code+1)
	m.SetSelection(a, b)
	if got := m.SelectedText(); got != long+"\nshort" {
		t.Fatalf("copy = %q", got)
	}
	m.ScrollSideways(code, -100)
	if rows = view(); rows[code] != "  "+long[:37]+"…" {
		t.Fatalf("back at the start: %q", rows[code])
	}
}

// Wide characters are never drawn by half.
func TestClipLineWideCharacters(t *testing.T) {
	o := opts()
	l := sline{plainSpan("日本語日本語")}
	for off := 0; off < 5; off++ {
		if c := clipLine(l, off, 7, o.Glyphs, o.Theme); c.width() != 7 {
			t.Errorf("off %d: %q is %d cells", off, c.plain(), c.width())
		}
	}
}

func writePNG(t *testing.T, w, h int) string {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.Set(x, y, color.NRGBA{R: uint8(y * 255 / h), B: 200, A: 255})
		}
	}
	p := filepath.Join(t.TempDir(), "p.png")
	out, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	if err := png.Encode(out, img); err != nil {
		t.Fatal(err)
	}
	return p
}

// D354-23: the sizes measured in Claude Code 2.1.354 (120 columns, 40
// rows, cells of 8 by 16 pixels; captures cc-2.1.354/image-thumbnails).
func TestThumbSizes(t *testing.T) {
	for _, c := range []struct{ w, h, cols, rows int }{
		{160, 80, 20, 5}, {1600, 800, 32, 8}, {300, 900, 5, 8}, {40, 20, 5, 1}, {900, 100, 37, 2}, {1000, 1000, 16, 8}, {3000, 300, 37, 2},
	} {
		th := NewThumbs(nil)
		th.SetScreen(40, 8, 16)
		if _, cols, rows, ok := th.size(writePNG(t, c.w, c.h), 120); !ok || cols != c.cols || rows != c.rows {
			t.Errorf("%dx%d: %dx%d %v, want %dx%d", c.w, c.h, cols, rows, ok, c.cols, c.rows)
		}
	}
	th := NewThumbs(nil)
	th.SetScreen(40, 8, 16)
	p := writePNG(t, 3000, 300)
	id, _, _, _ := th.size(p, 120)
	gen := th.Gen()
	th.Toggle(id)
	if _, cols, rows, _ := th.size(p, 120); cols != 116 || rows != 6 && rows != 5 || th.Gen() == gen {
		t.Errorf("enlarged: %dx%d", cols, rows)
	}
	bad := filepath.Join(t.TempDir(), "x.png")
	_ = os.WriteFile(bad, []byte("not a picture"), 0o600)
	for _, p := range []string{bad, t.TempDir(), "/no/such.png"} {
		if _, _, _, ok := th.size(p, 120); ok {
			t.Errorf("%s has a thumbnail", p)
		}
	}
}

// A prompt's image and a Read's stand in a box under their rows; the
// frame alone says where they are, whole or scrolled half out of view.
func TestThumbBoxes(t *testing.T) {
	path := writePNG(t, 160, 80)
	m := New()
	f := newFx(t).withModel(m)
	f.startTurn("T1", "[Image #1] look")
	f.call("T1", "r1", "Read", map[string]any{"file_path": path})
	f.item("T1", state.ItemToolResult, map[string]any{"call_id": "r1", "output": "x", "read": map[string]any{"type": "image", "size": 3072}})
	f.assistant("T1", "Done.")
	f.finish("T1", state.TurnCompleted, "")
	o := opts()
	if s := screenText(m, f.s, 120, 40, o); strings.Contains(s, "╭") {
		t.Fatalf("no box without thumbnails:\n%s", s)
	}
	o.Thumbs = NewThumbs(nil)
	o.Thumbs.SetScreen(40, 8, 16)
	frame := m.View(f.s, 120, 40, o)
	rows := strip(frame)
	top := rowOf(t, rows, "Read 1 file") + 1
	if rows[top] != "  ╭"+strings.Repeat("─", 20)+"╮" || rows[top+6] != "  ╰"+strings.Repeat("─", 20)+"╯" {
		t.Fatalf("box:\n%s", strings.Join(rows, "\n"))
	}
	ps := o.Thumbs.Placements(frame, m.Width())
	if len(ps) != 1 || ps[0].X != 3 || ps[0].Y != top+1 || ps[0].Cols != 20 || ps[0].Rows != 5 || ps[0].Top != 0 ||
		!ps[0].Contains(3, top+1) || ps[0].Contains(2, top+1) {
		t.Fatalf("placements %+v", ps)
	}
	whole := o.Thumbs.PNG(ps[0])
	part := o.Thumbs.Placements(frame[top+3:], m.Width())
	if len(part) != 1 || part[0].Y != 0 || part[0].Top != 2 || part[0].Rows != 3 {
		t.Fatalf("scrolled: %+v", part)
	}
	for i, c := range []struct {
		data []byte
		h    int
	}{{whole, 80}, {o.Thumbs.PNG(part[0]), 48}} {
		cfg, err := png.DecodeConfig(strings.NewReader(string(c.data)))
		if err != nil || cfg.Width != 160 || cfg.Height != c.h {
			t.Errorf("%d: %+v %v", i, cfg, err)
		}
	}
	a, _ := m.PointAt(0, top)
	b, _ := m.PointAt(119, top+6)
	m.SetSelection(a, b)
	if s := m.SelectedText(); strings.ContainsRune(s, thumbCell) {
		t.Errorf("a copy holds the picture's cells: %q", s)
	}
}
