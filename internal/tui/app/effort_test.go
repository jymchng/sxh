package app

import (
	tea "charm.land/bubbletea/v2"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/state"
)

func (f *fixture) effortChanged(level string) {
	f.emit(f.ev("session.config_changed", map[string]any{"changed": map[string]any{"effort": level}, "by": "cli"}))
}

// assistantReply adds an assistant message and its usage (a warm cache
// for the cache-miss question).
func (f *fixture) assistantReply(id, turn string, seq int64, out int64) {
	ev := f.ev("message.created", map[string]any{"item_id": id, "type": state.ItemAssistant})
	ev.Item = item(id, turn, state.ItemAssistant, seq, map[string]any{"text": "ok"})
	f.emit(ev)
	f.emit(f.ev("usage.recorded", map[string]any{"turn_id": turn, "provider": "gateway", "model": "gpt-6-luna", "input_tokens": 100, "output_tokens": out}))
}

// KEY-15: shift+down and shift+up step the session's effort one level
// (session.configure effort, never saved); a step up stops below max
// with Claude Code's notice.
func TestEffortStepKeys(t *testing.T) {
	f := modelFixture(t)
	f.key("shift+down")
	if ch := configureChanges(t, f.link); ch["effort"] != "medium" {
		t.Fatalf("shift+down: %v", ch)
	}
	f.effortChanged("xhigh")
	f.key("shift+up")
	if n := len(f.link.CallsTo("session.configure")); n != 1 {
		t.Fatalf("stepped to max: %d calls", n)
	}
	if got := f.toastText(); got != "shift+up stops below max · /effort max to set it" {
		t.Fatalf("toast %q", got)
	}
	f.key("ctrl+x")
	f.key("-")
	if ch := configureChanges(t, f.link); ch["effort"] != "high" {
		t.Fatalf("ctrl+x -: %v", ch)
	}
}

// REND-23: the effort notice "<glyph> <level> · /effort" shows on the
// notifications row at start and when the level changes; the composer
// rule carries it while the level is not the model's default.
func TestEffortNoticeAndRule(t *testing.T) {
	f := modelFixture(t)
	f.advance(0)
	if got := f.toastText(); got != "● high · /effort" {
		t.Fatalf("start notice %q", got)
	}
	f.effortChanged("medium")
	f.advance(0)
	if got := f.toastText(); got != "◐ medium · /effort" {
		t.Fatalf("change notice %q", got)
	}
	f.advance(11 * time.Second)
	if !strings.Contains(f.screen(), "◐ medium · /effort") {
		t.Fatalf("rule label missing:\n%s", f.screen())
	}
}

// SESS-22, CMD-06: a change of effort while the prompt cache may be warm
// asks Claude Code's question; No keeps the level, Yes applies it and
// the next change in the same stretch does not ask again.
func TestEffortCacheMissConfirm(t *testing.T) {
	f := modelFixture(t)
	f.assistantReply("a1", "t1", 2, 50)
	f.command("/effort low")
	f.mustContain("Change effort level?", "Your next response will be slower and use more tokens",
		"This conversation is cached for the current effort level. Switching to low", "Yes, switch to low", "No, go back")
	if n := len(f.link.CallsTo("session.configure")); n != 0 {
		t.Fatalf("configured before the answer: %d", n)
	}
	f.key("down")
	f.key("enter")
	if n := len(f.link.CallsTo("session.configure")); n != 0 {
		t.Fatalf("No applied the level: %d", n)
	}
	f.command("/effort low")
	f.key("enter")
	if ch := configureChanges(t, f.link); ch["effort"] != "low" {
		t.Fatalf("yes: %v", ch)
	}
	f.command("/effort medium")
	if ch := configureChanges(t, f.link); ch["effort"] != "medium" {
		t.Fatalf("asked twice in one stretch: %v (top %q)", ch, f.topID())
	}
	// An old reply: the cache has expired, nothing is asked.
	g := modelFixture(t)
	g.assistantReply("a1", "t1", 2, 50)
	g.advance(6 * time.Minute)
	g.command("/effort low")
	if ch := configureChanges(t, g.link); ch["effort"] != "low" {
		t.Fatalf("cold cache asked: %v", ch)
	}
	// SESS-22: the daemon's prompt-cache state decides when it reports
	// one (state.CacheMissNeedsConfirm): a recent reply with a cache it
	// calls cold does not ask; a warm one asks.
	h := modelFixture(t)
	h.assistantReply("a1", "t1", 2, 50)
	past := h.m.serverNow().Add(-time.Second).Unix()
	h.m.s.SetExt(state.ExtPromptCache, &state.PromptCache{CachingObserved: true, ExpiresAt: &past})
	h.command("/effort low")
	if ch := configureChanges(t, h.link); ch["effort"] != "low" {
		t.Fatalf("a cache the daemon reports cold asked: %v", ch)
	}
	k := modelFixture(t)
	k.assistantReply("a1", "t1", 2, 50)
	k.advance(20 * time.Minute) // past the 5 minute estimate
	future := k.m.serverNow().Add(30 * time.Minute).Unix()
	k.m.s.SetExt(state.ExtPromptCache, &state.PromptCache{CachingObserved: true, ExpiresAt: &future})
	k.command("/effort low")
	k.mustContain("Change effort level?")
}

// CMD-110: /clear shows no effort notice when the level did not change
// (Claude Code 2.1.341, live: cc-clear-screen), even though the new
// session's model list arrives after the swap.
func TestClearShowsNoEffortNotice(t *testing.T) {
	f := modelFixture(t)
	f.advance(0)
	f.advance(11 * time.Second)
	if got := f.toastText(); got != "" {
		t.Fatalf("start notice still up: %q", got)
	}
	snap := f.link.Snap
	snap.Session.ID = "ses-2"
	f.link.Snap = snap
	// The new session's model list comes after a few frames, as it does
	// against sxh-daemon: the frames before it must not forget the level
	// shown, or the list's arrival reads as a change.
	f.link.Handle("model.list", func(any) (any, error) { return nil, errors.New("not yet") })
	f.command("/clear")
	if f.m.s.ID() != "ses-2" {
		t.Fatalf("attached %q", f.m.s.ID())
	}
	for i := 0; i < 3; i++ {
		f.advance(100 * time.Millisecond)
	}
	if state.ModelCatalog(f.m.s) != nil {
		t.Fatal("the model list arrived early")
	}
	scriptModels(f.link)
	f.run(f.m.loadModels(nil), 0)
	if state.ModelCatalog(f.m.s) == nil {
		t.Fatal("no model list")
	}
	for i := 0; i < 3; i++ {
		f.advance(100 * time.Millisecond)
	}
	if got := f.toastText(); got != "" {
		t.Fatalf("notice after /clear: %q", got)
	}
}

// The done row's "· 1 shell still running" goes once a user record
// follows the turn (`/effort`, a prompt), not after a system record
// (`/color`): Claude Code 2.1.341, live (bg-shell-group.txt).
func TestStillRunningGoesAfterUserRecord(t *testing.T) {
	f := tui5Fixture(t)
	backgroundShell(f)
	f.has("1 shell, 1 monitor still running")
	f.emit(localCommandEvent(f, "it-9", "color", "blue", "Session color set to: blue", "system"))
	f.has("1 shell, 1 monitor still running")
	f.emit(localCommandEvent(f, "it-10", "effort", "high", "Set effort level to high", ""))
	f.lacks("still running")
}

// localCommandEvent is a local command record landing now (display ""
// is a user record, "system" a system one).
func localCommandEvent(f *fixture, id, command, args, stdout, display string) state.Event {
	f.advance(time.Second)
	ev := f.ev("message.created", map[string]any{"item_id": id, "turn_id": "", "type": ItemLocalCommand})
	c := map[string]any{"command": command, "args": args, "stdout": stdout}
	if display != "" {
		c["display"] = display
	}
	ev.Item = item(id, "", ItemLocalCommand, 20, c)
	ev.Item.CreatedAt = f.clock.Now()
	return ev
}

// The agents view names the model model.list reported before any turn
// names one (a new or cleared session): Claude Code 2.1.341 shows
// "New sessions: Opus 5.5" then (k3-hub-after.txt), not a placeholder.
func TestHubNamesListedModelBeforeATurn(t *testing.T) {
	f := modelFixture(t)
	f.link.Respond("session.overview", map[string]any{"sessions": []any{}})
	// A /clear's new session whose config names no model yet.
	snap := f.link.Snap
	snap.Session.ID = "ses-2"
	snap.Session.Config = map[string]string{}
	f.link.Snap = snap
	f.command("/clear")
	if f.m.s.ID() != "ses-2" || f.m.s.Model() != "" {
		t.Fatalf("attached %q on %q", f.m.s.ID(), f.m.s.Model())
	}
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	f.m.openHub(false)
	f.advance(0)
	f.has("New sessions: gpt-6-luna · ")
	f.lacks("default model")
}

// HUB-10: the agents view's /model takes a Claude Code family alias the
// catalogue does not list (the daemon resolves it) and names the model
// with its Claude Code default effort (live: `New sessions: Sonnet 5.5 ·
// medium effort`); an unknown name is refused in Claude Code's words.
func TestHubModelAliasHeader(t *testing.T) {
	f := modelFixture(t)
	f.link.Respond("session.overview", map[string]any{"sessions": []any{}})
	f.send(tea.WindowSizeMsg{Width: 140, Height: 40})
	f.m.openHub(false)
	f.advance(0)
	f.has("New sessions: gpt-6-luna · high effort")
	f.typeText("/model sonnet")
	f.key("enter")
	f.has("New sessions: Sonnet 5.6 · medium effort", "Model set to sonnet for new sessions from this window (not saved)")
	f.typeText("/model claude-opus-5-5")
	f.key("enter")
	f.has("New sessions: Opus 5.5 · high effort")
	f.typeText("/model nonesuch")
	f.key("enter")
	f.has("Unknown model 'nonesuch'. Type /model  to see options")
}

// TestTypedModelCacheMissConfirm (CMD-06): a typed `/model <name>` that
// changes the model while the prompt cache is warm asks `Switch model?`
// first, as Claude Code's typed route does (JIe kind "model"). "No, go
// back" keeps the model with the system line "Kept model as `X`"; the
// model in use and a cold cache ask nothing.
func TestTypedModelCacheMissConfirm(t *testing.T) {
	f := modelFixture(t)
	f.assistantReply("a1", "t1", 2, 50)
	f.command("/model claude-opus-5-5")
	f.mustContain("Switch model?", "Your next response will be slower and use more tokens",
		"This conversation is cached for the current model. Switching to", "1. Yes, switch to", "2. No, go back")
	if n := len(f.link.CallsTo("session.configure")); n != 0 {
		t.Fatalf("configured before the answer: %d", n)
	}
	f.key("down")
	f.key("enter")
	if n := len(f.link.CallsTo("session.configure")); n != 0 {
		t.Fatalf("No switched the model: %d", n)
	}
	if f.toastText() != "Kept model as gpt-6-luna" {
		t.Fatalf("No, go back: toast %q", f.toastText())
	}
	f.command("/model claude-opus-5-5")
	f.key("enter")
	if ch := configureChanges(t, f.link); ch["model"] != "claude-opus-5-5" {
		t.Fatalf("yes: %v", ch)
	}

	// The model in use: nothing to lose, nothing asked.
	g := modelFixture(t)
	g.assistantReply("a1", "t1", 2, 50)
	g.command("/model gpt-6-luna")
	if g.topID() == cacheMissID {
		t.Fatalf("the model in use asked:\n%s", g.screen())
	}
	// A cold cache does not ask.
	h := modelFixture(t)
	h.assistantReply("a1", "t1", 2, 50)
	h.advance(6 * time.Minute)
	h.command("/model claude-opus-5-5")
	if ch := configureChanges(t, h.link); ch["model"] != "claude-opus-5-5" {
		t.Fatalf("cold cache asked: %v", ch)
	}
}

// TestHeaderNamesEffortSwitch: with SXH_HEADER_EFFORT (Claude Code's
// tengu_eager_garden) the header names the level in use although none is
// set, the start shows no effort notice, and a change shows it as before
// (docs/cc-parity/captures/cc-2.1.358/flags/header-effort.txt).
func TestHeaderNamesEffortSwitch(t *testing.T) {
	head := func(f *fixture) string {
		return strings.Join(strings.Split(f.screen(), "\n")[:3], "\n")
	}
	// Off: the notice at the start, no effort words in the header.
	t.Setenv(envHeaderEffort, "")
	f := modelFixture(t)
	f.advance(0)
	if got := f.toastText(); got != "● high · /effort" || strings.Contains(head(f), "effort") {
		t.Fatalf("switch off: notice %q, header:\n%s", got, head(f))
	}
	t.Setenv(envHeaderEffort, "1")
	f = modelFixture(t)
	f.advance(0)
	if got := f.toastText(); got != "" {
		t.Fatalf("start notice %q, want none", got)
	}
	if !strings.Contains(head(f), " with high effort · API Usage Billing") {
		t.Fatalf("header does not name the level in use:\n%s", head(f))
	}
	f.effortChanged("medium")
	f.advance(0)
	if got := f.toastText(); got != "◐ medium · /effort" {
		t.Fatalf("change notice %q", got)
	}
	if !strings.Contains(head(f), " with medium effort · API Usage Billing") {
		t.Fatalf("header after the change:\n%s", head(f))
	}
}

// TestHelpEffortKeysHintSwitch: the ? panel lists "shift+↑/↓ to change
// effort" only with SXH_HELP_EFFORT_KEYS (Claude Code's
// tengu_velvety_kay), between "to cycle modes" and "to see full
// transcript" as there.
func TestHelpEffortKeysHintSwitch(t *testing.T) {
	const hint = "shift+↑/↓ to change effort"
	entries := func() []string {
		f := newFixtureWith(t, fixtureOpts{})
		f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
		return dialogs.ShortcutEntries(f.m.env())
	}
	t.Setenv(envHelpEffortKeys, "")
	if es := entries(); slices.ContainsFunc(es, func(e string) bool { return strings.Contains(e, "to change effort") }) {
		t.Fatalf("hint listed without the switch: %q", es)
	}
	t.Setenv(envHelpEffortKeys, "1")
	es := entries()
	i := slices.Index(es, hint)
	if i < 1 || i+1 >= len(es) || !strings.HasSuffix(es[i-1], "to cycle modes") || !strings.HasSuffix(es[i+1], "to see full transcript") {
		t.Fatalf("hint at %d of %q", i, es)
	}
}
