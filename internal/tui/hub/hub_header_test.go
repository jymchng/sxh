package hub

import (
	"strings"
	"testing"
	"time"
)

// headerOptions resolves models as an Anthropic catalogue would: opus is
// the default, Opus and Sonnet take effort (medium by default), the
// fast model none.
func headerOptions() Options {
	names := map[string]string{"claude-opus-5-5": "Opus 5.5", "opus": "Opus 5.5", "sonnet": "Sonnet 5.5", "fast": "Fast 1"}
	return Options{
		Workspace: "/home/dev/src/calculator-service/backend", Model: "claude-opus-5-5", Version: "0.1.83", DaemonVersion: "0.1.83",
		ModelName: func(m string) (string, bool) { n, ok := names[m]; return n, ok },
		EffortFor: func(m string) string {
			if m == "fast" {
				return ""
			}
			return "medium"
		},
	}
}

// HUB-10, HUB-16: the agents view header is Claude Code 2.1.341's (live,
// captures cc-2.1.341/slash-a-l/hub-header.txt): the logo beside the
// product and version, `New sessions: <model> · <effort> effort ·
// <cwd>` and the counts; the workspace takes its own row when it does
// not fit beside the line; below 70 columns no logo; when the list needs
// the rows only the counts; the screen's first row stays empty (live,
// hub-footer-menu.txt).
func TestHubHeaderAsClaudeCode(t *testing.T) {
	h, e := newHub(headerOptions())
	h.SetOverview(nil, "", t0, false)
	out := plain(h.View(e, 140, 40))
	lines := strings.Split(out, "\n")
	for i, want := range []string{
		"",
		"▄▀▀▀ ▀▄ ▄▀ █     sxh v0.1.83 · sxh-daemon v0.1.83",
		" ▀▀▄   █   █▀▀▄  New sessions: Opus 5.5 · medium effort · /home/dev/src/calculator-service/backend",
		"▀▀▀  ▄▀ ▀▄ ▀  ▀  nothing running · refreshing every 2s",
	} {
		if i >= len(lines) || strings.TrimRight(lines[i], " ") != want {
			t.Fatalf("line %d: want %q\n%s", i, want, out)
		}
	}
	if strings.Contains(out, "new worktree") || strings.Contains(out, "new: ") {
		t.Fatalf("sxh's old defaults line:\n%s", out)
	}
	// 80 columns: the workspace on its own row under the logo.
	out = plain(h.View(e, 80, 24))
	if !strings.Contains(out, "█▀▀▄  New sessions: Opus 5.5 · medium effort\n") || !strings.Contains(out, "▀  ▀  /home/dev/src/calculator-service/backend\n") {
		t.Fatalf("80x24:\n%s", out)
	}
	// Below 70 columns no logo.
	out = plain(h.View(e, 60, 20))
	if !strings.HasPrefix(out, "\nsxh v0.1.83 · sxh-daemon v0.1.83\nNew sessions: Opus 5.5 · medium effort\n/home/dev/src/calculator-service/backend\n") {
		t.Fatalf("60x20:\n%s", out)
	}
	// Narrower: `Opus 5.5 · medium effort`, then `Opus 5.5`.
	if got := h.newSessionsText(" · ", 30); got != "Opus 5.5 · medium effort" {
		t.Fatalf("30 columns: %q", got)
	}
	if got := h.newSessionsText(" · ", 12); got != "Opus 5.5" {
		t.Fatalf("12 columns: %q", got)
	}
	// Few rows: the counts line only.
	out = plain(h.View(e, 100, 14))
	if !strings.HasPrefix(out, "\nnothing running") || strings.Contains(out, "New sessions") {
		t.Fatalf("100x14:\n%s", out)
	}
}

// HUB-10: /model and /effort in the agents view set what new sessions
// start with, in Claude Code 2.1.341's words; the header follows.
func TestHubModelEffortCommands(t *testing.T) {
	h, e := newHub(headerOptions())
	h.SetOverview(nil, "", t0, false)
	run := func(cmd, notice, header string) {
		t.Helper()
		typeIn(h, e, cmd)
		kx(h, e, "enter")
		if got := h.Notice(h.now); got != notice {
			t.Fatalf("%s: notice %q, want %q", cmd, got, notice)
		}
		if out := plain(h.View(e, 140, 40)); !strings.Contains(out, header) {
			t.Fatalf("%s: header lacks %q:\n%s", cmd, header, out)
		}
		h.now = h.now.Add(10 * time.Second)
		h.in.SetValue("")
	}
	run("/effort low", "Effort set to low for new sessions from this window (not saved)", "New sessions: Opus 5.5 · low effort ·")
	run("/effort xhigh", "Effort set to xhigh for new sessions from this window (not saved)", "New sessions: Opus 5.5 · xhigh effort ·")
	run("/effort default", "Effort for new sessions reset to medium", "New sessions: Opus 5.5 · medium effort ·")
	typeIn(h, e, "/effort bogus")
	kx(h, e, "enter")
	if got := h.in.Value(); got != "/effort bogus" {
		t.Fatalf("the typed command did not stay: %q", got)
	}
	h.in.SetValue("")
	run("/model sonnet", "Model set to sonnet for new sessions from this window (not saved)", "New sessions: Sonnet 5.5 · medium effort ·")
	run("/model fast", "Model set to fast for new sessions from this window (not saved)", "New sessions: Fast 1 · /home/dev/src/calculator-service/backend")
	run("/model bogus", "Unknown model 'bogus'. Type /model  to see options", "New sessions: Fast 1 ·")
	run("/model default", "Model for new sessions reset to Opus 5.5", "New sessions: Opus 5.5 · medium effort ·")
	if d := h.Defaults(); d.Model != "" || d.Effort != "" {
		t.Fatalf("defaults %+v", d)
	}
	h.o.Ultracode = true
	if out := plain(h.View(e, 140, 40)); !strings.Contains(out, "New sessions: Opus 5.5 · medium effort · ultracode · /home/dev/src/calculator-service/backend") {
		t.Fatalf("ultracode:\n%s", out)
	}
}

// HUB-10: /model, /effort and /fast without an argument open Claude Code
// 2.1.341's picker over the input and footer: `Effort`, `for new
// sessions from this window · not saved`, the cursor on the current
// value, `default · Reset to configured default` last; Enter applies
// the row as the typed command would, Esc closes it.
func TestHubPickers(t *testing.T) {
	o := headerOptions()
	o.Models = []PickModel{{Name: "opus", Detail: "Opus 5.5 · Best for everyday, complex tasks · $4/$20 per Mtok"}, {Name: "sonnet", Detail: "Sonnet 5.5 · Efficient for routine tasks · $2/$10 per Mtok"}}
	o.CanFast, o.Fast = true, "off"
	h, e := newHub(o)
	h.SetOverview(nil, "", t0, false)
	typeIn(h, e, "/effort")
	kx(h, e, "enter")
	out := plain(h.View(e, 100, 30))
	for _, want := range []string{"│ Effort ", "│ for new sessions from this window · not saved ", "│   low ", "│ ❯ medium ", "│   default · Reset to configured default ", "│ ↑/↓ to navigate · enter to select · esc to close ", "╰────"} {
		if !strings.Contains(out, want) {
			t.Fatalf("effort picker lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "describe a task") {
		t.Fatalf("the input stays under the picker:\n%s", out)
	}
	kx(h, e, "down")
	kx(h, e, "enter")
	if h.pick != nil || h.Defaults().Effort != "high" || h.Notice(h.now) != "Effort set to high for new sessions from this window (not saved)" {
		t.Fatalf("pick high: %+v %q", h.Defaults(), h.Notice(h.now))
	}
	typeIn(h, e, "/model")
	kx(h, e, "enter")
	out = plain(h.View(e, 100, 30))
	if !strings.Contains(out, "│ ❯ opus · Opus 5.5 · Best for everyday, complex tasks · $4/$20 per Mtok") || !strings.Contains(out, "│   sonnet · Sonnet 5.5") {
		t.Fatalf("model picker:\n%s", out)
	}
	kx(h, e, "esc")
	if h.pick != nil || h.Defaults().Model != "" {
		t.Fatalf("esc: %+v", h.Defaults())
	}
	typeIn(h, e, "/fast")
	kx(h, e, "enter")
	if out := plain(h.View(e, 100, 30)); !strings.Contains(out, "│ Fast mode ") || !strings.Contains(out, "│ ❯ off ") {
		t.Fatalf("fast picker:\n%s", out)
	}
	kx(h, e, "up")
	kx(h, e, "enter")
	if h.Defaults().Fast != "on" || h.Notice(h.now) != "Fast mode on for new sessions from this window (not saved)" {
		t.Fatalf("fast on: %+v %q", h.Defaults(), h.Notice(h.now))
	}
	typeIn(h, e, "run the build")
	if m, ok := kx(h, e, "enter").(DispatchIntent); !ok || m.Fast != "on" || m.Effort != "high" {
		t.Fatalf("dispatch %#v", m)
	}
}
