package settings

import "testing"

// autoCompactWindow and modelSettings.<model>.autoCompactWindow merge as
// in Claude Code: a file's per-model value beats its top-level one, a
// higher file's top-level value replaces the lower files' per-model
// values, a per-model value of a higher file without a top-level one
// adds to them, "auto" and values below 100000 configure nothing.
func TestAutoCompactWindowMerge(t *testing.T) {
	f := newFixture(t)
	snap := func() *Snapshot { f.store.Refresh(); return f.store.Snapshot(f.ws, true) }
	if n := snap().AutoCompactWindow("claude-opus-5-5"); n != 0 {
		t.Fatalf("unset: %d", n)
	}
	write(t, f.user, `{"autoCompactWindow": 400000, "modelSettings": {"claude-opus-5-5": {"autoCompactWindow": 300000}}}`)
	s := snap()
	if n := s.AutoCompactWindow("claude-opus-5-5-20261001"); n != 300000 {
		t.Fatalf("per-model (dated spelling): %d", n)
	}
	if n := s.AutoCompactWindow("gpt-6-luna"); n != 400000 {
		t.Fatalf("top-level: %d", n)
	}
	// The project file's top-level value replaces the user's per-model
	// value too.
	write(t, ProjectPath(f.ws), `{"autoCompactWindow": 500000}`)
	if n := snap().AutoCompactWindow("claude-opus-5-5"); n != 500000 {
		t.Fatalf("project top-level over user per-model: %d", n)
	}
	// A local per-model value without a top-level one adds to it.
	write(t, LocalPath(f.ws), `{"modelSettings": {"claude-opus-5-5": {"autoCompactWindow": 250000}}}`)
	s = snap()
	if n := s.AutoCompactWindow("claude-opus-5-5"); n != 250000 {
		t.Fatalf("local per-model: %d", n)
	}
	if n := s.AutoCompactWindow("other"); n != 500000 {
		t.Fatalf("other model: %d", n)
	}
	// "auto" means the model's own window.
	write(t, LocalPath(f.ws), `{"modelSettings": {"claude-opus-5-5": {"autoCompactWindow": "auto"}}}`)
	if n := snap().AutoCompactWindow("claude-opus-5-5"); n != 0 {
		t.Fatalf("auto: %d", n)
	}
}

func TestParseAutoCompactWindow(t *testing.T) {
	for _, c := range []struct {
		in   string
		want int64
		ok   bool
	}{
		{"400000", 400000, true}, {"400k", 400000, true}, {"1m", 1000000, true}, {"1.5M", 1500000, true},
		{"50000", MinAutoCompactWindow, true}, {"", 0, false}, {"auto", 0, false}, {"-5", 0, false},
	} {
		got, ok := ParseAutoCompactWindow(c.in)
		if got != c.want || ok != c.ok {
			t.Errorf("%q = %d, %v; want %d, %v", c.in, got, ok, c.want, c.ok)
		}
	}
}

// totalTokensReminder: environment over settings over the model
// default (padded-countdown for the models with Claude Code's
// total_tokens_reminder capability, off otherwise).
func TestTotalTokensReminder(t *testing.T) {
	f := newFixture(t)
	env := map[string]string{}
	lookup := func(k string) (string, bool) { v, ok := env[k]; return v, ok }
	snap := func() *Snapshot { f.store.Refresh(); return f.store.Snapshot(f.ws, true) }

	r := snap().TotalTokensReminder(lookup, "gpt-6-luna")
	if r.Mode != ReminderOff || r.Budget != DefaultTotalTokensBudget || !r.AfterUserTurn {
		t.Fatalf("defaults, other model: %+v", r)
	}
	if r := snap().TotalTokensReminder(lookup, "anthropic/claude-opus-4-8[1m]"); r.Mode != ReminderPaddedCountdown {
		t.Fatalf("defaults, Claude model with the capability: %+v", r)
	}
	if r := snap().TotalTokensReminder(lookup, "claude-sonnet-4-5-20250929"); r.Mode != ReminderPaddedCountdown {
		t.Fatalf("defaults, dated Claude model with the capability: %+v", r)
	}
	// Claude Code 2.1.337's catalog gives the newest models no
	// total_tokens_reminder capability: no reminder by default (the
	// owner's claude-sonnet-5-5 on the Anthropic API).
	for _, m := range []string{"claude-sonnet-5-5", "anthropic/claude-opus-5-5[1m]", "claude-fable-5-2", "claude-mythos-5-2", "claude-sonnet-9"} {
		if r := snap().TotalTokensReminder(lookup, m); r.Mode != ReminderOff {
			t.Fatalf("defaults, %s: %+v", m, r)
		}
	}
	write(t, f.user, `{"totalTokensReminder": "countdown", "totalTokensReminderBudget": 500, "totalTokensReminderAfterUserTurn": false}`)
	r = snap().TotalTokensReminder(lookup, "claude-opus-5-5")
	if r.Mode != ReminderCountdown || r.Budget != 500 || r.AfterUserTurn {
		t.Fatalf("settings: %+v", r)
	}
	env["CLAUDE_CODE_TOTAL_TOKENS_REMINDER"] = "fixed"
	env["CLAUDE_CODE_TOTAL_TOKENS_REMINDER_BUDGET"] = "900"
	env["CLAUDE_CODE_TOTAL_TOKENS_REMINDER_AFTER_USER_TURN"] = "1"
	r = snap().TotalTokensReminder(lookup, "gpt-6-luna")
	if r.Mode != ReminderFixed || r.Budget != 900 || !r.AfterUserTurn {
		t.Fatalf("environment: %+v", r)
	}
	// Invalid environment values fall back to the settings.
	env["CLAUDE_CODE_TOTAL_TOKENS_REMINDER"] = "loud"
	env["CLAUDE_CODE_TOTAL_TOKENS_REMINDER_BUDGET"] = "-3"
	env["CLAUDE_CODE_TOTAL_TOKENS_REMINDER_AFTER_USER_TURN"] = "maybe"
	r = snap().TotalTokensReminder(lookup, "gpt-6-luna")
	if r.Mode != ReminderCountdown || r.Budget != 500 || r.AfterUserTurn {
		t.Fatalf("invalid environment: %+v", r)
	}
}

// OWN-051: autoCompactRaisedForLoad is read from the flag settings only
// (a session's --settings), true and nothing else; the window's origin
// is the highest file that sets one for the model (Claude Code `Rde`).
func TestAutoCompactRaisedForLoad(t *testing.T) {
	f := newFixture(t)
	snap := func(inline string) *Snapshot {
		f.store.Refresh()
		return f.store.SnapshotFor(Request{Workspace: f.ws, Trusted: true, Inline: inline})
	}
	write(t, f.user, `{"autoCompactRaisedForLoad": true, "modelSettings": {"claude-opus-5-5": {"autoCompactWindow": 400000}}}`)
	if snap("").AutoCompactRaisedForLoad() {
		t.Fatal("read from the user settings")
	}
	if !snap(`{"autoCompactRaisedForLoad": true}`).AutoCompactRaisedForLoad() {
		t.Fatal("not read from the flag settings")
	}
	for _, v := range []string{`false`, `"true"`, `1`} {
		if snap(`{"autoCompactRaisedForLoad": ` + v + `}`).AutoCompactRaisedForLoad() {
			t.Fatalf("%s counted as true", v)
		}
	}
	s := snap("")
	if sc, w, ok := s.AutoCompactWindowOrigin("claude-opus-5-5-20261001"); !ok || sc != ScopeUser || w != 400000 {
		t.Fatalf("origin = %v %d %v", sc, w, ok)
	}
	write(t, ProjectPath(f.ws), `{"autoCompactWindow": 500000}`)
	if sc, w, ok := snap("").AutoCompactWindowOrigin("claude-opus-5-5"); !ok || sc != ScopeProject || w != 500000 {
		t.Fatalf("project origin = %v %d %v", sc, w, ok)
	}
	if _, _, ok := snap("").AutoCompactWindowOrigin(""); !ok {
		t.Fatal("top-level window without a model")
	}
}
