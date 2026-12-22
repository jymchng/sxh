package modelpick

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// familyModels are model.list's family rows of an anthropic provider
// (feature model_aliases), as sxh-daemon lists them.
func familyModels() []state.ModelInfo {
	row := func(fam, label, id, desc string) state.ModelInfo {
		return state.ModelInfo{Provider: "anthropic", Model: fam, Resolved: id, Source: state.SourceAlias,
			Display: label, Description: desc, Aliases: []string{fam}, SupportsEffort: true,
			EffortLevels: []string{"low", "medium", "high", "xhigh", "max"}, DefaultEffort: "medium", Default: fam == "opus"}
	}
	return []state.ModelInfo{
		row("opus", "Opus", "claude-opus-5-5", "Opus 5.5 · For complex work and everyday tasks"),
		row("fable", "Fable", "claude-fable-5-2", "Fable 5.2 · For your toughest challenges"),
		row("sonnet", "Sonnet", "claude-sonnet-5-5", "Sonnet 5.5 · Most efficient for simpler tasks"),
		row("haiku", "Haiku", "claude-haiku-5-5", "Haiku 5.5 · Fastest for quick answers"),
	}
}

func pickerLines(t *testing.T, o Options) []string {
	t.Helper()
	env := dialogs.Env{Theme: theme.Default(), Glyphs: term.Unicode, Keys: keymap.Default()}
	p := New(o)
	var out []string
	for _, l := range strings.Split(term.StripANSI(strings.Join(p.View(env, 120, 40), "\n")), "\n") {
		if strings.HasPrefix(strings.TrimLeft(l, " ❯"), "1") || strings.HasPrefix(strings.TrimLeft(l, " ❯"), "2") ||
			strings.HasPrefix(strings.TrimLeft(l, " ❯"), "3") || strings.HasPrefix(strings.TrimLeft(l, " ❯"), "4") ||
			strings.HasPrefix(strings.TrimLeft(l, " ❯"), "5") || strings.HasPrefix(strings.TrimLeft(l, " ❯"), "6") ||
			strings.Contains(l, "effort") {
			out = append(out, strings.TrimRight(l, " "))
		}
	}
	return out
}

// Claude Code 2.1.351's /model on the Anthropic API (live captures of
// 2026-12-18, docs/cc-parity/captures/cc-2.1.351/aliases): Default,
// Opus, Fable, Sonnet, Haiku with their descriptions; the ✔ on the row
// whose model is in use, the column as wide as the widest label with
// its ✔; opusplan and an older model on a row of their own.
func TestAliasRows(t *testing.T) {
	base := Options{Models: familyModels(), Providers: []Provider{{Name: "anthropic", Default: true}},
		DefaultProvider: "anthropic", DefaultModel: "claude-opus-5-5", Provider: "anthropic"}

	o := base
	o.Model, o.Configured, o.Setting = "claude-sonnet-5-5", true, "sonnet"
	want := []string{
		"    1. Default (recommended)  Use the default model (currently Opus 5.5)",
		"    2. Opus                   Opus 5.5 · For complex work and everyday tasks",
		"    3. Fable                  Fable 5.2 · For your toughest challenges",
		"  ❯ 4. Sonnet ✔               Sonnet 5.5 · Most efficient for simpler tasks",
		"    5. Haiku                  Haiku 5.5 · Fastest for quick answers",
		"  ◐ Medium effort (default) ←/→ to adjust",
	}
	if got := pickerLines(t, o); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("sonnet:\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	o = base
	got := pickerLines(t, o)
	if got[0] != "  ❯ 1. Default (recommended) ✔  Use the default model (currently Opus 5.5)" || got[5] != "  ◐ Medium effort (default) ←/→ to adjust" {
		t.Fatalf("default:\n%s", strings.Join(got, "\n"))
	}

	o = base
	o.Model, o.Configured, o.Setting = "claude-sonnet-5-5", true, "opusplan"
	got = pickerLines(t, o)
	if got[5] != "  ❯ 6. Opus Plan Mode ✔       Use Opus in plan mode, Sonnet otherwise" || strings.Contains(got[3], "✔") {
		t.Fatalf("opusplan:\n%s", strings.Join(got, "\n"))
	}

	o = base
	o.Model, o.Configured, o.Setting = "claude-sonnet-4-6", true, "claude-sonnet-4-6"
	got = pickerLines(t, o)
	if got[5] != "  ❯ 6. Sonnet 4.6 ✔           Newer version available · select Sonnet for Sonnet 5.5" {
		t.Fatalf("older model:\n%s", strings.Join(got, "\n"))
	}

	o = base
	o.Model, o.Configured, o.Setting = "claude-opus-5-5", true, "best"
	got = pickerLines(t, o)
	if !strings.HasPrefix(got[1], "  ❯ 2. Opus ✔") {
		t.Fatalf("best:\n%s", strings.Join(got, "\n"))
	}
}

// Choosing a family row saves its alias, names the model ("Sonnet
// 5.5") and keys the effort by the model's id.
func TestAliasRowChosen(t *testing.T) {
	o := Options{Models: familyModels(), Providers: []Provider{{Name: "anthropic", Default: true}},
		DefaultProvider: "anthropic", DefaultModel: "claude-opus-5-5", Provider: "anthropic"}
	p := New(o)
	env := dialogs.Env{Theme: theme.Default(), Glyphs: term.Unicode, Keys: keymap.Default()}
	for i := 0; i < 3; i++ {
		p.HandleAction(env, keymap.SelectNext, "down")
	}
	_, cmd := p.HandleAction(env, keymap.SelectAccept, "enter")
	var c Chosen
	for _, msg := range collect(cmd) {
		if ch, ok := msg.(Chosen); ok {
			c = ch
		}
	}
	if c.Model != "sonnet" || c.Name != "Sonnet 5.5" || c.ID != "claude-sonnet-5-5" || !c.ModelChanged {
		t.Fatalf("chosen %+v", c)
	}
}

// D354-55: Enter on the row in use keeps the alias the setting names it
// by; another row, and a setting that names the id, save the id.
func TestEnterOnTheCurrentRowKeepsTheSavedAlias(t *testing.T) {
	models := []state.ModelInfo{
		{Provider: "gw", Model: "claude-sonnet-5-5", Aliases: []string{"sonnet", "sonnet[1m]"}},
		{Provider: "gw", Model: "gpt-6-luna", Aliases: []string{"fast"}},
	}
	env := dialogs.Env{Theme: theme.Default(), Glyphs: term.Unicode, Keys: keymap.Default()}
	for _, c := range []struct {
		setting, model string
		down           int
		want           string
	}{
		{"fast", "gpt-6-luna", 0, "fast"},
		{"gw/fast", "gpt-6-luna", 0, "fast"},
		{"sonnet[1m]", "claude-sonnet-5-5", 0, "sonnet[1m]"},
		{"sonnet[1m]", "claude-sonnet-5-5", 1, "gpt-6-luna"},
		{"gw/gpt-6-luna", "gpt-6-luna", 0, "gpt-6-luna"},
		{"", "gpt-6-luna", 0, "gpt-6-luna"},
	} {
		p := New(Options{Models: models, Provider: "gw", Model: c.model, Configured: true, Setting: c.setting})
		for i := 0; i < c.down; i++ {
			p.HandleAction(env, keymap.SelectNext, "down")
		}
		_, cmd := p.HandleAction(env, keymap.SelectAccept, "enter")
		var got Chosen
		for _, msg := range collect(cmd) {
			if ch, ok := msg.(Chosen); ok {
				got = ch
			}
		}
		if got.Model != c.want || got.Provider != "gw" || got.ModelChanged != (c.down > 0) {
			t.Errorf("setting %q, %d down: %+v, want model %q", c.setting, c.down, got, c.want)
		}
	}
}

// collect runs a command and the batches it returns.
func collect(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	msg := cmd()
	if b, ok := msg.(tea.BatchMsg); ok {
		var out []tea.Msg
		for _, c := range b {
			out = append(out, collect(c)...)
		}
		return out
	}
	return []tea.Msg{msg}
}
