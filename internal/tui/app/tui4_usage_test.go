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
	return newTUI4Fixture(t, scriptContext, "context_accounting", "instructions", "memory", "usage", "runtime_usage", "compaction", "model_list")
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
	f := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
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
	f.mustContain("Version:", "sxh 0.1.0 (daemon 0.1.0)", "Session name:", "calc-mod", "Session ID:", "ses-1",
		"cwd:", "/home/dev/src/calc", "Additional directories:", "~/src/shared", "Provider:", "gateway",
		"Model:", "gpt-6-luna", "Permission mode:", "Accept edits",
		// The project file exists but is not loaded (untrusted): not a source.
		"Setting sources:", "User settings, Project local settings",
		"MCP servers", "3 server(s) · 1 connected · 1 failed · 1 awaiting approval", "Instruction files", "2 loaded of 2",
		"Memory files", "1 · /memory",
		"Features:", "background shells", "aren't available on",
		"Daemon:", "connected · /tmp/sxh.sock", "Attached as:", "approver")
	scr := f.screen()
	for _, gone := range []string{"Status:", "Tokens", "Turns", "Workspace:", "sxh-daemon:", "Socket:", "Role:", "Client ID", "Connection:", "durable_events"} {
		if strings.Contains(scr, gone) {
			t.Errorf("/status still shows %q:\n%s", gone, scr)
		}
	}
	if strings.Index(scr, "Session name:") > strings.Index(scr, "Model:") || strings.Index(scr, "Model:") > strings.Index(scr, "Daemon:") {
		t.Fatalf("rows out of order:\n%s", scr)
	}
	// Verbose (Ctrl+O) adds the client id and every capability string.
	v := statusFixture(t)
	v.send(tea.WindowSizeMsg{Width: 120, Height: 50})
	v.m.verbose = true
	v.command("/status")
	v.mustContain("Client ID:", "fake-client", "Capabilities:", "durable_events")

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

// The Features row names what the daemon lacks, in words, and is left
// out when nothing is missing; permission modes use Claude Code's names.
func TestStatusFeaturesSentenceAndModeNames(t *testing.T) {
	var all []string
	for _, fn := range featureNames {
		all = append(all, string(fn.gate))
	}
	f := newTUI4Fixture(t, nil, all...)
	if s := f.m.unavailableFeatures(); s != "" {
		t.Fatalf("every feature present, still %q", s)
	}
	g := newTUI4Fixture(t, nil, all[1:]...)
	if s := g.m.unavailableFeatures(); s != featureNames[0].name+" isn't available on this daemon" {
		t.Fatalf("one missing: %q", s)
	}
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
	f.command("/status")
	f.key("right")
	// On Config the search line has the focus: ↑ reaches the tab bar.
	f.key("up")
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

// SESS-27: a model row priced with a configured multiplier says so.
func TestUsageShowsPriceMultiplier(t *testing.T) {
	f := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		l.Respond("session.usage", map[string]any{"session_id": "ses-1",
			"totals": map[string]any{"input": 1000, "output": 100, "cost_micro_usd": 800, "priced": true, "requests": 1},
			"by_model": []map[string]any{{"provider": "gw", "model": "m1", "input": 1000, "output": 100, "cost_micro_usd": 800,
				"priced": true, "requests": 1, "cost_basis": "configured", "multiplier": 0.8}}})
	}, "usage")
	f.command("/usage")
	f.mustContain("gw/m1: 1k input", "configured rates ×0.8")
}
