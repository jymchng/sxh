package app

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/prefs"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
)

// The client's preferences (internal/tui/prefs): where Claude Code keeps
// its own. The Model reads the snapshot m.prefs; a change shows at once
// (prefs.Values.With) and is written off the Update loop: the user
// settings and the local settings through the daemon, the global ones to
// ~/.sxh.json. settings.changed (another client, an editor) reloads the
// snapshot.

// prefState is the preference state kept on the Model.
type prefState struct {
	// pending are the preferences whose write has not finished.
	pending []prefs.Pref
	// applied runs after every new snapshot: features re-read their
	// values there.
	loaded bool
	// reads counts the reloads started and writes the write answers
	// applied: a reload answered after a newer reload started is
	// dropped, one overtaken by a write answer is read again (read lanes
	// run in parallel: an older snapshot could put back a value this
	// client just wrote).
	reads, writes int
}

func prefSt(m *Model) *prefState { return feature[prefState](m, "prefs") }

// PrefHook runs when the preference snapshot changed for a reason other
// than this client's own write (start, settings.changed).
type PrefHook func(m *Model)

var prefHooks []PrefHook

// RegisterPrefHook adds a PrefHook. Call from init().
func RegisterPrefHook(h PrefHook) { prefHooks = append(prefHooks, h) }

func (m *Model) runPrefHooks() {
	for _, h := range prefHooks {
		h(m)
	}
}

// prefsSaved is "" when preferences can be written, else why not.
func (m *Model) prefsUnsaved() string {
	if m.o.Prefs == nil {
		return "this session only (no settings store)"
	}
	return ""
}

// setPref changes one preference: now on the screen, then in its file.
func (m *Model) setPref(p prefs.Pref, value any) tea.Cmd {
	return m.setPrefs(prefs.Change{Pref: p, Value: value})
}

// setPrefs changes several preferences in one write sequence. A failed
// write is reported in a toast; the value stays applied for this
// session.
func (m *Model) setPrefs(changes ...prefs.Change) tea.Cmd {
	return m.setPrefsThen(nil, changes...)
}

// setPrefsThen is setPrefs with a callback run on the Update loop when
// the write finished (err nil: saved).
func (m *Model) setPrefsThen(then func(m *Model, err error) tea.Cmd, changes ...prefs.Change) tea.Cmd {
	if len(changes) == 0 {
		return nil
	}
	st := prefSt(m)
	for _, c := range changes {
		m.prefs = m.prefs.With(c.Pref, c.Value)
		st.pending = append(st.pending, c.Pref)
	}
	store, ctx, sid := m.o.Prefs, m.ctx, m.sid()
	done := func(m *Model, v *prefs.Values, err error) tea.Cmd {
		st := prefSt(m)
		for range changes {
			if len(st.pending) > 0 {
				st.pending = st.pending[1:]
			}
		}
		if v != nil && err == nil {
			m.prefs = v.Carry(m.prefs, st.pending)
			st.writes++
		}
		if then != nil {
			return then(m, err)
		}
		if err != nil {
			m.toast(changes[0].Pref.Name()+" applied for this session, not saved: "+prefError(err), 6*time.Second)
		}
		return nil
	}
	if store == nil {
		return func() tea.Msg {
			return later(func(m *Model) tea.Cmd { return done(m, nil, prefs.ErrNoStore) })
		}
	}
	return func() tea.Msg {
		store.SetSession(sid)
		v, err := store.Apply(ctx, changes...)
		return later(func(m *Model) tea.Cmd { return done(m, v, err) })
	}
}

// prefError words a write failure for a toast.
func prefError(err error) string {
	switch {
	case errors.Is(err, prefs.ErrNoStore):
		return "no settings store"
	case errors.Is(err, prefs.ErrUnknownKey):
		return "this sxh-daemon does not know the setting (update sxh-daemon)"
	}
	return term.Sanitize(errText(err), term.Inline)
}

// reloadPrefs reads the preferences again and runs the PrefHooks.
func (m *Model) reloadPrefs() tea.Cmd {
	store, ctx, sid := m.o.Prefs, m.ctx, m.sid()
	if store == nil {
		return nil
	}
	st := prefSt(m)
	st.reads++
	read, writes := st.reads, st.writes
	return func() tea.Msg {
		store.SetSession(sid)
		v, err := store.Load(ctx)
		return later(func(m *Model) tea.Cmd {
			// The settings problems come with the same answer
			// (settings_errors.go): no request of their own.
			var problems tea.Cmd
			if err == nil {
				problems = m.settingsProblemsOf(v)
			}
			st := prefSt(m)
			if st.reads != read {
				return problems // a newer read is on its way
			}
			if st.writes != writes {
				return tea.Batch(problems, m.reloadPrefs()) // older than a write applied since
			}
			if err != nil && !v.Loaded {
				return problems
			}
			m.prefs = v.Carry(m.prefs, prefSt(m).pending)
			m.runPrefHooks()
			// The status line follows its setting (a flag or profile
			// value read with the session, a settings file edit).
			return tea.Batch(problems, m.statuslineReload())
		})
	}
}

func init() {
	// The start-up snapshot was read before the session was attached;
	// read it again with the session (its flag settings and profile),
	// and whenever a settings file changes.
	RegisterAttachHook(func(m *Model) tea.Cmd {
		st := prefSt(m)
		first := !st.loaded
		if first {
			st.loaded = true
			m.runPrefHooks()
		}
		if first && m.o.PrefsFresh && m.o.Prefs != nil && m.prefs != nil && m.prefs.Loaded {
			// The launch read the snapshot with this session, right
			// before the program started (Options.PrefsFresh): it is
			// not asked for again (OWN-121). A later attach, and every
			// settings.changed, reads as before.
			return tea.Batch(m.settingsProblemsOf(m.prefs), m.statuslineReload())
		}
		return m.reloadPrefs()
	})
	RegisterEventHook(func(m *Model, ev state.Event) tea.Cmd {
		if ev.Type != "settings.changed" {
			return nil
		}
		// This client's own write already brought its snapshot.
		var p struct {
			By string `json:"by"`
		}
		if json.Unmarshal(ev.Payload, &p) == nil && p.By != "" && p.By == m.o.Link.ClientID() {
			return nil
		}
		return m.reloadPrefs()
	})
}

// loadPrefsNow reads the preferences on the calling goroutine (tests and
// start-up paths that already run off the loop).
func loadPrefsNow(ctx context.Context, s *prefs.Store) *prefs.Values {
	v, _ := s.Load(ctx)
	return v
}

// ClockOf is the clock of Claude Code's timeFormat and timeZone.
func ClockOf(format, zone string, getenv func(string) string) anim.TimeFormat {
	return anim.ParseClock(format, zone, Clock24(format, getenv))
}

// Clock24 says whether times are shown on a 24-hour clock for Claude
// Code's timeFormat: "12-hour", "24-hour", "24-hour-utc", or "auto" (and
// anything else), which follows the locale of LC_ALL, LC_TIME or LANG:
// 12-hour for the English-speaking locales that use it, 24-hour for the
// others, 12-hour when no locale is set (as the C locale).
func Clock24(format string, getenv func(string) string) bool {
	switch format {
	case "12-hour":
		return false
	case "24-hour", "24-hour-utc":
		return true
	}
	loc := ""
	for _, k := range []string{"LC_ALL", "LC_TIME", "LANG"} {
		if v := getenv(k); v != "" {
			loc = v
			break
		}
	}
	if i := strings.IndexAny(loc, ".@"); i >= 0 {
		loc = loc[:i]
	}
	switch loc {
	case "", "C", "POSIX":
		return false
	}
	for _, twelve := range []string{"en_US", "en_CA", "en_AU", "en_NZ", "en_PH", "en_IN", "es_MX", "es_US", "hi_IN", "ar_EG", "ar_SA", "ko_KR"} {
		if loc == twelve {
			return false
		}
	}
	return true
}

// NotifyChannelOf maps Claude Code's preferredNotifChannel to the
// channel the terminal layer sends on. Unset is off (owner decision D14:
// notifications are opt-in).
func NotifyChannelOf(v string) term.NotifyChannel {
	switch v {
	case "auto":
		return term.NotifyAuto
	case "iterm2", "iterm2_with_bell", "kitty":
		// Kitty also shows OSC 9 notifications; the bell of
		// iterm2_with_bell follows the notification.
		return term.NotifyOSC9
	case "terminal_bell":
		return term.NotifyBell
	case "ghostty":
		return term.NotifyOSC777
	}
	return term.NotifyNone
}

// VimRemaps reads vimInsertModeRemaps: Claude Code writes the target as
// "<Esc>", sxh's composer names the key "esc".
func VimRemaps(raw json.RawMessage) map[string]string {
	var in map[string]string
	if json.Unmarshal(raw, &in) != nil {
		return nil
	}
	out := make(map[string]string, len(in))
	for seq, target := range in {
		if strings.EqualFold(target, "<esc>") {
			target = "esc"
		}
		out[seq] = target
	}
	return out
}
