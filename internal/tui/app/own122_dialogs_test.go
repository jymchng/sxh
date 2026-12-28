package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/sxh-io/sxh/internal/ide"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	skillsdlg "github.com/sxh-io/sxh/internal/tui/dialogs/skills"
	"github.com/sxh-io/sxh/internal/tui/prefs"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// familyModels is model.list of an anthropic provider that serves Claude
// Code's family rows: the rows are the aliases, the session's model the
// id the Opus row stands for.
func familyModels(l *daemonlink.FakeLink) {
	levels := []string{"low", "medium", "high", "xhigh", "max"}
	row := func(alias, id, name, blurb string, def bool) map[string]any {
		return map[string]any{"provider": "anthropic", "model": alias, "display": name, "resolved": id, "source": "alias",
			"description": blurb, "supports_effort": true, "effort_levels": levels, "default_effort": "medium",
			"aliases": []string{alias}, "default": def}
	}
	l.Respond("model.list", map[string]any{
		"default": map[string]any{"provider": "anthropic", "model": "claude-opus-5-6"},
		"models": []map[string]any{
			row("opus", "claude-opus-5-6", "Opus", "Opus 5.6 · For complex work and everyday tasks", true),
			row("sonnet", "claude-sonnet-5-6", "Sonnet", "Sonnet 5.6 · Most efficient for simpler tasks", false),
		},
		"effort_levels": levels,
		"session":       map[string]any{"provider": "anthropic", "model": "claude-opus-5-6"},
	})
}

// Claude Code 2.1.358, live (OWN-122): with no effort chosen on Opus 5.6
// "/effort current" says "Effort level: auto (currently medium)" and the
// slider opens on medium. The session's model is the id a family row
// stands for, not a row of its own.
func TestEffortOfFamilyRowModel(t *testing.T) {
	f := cfgFixture(t, nil, withRecords(familyModels), append([]string{"model_switch", "turn_effort", "model_default_effort"}, recFeatures...)...)
	f.command("/effort current")
	wantRecord(t, f, "effort", "current", "Effort level: auto (currently medium)", "", false)
	f.command("/effort")
	if f.topID() != "effort" {
		t.Fatalf("slider not open: %q", f.topID())
	}
	var bar, names string
	for _, l := range strings.Split(ansi.Strip(f.screen()), "\n") {
		if strings.Contains(l, "▲") {
			bar = l
		}
		if strings.Contains(l, "medium") && strings.Contains(l, "xhigh") {
			names = l
		}
	}
	col := func(s, sub string) int {
		i := strings.Index(s, sub)
		if i < 0 {
			return -1
		}
		return len([]rune(s[:i]))
	}
	at, lo, hi := col(bar, "▲"), col(names, "medium"), col(names, "high")
	if bar == "" || names == "" || at < lo || at >= hi {
		t.Fatalf("the slider is not on medium:\n%s\n%s", bar, names)
	}
}

// Claude Code 2.1.358, live (OWN-122): "/model nonsense" records the
// switch and, under it, that the model is not recognized; nothing is
// added to the warning row.
func TestModelSwitchToUnknownModelSaysSoInTheRecord(t *testing.T) {
	levels := []string{"low", "medium", "high", "xhigh", "max"}
	f := cfgFixture(t, nil, withRecords(func(l *daemonlink.FakeLink) {
		l.Handle("model.list", func(any) (any, error) {
			ses := map[string]any{"provider": "anthropic", "model": "claude-opus-5-6"}
			if len(l.CallsTo("session.configure")) > 0 {
				ses = map[string]any{"provider": "anthropic", "model": "nonsense", "assumed_context_window": 1000000}
			}
			return map[string]any{
				"default": map[string]any{"provider": "anthropic", "model": "claude-opus-5-6"},
				"models": []map[string]any{{"provider": "anthropic", "model": "opus", "display": "Opus", "resolved": "claude-opus-5-6", "source": "alias",
					"supports_effort": true, "effort_levels": levels, "aliases": []string{"opus"}, "default": true}},
				"effort_levels": levels,
				"session":       ses,
			}, nil
		})
	}), append([]string{"model_switch", "turn_effort"}, recFeatures...)...)
	before := len(f.m.o.Warnings)
	f.command("/model nonsense")
	f.command("/status") // reads model.list again
	f.key("esc")
	wantRecord(t, f, "model", "nonsense", "Set model to `nonsense` and saved as your default for new sessions\n"+
		`sxh doesn't recognize the model "nonsense", so it assumes a context window of 1m tokens. Update sxh, or see `+
		"https://code.claude.com/docs/en/model-config#correct-the-window-for-a-gateway-or-custom-model-id to set the window.", "", false)
	if len(f.m.o.Warnings) != before {
		t.Fatalf("warning row: %q", f.m.o.Warnings)
	}
}

// Claude Code 2.1.358, live (OWN-122): the Model row of /status is
// "Default (claude-opus-5-6)" without a model setting, "sonnet
// (claude-sonnet-5-6)" for an alias, and the id for a model set by id.
func TestStatusModelRow(t *testing.T) {
	for _, c := range []struct {
		model, configured string
		set               bool
		want              string
	}{
		{"claude-opus-5-6", "", false, "Default (claude-opus-5-6)"},
		{"claude-sonnet-5-6", "sonnet", true, "sonnet (claude-sonnet-5-6)"},
		{"claude-opus-5-6", "opus[1m]", true, "opus[1m] (claude-opus-5-6)"},
		{"claude-sonnet-4-6", "", true, "claude-sonnet-4-6"},
		{"nonsense", "", true, "nonsense"},
	} {
		var l modelList
		b, _ := json.Marshal(map[string]any{
			"default": map[string]any{"provider": "anthropic", "model": "claude-opus-5-6"},
			"session": map[string]any{"provider": "anthropic", "model": c.model, "configured": c.configured},
		})
		if err := json.Unmarshal(b, &l); err != nil {
			t.Fatal(err)
		}
		if got := statusModelRow(l, c.set); got != c.want {
			t.Errorf("%s/%s: %q, want %q", c.model, c.configured, got, c.want)
		}
	}
	// The row is on the Status tab.
	f := cfgFixture(t, nil, withRecords(familyModels), append([]string{"model_switch"}, recFeatures...)...)
	f.command("/status")
	f.mustContain("Model:", "claude-opus-5-6")
}

// Claude Code 2.1.358, live (OWN-122): "/output-style Concise" saves
// outputStyle in the project's settings.local.json.
func TestOutputStyleArgumentIsSaved(t *testing.T) {
	f := cfgFixture(t, nil, withRecords(func(l *daemonlink.FakeLink) {
		l.Respond("output_style.list", map[string]any{
			"styles":  []map[string]any{{"name": "default", "source": "builtin"}, {"name": "Concise", "source": "builtin"}},
			"current": "default",
		})
	}), append([]string{"output_styles"}, recFeatures...)...)
	f.command("/output-style Concise")
	wantRecord(t, f, "output-style", "Concise", "Output style set to Concise", "", false)
	if got := f.m.prefs.String(prefs.OutputStyle); got != "Concise" {
		t.Fatalf("outputStyle = %q", got)
	}
}

// Claude Code 2.1.358, live (OWN-122): an "Unknown command" row stays
// where it was written; what comes later is under it.
func TestUnknownCommandNoticeKeepsItsPlace(t *testing.T) {
	f := cfgFixture(t, nil, withRecords(nil), recFeatures...)
	f.command("/zzznope")
	f.command("/zzzother")
	t0 := f.clock.Now()
	msg := func(id, typ string, seq int64, text string) state.Event {
		e := f.ev("message.created", map[string]any{"item_id": id, "turn_id": "turn-1", "type": typ})
		e.Item = item(id, "turn-1", typ, seq, map[string]any{"text": text})
		e.Item.CreatedAt = t0
		return e
	}
	f.turnStarted("turn-1", "go")
	f.emit(msg("u-1", state.ItemUser, 1, "go"), msg("a-1", state.ItemAssistant, 2, "a later prompt"))
	scr := f.screen()
	a, b, c := strings.Index(scr, "Unknown command: /zzznope"), strings.Index(scr, "Unknown command: /zzzother"), strings.Index(scr, "a later prompt")
	if a < 0 || b < a || c < b {
		t.Fatalf("order %d %d %d:\n%s", a, b, c, scr)
	}
}

// Claude Code 2.1.358, live (OWN-122): /autocompact saves the window
// under the model a family alias stands for.
func TestAutocompactKeyOfAlias(t *testing.T) {
	s := state.New()
	state.SetModelCatalog(s, []state.ModelInfo{{Provider: "anthropic", Model: "sonnet", Resolved: "claude-sonnet-5-6", Aliases: []string{"sonnet"}}}, "anthropic", "sonnet")
	if got := acModelKey(s, ""); got != "claude-sonnet-5-6" {
		t.Fatalf("key %q", got)
	}
}

// Claude Code 2.1.358, live (OWN-122): `/export /nonexistent/dir/x.txt`
// says "Couldn't export conversation: EACCES: permission denied, mkdir
// '/nonexistent/dir'".
func TestExportErrorIsWordedAsNode(t *testing.T) {
	if got := nodeFSError(&os.PathError{Op: "mkdir", Path: "/nonexistent/dir", Err: syscall.EACCES}); got != "EACCES: permission denied, mkdir '/nonexistent/dir'" {
		t.Fatalf("got %q", got)
	}
	file := filepath.Join(t.TempDir(), "plain")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	err := writeExport(filepath.Join(file, "sub", "x.txt"), "text", false)
	if err == nil {
		t.Fatal("no error")
	}
	if got, want := nodeFSError(err), "ENOTDIR: not a directory, mkdir '"+filepath.Join(file, "sub")+"'"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

// Claude Code 2.1.358, live (OWN-122): the record of /scroll-speed keeps
// what was typed after it ("❯ /scroll-speed foo").
func TestScrollSpeedRecordKeepsItsArguments(t *testing.T) {
	f := cfgFixture(t, nil, withRecords(nil), recFeatures...)
	f.command("/scroll-speed foo")
	f.key("esc")
	var p recParams
	lastParams(t, f.link, "session.record_local_command", &p)
	if p.Command != "scroll-speed" || p.Args != "foo" {
		t.Fatalf("record %s %q: %q", p.Command, p.Args, p.out())
	}
}

// Claude Code 2.1.358, live (OWN-122): the rows under "/model " read as
// the picker's: "opus  Opus 5.6 · For complex work and everyday tasks".
func TestModelCompletionOfAFamilyRow(t *testing.T) {
	f := cfgFixture(t, nil, nil)
	state.SetModelCatalog(f.m.s, []state.ModelInfo{{Provider: "anthropic", Model: "opus", Display: "Opus", Source: state.SourceAlias,
		Description: "Opus 5.6 · For complex work and everyday tasks", Resolved: "claude-opus-5-6", Aliases: []string{"opus"}, Default: true}}, "anthropic", "opus")
	got := f.m.modelCompletions()
	if len(got) != 2 || got[1].Value != "opus" || got[1].Description != "Opus 5.6 · For complex work and everyday tasks" {
		t.Fatalf("completions %+v", got)
	}
}

// Claude Code 2.1.358, live (OWN-122): /reload-plugins counts every agent
// type of the session ("6 agents" with no plugin, 7 with one in
// .claude/agents), not the plugins' agents.
func TestReloadPluginsCountsTheSessionsAgentTypes(t *testing.T) {
	f := newTUI4Fixture(t, withRecords(func(l *daemonlink.FakeLink) {
		scriptPlugins(l)
		l.Respond("extensions.reload", obj{"trusted": true, "counts": obj{"plugins": 0, "agents": 0}})
		l.Respond("agent.definitions.list", obj{"definitions": []obj{{"name": "claude"}, {"name": "Explore"}, {"name": "Plan"},
			{"name": "general-purpose"}, {"name": "statusline-setup"}, {"name": "claude-code-guide"}, {"name": "reviewer"}}})
	}), append([]string{"plugins", "extensions_reload", "reload_plugin_counts", string(daemonlink.GateAgentDefinitions)}, recFeatures...)...)
	f.command("/reload-plugins")
	wantRecord(t, f, "reload-plugins", "", "Reloaded: 0 plugins · 0 skills · 7 agents · 0 hooks · 0 plugin MCP servers · 0 plugin LSP servers", "", false)
}

// Claude Code 2.1.358, live (OWN-122): /reload-skills counts the skills
// the model can invoke and the custom commands: not a skill with
// disable-model-invocation, not a workflow command.
func TestReloadSkillsCountsWhatTheModelCanInvoke(t *testing.T) {
	d := skillsdlg.Data{}
	d.Skills.Skills = []skillsdlg.Skill{{Name: "dataviz", ModelInvocable: true}, {Name: "doctor"}, {Name: "mine", ModelInvocable: true}}
	d.Commands = &skillsdlg.CommandList{Commands: []skillsdlg.Command{{Name: "dataviz", Kind: "skill"}, {Name: "doctor", Kind: "skill"},
		{Name: "foo", Kind: "command", Source: ".sxh"}, {Name: "deep-research", Kind: "command", Source: "workflow"}, {Name: "srv:p", Kind: "mcp_prompt"}}}
	got := skillNames(d)
	if len(got) != 3 || !got["dataviz"] || !got["mine"] || !got["foo"] {
		t.Fatalf("names %v", got)
	}
}

// Claude Code 2.1.358, live (OWN-122): a failed install of the editor
// extension is on the notifications row ("couldn't install IDE extension
// · /status for details") and in /status's IDE row.
func TestIDEInstallFailureIsInStatus(t *testing.T) {
	f, _ := ideFixture(t, false)
	ideDirs = func() []string { return []string{t.TempDir()} }
	ideRunning = func() []ide.Running { return []ide.Running{{Key: "vscode", Name: "VS Code"}} }
	fail := "Command failed with ENOENT: code --force --install-extension anthropic.claude-code\nExecutable not found in $PATH: \"code\""
	ideInstall = func(context.Context, string) (ide.InstallResult, error) { return ide.InstallResult{}, errors.New(fail) }
	f.command("/ide")
	wantRecord(t, f, "ide", "", "Couldn't install the sxh extension in VS Code:\n"+fail+
		"\nTo install it yourself, see https://code.claude.com/docs/en/vs-code#install-the-extension", "", false)
	if got := f.toastText(); got != "couldn't install IDE extension · /status for details" {
		t.Fatalf("notice %q", got)
	}
	var row string
	for _, r := range f.m.statusRows(&statusExtra{}) {
		if r[0] == "IDE" {
			row = r[1]
		}
	}
	if !strings.HasPrefix(row, "✘ Couldn't install the sxh extension in VS Code: Command failed with ENOENT: code --force") {
		t.Fatalf("IDE row %q", row)
	}
}

// Claude Code 2.1.358, live (OWN-122): after /model nonsense on
// Anthropic's API the notifications row shows "● high · /effort": an
// unknown model is sent effort high.
func TestEffortNoticeOfAnUnknownModel(t *testing.T) {
	f := cfgFixture(t, nil, nil)
	// The catalogue does not list the session's model.
	state.SetModelCatalog(f.m.s, []state.ModelInfo{{Provider: "anthropic", Model: "opus", Resolved: "claude-opus-5-6", SupportsEffort: true}}, "", "")
	provider, _ := state.EffectiveModel(f.m.s)
	richUI(f.m).anthropicWire = map[string]bool{provider: true}
	if level, ok := f.m.appliedEffort(); !ok || level != "high" {
		t.Fatalf("applied effort %q %v", level, ok)
	}
	richUI(f.m).anthropicWire = nil // another kind of provider: nothing is said
	if _, ok := f.m.appliedEffort(); ok {
		t.Fatal("an unknown model of another provider has an effort")
	}
}
