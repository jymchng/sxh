package usage

import (
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/providers"
)

func cacheReq(system string, msgs ...string) *providers.Request {
	r := &providers.Request{Model: "m", System: system, Tools: []providers.ToolDef{{Name: "Read"}}}
	for _, t := range msgs {
		r.Messages = append(r.Messages, providers.Message{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.TextBlock{Text: t}}})
	}
	return r
}

// TestPromptCacheLedgerOutcomes follows Claude Code's ledger (kt.record):
// the first cached request is a cold start, a request reading the
// previous prefix is a hit, a request that re-processes most of it is a
// miss with its likely cause, and one a compaction announced is an
// expected rebuild.
func TestPromptCacheLedgerOutcomes(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	b := newCacheBook(func() time.Time { return now })
	b.observe("s", cacheReq("sys", "a"), "", &providers.Usage{InputTokens: 10, CacheWriteTokens: 20_000}, now)
	b.observe("s", cacheReq("sys", "a", "b"), "", &providers.Usage{InputTokens: 10, CacheReadTokens: 20_000, CacheWriteTokens: 500}, now.Add(time.Minute))
	st := b.state("s")
	if st.Requests != 2 || st.ColdStarts != 1 || st.Hits != 1 || st.Misses != 0 || !st.Warm || !st.CachingObserved {
		t.Fatalf("after a hit: %+v", st)
	}
	// The system prompt changed: the cache is read only up to the tools.
	b.observe("s", cacheReq("sys changed!", "a", "b", "c"), "", &providers.Usage{InputTokens: 10, CacheReadTokens: 100, CacheWriteTokens: 20_600}, now.Add(2*time.Minute))
	st = b.state("s")
	if st.Misses != 1 || st.LastMissCause == nil || st.LastMissCause.Causes[0] != "system_prompt_changed" ||
		st.LastMissCause.SystemCharDelta == nil || *st.LastMissCause.SystemCharDelta != 9 || st.MissRecacheTokens != 20_600 {
		t.Fatalf("miss: %+v %+v", st, st.LastMissCause)
	}
	if st.MissCauses["system_prompt_changed"] != 1 || st.LastMissAt == nil {
		t.Fatalf("miss causes: %+v", st.MissCauses)
	}
	// A compaction announces the next drop.
	b.expectDrop("s")
	if st := b.state("s"); st.RecacheTokensIfCold != nil {
		t.Fatalf("recache estimate after a compaction should be null: %v", *st.RecacheTokensIfCold)
	}
	b.observe("s", cacheReq("sys changed!", "summary"), "", &providers.Usage{InputTokens: 10, CacheReadTokens: 100, CacheWriteTokens: 3_000}, now.Add(3*time.Minute))
	st = b.state("s")
	if st.ExpectedRebuilds != 1 || st.Misses != 1 {
		t.Fatalf("expected rebuild: %+v", st)
	}
	if st.RecacheTokensIfCold == nil || *st.RecacheTokensIfCold != 3_110 {
		t.Fatalf("recache estimate: %+v", st.RecacheTokensIfCold)
	}
	// Six idle minutes later the 5m cache is cold, and an unchanged
	// prompt that misses is put down to the TTL.
	now = now.Add(10 * time.Minute)
	if st := b.state("s"); st.Warm || st.ExpiresAt == nil {
		t.Fatalf("cold: %+v", st)
	}
	b.observe("s", cacheReq("sys changed!", "summary", "next"), "", &providers.Usage{InputTokens: 10, CacheWriteTokens: 3_200}, now)
	st = b.state("s")
	if st.Misses != 2 || st.LastMissCause.Causes[0] != "ttl_expired_5m" {
		t.Fatalf("ttl miss: %+v %+v", st, st.LastMissCause)
	}
}

// TestPromptCacheLedgerUncached: a provider that reports no cache
// tokens is "no prompt caching", never cold or warm.
func TestPromptCacheLedgerUncached(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	b := newCacheBook(func() time.Time { return now })
	b.observe("s", cacheReq("sys", "a"), "", &providers.Usage{InputTokens: 5000}, now)
	b.observe("s", cacheReq("sys", "a", "b"), "", &providers.Usage{InputTokens: 6000}, now)
	st := b.state("s")
	if st.CachingObserved || st.Warm || st.ExpiresAt != nil || st.Misses != 0 || st.Requests != 2 {
		t.Fatalf("uncached: %+v", st)
	}
	if b.state("other") != nil {
		t.Fatal("a session without requests has no state")
	}
}

// TestPromptCacheDiagnoseCauses covers the cause names of Veo.
func TestPromptCacheDiagnoseCauses(t *testing.T) {
	at := time.Unix(1_700_000_000, 0)
	l := &cacheLedger{}
	a := cacheReq("sys", "a", "b")
	l.diagnose(shapeOf(a, "", at))
	b := cacheReq("sys", "x", "b")
	b.Model, b.Effort = "other", "high"
	b.Tools = append(b.Tools, providers.ToolDef{Name: "Bash"}, providers.ToolDef{Name: "Grep"})
	c := l.diagnose(shapeOf(b, "", at.Add(time.Second)))
	want := []string{"tools_changed", "model_changed", "effort_changed", "messages_rewritten"}
	if len(c.Causes) != len(want) {
		t.Fatalf("causes %v, want %v", c.Causes, want)
	}
	for i := range want {
		if c.Causes[i] != want[i] {
			t.Fatalf("causes %v, want %v", c.Causes, want)
		}
	}
	if *c.ToolsAdded != 2 || *c.ToolsRemoved != 0 {
		t.Fatalf("tool counts %d/%d", *c.ToolsAdded, *c.ToolsRemoved)
	}
	same := l.diagnose(shapeOf(b, "", at.Add(2*time.Second)))
	if same.Causes[0] != "likely_server_side" {
		t.Fatalf("unchanged prompt: %v", same.Causes)
	}
	// Fact 11:30: auto mode toggled, extra request fields changed and
	// deferred tool loading changed are told apart too.
	d := *b
	d.AutoMode = true
	d.Tools = append([]providers.ToolDef(nil), b.Tools...)
	d.Tools[len(d.Tools)-1].Deferred = true
	got := l.diagnose(shapeOf(&d, `{"x":1}`, at.Add(3*time.Second)))
	if strings.Join(got.Causes, ",") != "auto_mode_changed,extra_body_changed,defer_loading_changed" {
		t.Fatalf("causes %v", got.Causes)
	}
}
