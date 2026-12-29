package app

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	cfgdlg "github.com/sxh-io/sxh/internal/tui/dialogs/config"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs/usageview"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/pkg/client"
)

func scriptContext(l *daemonlink.FakeLink) {
	scriptModels(l)
	l.Respond("session.context", map[string]any{
		"session_id": "ses-1", "provider": "gateway", "model": "gpt-6-luna",
		"context_window": 200000, "context_window_source": "config",
		"estimated_tokens": 42000, "estimated": true, "last_input_tokens": 40100,
		"threshold": 180000, "auto_compact": true, "auto_compact_ratio": 0.9,
		"breakdown": map[string]any{"system": 3000, "instructions": 1500, "memory": 500, "tools": 9000, "messages": 28000, "compaction_summary": 0},
		"items":     57, "compactions": 0,
	})
	l.Respond("instructions.list", map[string]any{"files": []map[string]any{
		{"path": "/home/dev/src/calc/AGENTS.md", "scope": "project", "bytes": 2048, "loaded": true},
		{"path": "/home/dev/.config/sxh/AGENTS.md", "scope": "user", "bytes": 300, "loaded": true},
	}})
	l.Respond("memory.list", map[string]any{"entries": []map[string]any{
		{"scope": "project", "path": "MEMORY.md", "bytes": 512},
	}})
	l.Respond("session.usage", map[string]any{
		"session_id": "ses-1",
		"totals":     map[string]any{"input": 1200, "output": 340, "cache_read": 5000, "cache_write": 0, "cost_micro_usd": 9150, "priced": true, "api_ms": 4210, "requests": 3},
		"by_model": []map[string]any{{"provider": "gateway", "model": "gpt-6-luna", "input": 1200, "output": 340, "cache_read": 5000,
			"cost_micro_usd": 9150, "priced": true, "api_ms": 4210, "requests": 3}},
		"wall_ms": 9800, "api_ms": 4210, "lines_added": 12, "lines_removed": 3, "include_children": true,
		"prompt_cache": map[string]any{"warm": true, "caching_observed": true, "ttl": "5m", "requests": 3, "hits": 1, "misses": 1,
			"hit_ratio": 0.806, "miss_recache_tokens": 4200, "last_miss_at": fixedNow.Unix() - 60,
			"last_miss_cause":  map[string]any{"causes": []string{"tools_changed"}, "tools_added": 2, "tools_removed": 0},
			"last_activity_at": fixedNow.Unix() - 120, "expires_at": fixedNow.Unix() + 180, "recache_tokens_if_cold": 6200},
	})
	l.Respond("runtime.usage", map[string]any{
		"totals":   map[string]any{"input": 90000, "output": 12000, "priced": false, "api_ms": 61000, "requests": 40},
		"by_model": []map[string]any{{"provider": "gateway", "model": "gpt-6-luna", "input": 90000, "output": 12000, "priced": false, "requests": 40}},
		"sessions": 4,
	})
}

func contextFixture(t *testing.T) *fixture {
	return newTUI4Fixture(t, scriptContext, "context_accounting", "instructions", "memory", "usage", "runtime_usage", "compaction", "model_list")
}

func TestGoldenContextGrid(t *testing.T) {
	goldens(t, "context-grid", contextFixture, func(f *fixture) { f.command("/context") })
}

// Without display-only records the /context lines show in a pane.
func TestContextShowsEstimatesFilesAndBuffer(t *testing.T) {
	f := contextFixture(t)
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	f.command("/context")
	if f.topID() != "context" {
		t.Fatalf("top %q", f.topID())
	}
	f.mustContain("Context usage", "gpt-6-luna", "42k/200k tokens (21%)", "Estimated tokens by category",
		"System prompt: 3k (2%)", "System tools: 9k (5%)", "Memory files: 2k (1%)", "Messages: 28k (14%)",
		"Free space: 138k (69%)", "Autocompact buffer: 20k (10%)", "3 memory files", "/context all to expand")
	f.mustNotContain("Last request", "4 bytes per token", "Auto-compacts at", "Estimated usage by category", "Compaction summary")
	f.key("esc")
	f.command("/context all")
	f.mustContain("Memory files · /memory", "├ ~/src/calc/AGENTS.md: 512 tokens", "└ MEMORY.md: 128 tokens")
}

// Claude Code 2.1.337 records /context inline, shown only; the model
// reads the "## Context Usage" markdown (feature local_command_display_only).
func TestContextDisplayOnlyRecord(t *testing.T) {
	f := newTUI4Fixture(t, withRecords(scriptContext), append([]string{"context_accounting", "instructions", "memory", "model_list",
		"local_command_display_only"}, recFeatures...)...)
	f.send(tea.WindowSizeMsg{Width: 120, Height: 50})
	f.command("/context")
	var p struct {
		recParams
		Meta []string `json:"meta"`
	}
	lastParams(t, f.link, "session.record_local_command", &p)
	meta := strings.Join(p.Meta, "\n")
	if p.Command != "context" || p.Display != "displayOnly" || !strings.Contains(p.out(), "Estimated tokens by category") {
		t.Fatalf("record %+v", p.recParams)
	}
	for _, want := range []string{"## Context Usage", "**Model:** gpt-6-luna", "**Tokens:** 42k / 200k (21%)",
		"| System prompt | 3k | 1.5% |", "| Messages | 28k | 14.0% |", "| Free space | 138k | 69.0% |",
		"| Autocompact buffer | 20k | 10.0% |", "### Memory Files", "| Project | ~/src/calc/AGENTS.md | 512 |"} {
		if !strings.Contains(meta, want) {
			t.Errorf("meta lacks %q:\n%s", want, meta)
		}
	}
	if f.topID() == "context" {
		t.Fatal("a pane opened beside the record")
	}
	// The record keeps its colours (SGR only).
	if got := sanitizeKeepSGR("\x1b[31mred\x1b[m\x1b[2Jx"); got != "\x1b[31mred\x1b[mx" {
		t.Fatalf("sanitizeKeepSGR %q", got)
	}
}

func TestContextWithoutFileGates(t *testing.T) {
	f := newTUI4Fixture(t, scriptContext, "context_accounting")
	f.command("/context")
	if n := len(f.link.CallsTo("instructions.list")) + len(f.link.CallsTo("memory.list")); n != 0 {
		t.Fatalf("file lists fetched with closed gates: %d", n)
	}
	if strings.Contains(f.screen(), "AGENTS.md") {
		t.Fatal("instruction files listed without the gate")
	}
	g := newTUI4Fixture(t, nil)
	g.command("/context")
	if !strings.Contains(g.toastText(), "context") {
		t.Fatalf("closed gate toast %q", g.toastText())
	}
}

func TestGoldenUsage(t *testing.T) {
	goldens(t, "usage", contextFixture, func(f *fixture) { f.command("/usage") })
}

// /usage, /cost and /stats open the Settings dialog on Usage, Usage and
// Stats (Claude Code 2.1.337); Usage is Claude Code's Session block.
func TestUsageTabsAndAliases(t *testing.T) {
	f := contextFixture(t)
	f.send(tea.WindowSizeMsg{Width: 120, Height: 50})
	f.command("/cost")
	if f.topID() != cfgdlg.ID || f.m.dlg.Get(cfgdlg.ID).(*cfgdlg.Dialog).Current() != "Usage" {
		t.Fatalf("/cost top %q", f.topID())
	}
	f.mustContain("Session", "Estimated cost:         $0.0092", "Total duration (API):   4s",
		"Total duration (wall):  9s", "Total code changes:     12 lines added, 3 lines removed",
		// 2.1.358 (OWN-122): the model at the margin, a long value
		// carried on under the value column.
		"Usage by model:", "  gpt-6-luna:             1.2k input, 340 output, 5k cache read, 0 cache write ($0.0092)",
		"Prompt cache (main):    3 requests · 81% of input tokens from cache · 1 miss (last 1m 0s ago — likely cause: tool",
		"                          definitions changed (+2/-0), 4.2k tokens re-cached) · warm (5m TTL, last activity 2m 0s ago)",
		"Spend limit · Shown once your gateway reports one")
	var p struct {
		IncludeChildren bool `json:"include_children"`
	}
	lastParams(t, f.link, "session.usage", &p)
	if !p.IncludeChildren {
		t.Fatal("include_children not requested")
	}
	f.mustNotContain("All sessions", "Total cost:")
	f.key("esc")
	f.command("/usage")
	if d := f.m.dlg.Get(cfgdlg.ID).(*cfgdlg.Dialog); d.Current() != "Usage" {
		t.Fatalf("/usage tab %q", d.Current())
	}
}

func TestUsageOmitsAbsentLines(t *testing.T) {
	f := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		l.Respond("session.usage", map[string]any{"session_id": "ses-1", "totals": map[string]any{"priced": false, "requests": 0}})
	}, "usage")
	f.send(tea.WindowSizeMsg{Width: 120, Height: 50})
	f.command("/usage")
	f.mustContain("Estimated cost:         $0.0000", "Total code changes:     0 lines added, 0 lines removed",
		"Usage:                  0 input, 0 output, 0 cache read, 0 cache write")
	f.mustNotContain("Prompt cache", "Stats")
}

// The Stats tab: runtime.usage {stats: true}, Claude Code's Overview and
// Models, "r" cycling the date range.
func TestStatsTab(t *testing.T) {
	stats := map[string]any{
		"totals":   map[string]any{"input": 90000, "output": 12000, "cache_read": 3000, "priced": false, "api_ms": 61000, "requests": 40},
		"by_model": []map[string]any{{"provider": "gateway", "model": "gpt-6-luna", "input": 90000, "output": 12000, "cache_read": 3000, "priced": false, "requests": 40}},
		"sessions": 4,
		"stats": map[string]any{"timezone": "UTC",
			"days": []map[string]any{
				{"date": "2026-12-01", "input": 40000, "output": 5000, "cache_read": 1000, "tokens": 46000, "requests": 10, "sessions": 2,
					"by_model": []map[string]any{{"provider": "gateway", "model": "gpt-6-luna", "tokens": 46000}}},
				{"date": "2026-12-02", "input": 50000, "output": 7000, "cache_read": 2000, "tokens": 59000, "requests": 30, "sessions": 2,
					"by_model": []map[string]any{{"provider": "gateway", "model": "gpt-6-luna", "tokens": 59000}}},
			},
			"hours": make([]int, 24), "total_tokens": 105000, "sessions": 4, "active_days": 2, "range_days": 7,
			"current_streak": 0, "longest_streak": 2,
			"favorite_model":  map[string]any{"provider": "gateway", "model": "gpt-6-luna", "tokens": 105000},
			"most_active_day": map[string]any{"date": "2026-12-02", "tokens": 59000},
			"longest_session": map[string]any{"session_id": "ses-1", "duration_ms": 5400000},
		},
	}
	f := newTUI4Fixture(t, func(l *daemonlink.FakeLink) { l.Respond("runtime.usage", stats) }, "usage", "runtime_usage", "usage_stats")
	f.send(tea.WindowSizeMsg{Width: 120, Height: 60})
	f.command("/stats")
	if d := f.m.dlg.Get(cfgdlg.ID).(*cfgdlg.Dialog); d.Current() != "Stats" {
		t.Fatalf("/stats tab %q", d.Current())
	}
	// Claude Code 2.1.341 (live): the Overview and Models sub-tabs, the
	// header focused first.
	f.mustContain(" Overview   Models", "All time", "Last 7 days", "Last 30 days", "Favorite model: gpt-6-luna", "Total tokens: 105k",
		"Sessions: 4", "Longest session: 1h 30m", "Active days: 2/7", "Longest streak: 2 days",
		"Most active day: Dec 2", "Current streak: 0 days",
		"Input 90k · Output 12k · Cache read 3k · Cache write 0", "Less", "More",
		"↓ to navigate · ←/→ to switch · esc to close")
	f.mustNotContain("Tokens per day")
	var p map[string]any
	lastParams(t, f.link, "runtime.usage", &p)
	if p["stats"] != true || p["since"] != nil {
		t.Fatalf("params %v", p)
	}
	f.typeText("r") // the header has the focus: nothing
	lastParams(t, f.link, "runtime.usage", &p)
	if p["since"] != nil {
		t.Fatalf("r on the header: params %v", p)
	}
	f.key("down")
	f.mustContain("↑ to navigate · ←/→ to switch · r to cycle dates · ctrl+s to copy · esc to close")
	f.typeText("r")
	lastParams(t, f.link, "runtime.usage", &p)
	if p["since"] != "7d" {
		t.Fatalf("r: params %v", p)
	}
	f.key("right")
	f.mustContain("Tokens per day", "● gpt-6-luna (100%)", "In: 90k · Out: 12k", "Cache: 3k read · 0 write")
	if d := f.m.dlg.Get(cfgdlg.ID).(*cfgdlg.Dialog); d.Current() != "Stats" {
		t.Fatalf("→ on the sub-tabs left Stats: %q", d.Current())
	}
	f.key("up")
	f.key("right")
	if d := f.m.dlg.Get(cfgdlg.ID).(*cfgdlg.Dialog); d.Current() == "Stats" {
		t.Fatal("→ on the header kept Stats")
	}
	// No sessions yet.
	g := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		l.Respond("runtime.usage", map[string]any{"totals": map[string]any{}, "sessions": 0, "stats": map[string]any{"sessions": 0}})
	}, "usage", "runtime_usage", "usage_stats")
	g.command("/stats")
	g.mustContain("No stats yet", "Stats appear after your first conversation", "←/→ to switch · esc to close")
	if strings.Contains(g.screen(), "↓ to navigate") {
		t.Fatalf("empty stats offer ↓:\n%s", g.screen())
	}
	g.key("down")
	g.mustContain("↑ to navigate · ←/→ to switch · esc to close")
	if strings.Contains(g.screen(), "cycle dates") {
		t.Fatalf("empty stats offer r:\n%s", g.screen())
	}
	// A failure.
	h := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		l.Handle("runtime.usage", func(any) (any, error) { return nil, errors.New("database locked") })
	}, "usage", "runtime_usage", "usage_stats")
	h.command("/stats")
	h.mustContain("Couldn't load stats", "database locked")
}

func TestCompactCommand(t *testing.T) {
	f := contextFixture(t)
	f.link.Respond("session.compact", map[string]any{"id": "turn-c", "status": "RUNNING"})
	f.command("/compact keep the API notes")
	var p struct {
		SessionID      string `json:"session_id"`
		Instructions   string `json:"instructions"`
		IdempotencyKey string `json:"idempotency_key"`
	}
	lastParams(t, f.link, "session.compact", &p)
	if p.SessionID != "ses-1" || p.Instructions != "keep the API notes" || p.IdempotencyKey == "" {
		t.Fatalf("params %+v", p)
	}
	// Claude Code shows no notice when /compact starts.
	if f.toastText() != "" {
		t.Fatalf("toast %q", f.toastText())
	}
}

func TestCompactBusyAndNothing(t *testing.T) {
	for msg, want := range map[string]string{
		"session_busy":       "Can't compact while a turn is running",
		"nothing_to_compact": "messages to compact",
		"boom":               "Error during compaction: boom",
		"history: the model returned an empty summary": CompactNoSummaryText,
	} {
		f := contextFixture(t)
		f.link.Handle("session.compact", func(any) (any, error) {
			return nil, &daemonlink.RPCError{Code: daemonlink.CodeConflict, Message: msg}
		})
		f.command("/compact")
		if !strings.Contains(f.toastText(), want) {
			t.Fatalf("%s: toast %q", msg, f.toastText())
		}
	}
}

func statusFixture(t *testing.T) *fixture {
	return newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		scriptContext(l)
		l.Respond("mcp.list", map[string]any{"servers": []map[string]any{
			{"name": "github", "status": "connected", "enabled": true},
			{"name": "test", "status": "failed", "enabled": true},
			{"name": "proj", "status": "pending_approval", "enabled": true},
		}})
		l.Snap.Session.Config["permission_mode"] = "acceptEdits"
		l.Respond("workspace.roots", map[string]any{"primary": "/home/dev/src/calc", "roots": []string{"/home/dev/src/shared"}})
		l.Respond("settings.get", map[string]any{"scopes": []map[string]any{
			{"scope": "managed", "exists": false, "loaded": true},
			{"scope": "local", "exists": true, "loaded": true},
			{"scope": "project", "exists": true, "loaded": false},
			{"scope": "user", "exists": true, "loaded": true},
		}})
	}, "instructions", "memory", "mcp", "model_list", "effort", "settings", "workspace_roots")
}

func TestGoldenStatusExpanded(t *testing.T) {
	goldens(t, "status-expanded", statusFixture, func(f *fixture) {
		f.emit(f.ev("usage.recorded", map[string]any{"turn_id": "t1", "provider": "gateway", "model": "gpt-6-luna",
			"input_tokens": 900, "output_tokens": 40, "session_totals": map[string]any{"input": 900, "output": 40, "priced": false, "requests": 1}}))
		f.command("/status")
	})
}

// /status follows Claude Code's Status tab: its labels and order, the
// features this daemon lacks in words, and sxh's daemon rows last.
func TestStatusExpanded(t *testing.T) {
	f := statusFixture(t)
	f.send(tea.WindowSizeMsg{Width: 120, Height: 50})
	f.command("/status")
	f.mustContain("Version:", "0.1.0", "Session name:", "calc-mod", "Session ID:", "ses-1", "Session kind:", "interactive",
		"cwd:", "/home/dev/src/calc", "Additional directories:", "~/src/shared",
		"Model:", "gpt-6-luna",
		// The project file exists but is not loaded (untrusted): not a source.
		"Setting sources:", "User settings, Project local settings",
		"MCP servers:", "1 connected, 1 pending, 1 failed · /mcp", "Auto mode server:", "Disabled")
	scr := f.screen()
	for _, gone := range []string{"sxh 0.1.0 (daemon", "Provider:", "Permission mode:", "Instruction files", "Memory files", "Features:",
		"Daemon:", "Attached as:", "Client ID", "Capabilities:", "server(s)"} {
		if strings.Contains(scr, gone) {
			t.Errorf("/status still shows %q:\n%s", gone, scr)
		}
	}
	if strings.Index(scr, "Session name:") > strings.Index(scr, "Model:") || strings.Index(scr, "Model:") > strings.Index(scr, "Auto mode server:") {
		t.Fatalf("rows out of order:\n%s", scr)
	}

	g := newTUI4Fixture(t, nil)
	g.command("/status")
	if g.topID() != cfgdlg.ID || strings.Contains(g.screen(), "MCP servers:") || strings.Contains(g.screen(), "Setting sources:") {
		t.Fatalf("status without gates:\n%s", g.screen())
	}
	for _, method := range []string{"mcp.list", "settings.get", "workspace.roots"} {
		if n := len(g.link.CallsTo(method)); n != 0 {
			t.Fatalf("%s called with a closed gate", method)
		}
	}
	g.mustContain("Session name:", "calc-mod")
}

// Claude Code's System diagnostics: instruction files past the limits;
// the base URL row names the provider.
func TestStatusDiagnosticsAndBaseURL(t *testing.T) {
	f := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		scriptModels(l)
		l.Respond("instructions.list", map[string]any{"files": []map[string]any{
			{"path": "/home/dev/src/calc/AGENTS.md", "scope": "project", "bytes": 210000, "loaded": true},
			{"path": "/home/dev/src/calc/a/AGENTS.md", "scope": "project", "bytes": 55000, "loaded": true},
			{"path": "/home/dev/src/calc/b/AGENTS.md", "scope": "project", "bytes": 55000, "loaded": true},
			{"path": "/home/dev/src/calc/c/AGENTS.md", "scope": "project", "bytes": 55000, "loaded": true},
			{"path": "/home/dev/src/calc/d/AGENTS.md", "scope": "project", "bytes": 55000, "loaded": true},
		}})
	}, "instructions", "model_list")
	f.send(tea.WindowSizeMsg{Width: 140, Height: 60})
	f.command("/status")
	// A 1M-token window: files past 200,000 chars (5% in tokens), all
	// of them past 200,000.
	f.mustContain("System diagnostics", "Instruction files will impact performance: 5 files, 220,000 chars in total > 200,000",
		"Large ~/src/calc/AGENTS.md will impact performance (210,000 chars > 200,000)")
	if got := statusExtraRows(&statusExtra{mcp: &mcpCount{total: 3, connected: 2, needsAuth: 1}}); got[0][1] != "2 connected, 1 need auth · /mcp" {
		t.Fatalf("mcp row %q", got[0][1])
	}
	if v, l := baseURLRow("gateway", "openai", "http://localhost:4000/v1"); v != "http://localhost:4000/v1" || l != "OpenAI base URL" {
		t.Fatalf("base url %q %q", v, l)
	}
	if v, _ := baseURLRow("anthropic", "anthropic", "https://api.anthropic.com"); v != "" {
		t.Fatal("default base URL shown")
	}
}

// Permission modes use Claude Code's names in /status. (The Status tab
// has no Features row since it follows Claude Code's rows; the sentence
// built for it had no caller and is gone.)
func TestStatusModeNames(t *testing.T) {
	for mode, want := range map[string]string{"default": "Default", "acceptEdits": "Accept edits", "plan": "Plan mode",
		"bypassPermissions": "Bypass permissions", "dontAsk": "Don't ask"} {
		if got := permissionModeName(mode); got != want {
			t.Errorf("%s: %q, want %q", mode, got, want)
		}
	}
	// No name: Claude Code's hint to add one.
	h := newTUI4Fixture(t, func(l *daemonlink.FakeLink) { l.Snap.Session.Name = "" })
	h.send(tea.WindowSizeMsg{Width: 120, Height: 50})
	h.command("/status")
	h.mustContain("Session name:", "/rename to add a name")
}

// CMD-05: /status opens the settings dialog on Status; Usage is a tab.
func TestStatusUsageTab(t *testing.T) {
	f := statusFixture(t)
	f.send(tea.WindowSizeMsg{Width: 120, Height: 50})
	f.emit(f.ev("usage.recorded", map[string]any{"turn_id": "t1", "provider": "gateway", "model": "gpt-6-luna",
		"input_tokens": 900, "output_tokens": 40, "session_totals": map[string]any{"input": 900, "output": 40, "priced": false, "requests": 1},
		"prompt_cache": map[string]any{"requests": 1, "caching_observed": false, "ttl": "5m", "hit_ratio": 0, "last_activity_at": fixedNow.Unix() - 5}}))
	f.command("/config")
	f.key("up") // Tab switches tabs from the tab row (Claude Code 2.1.346)
	f.key("tab")
	// Without the usage gate: the totals usage.recorded carries.
	f.mustContain("Session", "Estimated cost:         $0.0000 (costs may be inaccurate due to usage of unknown models)",
		// Wrapped as Claude Code 2.1.358 (live, OWN-122): the value goes
		// on under its column.
		"Prompt cache (main):    1 request · 0% of input tokens from cache · no misses · no prompt caching reported by the\n"+
			"                          API\n")
}

func compactionItem(automatic bool) *state.Item {
	return item("it-c", "turn-c", "compaction", 9, map[string]any{
		"summary": "The user asked for a calculator. Parser and tests are done.", "from_seq": 1, "through_seq": 8,
		"tokens_before": 91000, "tokens_after": 2100, "tokens_estimated": false, "automatic": automatic, "scope": "all",
	})
}

func TestGoldenCompactionItem(t *testing.T) {
	goldens(t, "compaction-item", contextFixture, func(f *fixture) {
		ev := f.ev("message.created", map[string]any{"item_id": "it-c", "turn_id": "turn-c", "type": "compaction"})
		ev.Item = compactionItem(false)
		f.emit(ev)
		// The conversation view has no row for it (Claude Code
		// 2.1.358); the golden is the detailed view.
		f.key("ctrl+o")
	})
}

func TestCompactionItemAndAutoFooter(t *testing.T) {
	f := contextFixture(t)
	f.emit(f.eph("session.compacting", map[string]any{"session_id": "ses-1", "turn_id": "turn-1", "automatic": true, "phase": "started"}))
	f.mustContain("Auto-compacting the conversation…")
	ev := f.ev("message.created", map[string]any{"item_id": "it-c", "turn_id": "turn-c", "type": "compaction"})
	ev.Item = compactionItem(true)
	f.emit(ev, f.ev("session.compacted", map[string]any{"session_id": "ses-1", "automatic": true, "tokens_before": 91000, "tokens_after": 2100}))
	// Claude Code 2.1.358 (live, captures cc-2.1.358/compact): a
	// compaction leaves no row in the conversation view; ctrl+o shows
	// `● Compact summary` with what the model is given.
	f.lacks("Conversation compacted")
	f.lacks("Compact summary")
	f.key("ctrl+o")
	f.mustContain("● Compact summary", "This session is being continued from a previous conversation that ran out",
		"The user asked for a calculator. Parser and tests are done.")
	f.lacks("Conversation compacted")
	f.key("ctrl+o")
	if strings.Contains(f.screen(), "Auto-compacting") {
		t.Fatal("footer line stayed after session.compacted")
	}
	f.emit(f.eph("session.compacting", map[string]any{"session_id": "ses-1", "automatic": true, "phase": "failed", "error": "model overloaded"}))
	f.mustContain("Auto-compaction failed: model overloaded")
	// COMPACT-29: with Claude Code's word for the failure, its line,
	// from a daemon that does not store the failure (one that does:
	// TestCompactionRows).
	f.emit(f.eph("session.compacting", map[string]any{"session_id": "ses-1", "automatic": true, "phase": "failed",
		"error": "history: the model returned an empty summary", "error_code": "summarization produced empty response"}))
	f.mustContain("Could not compact · summarization produced empty response")
	f.lacks("Auto-compaction failed")
	// S346-12: a requested compaction that got no summary text.
	f.emit(f.eph("session.compacting", map[string]any{"session_id": "ses-1", "automatic": false, "phase": "failed", "error": "history: the model returned an empty summary"}))
	f.mustContain("sxh didn't write a summary. Your conversation is unchanged. Try again.")
	f.lacks("Auto-compaction failed")
}

// OWN-122: after a /compact Claude Code 2.1.358 shows the command's
// record and nothing else (live, captures cc-2.1.358/compact). sxh drew
// `✻ Conversation compacted (ctrl+o for the summary)` and a `✻ <verb>
// for 0s · done` row for the turn that wrote the summary. A turn that
// answered a prompt keeps its row when a compaction ran inside it.
func TestCompactionTurnHasNoDurationRow(t *testing.T) {
	finish := func(f *fixture, id, input string, items ...state.Event) {
		f.turnStarted(id, input)
		f.emit(items...)
		f.advance(3 * time.Second)
		done := f.ev("turn.completed", map[string]any{"turn_id": id, "status": state.TurnCompleted})
		at := f.clock.Now()
		start := at.Add(-3 * time.Second)
		done.Turn = &state.Turn{ID: id, SessionID: "ses-1", Input: input, Status: state.TurnCompleted, StartedAt: &start, CompletedAt: &at, CreatedAt: start}
		f.emit(done)
	}
	compaction := func(f *fixture, id, turn string) state.Event {
		ev := f.ev("message.created", map[string]any{"item_id": id, "turn_id": turn, "type": "compaction"})
		it := compactionItem(false)
		it.ID, it.TurnID = id, turn
		ev.Item = it
		return ev
	}
	f := contextFixture(t)
	finish(f, "turn-c", "", compaction(f, "it-c", "turn-c"))
	if scr := f.screen(); strings.Contains(scr, " for 3s") || strings.Contains(scr, "Conversation compacted") {
		t.Fatalf("a /compact left rows:\n%s", scr)
	}
	msg := f.ev("message.created", map[string]any{"item_id": "it-2", "turn_id": "turn-2", "type": state.ItemAssistant})
	msg.Item = item("it-2", "turn-2", state.ItemAssistant, 12, map[string]any{"text": "Done."})
	finish(f, "turn-2", "go on", compaction(f, "it-c2", "turn-2"), msg)
	if scr := f.screen(); !strings.Contains(scr, " for 3s · done ") || strings.Contains(scr, "Conversation compacted") {
		t.Fatalf("a turn with an automatic compaction:\n%s", scr)
	}
}

// SESS-27: a model row priced with a configured multiplier says so.
func TestUsageShowsPriceMultiplier(t *testing.T) {
	f := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		l.Respond("session.usage", map[string]any{"session_id": "ses-1",
			"totals": map[string]any{"input": 1000, "output": 100, "cost_micro_usd": 800, "priced": true, "requests": 1},
			"by_model": []map[string]any{{"provider": "gw", "model": "m1", "input": 1000, "output": 100, "cost_micro_usd": 800,
				"priced": true, "requests": 1, "cost_basis": "configured", "multiplier": 0.8}}})
	}, "usage")
	f.command("/usage")
	f.mustContain("m1:                     1k input", "($0.0008, configured rates ×0.8)", "at your organization's configured rates")
}

// TestContextCategoriesAsClaudeCode (CMD-13): /context shows Claude
// Code's categories (MCP tools, MCP server instructions, the deferred
// definitions, Custom agents, Skills) and their detail sections.
func TestContextCategoriesAsClaudeCode(t *testing.T) {
	f := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		scriptContext(l)
		l.Respond("session.context", map[string]any{
			"session_id": "ses-1", "provider": "gateway", "model": "gpt-6-luna",
			"context_window": 200000, "estimated_tokens": 42000, "estimated": true,
			"threshold": 180000, "auto_compact": true,
			"breakdown": map[string]any{"system": 3000, "instructions": 1500, "memory": 500, "tools": 7000, "messages": 24000,
				"mcp_tools": 2000, "mcp_instructions": 1000, "custom_agents": 1000, "skills": 2000,
				"mcp_tools_deferred": 6000, "system_tools_deferred": 4000},
			"tool_search": true,
			"mcp_tools": []map[string]any{
				{"name": "mcp__github__search", "server": "github", "tokens": 2000, "loaded": true},
				{"name": "mcp__linear__list", "server": "linear", "tokens": 6000, "loaded": false}},
			"agents": []map[string]any{{"name": "db-migrator", "source": "project", "tokens": 1000}},
			"skills": []map[string]any{{"name": "deploy", "source": "user", "tokens": 1204}, {"name": "tiny", "source": "bundled", "tokens": 12}},
		})
	}, "context_accounting", "instructions", "memory", "model_list")
	f.send(tea.WindowSizeMsg{Width: 120, Height: 60})
	f.command("/context")
	f.mustContain("System tools: 7k (4%)", "MCP tools: 2k (1%)", "MCP server instructions: 1k (0.5%)",
		"Custom agents: 1k (0.5%)",
		"Skills: 2k (1%)", "Messages: 24k (12%)", "Free space: 138k (69%)",
		"2 MCP tools (loaded on-demand) · 1 agent · 3 memory files · 2 skills", "/context all to expand")
	// Claude Code 2.1.358 (live, OWN-122): the terminal's list has no
	// row for deferred tools; `-p /context` keeps them (below).
	f.mustNotContain("(deferred)")
	f.key("esc")
	f.command("/context all")
	f.mustContain("MCP tools · /mcp (loaded on-demand)", "Loaded", "└ mcp__github__search: 2k tokens", "Available", "└ mcp__linear__list",
		"Custom agents · .claude/agents/", "Project", "└ db-migrator: 1k tokens",
		"Skills · /skills", "User", "└ deploy: ~1.2k tokens", "Built-in", "└ tiny: < 20 tokens")

	var c usageview.Context
	c.ContextWindow, c.EstimatedTokens, c.Model = 200000, 42000, "gpt-6-luna"
	c.Breakdown = map[string]int64{"mcp_tools": 2000, "mcp_tools_deferred": 6000, "custom_agents": 1000, "skills": 2000, "messages": 24000}
	c.ToolSearch = true
	c.MCPTools = []usageview.ContextTool{{Name: "mcp__github__search", Server: "github", Tokens: 2000, Loaded: true},
		{Name: "mcp__linear__list", Server: "linear", Tokens: 6000}}
	c.Agents = []usageview.ContextAgent{{Name: "db-migrator", Source: "project", Tokens: 1000}}
	c.Skills = []usageview.ContextSkill{{Name: "deploy", Source: "user", Tokens: 1204}}
	meta := usageview.ContextMeta(c, usageview.ContextOptions{})
	for _, want := range []string{"| MCP tools (deferred) | 6k | 3.0% |",
		"### MCP Tools\n\n| Tool | Server | Tokens |\n|------|--------|--------|\n| mcp__github__search | github | 2k |\n\n",
		"### Other MCP tools, by server\n\n| Server | Tools | Tokens if all were loaded |\n|--------|-------|---------------------------|\n| linear | 1 | 6k |\n",
		"### Custom Agents\n\n| Agent Type | Source | Tokens |\n|------------|--------|--------|\n| db-migrator | Project | 1k |\n",
		"### Skills\n\n| Skill | Source | Tokens |\n|-------|--------|--------|\n| deploy | User | ~1.2k |\n"} {
		if !strings.Contains(meta, want) {
			t.Errorf("meta lacks %q:\n%s", want, meta)
		}
	}
}

// The Status tab reads no proxy from the machine running the tests.
func init() { statusGetenv = func(string) string { return "" } }

// Claude Code 2.1.341 (live): a proxy variable adds "Proxy:" after the
// base URL.
func TestStatusProxyRow(t *testing.T) {
	old := statusGetenv
	defer func() { statusGetenv = old }()
	statusGetenv = func(k string) string {
		if k == "HTTPS_PROXY" {
			return "http://127.0.0.1:9"
		}
		return ""
	}
	f := statusFixture(t)
	f.send(tea.WindowSizeMsg{Width: 120, Height: 50})
	f.command("/status")
	f.mustContain("Proxy:", "http://127.0.0.1:9")
}

// Claude Code 2.1.341 (live): "Auth token:  none" and "API key:
// ANTHROPIC_API_KEY" under an API key; the session provider's rows only.
func TestStatusKeyRows(t *testing.T) {
	st := daemonlink.KeyStatus{
		Providers: []client.KeyProvider{
			{Name: "anthropic", Source: "env", Env: "ANTHROPIC_API_KEY", EnvSet: true},
			{Name: "gw", Source: "headers", Env: "GW_API_KEY", EnvSet: true},
			{Name: "h", Source: "helper"},
		},
		Variables: []client.KeyVariable{{Name: "GW_TOKEN", Role: "header", Providers: []string{"gw"}, Set: true}},
	}
	for _, c := range []struct {
		p    string
		want [][2]string
	}{
		{"anthropic", [][2]string{{"Auth token", "none"}, {"API key", "ANTHROPIC_API_KEY"}}},
		{"gw", [][2]string{{"Auth token", "GW_TOKEN"}, {"API key", "GW_API_KEY · not in use"}}},
		{"h", [][2]string{{"Auth token", "none"}, {"API key", "apiKeyHelper"}}},
		{"other", nil},
	} {
		if got := keyRows(st, c.p); fmt.Sprint(got) != fmt.Sprint(c.want) {
			t.Errorf("%s: %v, want %v", c.p, got, c.want)
		}
	}
}

// OWN-122: /status names the settings files with an entry that was
// skipped, as Claude Code 2.1.358 does (live: "⚠ Found invalid entries
// in: <user file>, <project file>." with a malformed rule in each).
func TestStatusNamesFilesWithSkippedEntries(t *testing.T) {
	r := statusSettings{ValidationErrors: []settingsProblem{
		{File: "/h/.sxh/settings.json", Path: "permissions.allow", Severity: "warning"},
		{File: "/h/.sxh/settings.json", Path: "permissions.deny", Severity: "warning"},
		{File: "/w/.sxh/settings.local.json", Path: "model", Severity: "fatal"},
		{File: "/w/.sxh/settings.json", Path: "permissions.ask", Severity: "warning"},
	}}
	got := statusDiagnostics(&statusExtra{invalidEntries: r.skippedEntryFiles()}, "/h")
	if len(got) != 1 || got[0] != "Found invalid entries in: /h/.sxh/settings.json, /w/.sxh/settings.json." {
		t.Fatalf("diagnostics %q", got)
	}
	if got := statusDiagnostics(&statusExtra{}, "/h"); len(got) != 0 {
		t.Fatalf("no skipped entry: %q", got)
	}
}
