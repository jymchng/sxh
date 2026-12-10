package app

import (
	"strings"
	"sync"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/prefs"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// teamEvent is the daemon's team.updated of the lead ses-1.
func teamEvent(f *fixture, members ...map[string]any) state.Event {
	all := append([]map[string]any{{"name": "team-lead", "session_id": "ses-1"}}, members...)
	list := make([]any, len(all))
	for i, m := range all {
		list[i] = m
	}
	return f.ev("team.updated", map[string]any{"team_name": "session-ses1", "lead_session_id": "ses-1", "members": list})
}

// fakeTmux records the tmux calls of the teammate panes.
func fakeTmux(t *testing.T) *[]string {
	var mu sync.Mutex
	calls := &[]string{}
	n := 0
	old, oldExe := tmuxRun, selfExe
	tmuxRun = func(args ...string) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		*calls = append(*calls, strings.Join(args, " "))
		if args[0] == "split-window" {
			n++
			return "%" + string(rune('0'+n)), nil
		}
		return "", nil
	}
	selfExe = func() string { return "/bin/sxh" }
	t.Cleanup(func() { tmuxRun, selfExe = old, oldExe })
	return calls
}

// teammateMode (Claude Code 2.1.339; unset is in-process): inside tmux, "auto" gives each
// teammate a pane running `sxh attach <session>`, split as Claude Code
// splits; a teammate leaving closes its pane; the /config row shows
// while the session has agent teams.
func TestTeammatePanes(t *testing.T) {
	t.Setenv("TMUX", "/tmp/tmux-1/default,1,0")
	t.Setenv("TMUX_PANE", "%0")
	t.Setenv("CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS", "")
	t.Setenv("SXH_EXPERIMENTAL_AGENT_TEAMS", "")
	calls := fakeTmux(t)
	f := cfgFixture(t, map[string]string{"settings.json": `{"teammateMode": "auto"}`}, nil)
	if agentTeamsOn(f.m) {
		t.Fatal("agent teams on without a team")
	}
	f.emit(teamEvent(f, map[string]any{"name": "researcher", "color": "blue", "session_id": "ses-t1"}))
	f.emit(teamEvent(f, map[string]any{"name": "researcher", "color": "blue", "session_id": "ses-t1"},
		map[string]any{"name": "tester", "color": "green", "session_id": "ses-t2"}))
	want := []string{
		"split-window -d -t %0 -h -l 70% -P -F #{pane_id} -- /bin/sxh attach ses-t1",
		"select-pane -t %1 -T researcher",
		"set-option -p -t %1 pane-border-style fg=blue",
		"set-option -p -t %1 pane-active-border-style fg=blue",
		"split-window -d -t %1 -v -P -F #{pane_id} -- /bin/sxh attach ses-t2",
		"select-pane -t %2 -T tester",
		"set-option -p -t %2 pane-border-style fg=green",
		"set-option -p -t %2 pane-active-border-style fg=green",
	}
	if strings.Join(*calls, "\n") != strings.Join(want, "\n") {
		t.Fatalf("tmux calls:\n%s\nwant:\n%s", strings.Join(*calls, "\n"), strings.Join(want, "\n"))
	}
	*calls = nil
	f.emit(teamEvent(f, map[string]any{"name": "tester", "color": "green", "session_id": "ses-t2"}))
	if strings.Join(*calls, "\n") != "kill-pane -t %1" {
		t.Fatalf("leaving teammate: %q", *calls)
	}
	if !agentTeamsOn(f.m) {
		t.Fatal("a team.updated turns agent teams on")
	}
	f.command("/config teammateMode=in-process")
	if got := f.m.prefs.String(prefs.TeammateMode); got != "in-process" {
		t.Fatalf("teammateMode = %q (toast %q)", got, f.toastText())
	}
	*calls = nil
	f.emit(teamEvent(f, map[string]any{"name": "tester", "color": "green", "session_id": "ses-t2"},
		map[string]any{"name": "third", "session_id": "ses-t3"}))
	if len(*calls) != 0 {
		t.Fatalf("in-process opened a pane: %q", *calls)
	}
}

// "tmux" outside tmux runs the teammate in this session with Claude
// Code's fallback notice.
func TestTeammatePaneFallback(t *testing.T) {
	t.Setenv("TMUX", "")
	t.Setenv("TMUX_PANE", "")
	calls := fakeTmux(t)
	f := cfgFixture(t, map[string]string{"settings.json": `{"teammateMode": "tmux"}`}, nil)
	f.emit(teamEvent(f, map[string]any{"name": "researcher", "session_id": "ses-t1"}))
	if len(*calls) != 0 {
		t.Fatalf("tmux called outside tmux: %q", *calls)
	}
	if got := f.toastText(); !strings.HasPrefix(got, "couldn't open a teammate pane, so the teammate is running in this session instead.") {
		t.Fatalf("toast %q", got)
	}
}

// --teammate-mode overrides the teammateMode setting for the process,
// and /config names the override: "Teammate mode [overridden: tmux]"
// (Claude Code 2.1.339).
func TestTeammateModeOverride(t *testing.T) {
	t.Setenv("TMUX", "")
	t.Setenv("TMUX_PANE", "")
	old := teammateModeArgs
	teammateModeArgs = func() []string { return []string{"--teammate-mode", "tmux"} }
	t.Cleanup(func() { teammateModeArgs = old })
	calls := fakeTmux(t)
	f := cfgFixture(t, map[string]string{"settings.json": `{"teammateMode": "in-process"}`}, nil)
	f.emit(teamEvent(f, map[string]any{"name": "researcher", "session_id": "ses-t1"}))
	if len(*calls) != 0 || !strings.HasPrefix(f.toastText(), "couldn't open a teammate pane") {
		t.Fatalf("the override was not applied: calls %q toast %q", *calls, f.toastText())
	}
	f.command("/config")
	f.typeText("teammate")
	f.mustContain("Teammate mode [overridden: tmux]")
	teammateModeArgs = func() []string { return []string{"--teammate-mode=bogus"} }
	if o := teammateModeOverride(); o != "" {
		t.Fatalf("an invalid value overrides: %q", o)
	}
}
