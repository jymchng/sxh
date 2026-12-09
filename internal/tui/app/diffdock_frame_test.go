package app

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs/diffview"
	"github.com/sxh-io/sxh/internal/tui/transcript"
)

// largeDiff is a unified diff of n changed Go lines in one hunk: a third
// context, a third added, a third removed.
func largeDiff(n int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "--- a/big.go\n+++ b/big.go\n@@ -1,%d +1,%d @@\n", n, n)
	for i := 0; i < n; i++ {
		line := fmt.Sprintf("\tif v, err := compute(%d, \"label-%d\"); err != nil { return fmt.Errorf(\"step %%d: %%w\", %d, err) }", i, i, i)
		b.WriteString([]string{" ", "+", "-"}[i%3] + line + "\n")
	}
	return b.String()
}

// largeDock is the side diff panel over 5 files of 400 changed lines
// each: 2,000 diff lines, every one drawn (the dock draws at most 400
// rows of a file).
func largeDock() *diffview.Dock {
	d := &diffview.Dock{Mode: "session"}
	for i := 0; i < 5; i++ {
		d.Files = append(d.Files, diffview.File{Path: fmt.Sprintf("pkg/big%d.go", i), Added: 133, Removed: 133, Diff: largeDiff(400), Loaded: true})
	}
	return d
}

// REND-04: the side diff panel over a 2,000-line diff highlights off the
// render path. Highlighting on the render path cost seconds a frame on
// the shared ci machine (2026-12-09: median 33 s under load 60), far over
// a 16 ms frame. With the background highlighter a frame draws the hunks
// plain, the worker colours them once and asks for a redraw, and later
// frames read the cache. The frame times are logged (-v).
func TestDockLargeDiffFrame(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	env := f.m.env()
	d := largeDock()
	ready := make(chan struct{}, 1)
	transcript.SetHighlightNotify(func() {
		select {
		case ready <- struct{}{}:
		default:
		}
	})
	defer transcript.SetHighlightNotify(nil)
	frame := func() (time.Duration, string) {
		start := time.Now()
		rows := d.View(env, 90, 40)
		return time.Since(start), strings.Join(rows, "\n")
	}
	first, plain := frame()
	select {
	case <-ready:
	case <-time.After(5 * time.Minute):
		t.Fatal("the hunks were not highlighted")
	}
	var ds []time.Duration
	var lit string
	for range 10 {
		d, v := frame()
		ds, lit = append(ds, d), v
	}
	slices.Sort(ds)
	t.Logf("side diff panel, 2,000 diff lines: first frame (plain) %v; cached frames median %v (min %v, max %v)", first, ds[5], ds[0], ds[9])
	if plain == lit {
		t.Fatal("the redrawn frame is not highlighted")
	}
}
