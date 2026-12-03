package transcript

import (
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// REND-18: a tool call that has just ended flashes its bullet bright for
// anim.FlashDuration, then shows its status colour; the view animates
// meanwhile. Reduced motion has no flash (the status colour is the
// static equivalent), and calls the app never flashed (replayed history)
// do not flash. The call's own row (detailed view, expanded group)
// flashes its bullet; collapsed, the group it folds into shows a bright
// bullet for the flash, then none (Claude Code's done group has none).
func TestToolCompletionFlash(t *testing.T) {
	m := New()
	f := newFx(t).withModel(m)
	f.at = t0.Add(-time.Minute)
	f.startTurn("T1", "x")
	f.call("T1", "c1", "execute_shell", map[string]any{"command": "true"})
	f.toolStarted("T1", "c1", "execute_shell")
	f.result("T1", "c1", "ok", false)
	f.toolEnded("T1", "c1", "execute_shell", false)
	bullet := func(o Options) string {
		for _, l := range m.View(f.s, 80, 20, o) {
			if strings.Contains(l, "Bash") {
				return l[:strings.Index(l, "Bash")]
			}
		}
		t.Fatal("no Bash row")
		return ""
	}
	o := opts()
	o.Detailed = true
	steady := bullet(o)
	if m.Animating(f.s, o) {
		t.Fatal("a call never flashed animates")
	}
	m.Flash("c1", t0)
	flash := bullet(o)
	if flash == steady || !strings.Contains(flash, "●") {
		t.Fatalf("no flash: %q vs %q", flash, steady)
	}
	strong := theme.Default().Spec(theme.TextStrong)
	strong.Bold = true
	if !strings.Contains(flash, strong.Render("●")) {
		t.Fatalf("flash style: %q", flash)
	}
	if !m.Animating(f.s, o) {
		t.Fatal("the flash animates")
	}
	o.Now = t0.Add(anim.FlashDuration)
	if got := bullet(o); got != steady {
		t.Fatalf("after the flash: %q want %q", got, steady)
	}
	if m.Animating(f.s, o) {
		t.Fatal("still animating after the flash")
	}
	o.Now = t0
	o.Motion = anim.MotionReduced
	reduced := opts()
	reduced.Detailed = true
	reduced.Motion = anim.MotionReduced
	reduced.Now = t0.Add(time.Hour)
	want := bullet(reduced)
	if got := bullet(o); got != want {
		t.Fatalf("reduced motion flashes: %q", got)
	}

	// Collapsed: the group's bullet.
	group := func(o Options) string {
		for _, l := range m.View(f.s, 80, 20, o) {
			if strings.Contains(l, "Ran ") {
				return l[:strings.Index(l, "Ran ")]
			}
		}
		t.Fatal("no group row")
		return ""
	}
	o = opts()
	o.Now = t0
	if got := group(o); !strings.Contains(got, strong.Render("●")) {
		t.Fatalf("collapsed group flash: %q", got)
	}
	if !m.Animating(f.s, o) {
		t.Fatal("the group flash animates")
	}
	o.Now = t0.Add(anim.FlashDuration)
	if got := group(o); strings.Contains(got, "●") || m.Animating(f.s, o) {
		t.Fatalf("after the flash the done group has no bullet: %q", got)
	}
	o.Now = t0
	o.Motion = anim.MotionReduced
	if got := group(o); strings.Contains(got, "●") {
		t.Fatalf("reduced motion flashes the group: %q", got)
	}
}
