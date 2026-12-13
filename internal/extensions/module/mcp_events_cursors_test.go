package extmodule

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
)

// The cursors the model read are kept in mcp-event-cursors.json and read
// back by a new module (a daemon restart): a subscription to the same
// event resumes there, up to an hour back.
func TestEventCursorFileAcrossRestart(t *testing.T) {
	dir := t.TempDir()
	cfg := &config.Config{DataDir: dir}
	m1 := &Module{cfg: cfg}
	t.Cleanup(func() { eventsStates.Delete(m1); cursorStores.Delete(m1) })
	st := m1.events()
	key := "sess1\x00/w\x00test\x00build.finished\x00{}\x00poll"
	st.mu.Lock()
	st.cursors[key] = heldCursor{cursor: "41", at: time.Now()}
	st.cursors["old"] = heldCursor{cursor: "1", at: time.Now().Add(-2 * time.Hour)}
	st.cursors["long"] = heldCursor{cursor: strings.Repeat("x", eventsCursorMax+1), at: time.Now()}
	st.mu.Unlock()
	m1.saveEventCursors()
	path := filepath.Join(dir, "mcp-event-cursors.json")
	fi, err := os.Stat(path)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("file: %v %v", fi, err)
	}
	raw, _ := os.ReadFile(path)
	var f cursorFile
	if err := json.Unmarshal(raw, &f); err != nil || f.Version != 1 || len(f.Cursors) != 1 || f.Cursors[0].Key != key || f.Cursors[0].Cursor != "41" {
		t.Fatalf("file content: %s", raw)
	}

	m2 := &Module{cfg: cfg}
	t.Cleanup(func() { eventsStates.Delete(m2); cursorStores.Delete(m2) })
	st2 := m2.events()
	st2.mu.Lock()
	got, ok := st2.cursors[key]
	st2.mu.Unlock()
	if !ok || got.cursor != "41" {
		t.Fatalf("after restart: %+v %v", got, ok)
	}

	// A later version's file is neither read nor written over.
	later := `{"version":2,"cursors":[{"key":"k","cursor":"9","at":"` + time.Now().UTC().Format(time.RFC3339) + `"}]}`
	if err := os.WriteFile(path, []byte(later), 0o600); err != nil {
		t.Fatal(err)
	}
	m3 := &Module{cfg: cfg}
	t.Cleanup(func() { eventsStates.Delete(m3); cursorStores.Delete(m3) })
	st3 := m3.events()
	st3.mu.Lock()
	st3.cursors["k2"] = heldCursor{cursor: "2", at: time.Now()}
	n := len(st3.cursors)
	st3.mu.Unlock()
	m3.saveEventCursors()
	if b, _ := os.ReadFile(path); string(b) != later || n != 1 {
		t.Fatalf("later version: %d cursors read, file %s", n, b)
	}

	// A file over the cap is not read; a full file leaves the longest out.
	if err := os.WriteFile(path, make([]byte, eventsCursorFileMax+1), 0o600); err != nil {
		t.Fatal(err)
	}
	m4 := &Module{cfg: cfg}
	t.Cleanup(func() { eventsStates.Delete(m4); cursorStores.Delete(m4) })
	st4 := m4.events()
	st4.mu.Lock()
	for i := 0; i < 80; i++ {
		st4.cursors[strings.Repeat("k", 10)+string(rune('A'+i))] = heldCursor{cursor: strings.Repeat("c", 4000), at: time.Now()}
	}
	st4.cursors["short"] = heldCursor{cursor: "s", at: time.Now()}
	st4.mu.Unlock()
	m4.saveEventCursors()
	raw, _ = os.ReadFile(path)
	f = cursorFile{}
	if err := json.Unmarshal(raw, &f); err != nil || len(raw) > eventsCursorFileMax || len(f.Cursors) == 0 || len(f.Cursors) >= 81 || f.Cursors[0].Key != "short" {
		t.Fatalf("full file: %d bytes, %d cursors, %v", len(raw), len(f.Cursors), err)
	}
}
