package dialogs

import (
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/tui/state"
)

func afkPane(t *testing.T, timeout, countdown time.Duration) (*QuestionPane, Env) {
	t.Helper()
	payload := map[string]any{"questions": []map[string]any{
		{"question": "Which colour do you prefer?", "header": "Colour", "options": []map[string]any{{"label": "Red"}, {"label": "Blue"}}},
		{"question": "Which size do you prefer?", "header": "Size", "options": []map[string]any{{"label": "Small"}, {"label": "Large"}}},
	}}
	s := interactionSession(t, state.KindQuestion, payload, "controller")
	e := env(s, "questions")
	return NewQuestion(state.InteractionByID(s, "int-1"), QuestionOptions{CanAnswer: true, AFKTimeout: timeout, AFKCountdown: countdown, Opened: e.Now}), e
}

// lastRow is the pane's last row, untrimmed (the countdown row).
func lastRow(q *QuestionPane, e Env, w int) string {
	lines := q.View(e, w, 40)
	return strings.Split(plain(lines), "\n")[len(lines)-1]
}

// TOOL-81: the idle countdown of the question pane, as Claude Code's
// askUserQuestionTimeout (2.1.337): nothing by default; with a timeout a
// blank row under the hint that shows `auto-continue in Ns · any key to
// stay`, right-aligned, during the last 20 s; any key starts the idle
// time again; when it runs out the pane answers with what was selected so
// far, marked afk_timeout_ms.
func TestQuestionIdleCountdown(t *testing.T) {
	// Default: no timeout, no extra row, nothing ever fires.
	q, e := afkPane(t, 0, 0)
	base := len(q.View(e, 80, 40))
	e.Now = e.Now.Add(24 * time.Hour)
	if cmd := q.IdleTick(e, false); cmd != nil || !q.IdleDeadline(e).IsZero() || len(q.View(e, 80, 40)) != base {
		t.Fatalf("a pane without a timeout has a timer")
	}

	q, e = afkPane(t, time.Minute, 0)
	start := e.Now
	if got := q.View(e, 80, 40); len(got) != base+1 || strings.TrimSpace(plain(got[len(got)-1:])) != "" {
		t.Fatalf("the countdown row is not reserved blank:\n%s", plain(got))
	}
	if d := q.IdleDeadline(e); !d.Equal(start.Add(40 * time.Second)) {
		t.Fatalf("first deadline %v, want the start of the countdown", d.Sub(start))
	}
	at := func(d time.Duration) { e.Now = start.Add(d) }
	at(39 * time.Second)
	if row := lastRow(q, e, 80); row != "" {
		t.Fatalf("countdown before its window: %q", row)
	}
	at(40 * time.Second)
	const want20 = "auto-continue in 20s · any key to stay"
	if row := lastRow(q, e, 80); row != strings.Repeat(" ", 80-len([]rune(want20)))+want20 {
		t.Fatalf("countdown row = %q", row)
	}
	if d := q.IdleDeadline(e); !d.Equal(start.Add(41 * time.Second)) {
		t.Fatalf("next deadline %v, want the next second", d.Sub(start))
	}
	at(52*time.Second + 300*time.Millisecond)
	if row := strings.TrimSpace(lastRow(q, e, 80)); row != "auto-continue in 8s · any key to stay" {
		t.Fatalf("countdown row = %q", row)
	}
	if cmd := q.IdleTick(e, false); cmd != nil {
		t.Fatal("fired before the timeout")
	}

	// Any key: the first question is answered and the idle time restarts.
	act(t, e, q, key("2"))
	q.Activity(e.Now)
	if row := lastRow(q, e, 80); row != "" {
		t.Fatalf("countdown after a key: %q", row)
	}
	restart := e.Now
	e.Now = restart.Add(59 * time.Second)
	if cmd := q.IdleTick(e, false); cmd != nil {
		t.Fatal("fired 59 s after the key")
	}
	if row := strings.TrimSpace(lastRow(q, e, 80)); row != "auto-continue in 1s · any key to stay" {
		t.Fatalf("countdown row = %q", row)
	}
	e.Now = restart.Add(time.Minute)
	cmd := q.IdleTick(e, false)
	if cmd == nil {
		t.Fatal("did not fire at the timeout")
	}
	d, ok := cmd().(QuestionAnswerIntent)
	if !ok || d.AFKTimeoutMs != 60000 || len(d.Answers) != 1 || d.Answers["Which colour do you prefer?"] != "Blue" {
		t.Fatalf("intent = %#v", cmd())
	}
	if q.IdleTick(e, false) != nil || !q.IdleDeadline(e).IsZero() {
		t.Fatal("fired twice")
	}
	if got := plain(q.View(e, 80, 40)); !strings.Contains(got, "Sending answer…") || strings.Contains(got, "auto-continue") {
		t.Fatalf("after firing:\n%s", got)
	}

	// Nothing selected: an empty answer.
	q, e = afkPane(t, time.Minute, 0)
	e.Now = e.Now.Add(61 * time.Second)
	if d, _ := q.IdleTick(e, false)().(QuestionAnswerIntent); d.AFKTimeoutMs != 60000 || len(d.Answers) != 0 || d.Annotations != nil {
		t.Fatalf("empty intent = %#v", d)
	}
}

// TOOL-81: the timer does not run while the terminal is known to have the
// focus, for a role that cannot answer, or while disconnected; a timeout
// shorter than the window shows the countdown at once (Claude Code with
// CLAUDE_AFK_TIMEOUT_MS=15000, live 2026-12-07).
func TestQuestionIdleTimerPaused(t *testing.T) {
	q, e := afkPane(t, 15*time.Second, 0)
	if row := strings.TrimSpace(lastRow(q, e, 80)); row != "auto-continue in 15s · any key to stay" {
		t.Fatalf("short timeout row = %q", row)
	}
	start := e.Now
	for i := 1; i <= 30; i++ { // focused: every tick restarts the idle time
		e.Now = start.Add(time.Duration(i) * time.Second)
		if q.IdleTick(e, true) != nil {
			t.Fatal("fired while the terminal has the focus")
		}
	}
	if row := strings.TrimSpace(lastRow(q, e, 80)); row != "auto-continue in 15s · any key to stay" {
		t.Fatalf("focused row = %q", row)
	}
	e.Now = start.Add(40 * time.Second) // blurred at 30 s
	if q.IdleTick(e, false) != nil {
		t.Fatal("fired 10 s after the blur")
	}
	if row := strings.TrimSpace(lastRow(q, e, 80)); row != "auto-continue in 5s · any key to stay" {
		t.Fatalf("blurred row = %q", row)
	}
	e.Now = start.Add(45 * time.Second)
	if q.IdleTick(e, false) == nil {
		t.Fatal("did not fire 15 s after the blur")
	}

	// A countdown window from CLAUDE_AFK_COUNTDOWN_MS.
	q, e = afkPane(t, time.Minute, 5*time.Second)
	e.Now = e.Now.Add(54 * time.Second)
	if row := lastRow(q, e, 80); row != "" {
		t.Fatalf("5 s window at 6 s left: %q", row)
	}
	e.Now = e.Now.Add(time.Second)
	if row := strings.TrimSpace(lastRow(q, e, 80)); row != "auto-continue in 5s · any key to stay" {
		t.Fatalf("5 s window row = %q", row)
	}

	// An observer has no timer and no row.
	payload := map[string]any{"questions": []map[string]any{{"question": "A?", "header": "A", "options": []map[string]any{{"label": "x"}, {"label": "y"}}}}}
	s := interactionSession(t, state.KindQuestion, payload, "controller")
	e = env(s, "questions")
	obs := NewQuestion(state.InteractionByID(s, "int-1"), QuestionOptions{AFKTimeout: time.Minute, Opened: e.Now})
	plainPane := NewQuestion(state.InteractionByID(s, "int-1"), QuestionOptions{})
	e.Now = e.Now.Add(time.Hour)
	if obs.IdleTick(e, false) != nil || len(obs.View(e, 80, 40)) != len(plainPane.View(e, 80, 40)) {
		t.Fatal("an observer's pane has a timer")
	}

	// Disconnected: the idle time starts again on reconnect.
	q, e = afkPane(t, time.Minute, 0)
	start = e.Now
	e.Session.SetConn(state.Conn{State: state.ConnReconnecting})
	e.Now = start.Add(2 * time.Minute)
	if q.IdleTick(e, false) != nil {
		t.Fatal("fired while disconnected")
	}
	e.Session.SetConn(state.Conn{State: state.ConnConnected})
	e.Now = start.Add(2*time.Minute + 59*time.Second)
	if q.IdleTick(e, false) != nil {
		t.Fatal("the idle time did not restart after the reconnect")
	}
	e.Now = start.Add(3 * time.Minute)
	if q.IdleTick(e, false) == nil {
		t.Fatal("did not fire a minute after the reconnect")
	}
}

func TestAFKDuration(t *testing.T) {
	for ms, want := range map[int64]string{15000: "15s", 60000: "1m", 300000: "5m", 600000: "10m", 90000: "1m 30s", 1500: "2s"} {
		if got := AFKDuration(ms); got != want {
			t.Errorf("AFKDuration(%d) = %q, want %q", ms, got, want)
		}
	}
}
