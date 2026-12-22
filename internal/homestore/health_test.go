package homestore_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/sxh-io/sxh/internal/homestore"
)

// D354-32: a transcript that cannot be written is told to the session's
// clients, and so is its recovery; the conversation then is in the file.
func TestTranscriptHealthEvent(t *testing.T) {
	e := setup(t, nil)
	e.turn(t, "first")
	path := e.status(t).Session.TranscriptPath
	eventually(t, "the transcript is written", func() bool { return exists(path) })

	watch := e.d.Client(t)
	if _, err := watch.SessionAttach(ctx(t), e.sid, "observer"); err != nil {
		t.Fatal(err)
	}
	latest, _, err := watch.EventsLatest(ctx(t), e.sid)
	if err != nil {
		t.Fatal(err)
	}
	st, err := watch.Subscribe(ctx(t), e.sid, latest, 4096)
	if err != nil {
		t.Fatal(err)
	}
	next := func(state string) map[string]any {
		t.Helper()
		done := ctx(t).Done()
		for {
			select {
			case env := <-st.C:
				if env.Type == homestore.EventTranscriptHealth {
					var p map[string]any
					if err := json.Unmarshal(env.Payload, &p); err != nil || p["state"] != state {
						t.Fatalf("event %v (%v), want %s", p, err, state)
					}
					return p
				}
			case <-done:
				t.Fatalf("no transcript_health event, want %s", state)
			}
		}
	}

	dir := filepath.Dir(path)
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir, []byte("in the way"), 0o644); err != nil {
		t.Fatal(err)
	}
	e.turn(t, "second")
	if p := next("blocked"); filepath.Base(p["dir"].(string)) != filepath.Base(dir) {
		t.Errorf("dir %v, want %s", p["dir"], dir)
	}
	if h := e.status(t).Session.TranscriptHealth; h == nil || h.State != "blocked" {
		t.Errorf("storage.status: %+v", h)
	}

	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	e.turn(t, "third")
	for {
		// The turn's end repeats the warning when it came before the
		// folder was free again.
		var p map[string]any
		env := <-st.C
		if env.Type == homestore.EventTranscriptHealth {
			if err := json.Unmarshal(env.Payload, &p); err != nil {
				t.Fatal(err)
			}
			if p["state"] == "ok" {
				break
			}
		}
	}
	if h := e.status(t).Session.TranscriptHealth; h != nil {
		t.Errorf("storage.status when it can be written: %+v", h)
	}
	prompts := 0
	for _, r := range readRows(t, path) {
		if m, ok := r["message"].(map[string]any); ok && r["type"] == "user" {
			switch m["content"] {
			case "first", "second", "third":
				prompts++
			}
		}
	}
	if prompts < 2 {
		t.Errorf("%d of the prompts are in the file after it can be written again", prompts)
	}
}
