package app

import (
	tea "charm.land/bubbletea/v2"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs/modelpick"
	"github.com/sxh-io/sxh/internal/tui/prefs"
	"github.com/sxh-io/sxh/internal/tui/state"
)

func scriptModels(l *daemonlink.FakeLink) {
	l.Respond("model.list", map[string]any{
		"default": map[string]any{"provider": "gateway", "model": "gpt-6-luna"},
		"models": []map[string]any{
			{"provider": "gateway", "model": "gpt-6-luna", "context_window": 1000000, "supports_effort": true, "priced": false, "default": true},
			{"provider": "anthropic", "model": "claude-opus-5-5", "display": "Opus 5.5", "context_window": 200000, "supports_effort": true,
				"effort_levels": []string{"low", "medium", "high", "max"}, "priced": true,
				"pricing": map[string]any{"input_per_mtok": 4, "output_per_mtok": 20}},
			{"provider": "fake", "model": "fake", "supports_effort": false, "priced": false},
		},
		"effort_levels": []string{"low", "medium", "high", "xhigh", "max"},
		"session":       map[string]any{"provider": "gateway", "model": "gpt-6-luna", "effort": "high"},
	})
}

// sessionOn is scriptModels' model.list with the session on model.
func sessionOn(_ *daemonlink.FakeLink, provider, model string) map[string]any {
	return map[string]any{
		"default": map[string]any{"provider": "gateway", "model": "gpt-6-luna"},
		"models": []map[string]any{
			{"provider": "gateway", "model": "gpt-6-luna", "context_window": 1000000, "supports_effort": true, "priced": false, "default": true},
			{"provider": "anthropic", "model": "claude-opus-5-5", "display": "Opus 5.5", "context_window": 200000, "supports_effort": true,
				"effort_levels": []string{"low", "medium", "high", "max"}, "priced": true,
				"pricing": map[string]any{"input_per_mtok": 4, "output_per_mtok": 20}},
			{"provider": "fake", "model": "fake", "supports_effort": false, "priced": false},
		},
		"effort_levels": []string{"low", "medium", "high", "xhigh", "max"},
		"session":       map[string]any{"provider": provider, "model": model, "effort": "high"},
	}
}

func modelFixture(t *testing.T) *fixture {
	return newTUI4Fixture(t, scriptModels, "model_switch", "turn_effort")
}

func configureChanges(t *testing.T, l *daemonlink.FakeLink) map[string]any {
	t.Helper()
	calls := l.CallsTo("session.configure")
	if len(calls) == 0 {
		t.Fatalf("no session.configure; calls %v", methodNames(l))
	}
	return calls[len(calls)-1].Args[1].(map[string]any)
}

func TestGoldenModelPicker(t *testing.T) {
	goldens(t, "model-picker", modelFixture, func(f *fixture) {
		f.command("/model")
		f.key("down")
	})
}

func TestModelPickerSwitchesModelAndEffort(t *testing.T) {
	f := modelFixture(t)
	f.command("/model")
	if f.topID() != "model" {
		t.Fatalf("top dialog %q", f.topID())
	}
	f.mustContain("Select model", "1. Default (recommended)", "gateway · default provider", "2. gpt-6-luna ✔", "anthropic",
		"3. claude-opus-5-5", "200k context", "$4/$20 per Mtok", "● High effort ←/→ to adjust",
		// Claude Code 2.1.341 (live) leads with "↑/↓ to navigate".
		"↑/↓ to navigate · s to use this session only · enter to save · esc to cancel")
	f.key("down")  // claude-opus (levels low, medium, high, max)
	f.key("right") // high -> max
	f.mustContain("◈ Max effort")
	f.key("enter")
	ch := configureChanges(t, f.link)
	if ch["model"] != "claude-opus-5-5" || ch["provider"] != "anthropic" || ch["effort"] != "max" {
		t.Fatalf("changes %v", ch)
	}
	// Without a settings store the pick is this session's.
	if f.toastText() != "Set model to Opus 5.5 for this session only with max effort" {
		t.Fatalf("toast %q", f.toastText())
	}
	if f.topID() != "" {
		t.Fatalf("picker still open: %q", f.topID())
	}
}

func TestModelPickerEscKeepsModel(t *testing.T) {
	f := modelFixture(t)
	f.command("/model")
	f.key("esc")
	if f.topID() != "" || f.toastText() != "Kept model as gpt-6-luna" {
		t.Fatalf("top %q toast %q", f.topID(), f.toastText())
	}
	if len(f.link.CallsTo("session.configure")) != 0 {
		t.Fatal("Esc must not configure")
	}
}

func TestModelPickerNoEffortRowWithoutSupport(t *testing.T) {
	f := modelFixture(t)
	f.command("/model")
	f.key("4") // fake: no effort support -> chosen at once
	ch := configureChanges(t, f.link)
	if ch["model"] != "fake" {
		t.Fatalf("changes %v", ch)
	}
	if _, ok := ch["effort"]; ok {
		t.Fatalf("effort sent for a model without effort: %v", ch)
	}
}

func TestAltPOpensModelPicker(t *testing.T) {
	f := modelFixture(t)
	f.key("alt+p")
	if f.topID() != "model" {
		t.Fatalf("alt+p: top %q", f.topID())
	}
	g := newTUI4Fixture(t, nil) // gate closed
	g.key("alt+p")
	if g.topID() != "" || !strings.Contains(g.toastText(), "model_switch") {
		t.Fatalf("closed gate: top %q toast %q", g.topID(), g.toastText())
	}
}

func TestModelCommandGateClosedIsListedDimmed(t *testing.T) {
	g := newTUI4Fixture(t, nil)
	g.command("/model")
	if g.topID() != "" || !strings.Contains(g.toastText(), "needs daemon model_switch support") {
		t.Fatalf("toast %q", g.toastText())
	}
}

func TestModelCommandWithArgs(t *testing.T) {
	f := modelFixture(t)
	f.command("/model anthropic/claude-opus-5-5 low")
	ch := configureChanges(t, f.link)
	if ch["model"] != "claude-opus-5-5" || ch["provider"] != "anthropic" || ch["effort"] != "low" {
		t.Fatalf("changes %v", ch)
	}
	// A slash inside a model id is not a provider prefix unless model.list
	// names that provider.
	g := modelFixture(t)
	g.command("/model meta/llama-5")
	ch = configureChanges(t, g.link)
	if ch["model"] != "meta/llama-5" || ch["provider"] != nil {
		t.Fatalf("changes %v", ch)
	}
}

func TestEffortCommand(t *testing.T) {
	f := modelFixture(t)
	f.command("/effort medium")
	if ch := configureChanges(t, f.link); ch["effort"] != "medium" {
		t.Fatalf("changes %v", ch)
	}
	f.command("/effort auto")
	if ch := configureChanges(t, f.link); ch["effort"] != "" {
		t.Fatalf("auto should clear: %v", ch)
	}
	f.command("/effort")
	if f.topID() != "effort" {
		t.Fatalf("slider not open: %q", f.topID())
	}
	f.mustContain("Effort", "Faster", "Smarter", "▲", "low", "medium", "high", "xhigh", "max",
		"←/→ to adjust · s to use this session only · enter to save · esc to cancel")
	f.mustNotContain("Default")
	f.key("left")
	f.key("enter")
	if ch := configureChanges(t, f.link); ch["effort"] != "medium" { // high -> medium
		t.Fatalf("slider changes %v", ch)
	}
}

// /effort as Claude Code 2.1.337: the records of typed arguments, the
// slider's max warning and its Esc.
func TestEffortRecords(t *testing.T) {
	f := cfgFixture(t, nil, withRecords(scriptModels), append([]string{"model_switch", "turn_effort"}, recFeatures...)...)
	f.command("/effort medium")
	wantRecord(t, f, "effort", "medium", "Set effort level to medium (saved as your default for new sessions): Balanced approach with standard implementation and testing", "", false)
	f.command("/effort med")
	wantRecord(t, f, "effort", "med", "Set effort level to medium (saved as your default for new sessions): Balanced approach with standard implementation and testing", "", false)
	f.command("/effort max")
	wantRecord(t, f, "effort", "max", "Set effort level to max (this session only): Maximum capability with deepest reasoning. May use excessive tokens resulting in long response times or overthinking. Use sparingly for the hardest tasks.", "", false)
	f.command("/effort auto")
	wantRecord(t, f, "effort", "auto", "Effort level set to auto", "", false)
	f.command("/effort unset")
	wantRecord(t, f, "effort", "unset", "Effort level set to auto", "", false)
	f.command("/effort default")
	wantRecord(t, f, "effort", "default", "Unknown option: default. Options: low, medium, high, xhigh, max, auto", "", false)
	f.command("/effort help")
	wantRecord(t, f, "effort", "help", "Usage: /effort [low|medium|high|xhigh|max|auto]\n\nEffort levels:\n"+
		"- low: Quick, straightforward implementation\n- medium: Balanced approach with standard testing\n"+
		"- high: Comprehensive implementation with extensive testing\n- xhigh: Extended reasoning with thorough analysis (on supported models)\n"+
		"- max: Maximum capability with deepest reasoning (on supported models)\n- auto: Use the default effort level for your model", "", false)
	f.command("/effort current")
	wantRecord(t, f, "effort", "current", "Current effort level: high (Comprehensive implementation with extensive testing and documentation)", "", false)
	f.link.ConfigureErr = &daemonlink.RPCError{Method: "session.configure", Code: -32602, Message: "invalid params", Data: "boom"}
	f.command("/effort low")
	wantRecord(t, f, "effort", "low", "Couldn't set effort level: boom", "", false)
	f.link.ConfigureErr = nil

	f.command("/effort")
	f.key("right")
	f.key("right")
	f.mustContain(modelpick.MaxWarning[:40], "←/→ to adjust · enter to use this session only · esc to cancel")
	f.key("esc")
	wantRecord(t, f, "effort", "", "Cancelled", "", false)
}

func TestGoldenEffortSlider(t *testing.T) {
	goldens(t, "effort-slider", modelFixture, func(f *fixture) {
		f.command("/effort")
	})
}

func TestEffortFromCapabilitiesWithoutModelList(t *testing.T) {
	f := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		l.Respond("runtime.capabilities", map[string]any{"effort_levels": []string{"low", "high"}})
	})
	f.command("/effort")
	if f.topID() != "effort" {
		t.Fatalf("top %q toast %q", f.topID(), f.toastText())
	}
	f.mustContain("low", "high")
}

// ultrathinkFixture is modelFixture with the session on model (from
// scriptModels' catalogue) at effort ("" = provider default).
func ultrathinkFixture(t *testing.T, provider, model, effort string, features ...string) *fixture {
	if features == nil {
		features = []string{"model_switch", "turn_effort"}
	}
	return newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		scriptModels(l)
		l.Snap.Session.Config = map[string]string{"provider": provider, "model": model}
		if effort != "" {
			l.Snap.Session.Config["effort"] = effort
		}
	}, features...)
}

func submittedEffort(t *testing.T, f *fixture) string {
	t.Helper()
	calls := f.link.CallsTo("turn.submit")
	if len(calls) != 1 {
		t.Fatalf("submits %d", len(calls))
	}
	return calls[0].Args[2].(daemonlink.SubmitOptions).Effort
}

// ultrathink runs the turn at xhigh effort, as in Claude Code, and only
// where that changes something.
func TestUltrathinkMapsToXHighEffort(t *testing.T) {
	f := modelFixture(t) // gpt-6-luna at high, effort supported
	f.typeText("please ultrathink about this")
	f.key("enter")
	if e := submittedEffort(t, f); e != "xhigh" {
		t.Fatalf("effort %q, want xhigh", e)
	}
	if !strings.Contains(f.toastText(), "xhigh effort for this turn") {
		t.Fatalf("toast %q", f.toastText())
	}
	for _, c := range []struct {
		name string
		f    *fixture
	}{
		// Already at xhigh or max: the turn stays as it is.
		{"session at xhigh", ultrathinkFixture(t, "gateway", "gpt-6-luna", "xhigh")},
		{"session at max", ultrathinkFixture(t, "gateway", "gpt-6-luna", "max")},
		// The model lists its levels and xhigh is not one of them.
		{"model without xhigh", ultrathinkFixture(t, "anthropic", "claude-opus-5-5", "high")},
		// The model takes no effort at all.
		{"model without effort", ultrathinkFixture(t, "fake", "fake", "")},
		// sxh-daemon does not take a per-turn effort.
		{"gate off", ultrathinkFixture(t, "gateway", "gpt-6-luna", "", "model_switch")},
	} {
		c.f.typeText("ultrathink")
		c.f.key("enter")
		if e := submittedEffort(t, c.f); e != "" {
			t.Errorf("%s: effort %q, want none", c.name, e)
		}
	}
	// Not a word: no mapping.
	h := modelFixture(t)
	h.typeText("ultrathinking")
	h.key("enter")
	if e := submittedEffort(t, h); e != "" {
		t.Fatalf("substring matched: %q", e)
	}
}

// The keyword is drawn as a rainbow in the composer only while it will
// apply: a word (not a substring), in a prompt, under the same rule as
// the submit (TestUltrathinkMapsToXHighEffort).
func TestUltrathinkRainbowInComposer(t *testing.T) {
	if n := len(ultrathinkMarks([]rune("ULTRATHINK now"))); n != 10 {
		t.Fatalf("marks %d, want one per letter", n)
	}
	for _, s := range []string{"ultrathinking", "notultrathink", "ultrathink_x"} {
		if n := len(ultrathinkMarks([]rune(s))); n != 0 {
			t.Fatalf("%q: %d marks", s, n)
		}
	}
	if n := len(ultrathinkMarks([]rune("ultrathink, ultrathink"))); n != 20 {
		t.Fatalf("two words: %d marks", n)
	}
	composerLine := func(f *fixture) string {
		lines, _ := f.m.Render(f.m.w, f.m.h)
		for _, l := range lines {
			if strings.Contains(ansi.Strip(l), "❯\u00a0please ultrathink") {
				return l
			}
		}
		t.Fatalf("no composer line:\n%s", f.screen())
		return ""
	}
	rainbowShown := func(f *fixture) bool {
		f.typeText("please ultrathink hard")
		return strings.Contains(composerLine(f), f.m.th.Render(rainbow[1], "l")+f.m.th.Render(rainbow[2], "t"))
	}
	if !rainbowShown(modelFixture(t)) {
		t.Fatal("no rainbow where ultrathink applies")
	}
	for name, f := range map[string]*fixture{
		"session at xhigh":     ultrathinkFixture(t, "gateway", "gpt-6-luna", "xhigh"),
		"session at max":       ultrathinkFixture(t, "gateway", "gpt-6-luna", "max"),
		"model without xhigh":  ultrathinkFixture(t, "anthropic", "claude-opus-5-5", ""),
		"model without effort": ultrathinkFixture(t, "fake", "fake", ""),
		"gate off":             newTUI4Fixture(t, nil),
	} {
		if rainbowShown(f) {
			t.Errorf("%s: rainbow although ultrathink does not apply", name)
		}
	}
}

func TestFooterContextPercentFromUsage(t *testing.T) {
	f := modelFixture(t)
	if state.ContextWindow(f.m.s) != 1000000 {
		t.Fatalf("window %d", state.ContextWindow(f.m.s))
	}
	f.emit(f.ev("usage.recorded", map[string]any{"turn_id": "t1", "provider": "gateway", "model": "gpt-6-luna",
		"input_tokens": 20000, "output_tokens": 300, "cache_read_tokens": 2000,
		"session_totals": map[string]any{"input": 20000, "output": 300, "cache_read": 2000, "requests": 1, "priced": false}}))
	if foot := f.footerText(); !strings.Contains(foot, "ctx 2%") || strings.Contains(foot, "gpt-6-luna") {
		t.Fatalf("footer: want ctx 2%% and no model name:\n%s", foot)
	}
	if tot := state.SessionTotals(f.m.s); tot == nil || tot.Requests != 1 {
		t.Fatalf("totals %+v", tot)
	}
	// A switch to a model with a smaller window updates the percentage.
	f.emit(f.ev("session.config_changed", map[string]any{"changed": map[string]any{"model": "claude-opus-5-5", "provider": "anthropic"}}))
	if foot := f.footerText(); !strings.Contains(foot, "ctx 11%") {
		t.Fatalf("footer: want ctx 11%%:\n%s", foot)
	}
	// Unknown window: no percentage, never a guess.
	f.emit(f.ev("session.config_changed", map[string]any{"changed": map[string]any{"model": "mystery", "provider": "x"}}))
	if strings.Contains(f.screen(), "ctx ") {
		t.Fatalf("ctx shown for an unknown window:\n%s", f.screen())
	}
}

// The header names the model before the first turn: model.list on attach
// reports the session's effective model even when its config leaves the
// choice to the daemon default. The footer names no model (Claude Code;
// owner decision 2026-12-04).
func TestEffectiveModelOnAttach(t *testing.T) {
	f := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		scriptModels(l)
		l.Snap.Session.Config = nil
	}, "model_switch")
	if len(f.link.CallsTo("model.list")) == 0 {
		t.Fatal("model.list not called on attach")
	}
	if strings.Contains(f.footerText(), "gpt-6-luna") {
		t.Fatalf("footer names the model:\n%s", f.screen())
	}
	// The welcome header names it (model-at-launch).
	if f.m.o.Header.Model != "gpt-6-luna" || f.m.o.Header.Provider != "API Usage Billing" {
		t.Fatalf("header %+v", f.m.o.Header)
	}
	if !strings.Contains(strings.Join(strings.Split(f.screen(), "\n")[:3], "\n"), "gpt-6-luna · API Usage Billing") {
		t.Fatalf("header rows have no model:\n%s", f.screen())
	}
}

// Without model.list and without a configured model the TUI does not know
// the model: header and footer leave it out instead of guessing.
func TestNoModelShownWhenUnknown(t *testing.T) {
	f := newTUI4Fixture(t, func(l *daemonlink.FakeLink) { l.Snap.Session.Config = nil })
	if f.m.o.Header.Model != "" || strings.Contains(f.screen(), "gpt-6-luna") {
		t.Fatalf("a model was shown without the daemon naming one:\n%s", f.screen())
	}
	// A usage event names the model the call used: from then on it shows.
	f.emit(f.ev("usage.recorded", map[string]any{"turn_id": "t1", "provider": "gateway", "model": "gpt-6-luna",
		"input_tokens": 10, "output_tokens": 2}))
	if f.m.o.Header.Model != "gpt-6-luna" {
		t.Fatalf("model from usage.recorded not shown (header %+v):\n%s", f.m.o.Header, f.screen())
	}
}

// /clear (and /resume, fork) attaches another session: the header takes
// its working directory and model instead of keeping the first session's.
func TestHeaderFollowsSessionSwap(t *testing.T) {
	f := newTUI4Fixture(t, nil)
	f.mustContain("gpt-6-luna · API Usage Billing", "~/src/calc")
	f.link.Snap = state.Snapshot{Session: state.SessionInfo{
		ID: "ses-2", Name: "other", WorkspacePath: "/home/dev/src/other", Status: "ACTIVE",
		Config: map[string]string{"model": "claude-opus-5-5", "provider": "anthropic"},
	}}
	f.command("/clear")
	if f.m.s.ID() != "ses-2" {
		t.Fatalf("not swapped: %q", f.m.s.ID())
	}
	f.mustContain("Opus 5.5 · API Usage Billing", "~/src/other") // Claude Code's name, off the catalog
	if strings.Contains(f.screen(), "gpt-6-luna") || strings.Contains(f.screen(), "~/src/calc") {
		t.Fatalf("header kept the previous session:\n%s", f.screen())
	}
}

// CONF-130: Enter saves the pick as the model setting (with its
// provider when that is not the default one) and the effort under
// modelSettings.<id>.effortLevel; s switches this session only; Default
// removes the setting.
func TestModelPickerSavesAsClaudeCode(t *testing.T) {
	f := cfgFixture(t, nil, scriptModels, "model_switch", "turn_effort")
	f.command("/model")
	f.key("down") // from gpt-6-luna (in use) to claude-opus-5-5
	f.key("left") // high -> medium
	f.key("enter")
	got := settingsJSON(t, f)
	ms, _ := got["modelSettings"].(map[string]any)
	eff, _ := ms["claude-opus-5-5"].(map[string]any)
	if got["model"] != "anthropic/claude-opus-5-5" || eff["effortLevel"] != "medium" {
		t.Fatalf("settings %v", got)
	}
	if f.toastText() != "Set model to Opus 5.5 and saved as your default for new sessions with medium effort" {
		t.Fatalf("toast %q", f.toastText())
	}

	f.command("/model")
	f.key("down") // the fake link still reports gpt-6-luna in use
	f.key("down") // fake
	f.key("s")
	if ch := configureChanges(t, f.link); ch["model"] != "fake" {
		t.Fatalf("changes %v", ch)
	}
	if settingsJSON(t, f)["model"] != "anthropic/claude-opus-5-5" {
		t.Fatalf("s saved: %v", settingsJSON(t, f))
	}

	f.command("/model")
	f.key("1")
	f.key("enter")
	if _, set := settingsJSON(t, f)["model"]; set {
		t.Fatalf("Default kept the setting: %v", settingsJSON(t, f))
	}
}

// CONF-131: availableModels hides the models it does not allow and
// refuses /model <name> with Claude Code's words.
func TestModelAvailableModels(t *testing.T) {
	f := cfgFixture(t, map[string]string{"settings.json": `{"availableModels": ["gpt-6-luna"]}`}, scriptModels, "model_switch", "turn_effort")
	f.command("/model")
	if strings.Contains(f.screen(), "claude-opus-5-5") || !strings.Contains(f.screen(), "gpt-6-luna") {
		t.Fatalf("availableModels not applied:\n%s", f.screen())
	}
	f.key("esc")
	n := len(f.link.CallsTo("session.configure"))
	f.command("/model claude-opus-5-5")
	if f.toastText() != "Model 'claude-opus-5-5' is not available. Your organization restricts model selection." {
		t.Fatalf("toast %q", f.toastText())
	}
	if len(f.link.CallsTo("session.configure")) != n {
		t.Fatal("a refused model was configured")
	}
}

// CONF-131: deniedModels (a managed setting, as the daemon merges it)
// hides and refuses what it names, the default model included.
func TestModelDeniedModels(t *testing.T) {
	f := cfgFixture(t, nil, scriptModels, "model_switch", "turn_effort")
	f.m.prefs = f.m.prefs.With(prefs.DeniedModels, []string{"anthropic/*", "gpt-6-luna"})
	f.command("/model")
	if scr := f.screen(); strings.Contains(scr, "claude-opus-5-5") || strings.Contains(scr, "2. gpt-6-luna") || !strings.Contains(scr, "fake") {
		t.Fatalf("deniedModels not applied:\n%s", scr)
	}
	f.key("esc")
	f.command("/model claude-opus-5-5")
	if !strings.Contains(f.toastText(), "is not available") {
		t.Fatalf("toast %q", f.toastText())
	}
}

// CONF-130: a session model its provider's list does not name gets
// Claude Code's "isn't recognized" warning, once; the picker shows it as
// a Custom model row.
func TestUnknownModelWarning(t *testing.T) {
	f := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		scriptModels(l)
		l.Respond("model.list", map[string]any{
			"default": map[string]any{"provider": "gateway", "model": "gpt-6-luna"},
			"models": []map[string]any{
				{"provider": "gateway", "model": "gpt-6-luna", "context_window": 1000000, "default": true},
			},
			"session": map[string]any{"provider": "gateway", "model": "gpt-9-nova", "configured": "gpt-9-nova", "assumed_context_window": 1000000},
		})
	}, "model_switch")
	want := `Model "gpt-9-nova" isn't recognized · context assumed to be 1m tokens · update sxh, or see https://code.claude.com/docs/en/model-config`
	f.send(tea.WindowSizeMsg{Width: 160, Height: 30})
	f.mustContain(want)
	f.command("/model")
	f.mustContain("gpt-9-nova ✔", "Custom model")
	// The row is the header's (Claude Code 2.1.358 draws it under the
	// header), not the start-up warning row's, and it is there once.
	if f.m.o.Header.ModelWarning != want || len(f.m.o.Warnings) != 0 {
		t.Fatalf("header warning %q, warnings %v", f.m.o.Header.ModelWarning, f.m.o.Warnings)
	}
	// A warning that was told before there was a header (the model
	// list answered first) moves under the header when it is there
	// (OWN-122, live: parity run oddcli2/model-soon-tui drew it in the
	// start-up warning row).
	feature[modelPickState](f.m, "modelpick").warning = "W"
	f.m.o.Warnings = []string{"W", "other"}
	f.m.syncHeader()
	if f.m.o.Header.ModelWarning != "W" || len(f.m.o.Warnings) != 1 || f.m.o.Warnings[0] != "other" {
		t.Fatalf("after the header came: header warning %q, warnings %v", f.m.o.Header.ModelWarning, f.m.o.Warnings)
	}
}

// CONF-130: modelPicker rows, which model.list appends (Source
// "picker"), show their label and description after the built-in list.
func TestModelPickerRowsFromSettings(t *testing.T) {
	f := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		l.Respond("model.list", map[string]any{
			"default": map[string]any{"provider": "gateway", "model": "gpt-6-luna"},
			"models": []map[string]any{
				{"provider": "gateway", "model": "gpt-6-luna", "default": true},
				{"provider": "gateway", "model": "gpt-6-mini", "display": "Luna Mini", "description": "Local gateway model", "source": "picker"},
			},
			"session": map[string]any{"provider": "gateway", "model": "gpt-6-luna"},
		})
	}, "model_switch")
	f.command("/model")
	f.mustContain("3. Luna Mini", "Local gateway model")
}

// CONF-137: model.fallback puts Claude Code's warning line in the
// conversation: the daemon's notice, or the same words from the reason.
func TestModelFallbackNotice(t *testing.T) {
	f := modelFixture(t)
	f.turnStarted("turn-1", "go")
	f.emit(f.ev("model.fallback", map[string]any{"turn_id": "turn-1", "iteration": 1,
		"from": map[string]any{"provider": "gateway", "model": "gpt-6-luna"}, "to": map[string]any{"provider": "gateway", "model": "gpt-6-mini"},
		"reason": "overloaded", "fallback_reason": "overloaded", "notice": "Switched to gpt-6-mini due to high demand for gpt-6-luna"}))
	f.mustContain("⚠ Switched to gpt-6-mini due to high demand for gpt-6-luna")
	// An older daemon: no notice, the words come from the reason.
	f.emit(f.ev("model.fallback", map[string]any{"turn_id": "turn-1", "iteration": 2,
		"from": map[string]any{"model": "gpt-6-mini"}, "to": map[string]any{"model": "fake"}, "error_kind": "model_not_found"}))
	f.mustContain("⚠ Switched to fake because gpt-6-mini is not available")
}

// CONF-131: the daemon's policy refusal (-32602, Claude Code's text) is
// shown as is.
// /model as Claude Code 2.1.337 (Pr): help and list words, default, and
// failures as system records.
func TestModelCommandWords(t *testing.T) {
	t.Setenv("ANTHROPIC_MODEL", "")
	t.Setenv("SXH_ANTHROPIC_MODEL", "")
	f := cfgFixture(t, nil, withRecords(scriptModels), append([]string{"model_switch", "turn_effort"}, recFeatures...)...)
	f.command("/model help")
	wantRecord(t, f, "model", "help", "Run /model to pick a model, or /model [modelName] to set one.", "system", false)
	f.command("/model current")
	wantRecord(t, f, "model", "current", "Current model: `gpt-6-luna` (effort: high)", "", false)
	f.command("/model default")
	if ch := configureChanges(t, f.link); ch["model"] != "gpt-6-luna" || ch["provider"] != "gateway" {
		t.Fatalf("changes %v", ch)
	}
	wantRecord(t, f, "model", "default", "Set model to `gpt-6-luna (default)` and saved as your default for new sessions", "", false)
	f.link.ConfigureErr = &daemonlink.RPCError{Method: "session.configure", Code: -32602, Message: "invalid params", Data: "no such model"}
	f.command("/model nope")
	wantRecord(t, f, "model", "nope", "Couldn't switch model: no such model", "system", false)
	f.link.ConfigureErr = nil
	// s in the picker: "this session only", then the picker and the list
	// words name the base model.
	f.command("/model")
	f.key("down")
	f.key("down")
	f.key("s")
	f.link.Respond("model.list", sessionOn(f.link, "anthropic", "claude-opus-5-5"))
	f.command("/model show")
	wantRecord(t, f, "model", "show", "Current model: `Opus 5.5` (this session only) (effort: high)\nBase model: `gpt-6-luna`", "", false)
	f.command("/model")
	// Wrapped within both margins, as Claude Code 2.1.341 (TERM-11).
	f.mustContain("Using Opus 5.5 for this session only (base model: gpt-6-luna). Picking a", "model here replaces both.")
	f.key("down")
	f.mustContain("◌ Effort not supported for fake")
}

func TestModelPolicyRefusalFromTheDaemon(t *testing.T) {
	f := modelFixture(t)
	msg := "Model 'claude-opus-5-5' is not available. Your organization restricts model selection."
	f.link.ConfigureErr = &daemonlink.RPCError{Method: "session.configure", Code: -32602, Message: "invalid params", Data: msg}
	f.command("/model claude-opus-5-5")
	if f.toastText() != msg {
		t.Fatalf("toast %q", f.toastText())
	}
}

// CONF-134: with the model's default effort known (model.list
// default_effort), the effort row shows it as Claude Code does: "● High
// effort (default)"; keeping it sends no effort.
func TestModelPickerDefaultEffort(t *testing.T) {
	f := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		l.Respond("model.list", map[string]any{
			"default": map[string]any{"provider": "anthropic", "model": "claude-opus-5-5"},
			"models": []map[string]any{
				{"provider": "anthropic", "model": "claude-opus-5-5", "supports_effort": true, "default": true,
					"effort_levels": []string{"low", "medium", "high", "xhigh", "max"}, "default_effort": "high"},
			},
			"session": map[string]any{"provider": "anthropic", "model": "claude-opus-5-5"},
		})
	}, "model_switch", "turn_effort")
	f.command("/model")
	f.mustContain("● High effort (default) ←/→ to adjust")
	f.key("right")
	f.mustContain("◉ xHigh effort ←/→")
	f.key("left")
	f.key("left")
	f.mustContain("◐ Medium effort ←/→")
	f.key("right")
	f.key("enter")
	if n := len(f.link.CallsTo("session.configure")); n != 0 {
		if _, sent := configureChanges(t, f.link)["effort"]; sent {
			t.Fatalf("the default level sent an effort: %v", configureChanges(t, f.link))
		}
	}
}

// CONF-137: the fallback line survives a resume, as it stays in Claude
// Code's transcript: on attach the client reads the session's durable
// model.fallback events back (events.replay, types filter) and puts the
// line at its place again; reading twice adds no second line.
func TestModelFallbackSurvivesResume(t *testing.T) {
	var env any
	f := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		scriptModels(l)
		e := l.Event("model.fallback", map[string]any{"turn_id": "turn-1",
			"from": map[string]any{"model": "gpt-6-luna"}, "to": map[string]any{"model": "gpt-6-mini"},
			"fallback_reason": "overloaded", "notice": "Switched to gpt-6-mini due to high demand for gpt-6-luna"})
		env = e.Envelope
		l.Respond("events.replay", map[string]any{"events": []any{env}})
	}, "model_switch", "model_fallback")
	f.run(f.m.runAttachHooks(), 0)
	f.mustContain("⚠ Switched to gpt-6-mini due to high demand for gpt-6-luna")
	f.run(f.m.runAttachHooks(), 0)
	if n := strings.Count(f.screen(), "Switched to gpt-6-mini"); n != 1 {
		t.Fatalf("%d fallback lines", n)
	}
	calls := f.link.CallsTo("events.replay")
	if len(calls) == 0 {
		t.Fatal("no events.replay")
	}
	args := calls[0].Args[0].(map[string]any)
	if ty, _ := args["types"].([]string); len(ty) != 1 || ty[0] != "model.fallback" {
		t.Fatalf("events.replay %v", args)
	}
}

// A PreModelSwitch hook that answers "ask" (session.configure -32004
// data reason confirm_required): the picker's choice gets Claude Code
// 2.1.337's confirmation; Yes sends the switch again with
// confirm_model_switch, No goes back to the picker.
func TestModelSwitchHookAskConfirms(t *testing.T) {
	f := modelFixture(t)
	ask := &daemonlink.RPCError{Method: "session.configure", Code: -32004,
		Message: "Model switch to claude-opus-5-5 was blocked by a PreModelSwitch hook: costly model (run /model to confirm)",
		Data:    map[string]any{"reason": "confirm_required", "hook_event": "PreModelSwitch", "model": "claude-opus-5-5", "message": "costly model"}}
	f.link.ConfigureErr = ask
	f.command("/model")
	f.key("down")
	f.key("enter")
	if f.topID() != modelSwitchConfirmID {
		t.Fatalf("top dialog %q", f.topID())
	}
	f.mustContain("Switch model?", "A PreModelSwitch hook asked you to confirm", "costly model",
		"1. Yes, switch to Opus 5.5", "2. No, go back")
	f.key("down")
	f.key("enter")
	if f.topID() != "model" {
		t.Fatalf("No did not go back to the picker: %q", f.topID())
	}
	f.key("down")
	f.key("enter")
	f.link.ConfigureErr = nil
	f.key("enter")
	ch := configureChanges(t, f.link)
	if ch["confirm_model_switch"] != true || ch["model"] != "claude-opus-5-5" {
		t.Fatalf("changes %v", ch)
	}
	if f.topID() != "" || f.toastText() != "Set model to Opus 5.5 for this session only" {
		t.Fatalf("top %q toast %q", f.topID(), f.toastText())
	}

	// /model <name>: the daemon's text stands alone.
	f.link.ConfigureErr = ask
	f.command("/model claude-opus-5-5")
	if f.toastText() != ask.Message {
		t.Fatalf("toast %q", f.toastText())
	}
}

// LAUNCH-17: the header names the effort level set for the session, as
// Claude Code 2.1.339 ("Opus 5.5 with high effort · API Usage Billing"),
// follows /effort changes, and has no effort words when none is set
// (auto).
func TestHeaderEffort(t *testing.T) {
	head := func(f *fixture) string {
		return strings.Join(strings.Split(f.screen(), "\n")[:3], "\n")
	}
	f := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		scriptModels(l)
		l.Snap.Session.Config = map[string]string{"effort": "high"}
	}, "model_switch")
	if f.m.o.Header.Effort != "high" || !strings.Contains(head(f), "gpt-6-luna with high effort · API Usage Billing") {
		t.Fatalf("header %+v:\n%s", f.m.o.Header, f.screen())
	}
	// A change of the session's effort shows at once; auto drops the words.
	f.emit(f.ev("session.config_changed", map[string]any{"changed": map[string]any{"effort": "low"}}))
	if !strings.Contains(head(f), "gpt-6-luna with low effort · API Usage Billing") {
		t.Fatalf("header after /effort low:\n%s", f.screen())
	}
	f.emit(f.ev("session.config_changed", map[string]any{"changed": map[string]any{"effort": ""}}))
	if f.m.o.Header.Effort != "" || strings.Contains(head(f), "effort") || !strings.Contains(head(f), "gpt-6-luna · API Usage Billing") {
		t.Fatalf("header on auto: %+v\n%s", f.m.o.Header, f.screen())
	}
}

// HEAD-13: a mistyped model gets the closest listed model as a
// suggestion, as Claude Code's docs give it: `⚠ Model "<model>" isn't
// recognized · did you mean "<suggestion>"?`.
func TestUnknownModelSuggestion(t *testing.T) {
	f := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		scriptModels(l)
		l.Respond("model.list", map[string]any{
			"default": map[string]any{"provider": "gateway", "model": "gpt-6-luna"},
			"models": []map[string]any{
				{"provider": "gateway", "model": "gpt-6-luna", "context_window": 1000000, "default": true},
				{"provider": "gateway", "model": "gpt-6-terra"},
			},
			"session": map[string]any{"provider": "gateway", "model": "gpt-6-lunna", "configured": "gpt-6-lunna"},
		})
	}, "model_switch")
	f.send(tea.WindowSizeMsg{Width: 120, Height: 30})
	f.mustContain(`Model "gpt-6-lunna" isn't recognized · did you mean "gpt-6-luna"?`)
}

// Claude Code 2.1.341 (live): a saved default under ANTHROPIC_MODEL adds
// "ANTHROPIC_MODEL is set to `x` — new sessions use that while it is
// set" on a second, indented line.
func TestModelEnvNote(t *testing.T) {
	t.Setenv("SXH_ANTHROPIC_MODEL", "")
	t.Setenv("ANTHROPIC_MODEL", "gpt-6-luna")
	f := cfgFixture(t, nil, withRecords(scriptModels), append([]string{"model_switch", "turn_effort"}, recFeatures...)...)
	f.command("/model default")
	wantRecord(t, f, "model", "default", "Set model to `gpt-6-luna (default)` and saved as your default for new sessions\n     ANTHROPIC_MODEL is set to `gpt-6-luna` — new sessions use that while it is set", "", false)
}

// OWN-105 (Claude Code 2.1.354): a typed name of the default model is
// refused when the list leaves it out, a family alias with an older
// model on the list goes to the daemon, and "default" always does.
func TestModelTypedUnderAvailableModels(t *testing.T) {
	a := modelAllow{set: true, entries: []string{"claude-sonnet-4-6"}}
	l := modelList{}
	for name, want := range map[string]bool{"sonnet": true, "sonnet[1m]": true, "opus": false, "haiku": false, "claude-sonnet-5-5": false} {
		if got := a.allowsTyped(name, l); got != want {
			t.Errorf("%s: %v, want %v", name, got, want)
		}
	}
	if d := (modelAllow{denied: []string{"claude-sonnet-5-5"}}); !d.allowsTyped("sonnet", l) {
		t.Error("deniedModels: the daemon chooses the family's allowed model")
	}
	if got := noticeModel(`Model "sonnet" is restricted by your organization's settings. Using claude-sonnet-4-6 instead.`); got != "claude-sonnet-4-6" {
		t.Errorf("notice model %q", got)
	}
}

// A typed name is the daemon's to judge (typed_model), whose refusal is
// shown as it is.
func TestModelTypedIsMarked(t *testing.T) {
	f := cfgFixture(t, nil, scriptModels, "model_switch", "turn_effort", "model_notice")
	f.command("/model claude-opus-5-5")
	calls := f.link.CallsTo("session.configure")
	if len(calls) == 0 || !strings.Contains(fmt.Sprint(calls[len(calls)-1]), "typed_model") {
		t.Fatalf("session.configure calls %v", calls)
	}
}

// The model.fallback row stands at the event's point of the turn: after
// what the turn had said by then, before what it said afterwards, also
// when it is read back on a resume with the whole conversation loaded.
// (It took the event's log sequence as its conversation seq, a far
// larger number, and sorted below everything that came later.)
func TestModelFallbackRowKeepsItsPlace(t *testing.T) {
	f := modelFixture(t)
	t0 := f.clock.Now()
	msg := func(id, typ string, seq int64, text string, at time.Time) state.Event {
		e := f.ev("message.created", map[string]any{"item_id": id, "turn_id": "turn-1", "type": typ})
		e.Item = item(id, "turn-1", typ, seq, map[string]any{"text": text})
		e.Item.CreatedAt = at
		return e
	}
	f.turnStarted("turn-1", "go")
	f.emit(msg("u-1", state.ItemUser, 1, "go", t0), msg("a-1", state.ItemAssistant, 2, "BEFORE the switch", t0.Add(time.Second)))
	// Read back late, as on a resume: the later text is already there.
	f.emit(msg("a-2", state.ItemAssistant, 3, "AFTER the switch", t0.Add(3*time.Second)))
	fb := f.ev("model.fallback", map[string]any{"turn_id": "turn-1", "iteration": 1,
		"notice": "Switched to gpt-6-mini due to high demand for gpt-6-luna"})
	fb.OccurredAt = t0.Add(2 * time.Second) // its log sequence is past every seq above
	f.emit(fb)
	scr := f.screen()
	before, row, after := strings.Index(scr, "BEFORE the switch"), strings.Index(scr, "Switched to gpt-6-mini"), strings.Index(scr, "AFTER the switch")
	if before < 0 || row < 0 || after < 0 || !(before < row && row < after) {
		t.Fatalf("the row is not between the two texts (%d, %d, %d):\n%s", before, row, after, scr)
	}
	for _, it := range f.m.s.Items() {
		if strings.HasPrefix(it.ID, "model-fallback-") && it.Seq != 2 {
			t.Fatalf("the row's seq is %d, want 2 (the seq of the item before it)", it.Seq)
		}
	}
}

// OWN-122: without a complete list, only a provider that speaks the
// Anthropic API can call a model unknown (from Claude Code's own list
// of Claude model ids); an OpenAI-compatible provider's other models
// are normal.
func TestUnknownModelNeedsAListOrAnAnthropicProvider(t *testing.T) {
	var l modelList
	raw := `{"models":[{"provider":"gw","model":"gpt-6-luna"},{"provider":"anthropic","model":"claude-opus-5-6"}],
		"providers":[{"name":"gw","type":"openai","authoritative":false},{"name":"anthropic","type":"anthropic","authoritative":false}],
		"session":{"provider":"gw","model":"llama-70b","assumed_context_window":1000000}}`
	if err := json.Unmarshal([]byte(raw), &l); err != nil {
		t.Fatal(err)
	}
	for _, m := range []string{"llama-70b", "gpt-4", "claude-opus-5-7"} {
		if row, long := unknownModelTexts(l, "gw", m); row != "" || long != "" {
			t.Errorf("%s on an OpenAI-compatible provider without a complete list: %q", m, row)
		}
	}
	for _, m := range []string{"claude-opus-5-7", "gpt-4", "my-opus-proxy"} {
		if row, _ := unknownModelTexts(l, "anthropic", m); !strings.Contains(row, `Model "`+m+`" isn't recognized`) {
			t.Errorf("%s on an Anthropic provider: %q", m, row)
		}
	}
	for _, m := range []string{"claude-3-haiku-20240307", "claude-haiku-4-5", "claude-opus-5-6-20261001"} {
		if row, _ := unknownModelTexts(l, "anthropic", m); row != "" {
			t.Errorf("%s: %q", m, row)
		}
	}
	// A complete list says so for any kind of provider.
	yes := true
	l.Providers[0].Authoritative = &yes
	if row, _ := unknownModelTexts(l, "gw", "llama-70b"); row == "" {
		t.Error("a complete list: no warning")
	}
}

// OWN-122: the start-up warning of a retired, soon retired or replaced
// Claude model (Claude Code 2.1.358, live, oddcli2/model-*-tui), on a
// provider that speaks the Anthropic API only.
func TestModelNoticeRow(t *testing.T) {
	var l modelList
	raw := `{"providers":[{"name":"anthropic","type":"anthropic"},{"name":"gw","type":"openai"}],"session":{"provider":"anthropic","model":"claude-3-5-haiku-20241022"}}`
	if err := json.Unmarshal([]byte(raw), &l); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 28, 0, 0, 0, 0, time.UTC)
	for m, want := range map[string]string{
		"claude-3-5-haiku-20241022": "Claude 3.5 Haiku retired February 19, 2026 · /model to switch",
		"claude-opus-4-5":           "Claude Opus 4.5 retires January 22, 2027 · /model to switch",
		"claude-opus-5-6":           "",
		"gpt-4":                     "",
	} {
		if got := modelNoticeRow(l, "anthropic", m, now); got != want {
			t.Errorf("%s: %q", m, got)
		}
	}
	if got := modelNoticeRow(l, "gw", "claude-3-5-haiku-20241022", now); got != "" {
		t.Errorf("another kind of provider: %q", got)
	}
	// The second notice, above the prompt: only for a model retired
	// already (OWN-122; live, parity runs oddcli2/model-retired-tui and
	// model-soon-tui).
	for m, want := range map[string]string{
		"claude-3-5-haiku-20241022": "⚠ Claude 3.5 Haiku was retired on February 19, 2026. Consider switching to a newer model.",
		"claude-opus-4-5":           "",
		"claude-opus-5-6":           "",
	} {
		if got := retiredModelNote(l, "anthropic", m, now); got != want {
			t.Errorf("second notice of %s: %q", m, got)
		}
	}
	if got := retiredModelNote(l, "gw", "claude-3-5-haiku-20241022", now); got != "" {
		t.Errorf("second notice on another kind of provider: %q", got)
	}
	l.Session.Configured = "claude-opus-4-1"
	if got := modelNoticeRow(l, "anthropic", "claude-opus-5-6", now); got != "Claude Opus 4.1 now runs as the latest Opus · /model to change" {
		t.Errorf("replaced: %q", got)
	}
}

// OWN-122: the effort mark of a Claude model the list leaves out.
func TestClaudeEffortOfOldAndReplacedModels(t *testing.T) {
	for _, c := range []struct {
		name     string
		replaced bool
		def      string
		supports bool
	}{
		{"claude-3-5-haiku-20241022", false, "high", false},
		{"claude-opus-4-5", false, "high", true},
		{"claude-opus-4-1", true, "medium", true},
		{"claude-opus-4-1", false, "high", true}, // kept: the remap is switched off
		{"claude-opus-5-6", false, "medium", true},
	} {
		if def, supports := claudeEffort(c.name, c.replaced); def != c.def || supports != c.supports {
			t.Errorf("%s (replaced %v): %q %v", c.name, c.replaced, def, supports)
		}
	}
}
