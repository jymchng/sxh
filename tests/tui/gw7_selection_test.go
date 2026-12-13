package tui

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/tests/tui/harness"
)

var longLine = regexp.MustCompile(`Line-(\d\d)`)

// D346-30 (Claude Code 2.1.346: "Copied text no longer misses or repeats
// lines when selecting past the edge, scrolling or shrinking in
// fullscreen"). A selection is dragged below the conversation and held
// there: the view keeps scrolling without another mouse report, down to
// the last line. The wheel scrolls during the drag and the window
// shrinks before the button is released. The copied text holds every
// line once, in order.
//
// The clipboard is a `wl-copy` of the test's own, first in PATH.
func TestSelectionPastEdgeCopiesEveryLine(t *testing.T) {
	f := newFixture(t)
	bin, clip := t.TempDir(), filepath.Join(t.TempDir(), "clip")
	tool := "#!/bin/sh\ncat > '" + clip + ".tmp' && mv '" + clip + ".tmp' '" + clip + "'\n"
	if err := os.WriteFile(filepath.Join(bin, "wl-copy"), []byte(tool), 0o755); err != nil {
		t.Fatal(err)
	}
	f.env = append(f.env, "WAYLAND_DISPLAY=wayland-e2e", "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	term := f.start(classic)
	submit(term, "e2e long")
	term.WaitFlat("Long-complete-marker.")
	waitIdle(term)

	term.Send(harness.KeyCtrlHome)
	s := term.WaitFor(func(s harness.Screen) bool { return s.Contains("Line-02.") && !s.Contains("Long-complete-marker.") })
	y := s.Row("Line-02.")
	if y < 0 {
		t.Fatalf("Line-02 is not on screen:\n%s", s.Framed())
	}
	// Press on Line-02, then one report below the conversation: the view
	// scrolls on by itself to the last line.
	term.Send(harness.MousePress(0, y), harness.MouseDrag(40, classic.rows-1))
	term.WaitFor("Long-complete-marker.")
	// The wheel scrolls back during the drag; the next report below the
	// edge scrolls down again.
	for i := 0; i < 10; i++ {
		term.Send(harness.MouseWheelUp(40, 5))
	}
	term.WaitGone("Long-complete-marker.")
	term.Send(harness.MouseDrag(41, classic.rows-1))
	term.WaitFor("Long-complete-marker.")
	// The window shrinks under the held button.
	term.Resize(60, 16)
	term.WaitFor(func(s harness.Screen) bool { return s.Rows == 16 && s.Contains("Long-complete-marker.") })
	term.Send(harness.MouseDrag(40, 15))
	term.WaitStable()
	term.Send(harness.MouseRelease(40, 15))

	var text string
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if b, err := os.ReadFile(clip); err == nil && len(b) > 0 {
			text = string(b)
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if text == "" {
		t.Fatalf("nothing was copied:\n%s", term.Screen().Framed())
	}
	var nums []int
	for _, m := range longLine.FindAllStringSubmatch(text, -1) {
		n, _ := strconv.Atoi(m[1])
		nums = append(nums, n)
	}
	if len(nums) == 0 || nums[0] != 2 || nums[len(nums)-1] != 29 {
		t.Fatalf("copied lines %v, want 2 to 29:\n%s", nums, text)
	}
	for i := 1; i < len(nums); i++ {
		if nums[i] != nums[i-1]+1 {
			t.Fatalf("copied lines %v: one is missing or repeated:\n%s", nums, text)
		}
	}
	if !strings.Contains(text, "Long-complete-marker") {
		t.Fatalf("the last line was not copied:\n%s", text)
	}
}
