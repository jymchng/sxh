package host

import (
	"context"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/jsrt"
)

const guardProbeMod = `
export function register(on) {
  on('classic.Stop', ($, e, next) => ({ seen: 'classic' }))
  on('prompt.section', ($, e, next) => ({ seen: 'section' }))
  on('session.append', ($, e, next) => ({ seen: 'append' }))
  on('turn.complete', ($, e, next) => ({ seen: 'turn' }))
}`

func guardHost(t *testing.T, s *sink, g *Guard) *Host {
	t.Helper()
	h := New(Config{Session: SessionInfo{ID: "s1", Cwd: "/w", Surface: "terminal", IsInteractive: true, ConfigDir: t.TempDir()}, Sink: s, Guard: g})
	t.Cleanup(h.Close)
	return h
}

func seen(t *testing.T, h *Host, event string, input map[string]any) string {
	t.Helper()
	r, err := h.Dispatch(context.Background(), Event{Name: event, Input: input,
		Core: func(context.Context, Value) (Value, error) { return jsrt.NewObject("seen", "core"), nil }})
	if err != nil {
		t.Fatalf("%s: %v", event, err)
	}
	return jsrt.StringField(r, "seen")
}

// TestGuardPassesOverUserMods (22:90): with the guard seated, the
// guarded events pass over a person's mod and reach an organization's;
// the other events still reach both. Without the guard every hook runs.
func TestGuardPassesOverUserMods(t *testing.T) {
	cases := []struct {
		event string
		input map[string]any
		over  bool
	}{
		{"classic.Stop", map[string]any{}, true},
		{"prompt.section", map[string]any{}, true},
		{"session.append", map[string]any{"door": "attachment"}, true},
		{"session.append", map[string]any{"door": "hook-context"}, true},
		{"session.append", map[string]any{"door": "plugin"}, false},
		{"turn.complete", map[string]any{}, false},
	}
	for _, guarded := range []bool{false, true} {
		for _, tier := range []Tier{TierUser, TierPrepend} {
			var g *Guard
			if guarded {
				g = &Guard{Why: "this machine has managed settings"}
			}
			s := &sink{}
			h := guardHost(t, s, g)
			spec := writeMod(t, t.TempDir(), "gp", "register.ts", guardProbeMod)
			spec.Tier = tier
			load(t, h, spec)
			for _, c := range cases {
				want := "core"
				if !(guarded && tier == TierUser && c.over) {
					want = map[string]string{"classic.Stop": "classic", "prompt.section": "section", "session.append": "append", "turn.complete": "turn"}[c.event]
				}
				if got := seen(t, h, c.event, c.input); got != want {
					t.Errorf("guard=%v tier=%s %s %v: answered by %q, want %q", guarded, tier, c.event, c.input, got, want)
				}
			}
			note := h.GuardNote(h.Mod("gp"))
			wantNote := ""
			if guarded && tier == TierUser {
				wantNote = "Its hooks on classic.Stop, prompt.section do not run here: where an organization manages sxh, these events pass over the plugins you install"
			}
			if note != wantNote {
				t.Errorf("guard=%v tier=%s note = %q, want %q", guarded, tier, note, wantNote)
			}
		}
	}
}

// TestGuardManagedModsOnly (22:90): allowManagedModsOnly leaves a
// person's mod out with Claude Code's debug lines and no transcript
// row; the organization's and the built-in mods load.
func TestGuardManagedModsOnly(t *testing.T) {
	s := &sink{}
	h := guardHost(t, s, &Guard{ManagedOnly: true})
	dir := t.TempDir()
	user := writeMod(t, dir, "gp", "register.ts", guardProbeMod)
	org := writeMod(t, dir, "orgmod", "register.ts", guardProbeMod)
	org.Tier = TierAppend
	built := writeMod(t, dir, "built", "register.ts", guardProbeMod)
	built.Tier, built.Source = TierBuiltin, SourceBuiltin
	fails := h.Load(context.Background(), []ModSpec{user, org, built})
	if len(fails) != 1 || fails[0].Name != "gp" || !fails[0].Guard {
		t.Fatalf("fails = %v", fails)
	}
	if h.Mod("gp") != nil || h.Mod("orgmod") == nil || h.Mod("built") == nil {
		t.Fatal("only the person's mod is left out")
	}
	for _, want := range []string{
		"[cc-plugin-sec-default] $.ui.log (to debug): mods are limited to your organization's by policy (allowManagedModsOnly); gp was not loaded",
		"plugin.register: gp (user, gp@inline), judged by cc-plugin-sec-default: hooks module left out by cc-plugin-sec-default",
	} {
		if !strings.Contains(s.debug(), want) {
			t.Errorf("debug log lacks %q:\n%s", want, s.debug())
		}
	}
	// A hot reload of the same mod is refused the same way.
	if h.Reload(context.Background(), user) {
		t.Fatal("a reload loaded a mod the guard leaves out")
	}
	// /plugin's `mod off`: the mod is listed as not running, with the
	// reason, until it is unloaded.
	if idle := h.NotRunning(); len(idle) != 1 || idle[0] != (Idle{Name: "gp", Provenance: "gp@inline", Reason: "hooks module left out by cc-plugin-sec-default"}) {
		t.Fatalf("NotRunning = %+v", idle)
	}
	// The transcript row of an interactive session, once (live 2.1.346).
	if got := s.all(); got != "gp: hooks module left out by cc-plugin-sec-default" {
		t.Errorf("rows = %q", got)
	}
	// A -p run prints nothing.
	hs := &sink{}
	hh := New(Config{Session: SessionInfo{ID: "s2", Cwd: "/w", ConfigDir: t.TempDir()}, Sink: hs, Headless: true, Guard: &Guard{ManagedOnly: true}})
	t.Cleanup(hh.Close)
	hh.Load(context.Background(), []ModSpec{user})
	if hs.all() != "" || len(hs.stderr) != 0 {
		t.Errorf("headless rows = %q stderr = %v", hs.all(), hs.stderr)
	}
}

// TestGuardAllowStands (22:90): a person's tool.check "allow" does not
// stand over a deny or an ask unless allowModsToOverrideDenyRules; an
// organization's does.
func TestGuardAllowStands(t *testing.T) {
	dir := t.TempDir()
	for _, c := range []struct {
		g          *Guard
		tier       Tier
		core       string
		want       bool
		wantLogged bool
	}{
		{nil, TierUser, "deny", true, false},
		{&Guard{}, TierUser, "allow", true, false},
		{&Guard{}, TierUser, "deny", false, true},
		{&Guard{}, TierUser, "ask", false, true},
		{&Guard{OverrideDeny: true}, TierUser, "deny", true, false},
		{&Guard{}, TierPrepend, "deny", true, false},
	} {
		s := &sink{}
		h := guardHost(t, s, c.g)
		spec := writeMod(t, dir, "gp", "register.ts", guardProbeMod)
		spec.Tier = c.tier
		load(t, h, spec)
		if got := h.GuardAllowStands("gp", c.core); got != c.want {
			t.Errorf("%+v tier=%s core=%s: stands = %v", c.g, c.tier, c.core, got)
		}
		if logged := strings.Contains(s.debug(), "(allowModsToOverrideDenyRules)"); logged != c.wantLogged {
			t.Errorf("%+v tier=%s core=%s: logged = %v", c.g, c.tier, c.core, logged)
		}
	}
}

// forceHotReloadPrompt (Claude Code 2.1.337, the guard's
// plugin.register hook): a mod Claude writes loads only after "Turn
// them on"; "Not now" and no answer refuse it with Claude Code's
// reasons; other sources are not asked about.
func TestGuardForceHotReloadPrompt(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct{ answer, reason string }{
		{GuardTurnOn, ""},
		{GuardNotNow, "you answered Not now (forceHotReloadPrompt); dev was not loaded"},
		{"", "nobody answered the question about it (forceHotReloadPrompt); dev was not loaded"},
	} {
		asked := 0
		s := &sink{}
		h := guardHost(t, s, &Guard{ForceHotReloadPrompt: true, ConfirmHotReload: func(context.Context) string { asked++; return tc.answer }})
		dir := t.TempDir()
		dev := writeMod(t, dir, "dev", "register.ts", guardProbeMod)
		dev.Source = SourceDevMods
		other := writeMod(t, dir, "other", "register.ts", guardProbeMod)
		fails := h.Load(ctx, []ModSpec{dev, other})
		if asked != 1 || h.Mod("other") == nil {
			t.Fatalf("%q: asked %d times, other loaded %v", tc.answer, asked, h.Mod("other") != nil)
		}
		if tc.reason == "" {
			if len(fails) != 0 || h.Mod("dev") == nil {
				t.Fatalf("Turn them on: fails %v", fails)
			}
			continue
		}
		if len(fails) != 1 || fails[0].Reason != tc.reason || fails[0].Guard || h.Mod("dev") != nil {
			t.Fatalf("%q: fails %v", tc.answer, fails)
		}
		if got := s.all(); !strings.Contains(got, "dev: hooks module did not load: "+tc.reason) {
			t.Errorf("%q: rows = %q", tc.answer, got)
		}
		if h.Reload(ctx, dev) {
			t.Fatalf("%q: a reload loaded the refused mod", tc.answer)
		}
	}
	// Without the option, and with nobody to ask.
	h := guardHost(t, &sink{}, &Guard{})
	dev := writeMod(t, t.TempDir(), "dev", "register.ts", guardProbeMod)
	dev.Source = SourceDevMods
	if fails := h.Load(ctx, []ModSpec{dev}); len(fails) != 0 {
		t.Fatalf("no option: %v", fails)
	}
	h = guardHost(t, &sink{}, &Guard{ForceHotReloadPrompt: true})
	if fails := h.Load(ctx, []ModSpec{dev}); len(fails) != 1 || !strings.HasPrefix(fails[0].Reason, "nobody answered") {
		t.Fatalf("nobody to ask: %v", fails)
	}
}
