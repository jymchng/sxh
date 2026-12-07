package app

import (
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/envx"
	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/prefs"
)

// The question pane's idle timeout: Claude Code's askUserQuestionTimeout
// (TOOL-80, TOOL-81). The setting is the TUI's (user settings, /config
// "Question auto-continue timeout": never, 60s, 5m, 10m; unset = never),
// because the countdown belongs to the terminal that shows the question
// and any key in it starts the idle time again. CLAUDE_AFK_TIMEOUT_MS
// and CLAUDE_AFK_COUNTDOWN_MS (SXH_AFK_*) override it, as in Claude
// Code. The pane (dialogs/question_afk.go) owns the timer; this file
// feeds it the clock, the user's activity and the terminal's focus.

// SettingQuestionTimeout is the /config row id and settings key
// (Claude Code's name).
const SettingQuestionTimeout = "askUserQuestionTimeout"

// afkState is what the idle timers need from the app.
type afkState struct {
	// focus: 1 after the terminal reported focus, -1 after it reported
	// blur, 0 while it has reported neither.
	focus int8
}

func afkFeature(m *Model) *afkState { return feature[afkState](m, "question-afk") }

// envMillis reads a positive number of milliseconds from a variable
// shared with Claude Code (ok is false when it is unset or not one).
func envMillis(name string) (time.Duration, bool) {
	n, err := strconv.ParseInt(strings.TrimSpace(envx.Get(name)), 10, 64)
	if err != nil || n <= 0 || n > 1<<31-1 {
		return 0, false
	}
	return time.Duration(n) * time.Millisecond, true
}

// questionTimeout is the idle timeout and countdown window of question
// panes (zero timeout: questions wait until they are answered).
func (m *Model) questionTimeout() (timeout, countdown time.Duration) {
	timeout = dialogs.AFKTimeouts[m.prefs.String(prefs.QuestionTimeout)]
	if d, ok := envMillis("CLAUDE_AFK_TIMEOUT_MS"); ok {
		timeout = d
	}
	countdown, _ = envMillis("CLAUDE_AFK_COUNTDOWN_MS")
	return timeout, countdown
}

// questionTimeoutSetting is the setting as /config shows it.
func (m *Model) questionTimeoutSetting() string {
	v := m.prefs.String(prefs.QuestionTimeout)
	if _, ok := dialogs.AFKTimeouts[v]; ok {
		return v
	}
	return "never"
}

func questionPanes(m *Model) []*dialogs.QuestionPane {
	var out []*dialogs.QuestionPane
	for _, d := range m.dlg.All() {
		if p, ok := d.(*dialogs.QuestionPane); ok {
			out = append(out, p)
		}
	}
	return out
}

func init() {
	RegisterUpdateHook(func(m *Model, msg tea.Msg) tea.Cmd {
		st := afkFeature(m)
		// The terminal had the focus up to a blur report: the idle time
		// starts at the blur, not at the last message before it.
		active, focused := false, st.focus == 1
		switch msg.(type) {
		case tea.KeyPressMsg, tea.PasteMsg, tea.MouseClickMsg, tea.MouseWheelMsg:
			active = true
		case tea.FocusMsg:
			st.focus = 1
		case tea.BlurMsg:
			st.focus = -1
		}
		var cmds []tea.Cmd
		env := m.env()
		for _, p := range questionPanes(m) {
			if active {
				p.Activity(m.now)
			}
			cmds = append(cmds, p.IdleTick(env, focused || st.focus == 1))
		}
		return tea.Batch(cmds...)
	})
	RegisterDeadlineHook(func(m *Model) time.Time {
		if afkFeature(m).focus == 1 {
			return time.Time{} // the idle time does not run
		}
		var ds []time.Time
		env := m.env()
		for _, p := range questionPanes(m) {
			ds = append(ds, p.IdleDeadline(env))
		}
		return anim.Earliest(ds...)
	})
}
