package transcript

import (
	"strings"
	"testing"
	"time"
)

// TestMCPImageResultDetailed: the detailed view draws the parts of an
// MCP result with an image as results of their own, and the saved
// file's long path starts on the row of `[Image: source:` (Claude Code
// 2.1.358, live, 150 columns).
func TestMCPImageResultDetailed(t *testing.T) {
	m := New()
	f := newFx(t).withModel(m)
	f.at = t0.Add(-time.Minute)
	f.startTurn("T1", "x")
	path := "/home/dev/.sxh/projects/-home-dev-src-calc/ses_9a3bfbda716f809d85ff0f12/tool-results/mcp-labsrv-blob-1798488978741-6f46e7.png"
	f.call("T1", "c1", "mcp__labsrv__picture", map[string]any{})
	f.resultWith("T1", "c1", "a picture\n[image image/png, 96 base64 bytes omitted]", false, map[string]any{"parts": []map[string]string{
		{"type": "text", "text": "a picture"},
		{"type": "image", "media_type": "image/png", "data": "aGk="},
		{"type": "text", "text": "[Image: source: " + path + "]"},
	}})
	o := opts()
	o.Detailed = true
	m.Bottom()
	d := strings.Join(strip(m.View(f.s, 100, 40, o)), "\n")
	want := "  ⎿ \u00a0a picture\n" +
		"  ⎿ \u00a0[Image]\n" +
		"  ⎿ \u00a0[Image: source: " + path[:79] + "\n" +
		"     " + path[79:] + "]\n"
	if !strings.Contains(d, want) {
		t.Errorf("detailed view lacks\n%s\nin\n%s", want, d)
	}
	// The brief view keeps one result.
	o.Detailed = false
	b := strings.Join(strip(m.View(f.s, 100, 40, o)), "\n")
	if strings.Count(b, "⎿") > 1 || strings.Contains(b, "base64 bytes omitted") {
		t.Errorf("brief view:\n%s", b)
	}
}

// TestWrapFillsWithALongWord: a word longer than a line starts in the
// room left on the current line unless the next line saves a row.
func TestWrapFillsWithALongWord(t *testing.T) {
	plainLines := func(text string, w int) []string {
		var out []string
		for _, l := range wrapSpansFill([]span{plainSpan(text)}, w, w) {
			out = append(out, l.plain())
		}
		return out
	}
	long := strings.Repeat("x", 30)
	// 20 cells: "see " leaves 16; 30 cells take two rows either way.
	if got := plainLines("see "+long, 20); len(got) != 2 || got[0] != "see "+long[:16] || got[1] != long[16:] {
		t.Errorf("starts in the room left: %q", got)
	}
	// 40 cells in rows of 20: two rows from the next line, three from
	// this one, so it goes down.
	long = strings.Repeat("y", 40)
	if got := plainLines("see "+long, 20); len(got) != 3 || got[0] != "see" || got[1] != long[:20] {
		t.Errorf("goes down when that saves a row: %q", got)
	}
	// wrapSpans keeps its rule.
	var plain []string
	for _, l := range wrapSpans([]span{plainSpan("see " + strings.Repeat("x", 30))}, 20, 20) {
		plain = append(plain, l.plain())
	}
	if len(plain) != 3 || plain[0] != "see" {
		t.Errorf("wrapSpans changed: %q", plain)
	}
}
