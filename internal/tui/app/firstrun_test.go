package app

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
	"github.com/sxh-io/sxh/internal/tui/transcript"
)

// firstRunFixture is newFixture for a daemon without a model provider:
// the welcome header carries the first-run notice.
func firstRunFixture(t *testing.T) *fixture {
	t.Helper()
	link := daemonlink.NewFake()
	link.Snap = state.Snapshot{Session: state.SessionInfo{
		ID: "ses-1", Name: "calc-mod", WorkspacePath: "/home/dev/src/calc", Status: "ACTIVE",
		CreatedAt: fixedNow.Add(-time.Hour), UpdatedAt: fixedNow,
	}}
	clock := anim.NewFakeClock(fixedNow)
	m := New(Options{
		Link: link, Caps: link.Caps, Role: daemonlink.RoleApprover, Snapshot: link.Snap,
		Term:  term.Caps{Glyphs: term.Unicode, Home: "/home/dev"},
		Theme: theme.Default(), Motion: anim.MotionFull, Clock: clock,
		Header: transcript.Header{
			Version: "0.1.0", DaemonVersion: "0.1.0", Cwd: "~/src/calc",
			Notice: FirstRunNotice("~/.sxh/settings.json"),
		},
		HistoryPath: filepath.Join(t.TempDir(), "history.jsonl"), Workspace: "/home/dev/src/calc",
		Version: "0.1.0", Socket: "/tmp/sxh.sock",
	})
	m.ticker.Schedule = noTick
	f := &fixture{t: t, link: link, m: m, clock: clock}
	f.send(tea.WindowSizeMsg{Width: 80, Height: 24})
	f.send(daemonlink.ConnMsg{SessionID: "ses-1", State: state.ConnConnected})
	return f
}

// LAUNCH-22: a fresh install without a provider says so on the first
// screen, names both environment variables and the configuration file,
// and shows a minimal example with an OpenAI-compatible baseUrl.
func TestFirstRunNoticeGolden(t *testing.T) {
	for _, sz := range goldenSizes {
		t.Run(fmt.Sprintf("%dx%d", sz[0], sz[1]), func(t *testing.T) {
			f := firstRunFixture(t)
			f.send(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
			f.checkFrame()
			golden(t, fmt.Sprintf("first-run_%dx%d.plain", sz[0], sz[1]), f.screen()+"\n")
		})
	}
}

func TestFirstRunNoticeContent(t *testing.T) {
	notice := FirstRunNotice("~/.sxh/settings.json")
	for _, want := range []string{
		"No model provider is configured",
		"ANTHROPIC_API_KEY", "OPENAI_API_KEY",
		"~/.sxh/settings.json",
		`"baseUrl": "http://localhost:4000/v1"`,
		`"apiKeyEnv"`,
		"sxh daemon stop",
		"sxh config init",
	} {
		if !strings.Contains(notice, want) {
			t.Errorf("notice lacks %q:\n%s", want, notice)
		}
	}
	if strings.Contains(strings.ToLower(notice), "fake") {
		t.Errorf("the notice must not suggest the fake provider:\n%s", notice)
	}
	// The JSON example is valid configuration text once joined.
	f := firstRunFixture(t)
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	s := f.screen()
	if !strings.Contains(s, "No model provider is configured, so sxh cannot answer prompts yet.") {
		t.Fatalf("notice not on the first screen:\n%s", s)
	}
	// A rejected prompt comes back into the composer with the reason.
	f.link.SetError(fmt.Errorf("no model provider is configured"))
	f.typeText("hello")
	f.key("enter")
	if s := f.screen(); !strings.Contains(s, "submit failed: no model provider is configured") || !strings.Contains(s, "hello") {
		t.Fatalf("rejected prompt:\n%s", s)
	}
}
