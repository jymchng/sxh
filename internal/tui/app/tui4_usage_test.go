package app

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	cfgdlg "github.com/sxh-io/sxh/internal/tui/dialogs/config"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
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
	})
	l.Respond("runtime.usage", map[string]any{
		"totals":   map[string]any{"input": 90000, "output": 12000, "priced": false, "api_ms": 61000, "requests": 40},
		"by_model": []map[string]any{{"provider": "gateway", "model": "gpt-6-luna", "input": 90000, "output": 12000, "priced": false, "requests": 40}},
		"sessions": 4,
	})
}

func contextFixture(t *testing.T) *fixture {
	return newFixtureWith(t, scriptContext, "context_accounting", "instructions", "memory", "usage", "runtime_usage", "compaction", "model_list")
}

func TestGoldenContextGrid(t *testing.T) {
	goldens(t, "context-grid", contextFixture, func(f *fixture) { f.command("/context") })
}

func TestContextShowsEstimatesFilesAndBuffer(t *testing.T) {
	f := contextFixture(t)
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	f.command("/context")
	if f.topID() != "context" {
		t.Fatalf("top %q", f.topID())
	}
	f.mustContain("Context usage", "gpt-6-luna · 42k/200k tokens (21%)", "Estimated usage by category",
		"System prompt: 3k tokens", "Messages: 28k tokens", "Autocompact buffer: 20k (10%)",
		"Last request: 40.1k input tokens (reported by the provider)", "Estimates of the next request",
		"Instruction files", "AGENTS.md (project)", "Memory files", "MEMORY.md (project)")
	if strings.Contains(f.screen(), "Compaction summary") {
		t.Fatal("an empty compaction summary must be left out")
	}
}

func TestContextWithoutFileGates(t *testing.T) {
	f := newFixtureWith(t, scriptContext, "context_accounting")
	f.command("/context")
	if n := len(f.link.CallsTo("instructions.list")) + len(f.link.CallsTo("memory.list")); n != 0 {
		t.Fatalf("file lists fetched with closed gates: %d", n)
	}
	if strings.Contains(f.screen(), "AGENTS.md") {
		t.Fatal("instruction files listed without the gate")
	}
	g := newFixtureWith(t, nil)
	g.command("/context")
	if !strings.Contains(g.toastText(), "context") {
		t.Fatalf("closed gate toast %q", g.toastText())
	}
}

func TestGoldenUsage(t *testing.T) {
	goldens(t, "usage", contextFixture, func(f *fixture) { f.command("/usage") })
}

func TestUsageTabsAndAliases(t *testing.T) {
	f := contextFixture(t)
	f.command("/cost")
	f.mustContain("Session", "All sessions", "Total cost:", "$0.0092", "Total duration (API):", "4s",
		"Total code changes:", "12 lines added, 3 lines removed", "gateway/gpt-6-luna: 1.2k input")
	var p struct {
		IncludeChildren bool `json:"include_children"`
	}
	lastParams(t, f.link, "session.usage", &p)
	if !p.IncludeChildren {
		t.Fatal("include_children not requested")
	}
	f.key("right")
	f.mustContain("Sessions:", "4", "unpriced (no price list for these models)")
	if strings.Contains(f.screen(), "$0.0000") {
		t.Fatal("unpriced usage shown as $0")
	}
	f.key("esc")
	f.command("/stats")
	if f.topID() != "usage" {
		t.Fatalf("/stats top %q", f.topID())
	}
}

func TestUsageOmitsAbsentLines(t *testing.T) {
	f := newFixtureWith(t, func(l *daemonlink.FakeLink) {
		l.Respond("session.usage", map[string]any{"session_id": "ses-1", "totals": map[string]any{"priced": false, "requests": 0}})
	}, "usage")
	f.command("/usage")
	f.mustContain("no model calls yet", "Total code changes:", "not reported")
	if f.topID() != "usage" || strings.Contains(f.screen(), "All sessions") {
		t.Fatalf("runtime tab without its gate:\n%s", f.screen())
	}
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
	if !strings.Contains(f.toastText(), "Compacting conversation") {
		t.Fatalf("toast %q", f.toastText())
	}
}

func TestCompactBusyAndNothing(t *testing.T) {
	for msg, want := range map[string]string{
		"session_busy":       "Can't compact while a turn is running",
		"nothing_to_compact": "Nothing to compact yet",
		"boom":               "Compaction failed: boom",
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
	return newFixtureWith(t, func(l *daemonlink.FakeLink) {
		scriptContext(l)
		l.Respond("mcp.list", map[string]any{"servers": []map[string]any{
			{"name": "github", "status": "connected", "enabled": true},
			{"name": "test", "status": "failed", "enabled": true},
			{"name": "proj", "status": "pending_approval", "enabled": true},
		}})
	}, "instructions", "memory", "mcp", "model_list", "effort")
}

func TestGoldenStatusExpanded(t *testing.T) {
	goldens(t, "status-expanded", statusFixture, func(f *fixture) {
		f.emit(f.ev("usage.recorded", map[string]any{"turn_id": "t1", "provider": "gateway", "model": "gpt-6-luna",
			"input_tokens": 900, "output_tokens": 40, "session_totals": map[string]any{"input": 900, "output": 40, "priced": false, "requests": 1}}))
		f.command("/status")
	})
}

func TestStatusExpanded(t *testing.T) {
	f := statusFixture(t)
	f.send(tea.WindowSizeMsg{Width: 120, Height: 50})
	f.command("/status")
	f.mustContain("Model", "gpt-6-luna", "Provider", "gateway", "Context window", "1m tokens",
		"MCP servers", "3 server(s) · 1 connected · 1 failed · 1 awaiting approval", "Instruction files", "2 loaded of 2",
		"Memory files", "1 · /memory", "Socket", "/tmp/sxh.sock")
	g := newFixtureWith(t, nil)
	g.command("/status")
	if g.topID() != cfgdlg.ID || strings.Contains(g.screen(), "MCP servers") {
		t.Fatalf("status without gates:\n%s", g.screen())
	}
	if n := len(g.link.CallsTo("mcp.list")); n != 0 {
		t.Fatalf("mcp.list called with a closed gate")
	}
}

// CMD-05: /status opens the settings dialog on Status; Usage is a tab.
func TestStatusUsageTab(t *testing.T) {
	f := statusFixture(t)
	f.command("/status")
	f.key("right")
	f.key("right")
	f.mustContain("No usage reported for this session yet.")
	f.key("esc")
	f.emit(f.ev("usage.recorded", map[string]any{"turn_id": "t1", "provider": "gateway", "model": "gpt-6-luna",
		"input_tokens": 900, "output_tokens": 40, "session_totals": map[string]any{"input": 900, "output": 40, "priced": false, "requests": 1}}))
	f.command("/config")
	f.key("tab")
	f.mustContain("Cost:", "unpriced", "Input tokens:", "900", "Requests:", "1")
	if strings.Contains(f.screen(), "$0") {
		t.Fatal("unpriced usage shown as $0")
	}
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
	})
}

func TestCompactionItemAndAutoFooter(t *testing.T) {
	f := contextFixture(t)
	f.emit(f.eph("session.compacting", map[string]any{"session_id": "ses-1", "turn_id": "turn-1", "automatic": true, "phase": "started"}))
	f.mustContain("Auto-compacting the conversation…")
	ev := f.ev("message.created", map[string]any{"item_id": "it-c", "turn_id": "turn-c", "type": "compaction"})
	ev.Item = compactionItem(true)
	f.emit(ev, f.ev("session.compacted", map[string]any{"session_id": "ses-1", "automatic": true, "tokens_before": 91000, "tokens_after": 2100}))
	f.mustContain("✻ Conversation compacted automatically · 91k → 2.1k tokens", "ctrl+o to see the summary")
	if strings.Contains(f.screen(), "Auto-compacting") {
		t.Fatal("footer line stayed after session.compacted")
	}
	f.emit(f.eph("session.compacting", map[string]any{"session_id": "ses-1", "automatic": true, "phase": "failed", "error": "model overloaded"}))
	f.mustContain("Auto-compaction failed: model overloaded")
}
