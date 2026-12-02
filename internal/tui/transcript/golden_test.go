package transcript

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

var update = flag.Bool("update", false, "rewrite the golden files under testdata/golden")

// goldenSizes are the terminal sizes every scenario is rendered at.
var goldenSizes = [][2]int{{120, 40}, {80, 24}, {60, 20}, {40, 12}}

// checkGolden compares got with testdata/golden/<test>/<name>.golden.
func checkGolden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", "golden", strings.Split(t.Name(), "/")[0], name+".golden")
	if *update {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run go test -update to create it)", err)
	}
	if string(want) != got {
		t.Errorf("%s differs (run go test -update after checking):\n--- want\n%s\n--- got\n%s", path, want, got)
	}
}

func plainView(lines []string) string {
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = ansi.Strip(l)
	}
	return strings.Join(out, "\n") + "\n"
}

// ansiView makes escapes visible so the golden is reviewable text.
func ansiView(lines []string) string {
	return strings.ReplaceAll(strings.Join(lines, "\n"), "\x1b", "\\e") + "\n"
}

// TestGolden renders every scenario at four sizes (plain text) and once
// with styling (120x40).
func TestGolden(t *testing.T) {
	for _, sc := range scenarios {
		t.Run(sc.name, func(t *testing.T) {
			for _, sz := range goldenSizes {
				m, s, o := buildScenario(t, sc)
				lines := m.View(s, sz[0], sz[1], o)
				assertViewShape(t, lines, sz[0], sz[1])
				checkGolden(t, fmt.Sprintf("%s_%dx%d", sc.name, sz[0], sz[1]), plainView(lines))
				if sz == goldenSizes[0] {
					checkGolden(t, fmt.Sprintf("%s-ansi_%dx%d", sc.name, sz[0], sz[1]), ansiView(lines))
				}
			}
		})
	}
}

// assertViewShape checks the View contract: exactly h lines of at most w
// cells, and no style left open at the end of a line.
func assertViewShape(t *testing.T, lines []string, w, h int) {
	t.Helper()
	if len(lines) != h {
		t.Fatalf("View returned %d lines, want %d", len(lines), h)
	}
	for i, l := range lines {
		if got := ansi.StringWidth(l); got > w {
			t.Errorf("line %d is %d cells wide, max %d: %q", i, got, w, l)
		}
		if strings.Contains(l, "\n") {
			t.Errorf("line %d contains a newline: %q", i, l)
		}
		if openStyle(l) {
			t.Errorf("line %d leaves a style open: %q", i, l)
		}
		if k := strings.LastIndex(l, "\x1b]8;"); k >= 0 && !strings.HasPrefix(l[k:], "\x1b]8;;\x07") {
			t.Errorf("line %d leaves a hyperlink open: %q", i, l)
		}
	}
}

// openStyle reports whether the last SGR sequence of a line sets a style
// (anything but a reset), i.e. the style would leak into the next line.
func openStyle(l string) bool {
	last := strings.LastIndex(l, "\x1b[")
	for last >= 0 {
		rest := l[last+2:]
		end := strings.IndexAny(rest, "ABCDEFGHJKSTfmhlnsu")
		if end < 0 {
			return true
		}
		if rest[end] == 'm' {
			params := rest[:end]
			return params != "" && params != "0"
		}
		// Not SGR: look further back.
		last = strings.LastIndex(l[:last], "\x1b[")
	}
	return false
}
