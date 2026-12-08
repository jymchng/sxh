package history_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/ccprompt"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/settings"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
)

// Prompt caching of the conversation (docs/cc-parity/prompt-caching.md):
// the system prompt opens with the identity line and goes as Claude
// Code's two cached blocks; caching is on for five minutes by default;
// the request prefix (tools, system, earlier messages) is byte-stable
// from one turn to the next, so turn N+1 reads what turn N wrote.
func TestL3PromptCacheConversation(t *testing.T) {
	e := setup(t, daemontest.Options{})
	f := e.d.Fake()
	f.SetSteps(fake.TextStep{Chunks: []string{"one"}}, fake.TextStep{Chunks: []string{"two"}})
	e.run(t, "first question")
	e.run(t, "second question")
	reqs := f.Requests()
	if len(reqs) != 2 {
		t.Fatalf("requests = %d", len(reqs))
	}
	a, b := reqs[0], reqs[1]
	if !strings.HasPrefix(a.System, ccprompt.IdentityInteractive+"\n") {
		t.Fatalf("system does not open with the identity line: %.80q", a.System)
	}
	// The identity line, the static part (the same in every session and
	// project: no workspace path), the blank line, the session's part.
	if len(a.SystemBlocks) != 4 || a.SystemBlocks[0].Text != ccprompt.IdentityInteractive ||
		a.SystemBlocks[1].Kind != providers.SystemStatic || strings.Contains(a.SystemBlocks[1].Text, e.ws) ||
		!strings.HasPrefix(a.SystemBlocks[1].Text, "\n"+ccprompt.OpeningDefault) || a.SystemBlocks[2].Kind != providers.SystemGap ||
		providers.JoinSystem(a.SystemBlocks) != a.System || strings.Contains(a.System, e.ws) {
		t.Fatalf("system blocks = %+v", a.SystemBlocks)
	}
	// The environment, the model and the date: one system message after
	// the first prompt, not repeated on the next turn.
	if n := len(a.Messages); n != 2 || a.Messages[1].Role != providers.RoleSystem ||
		!strings.HasPrefix(a.Messages[1].Text(), "# Environment\nYou have been invoked in the following environment: \n - Primary working directory: "+e.ws+"\n") ||
		!strings.Contains(a.Messages[1].Text(), "\n\nToday's date is ") {
		t.Fatalf("turn 1 messages = %+v", a.Messages)
	}
	for _, m := range b.Messages[len(a.Messages):] {
		if m.Role == providers.RoleSystem {
			t.Fatalf("turn 2 announced again: %q", m.Text())
		}
	}
	// The prompt cache key is the session's id (CACHE-14).
	if want := (providers.PromptCache{On: true, TTL: providers.CacheTTL5m, Key: e.sid}); a.Cache != want || b.Cache != want {
		t.Fatalf("cache = %+v / %+v, want %+v", a.Cache, b.Cache, want)
	}
	if a.System != b.System {
		t.Fatalf("system changed between turns:\n%q\n%q", a.System, b.System)
	}
	ta, _ := json.Marshal(a.Tools)
	tb, _ := json.Marshal(b.Tools)
	if string(ta) != string(tb) {
		t.Fatal("tools changed between turns")
	}
	if len(b.Messages) <= len(a.Messages) || !reflect.DeepEqual(b.Messages[:len(a.Messages)], a.Messages) {
		t.Fatalf("turn 2 does not extend turn 1's messages:\n%+v\n%+v", a.Messages, b.Messages)
	}
}

// The user's settings decide: promptCacheTtl, and the env of the
// settings files (DISABLE_PROMPT_CACHING), as Claude Code reads its
// settings and environment.
func TestL3PromptCacheSettings(t *testing.T) {
	user := filepath.Join(t.TempDir(), "settings.json")
	t.Setenv(settings.EnvUserFile, user)
	old := application.SettingsPollInterval
	application.SettingsPollInterval = 20 * time.Millisecond
	t.Cleanup(func() { application.SettingsPollInterval = old })
	put := func(body string) {
		if err := os.WriteFile(user+".new", []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(user+".new", user); err != nil {
			t.Fatal(err)
		}
	}
	put(`{"promptCacheTtl": "1h"}`)
	e := setup(t, daemontest.Options{})
	f := e.d.Fake()
	f.SetSteps(fake.TextStep{Chunks: []string{"one"}}, fake.TextStep{Chunks: []string{"two"}})
	e.run(t, "first question")
	if got := lastRequest(t, f).Cache; got != (providers.PromptCache{On: true, TTL: providers.CacheTTL1h, Key: e.sid}) {
		t.Fatalf("promptCacheTtl 1h: cache = %+v", got)
	}
	put(`{"promptCacheTtl": "1h", "env": {"DISABLE_PROMPT_CACHING": "1"}}`)
	time.Sleep(300 * time.Millisecond) // the settings poll sees the change
	e.run(t, "second question")
	if got := lastRequest(t, f).Cache; got.On || got.Key != "" {
		t.Fatalf("DISABLE_PROMPT_CACHING: cache = %+v", got)
	}
}
