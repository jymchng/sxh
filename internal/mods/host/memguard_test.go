package host

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/jsrt"
)

// A mod whose job grows the heap past the limit is unloaded with the
// watchdog's row, and the daemon (the dispatch) goes on.
func TestMemoryGuardUnloadsRunawayMod(t *testing.T) {
	s := &sink{}
	h := New(Config{Session: SessionInfo{ID: "s1", Cwd: "/w", Surface: "terminal", IsInteractive: true, ConfigDir: t.TempDir()},
		Sink: s, Budget: 5 * time.Second, Watchdog: time.Minute, MemoryLimit: 64 << 20})
	defer h.Close()
	load(t, h, writeMod(t, t.TempDir(), "hog", "register.ts", `
export function register(on) {
  on('command.run', ($, e, next) => {
    if (e.command === 'hog') { const keep = []; for (;;) { keep.push(new Array(4096).fill(keep.length)) } }
    return next(e)
  })
}`))
	var seen []Value
	r, err := h.Dispatch(context.Background(), Event{Name: "command.run", Input: map[string]any{"command": "small"}, Core: toolCore(&seen)})
	if err != nil || jsrt.StringField(r, "result") != "ran" || h.Mod("hog") == nil {
		t.Fatalf("a small job: %v %v", r, err)
	}
	r, _ = h.Dispatch(context.Background(), Event{Name: "command.run", Input: map[string]any{"command": "hog"}, Core: toolCore(&seen)})
	if jsrt.StringField(r, "result") != "ran" {
		t.Fatal(r)
	}
	// What matters is the unload and its row, not how fast a loaded
	// machine gets there: the bound is generous.
	// crashed removes the mod before it writes the row, so wait for both.
	const row = "hog: hog was unloaded: it crashed the hooks worker"
	deadline := time.Now().Add(60 * time.Second)
	for (h.Mod("hog") != nil || !strings.Contains(s.all(), row)) && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if h.Mod("hog") != nil || !strings.Contains(s.all(), row) {
		t.Fatalf("memory guard: %q", s.all())
	}
}
