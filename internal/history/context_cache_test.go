package history_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/history"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
	"github.com/sxh-io/sxh/pkg/client"
)

// TestContextCachedEqualsFresh (PERF-DMN-07): session.context answered
// from the kept request preview is exactly what a fresh build gives, at
// every step of a session: new, after turns (appends and usage), after a
// configuration change, after a settings change, after a rewind.
func TestContextCachedEqualsFresh(t *testing.T) {
	e := setup(t, daemontest.Options{})
	raw := func() string {
		t.Helper()
		var rep map[string]any
		if err := e.c.Do(ctx(t), "session.context", map[string]any{"session_id": e.sid}, &rep); err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(rep)
		return string(b)
	}
	check := func(step string) {
		t.Helper()
		cached := raw()
		again := raw() // answered from the cache
		restore := history.SetContextPreviewFresh(true)
		fresh := raw()
		restore()
		if cached != fresh || again != fresh {
			t.Fatalf("%s: cached session.context differs from a fresh one:\ncached %s\nagain  %s\nfresh  %s", step, cached, again, fresh)
		}
	}
	check("new session")
	f := e.d.Fake()
	f.SetSteps(
		fake.TextStep{Chunks: []string{"first answer"}, Usage: providers.Usage{InputTokens: 1200, OutputTokens: 10}},
		fake.TextStep{Chunks: []string{"second answer, a bit longer than the first one"}, Usage: providers.Usage{InputTokens: 1300, OutputTokens: 12}},
	)
	first := e.run(t, "hello")
	check("after a turn")
	e.run(t, "and again")
	check("after a second turn")
	before := raw()
	if _, err := e.c.SessionConfigure(ctx(t), e.sid, client.ConfigureOptions{SystemPrompt: client.String("You are terse. Answer in one line, with no preamble at all.")}); err != nil {
		t.Fatal(err)
	}
	if raw() == before {
		t.Fatal("a new system prompt must change session.context")
	}
	check("after session.configure")
	if err := os.MkdirAll(filepath.Join(e.ws, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(e.ws, ".claude", "settings.json"), []byte(`{"autoCompactWindow": 150000}`), 0o644); err != nil {
		t.Fatal(err)
	}
	// The settings poll picks the file up (within a second or two); the
	// cached answer must follow it.
	restore := history.SetContextPreviewFresh(true)
	before = raw()
	deadline := time.Now().Add(5 * time.Second)
	for raw() == before && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	restore()
	check("after a settings change")
	if _, err := e.c.SessionRewind(ctx(t), e.sid, first, client.RewindOptions{}); err != nil {
		t.Fatal(err)
	}
	check("after a rewind")
}
