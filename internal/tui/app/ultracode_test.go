package app

import (
	"testing"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

func ultraFixture(t *testing.T, extra ...string) *fixture {
	feats := append([]string{"model_switch", "turn_effort", "workflows", "ultracode_toggle", "workflow_keyword_ignore"}, recFeatures...)
	return cfgFixture(t, nil, withRecords(scriptModels), append(feats, extra...)...)
}

// CMD-56: /effort ultracode [on|off] sets the session's switch with
// Claude Code's texts; the help and options name it.
func TestEffortUltracodeCommand(t *testing.T) {
	f := ultraFixture(t)
	f.command("/effort ultracode")
	if ch := configureChanges(t, f.link); ch["ultracode"] != "true" {
		t.Fatalf("changes %v", ch)
	}
	wantRecord(t, f, "effort", "ultracode", "Ultracode on (this session only): dynamic workflows on every task. Effort stays high.", "", false)
	f.emit(f.ev("session.config_changed", map[string]any{"changed": map[string]any{"ultracode": "true"}, "by": "cli"}))
	f.command("/effort current")
	wantRecord(t, f, "effort", "current", "Current effort level: high (Comprehensive implementation with extensive testing and documentation) · Ultracode on", "", false)
	f.command("/effort ultracode off")
	if ch := configureChanges(t, f.link); ch["ultracode"] != "false" {
		t.Fatalf("changes %v", ch)
	}
	wantRecord(t, f, "effort", "ultracode off", "Ultracode off. Effort stays high.", "", false)
	f.command("/effort bogus")
	wantRecord(t, f, "effort", "bogus", "Unknown option: bogus. Options: low, medium, high, xhigh, max, auto, ultracode [on|off]", "", false)
	f.link.ConfigureErr = &daemonlink.RPCError{Method: "session.configure", Code: -32602, Message: "Ultracode needs dynamic workflows turned on (see /config)"}
	f.command("/effort ultracode on")
	wantRecord(t, f, "effort", "ultracode on", "Ultracode needs dynamic workflows turned on (see /config). Options: low, medium, high, xhigh, max, auto, ultracode [on|off]", "", false)
}

// CMD-56: the slider's Ultracode row; Tab toggles it and Enter applies
// it for this session only.
func TestEffortSliderUltracode(t *testing.T) {
	f := ultraFixture(t)
	f.command("/effort")
	f.mustContain("▲", "Ultracode  off", "max      Tab to toggle", "Enter to save")
	f.key("tab")
	f.mustContain("Ultracode  on", "Ultracode: dynamic workflows on every task", "Enter to use this session only")
	f.key("enter")
	if ch := configureChanges(t, f.link); ch["ultracode"] != "true" {
		t.Fatalf("changes %v", ch)
	}
	wantRecord(t, f, "effort", "", "Ultracode on (this session only): dynamic workflows on every task. Effort stays high.", "", false)
}

// The slider cut at maxEffortLevel, with Claude Code's cap note, and the
// per-level cost line when the model's cost index is known.
func TestEffortSliderCapAndCost(t *testing.T) {
	f := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		l.Respond("model.list", map[string]any{
			"models": []map[string]any{{"provider": "gateway", "model": "gpt-6-luna", "supports_effort": true,
				"effort_levels": []string{"low", "medium", "high", "xhigh", "max"}, "default_effort": "high", "max_effort": "xhigh",
				"effort_cost_index": map[string]float64{"low": 0.25, "medium": 0.5, "high": 1, "xhigh": 1.5, "max": 3}}},
			"session": map[string]any{"provider": "gateway", "model": "gpt-6-luna"},
		})
	}, "model_switch")
	f.command("/effort")
	f.mustContain("The default effort for this model", "Higher effort levels are capped by your settings or organization.")
	f.mustNotContain("max ")
	f.key("left")
	f.mustContain("~0.5x the estimated cost of high (the default)")
	f.key("esc")
	f.command("/effort max")
	if ch := configureChanges(t, f.link); ch["effort"] != "xhigh" {
		t.Fatalf("max over the cap: %v", ch)
	}
}

// The ultracode keyword: the notice while the draft carries it, alt+w
// ignores it for the prompt and turn.submit says so.
func TestWorkflowKeywordToggle(t *testing.T) {
	f := ultraFixture(t)
	f.typeText("ultracode fix it")
	f.advance(0)
	if got := f.toastText(); got != "Dynamic workflow requested for this turn · alt+w to ignore" {
		t.Fatalf("notice %q", got)
	}
	f.key("alt+w")
	if got := f.toastText(); got != "Ultracode keyword ignored for this prompt · alt+w to undo" {
		t.Fatalf("ignored %q", got)
	}
	f.key("enter")
	calls := f.link.CallsTo("turn.submit")
	if len(calls) != 1 {
		t.Fatalf("turn.submit %v", calls)
	}
	if o, _ := calls[0].Args[2].(daemonlink.SubmitOptions); !o.IgnoreWorkflowKeyword {
		t.Fatalf("submit %+v", o)
	}
}

// The /model picker's effort row says ultracode is on.
func TestModelPickerUltracodeSuffix(t *testing.T) {
	f := ultraFixture(t)
	f.emit(f.ev("session.config_changed", map[string]any{"changed": map[string]any{"ultracode": "true"}, "by": "cli"}))
	f.command("/model")
	f.mustContain("· Ultracode on (/effort)")
}
