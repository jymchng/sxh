package history_test

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
	"github.com/sxh-io/sxh/pkg/client"
)

// TestLiveHistory runs the BE-B features against a live OpenAI-compatible
// endpoint (opt-in: SXH_LIVE_OPENAI=1; SXH_LIVE_BASE_URL, SXH_LIVE_MODEL,
// SXH_LIVE_API_KEY default to the local gateway): tool.started while the
// response streams, steering, manual compaction with real usage, context
// accounting and a side question.
func TestLiveHistory(t *testing.T) {
	if os.Getenv("SXH_LIVE_OPENAI") != "1" {
		t.Skip("set SXH_LIVE_OPENAI=1 to run live provider tests")
	}
	get := func(k, def string) string {
		if v := os.Getenv(k); v != "" {
			return v
		}
		return def
	}
	base, model := get("SXH_LIVE_BASE_URL", "http://localhost:4000/v1"), get("SXH_LIVE_MODEL", "gpt-6-luna")
	t.Setenv("SXH_LIVE_KEY_FOR_TEST", get("SXH_LIVE_API_KEY", "dummy"))
	e := setup(t, daemontest.Options{Configure: func(c *config.Config) {
		c.Providers.Registry["live"] = config.ProviderConfig{
			Type: "openai", Model: model, BaseURL: base, APIKeyEnv: "SXH_LIVE_KEY_FOR_TEST",
			Timeout: config.Duration(3 * time.Minute), DiscoverModels: true,
		}
		c.Providers.Default = "live"
	}})
	wait := func(turnID string) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Minute)
		for time.Now().Before(deadline) {
			tr, err := e.d.App.TurnGet(context.Background(), e.sid, turnID)
			if err == nil && !tr.Status.Active() && tr.Status.String() != "QUEUED" {
				if tr.Status.String() != "COMPLETED" {
					t.Fatalf("turn %s ended %s: %s", turnID, tr.Status, tr.Error)
				}
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatalf("turn %s did not finish", turnID)
	}
	c := context.Background()
	if err := os.WriteFile(e.ws+"/notes.txt", []byte("The secret word is pelican.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	stream, err := e.c.Subscribe(c, e.sid, 0, 4096)
	if err != nil {
		t.Fatal(err)
	}
	t1 := e.submit(t, "Use the read_file tool to read notes.txt, then tell me the secret word in one sentence.")
	wait(t1)
	streamed := false
	drain := time.After(2 * time.Second)
loop:
	for {
		select {
		case ev := <-stream.C:
			if ev.Type == "tool.started" {
				var p map[string]any
				_ = json.Unmarshal(ev.Payload, &p)
				t.Logf("tool.started %v", p)
				if p["streamed"] == true {
					streamed = true
				}
			}
		case <-drain:
			break loop
		}
	}
	if !streamed {
		t.Error("no tool.started was sent while the response streamed")
	}

	res, err := e.c.SessionSideQuery(c, e.sid, "Which file did you read? Answer with the file name only.", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("side query: %q usage %+v", res.Answer, res.Usage)
	if !strings.Contains(strings.ToLower(res.Answer), "notes") {
		t.Errorf("side answer = %q", res.Answer)
	}

	before, err := e.c.SessionContext(c, e.sid)
	if err != nil {
		t.Fatal(err)
	}
	ct, err := e.c.SessionCompact(c, e.sid, client.CompactOptions{Instructions: "Keep the secret word."})
	if err != nil {
		t.Fatal(err)
	}
	wait(ct.ID)
	after, err := e.c.SessionContext(c, e.sid)
	if err != nil {
		t.Fatal(err)
	}
	if before.LastInputTokens == nil {
		t.Fatal("no provider-reported input before compaction")
	}
	t.Logf("context before: est %d last %d; after: est %d compactions %d window %d (%s)",
		before.EstimatedTokens, *before.LastInputTokens, after.EstimatedTokens, after.Compactions, after.ContextWindow, after.ContextWindowSource)
	if after.Compactions != 1 || after.ContextWindowSource != "catalog" {
		t.Fatalf("context after compaction = %+v", after)
	}
	t2 := e.submit(t, "What was the secret word? One word.")
	wait(t2)
	items := e.items(t, false)
	last := items[len(items)-1]
	if !strings.Contains(strings.ToLower(string(last.Content)), "pelican") {
		t.Errorf("answer after compaction = %s", last.Content)
	}
}
