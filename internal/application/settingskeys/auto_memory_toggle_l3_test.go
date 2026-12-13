package settingskeys_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/memory"
)

// Fact 02:44 (Claude Code 2.1.346, live): switching Auto-memory in an
// open conversation that began with the memory instructions tells the
// model once that it went off, and once that it is back; a conversation
// that began without them is told nothing.
func TestAutoMemoryToggleNotice(t *testing.T) {
	h := startKeys(t, "")
	user := filepath.Join(h.dir, "user-settings.json")
	var sid string
	// set writes the user file, then waits until the daemon reads the
	// new value, so the next turn cannot race the settings reload.
	set := func(v string) {
		t.Helper()
		if err := os.WriteFile(user, []byte(`{"autoMemoryEnabled": `+v+`}`), 0o600); err != nil {
			t.Fatal(err)
		}
		if sid == "" {
			return
		}
		deadline := time.Now().Add(20 * time.Second)
		for {
			st, err := h.c.SettingsGet(context.Background(), sid)
			if err == nil {
				if e := st.Entry("autoMemoryEnabled"); e != nil && strings.TrimSpace(string(e.Value)) == v {
					return
				}
			}
			if time.Now().After(deadline) {
				t.Fatalf("the daemon never read autoMemoryEnabled=%s", v)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	count := func(text, sub string) int { return strings.Count(text, sub) }

	sid = h.session(nil)
	if r := reqText(h.turn(sid, "one")); count(r, "Auto-memory was turned") != 0 {
		t.Fatalf("a notice without a switch:\n%s", r)
	}
	set("false")
	r := reqText(h.turn(sid, "two"))
	if count(r, memory.AutoMemoryOffNotice) != 1 || count(r, memory.AutoMemoryOnNotice) != 0 {
		t.Fatalf("off notice missing:\n%s", r)
	}
	if r = reqText(h.turn(sid, "three")); count(r, memory.AutoMemoryOffNotice) != 1 {
		t.Fatalf("the off notice is said once and stays in the history:\n%s", r)
	}
	set("true")
	if r = reqText(h.turn(sid, "four")); count(r, memory.AutoMemoryOnNotice) != 1 || count(r, memory.AutoMemoryOffNotice) != 1 {
		t.Fatalf("on notice missing:\n%s", r)
	}

	// A conversation that begins with Auto-memory off is told nothing
	// when it is turned on.
	set("false")
	sid = h.session(nil)
	h.turn(sid, "one")
	set("true")
	if r = reqText(h.turn(sid, "two")); count(r, "Auto-memory was turned") != 0 {
		t.Fatalf("a notice in a conversation that began without memory:\n%s", r)
	}
}
