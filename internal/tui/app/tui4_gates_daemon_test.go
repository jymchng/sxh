package app

import (
	"sort"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers/fake"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// The TUI-4 gates against a real in-process sxh-daemon: sxh-daemon's feature strings
// differ from several gate names (context_accounting, session_rewind,
// session_fork, session_export, tool_output_stream, custom_commands,
// effort for per-turn effort), so each gate must open on what the daemon
// really advertises, not only on a FakeLink that lists the gate name.

// tui4Gates are the gates the TUI-4 surfaces check, with the daemon
// methods that implement each.
var tui4Gates = map[daemonlink.Gate][]string{
	daemonlink.GateModelSwitch:      {"model.list"},
	daemonlink.GateEffort:           {"session.configure"},
	daemonlink.GateTurnEffort:       {"turn.submit"},
	daemonlink.GateSettings:         {"settings.get"},
	daemonlink.GateSessionConfigure: {"session.configure"},
	daemonlink.GateUsage:            {"session.usage"},
	daemonlink.GateRuntimeUsage:     {"runtime.usage"},
	daemonlink.GateCompaction:       {"session.compact"},
	daemonlink.GateContext:          {"session.context"},
	daemonlink.GateRewind:           {"session.rewind"},
	daemonlink.GateCheckpoints:      {"session.checkpoints"},
	daemonlink.GateUnrewind:         {"session.unrewind"},
	daemonlink.GateFileSnapshots:    {"session.rewind"},
	daemonlink.GateFork:             {"session.fork"},
	daemonlink.GateExport:           {"session.export"},
	daemonlink.GateSideQuery:        {"session.side_query"},
	daemonlink.GateChanges:          {"session.changes"},
	daemonlink.GateRename:           {"session.update"},
	daemonlink.GateSessionList:      {"session.list"},
	daemonlink.GateGit:              {"workspace.git_diff"},
	daemonlink.GateGitStatus:        {"workspace.git_status"},
	daemonlink.GateInstructions:     {"instructions.list"},
	daemonlink.GateMemory:           {"memory.list"},
	daemonlink.GateMemoryView:       {"instructions.list", "memory.list"},
	daemonlink.GateInitPrompt:       {"instructions.init_prompt"},
	daemonlink.GateRemember:         {"memory.remember"},
	daemonlink.GateOutputStyles:     {"output_style.list"},
	daemonlink.GateRoots:            {"session.add_dir"},
	daemonlink.GateMCP:              {"mcp.list"},
	daemonlink.GateHooks:            {"hooks.list"},
	daemonlink.GateSkills:           {"skills.list"},
	daemonlink.GateCommands:         {"commands.list"},
	daemonlink.GatePlugins:          {"plugin.list"},
	daemonlink.GateReload:           {"extensions.reload"},
	daemonlink.GateToolOutput:       {"tool.output_tail"},
}

// tui4Commands are the slash commands TUI-4 implements (/doctor is now
// the daemon's bundled skill, CMD-71).
var tui4Commands = []string{
	"add-dir", "branch", "btw", "compact", "config", "context", "copy",
	"diff", "effort", "export", "feedback", "fork", "hooks",
	"init", "mcp", "memory", "model", "output-style", "plugin",
	"release-notes", "reload-plugins", "reload-skills", "remember",
	"remove-dir", "rename", "resume", "rewind", "skills", "status",
	"statusline", "theme", "usage",
}

// Every TUI-4 gate whose method sxh-daemon serves reports open, both on the
// full capabilities and on the advertised feature strings alone (a
// daemon may advertise a feature before listing its methods; the alias
// table is what maps sxh-daemon's names to the gates).
func TestDaemonOpensEveryTUI4Gate(t *testing.T) {
	f := newDaemonFixture(t, nil, nil)
	featuresOnly := daemonlink.CapabilitiesFrom(f.caps.Version, nil, f.caps.FeatureList())
	gates := make([]string, 0, len(tui4Gates))
	for g := range tui4Gates {
		gates = append(gates, string(g))
	}
	sort.Strings(gates)
	for _, name := range gates {
		g := daemonlink.Gate(name)
		served := false
		for _, m := range tui4Gates[g] {
			served = served || f.caps.HasMethod(m)
		}
		if !served {
			t.Errorf("sxh-daemon does not serve %v for gate %s: the table or the daemon changed", tui4Gates[g], g)
			continue
		}
		if !f.caps.Gate(g) {
			t.Errorf("gate %s is closed against sxh-daemon although it serves %v", g, tui4Gates[g])
		}
		// Gates that open only on a method (no sxh-daemon feature names them).
		switch g {
		case daemonlink.GateRename, daemonlink.GateSessionList, daemonlink.GateRuntimeUsage:
			continue
		}
		if !featuresOnly.Gate(g) {
			t.Errorf("gate %s does not open on sxh-daemon's feature strings %v", g, f.caps.FeatureList())
		}
	}
}

// Every TUI-4 command is available against a real sxh-daemon (no dimmed entry
// in the slash menu, no "needs daemon … support" reason).
func TestDaemonTUI4CommandsAreAvailable(t *testing.T) {
	f := newDaemonFixture(t, nil, nil)
	gate := func(s string) bool { return f.caps.Gate(daemonlink.Gate(s)) }
	for _, name := range tui4Commands {
		c, ok := commands.Lookup(name)
		if !ok {
			t.Errorf("/%s is not registered", name)
			continue
		}
		if c.Planned {
			t.Errorf("/%s is still a planned placeholder", name)
		}
		if why := commands.Availability(c, gate); why != "" {
			t.Errorf("/%s unavailable against sxh-daemon: %s", name, why)
		}
	}
}

// ultrathink reaches sxh-daemon as turn.submit{effort: "xhigh"}: the daemon
// stores the per-turn effort as turn metadata (docs/protocol/models.md).
// The session's model must take effort (model.list supports_effort).
func TestDaemonUltrathinkSubmitsXHighEffort(t *testing.T) {
	effortModel := func(c *config.Config) {
		p := c.Providers.Registry["fake"]
		yes := true
		p.Models = []config.ModelConfig{{ID: p.Model, SupportsEffort: &yes}}
		c.Providers.Registry["fake"] = p
	}
	f := newDaemonFixture(t, effortModel, nil)
	f.wait("model.list", func() bool { return len(state.ModelCatalog(f.m.s)) > 0 })
	f.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"Thought hard."}})
	f.command("ultrathink about the design")
	f.wait("the model's reply", func() bool { return strings.Contains(f.screen(), "Thought hard.") })
	type turnList struct {
		Turns []struct {
			Input    string            `json:"input"`
			Metadata map[string]string `json:"metadata"`
		} `json:"turns"`
	}
	var r turnList
	f.rpc("turn.list", nil, &r)
	if len(r.Turns) != 1 || r.Turns[0].Metadata["effort"] != "xhigh" {
		t.Fatalf("turns %+v, want one turn with metadata effort=xhigh", r.Turns)
	}
	// A plain prompt carries no per-turn effort.
	f.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"Plain."}})
	f.command("think about it")
	f.wait("the second reply", func() bool { return strings.Contains(f.screen(), "Plain.") })
	var r2 turnList // fresh: Unmarshal keeps old map entries
	f.rpc("turn.list", nil, &r2)
	if len(r2.Turns) != 2 {
		t.Fatalf("turns %+v, want 2", r2.Turns)
	}
	for _, turn := range r2.Turns {
		if turn.Input == "think about it" && turn.Metadata["effort"] != "" {
			t.Fatalf("plain prompt got effort %q", turn.Metadata["effort"])
		}
	}
}

// model-at-launch: before any turn, the header and the footer name the
// model sxh-daemon reports for the session (model.list's session entry), even
// though session.get has no config.model for a session on the default.
func TestDaemonModelShownAtAttach(t *testing.T) {
	f := newDaemonFixture(t, nil, nil)
	var l struct {
		Session *struct {
			Provider string `json:"provider"`
			Model    string `json:"model"`
		} `json:"session"`
	}
	f.rpc("model.list", nil, &l)
	if l.Session == nil || l.Session.Model == "" {
		t.Fatalf("sxh-daemon reports no session model: %+v", l)
	}
	if got := f.m.s.Info().Config["model"]; got != "" {
		t.Logf("session config names the model %q already", got)
	}
	want := l.Session.Model
	if len(f.m.s.Turns()) != 0 {
		t.Fatal("a turn ran before the check")
	}
	if strings.Contains(f.footerText(), want) {
		t.Fatalf("footer names the model %q (Claude Code shows none there):\n%s", want, f.screen())
	}
	if f.m.o.Header.Model != want {
		t.Fatalf("header model %q, want %q", f.m.o.Header.Model, want)
	}
}

// Against sxh-daemon's default fake model, which takes no effort, ultrathink
// sends no per-turn effort and the word is not coloured.
func TestDaemonUltrathinkNeedsAnEffortModel(t *testing.T) {
	f := newDaemonFixture(t, nil, nil)
	f.wait("model.list", func() bool { return len(state.ModelCatalog(f.m.s)) > 0 })
	if f.m.ultrathinkApplies() {
		t.Fatal("ultrathink applies to a model without effort support")
	}
	f.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"Done."}})
	f.command("ultrathink about the design")
	f.wait("the model's reply", func() bool { return strings.Contains(f.screen(), "Done.") })
	var r struct {
		Turns []struct {
			Metadata map[string]string `json:"metadata"`
		} `json:"turns"`
	}
	f.rpc("turn.list", nil, &r)
	if len(r.Turns) != 1 || r.Turns[0].Metadata["effort"] != "" {
		t.Fatalf("turns %+v, want one turn without a per-turn effort", r.Turns)
	}
}

// /status against sxh-daemon: Claude Code's rows, the setting sources from
// settings.get, and no Features row for what sxh-daemon serves.
func TestDaemonStatus(t *testing.T) {
	f := newDaemonFixture(t, nil, nil)
	f.send(tea.WindowSizeMsg{Width: 140, Height: 60})
	f.command("/status")
	f.wait("the Status tab", func() bool { return strings.Contains(f.screen(), "Auto mode server:") })
	scr := f.screen()
	for _, want := range []string{"Version:", "Session name:", "Session ID:", "Session kind:", "cwd:", "Model:", "Auto mode server:"} {
		if !strings.Contains(scr, want) {
			t.Errorf("no %q:\n%s", want, scr)
		}
	}
	if s := f.m.unavailableFeatures(); s != "" {
		t.Errorf("sxh-daemon lacks features in the Status tab: %s", s)
	}
}
