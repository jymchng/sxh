package tui

import (
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/tests/tui/harness"
)

// Scenario 1: launch and welcome.
func TestLaunchWelcome(t *testing.T) {
	atSizes(t, allSizes, func(t *testing.T, sz size) {
		f := newFixture(t)
		term := f.start(sz)
		s := term.Checkpoint("welcome")

		// Composer above the footer, both at the bottom of the screen.
		prompt, footer := s.LastRow(promptGlyph), s.LastRow(hintShortcuts)
		if prompt < 0 || footer <= prompt {
			t.Fatalf("composer prompt (row %d) must sit above the footer (row %d):\n%s", prompt, footer, s.Framed())
		}
		if footer < s.Rows-3 {
			t.Fatalf("footer on row %d of %d, want it in the last rows:\n%s", footer, s.Rows, s.Framed())
		}
		// The composer has focus: its caret is a reverse cell, the
		// terminal cursor hidden but parked on the composer row for IMEs
		// and screen readers (plan A3, as Claude Code 2.1.341), on the
		// alternate screen.
		m := term.Modes()
		if !m.AltScreen || !m.BracketedPaste {
			t.Fatalf("expected alternate screen and bracketed paste: %s", m)
		}
		if c := term.Cursor(); c.Visible || c.Y != prompt {
			t.Fatalf("cursor %+v, want it hidden on the composer row %d:\n%s", c, prompt, s.Framed())
		}
		// The welcome header names the product; at normal widths it also
		// shows the model and the working directory.
		if !regexp.MustCompile(`(?i)sxh`).MatchString(s.String()) {
			t.Fatalf("welcome header does not name sxh:\n%s", s.Framed())
		}
		if sz.cols >= 80 {
			if !s.Contains(harness.FakeModel) {
				// The model comes from model.list on attach, which may
				// answer after the first frame.
				s = term.WaitFor(harness.FakeModel)
			}
			if !s.Contains(filepath.Base(f.workspace)) {
				t.Errorf("working directory %q not shown at %s:\n%s", filepath.Base(f.workspace), sz, s.Framed())
			}
		}
		// No turn is running and nothing asks for attention.
		if s.Contains(hintInterrupt) || s.Contains(permissionQuestion) {
			t.Fatalf("idle screen shows turn or approval UI:\n%s", s.Framed())
		}
		// Scenario 16: no daemon or library logging reaches the screen.
		for _, stray := range []string{"AUTHZ-DEBUG", "level=", "panic:", "goroutine "} {
			if strings.Contains(string(term.Output()), stray) {
				t.Errorf("stray output %q reached the terminal", stray)
			}
		}
		// The TUI created exactly one session in this workspace.
		id := f.sessionID()
		sess := f.do("session.get", map[string]any{"session_id": id})
		if ws := findString(sess, "workspace_path"); ws != "" && filepath.Base(ws) != filepath.Base(f.workspace) {
			t.Errorf("session workspace %q, want the TUI's working directory %q", ws, f.workspace)
		}
	})
}

// Scenario 1b: `sxh "<prompt>"` opens the conversation and submits
// the prompt (requirement LAUNCH-01).
func TestLaunchWithPrompt(t *testing.T) {
	f := newFixture(t)
	term := f.open(normal, "e2e hello")
	f.ready(term)
	if _, err := term.Terminal().WaitFor(harness.Flat("scripted fake provider."), harness.Scale(3*time.Second)); err != nil {
		t.Fatalf("no answer to the prompt given on the command line (%d turn(s) on the daemon):\n%s",
			len(f.turnStatuses(f.sessionID())), term.Screen().Framed())
	}
	s := waitIdle(term)
	term.Checkpoint("launched-with-prompt")
	if !s.ContainsFlat(promptGlyph + "e2ehello") {
		t.Fatalf("the launch prompt is not shown as a user message:\n%s", s.Framed())
	}
}

// Scenario 2: submit a prompt and see the streamed answer.
func TestSubmitStreamedAnswer(t *testing.T) {
	atSizes(t, allSizes, func(t *testing.T, sz size) {
		f := newFixture(t)
		term := f.start(sz)

		submit(term, "e2e stream")
		// The gate freezes the stream after the first chunk: partial
		// answer, interrupt hint, and nothing of the rest.
		f.d.WaitHeld("stream")
		term.WaitFlat("First-chunk-visible.")
		s := term.WaitFor(hintInterrupt)
		if s.ContainsFlat("Stream-complete-marker") {
			t.Fatalf("text after the gate is already on screen:\n%s", s.Framed())
		}
		if s.Contains(hintShortcuts) {
			t.Errorf("idle hint %q shown while a turn runs at %s:\n%s", hintShortcuts, sz, s.Framed())
		}
		term.Checkpoint("streaming")

		f.d.Release("stream")
		term.WaitFlat("Stream-complete-marker.")
		s = waitIdle(term)
		term.Checkpoint("answered")

		// The prompt is in the transcript as a user message and the
		// answer as assistant text, in that order.
		user := s.Row(promptGlyph + " e2e stream")
		answer := -1
		for i, l := range s.Lines {
			if strings.HasPrefix(strings.TrimSpace(l), bulletGlyph) && strings.Contains(l, "First-chunk-visible") {
				answer = i
			}
		}
		if sz.cols >= 60 && (user < 0 || answer <= user) {
			t.Fatalf("want user message %q (row %d) above the assistant bullet (row %d):\n%s", promptGlyph+" e2e stream", user, answer, s.Framed())
		}
		if !s.ContainsFlat("First-chunk-visible. Second chunk after the gate. Stream-complete-marker.") {
			t.Fatalf("final answer is not the concatenation of the chunks:\n%s", s.Framed())
		}
		// The turn completed in the daemon.
		eventually(t, "the turn to complete in the daemon", func() bool {
			st := f.turnStatuses(f.sessionID())
			return len(st) == 1 && st[0] == "COMPLETED"
		})
	})
}

// Scenario 2 (rendering): the final text renders as Markdown.
func TestAnswerRendersMarkdown(t *testing.T) {
	atSizes(t, []size{normal, small}, func(t *testing.T, sz size) {
		f := newFixture(t)
		term := f.start(sz)
		submit(term, "e2e markdown")
		term.WaitFlat("fenced-marker")
		waitIdle(term)
		s := term.Checkpoint("markdown")
		for _, want := range []string{"Heading-marker", "bold-marker", "code-marker", "item-one", "item-two", `fmt.Println("fenced-marker")`} {
			if !s.ContainsFlat(want) {
				t.Errorf("rendered answer lacks %q:\n%s", want, s.Framed())
			}
		}
		for _, raw := range []string{"**bold-marker**", "```", "# Heading-marker", "`code-marker`"} {
			if s.Contains(raw) {
				t.Errorf("Markdown syntax %q shown verbatim:\n%s", raw, s.Framed())
			}
		}
	})
}

// Composer: Shift+Enter inserts a newline in every encoding a terminal
// may use, and a bracketed paste never submits.
func TestComposerMultilineAndPaste(t *testing.T) {
	keys := []harness.Key{harness.KeyShiftEnterCSIu, harness.KeyShiftEnterKitty, harness.KeyShiftEnterXterm, harness.KeyAltEnter, harness.KeyCtrlJ}
	for _, key := range keys {
		t.Run(key.Name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			term := f.start(classic)
			term.Type("line-alpha")
			term.WaitFor("line-alpha")
			term.Send(key)
			term.Type("line-beta")
			s := term.WaitFor("line-beta")
			a, b := s.Row("line-alpha"), s.Row("line-beta")
			if a < 0 || b != a+1 {
				t.Fatalf("%s: want line-beta on the row after line-alpha (rows %d, %d):\n%s", key, a, b, s.Framed())
			}
			if s.Contains(hintInterrupt) || len(f.turnStatuses(f.sessionID())) != 0 {
				t.Fatalf("%s submitted the prompt instead of inserting a newline:\n%s", key, s.Framed())
			}
			term.Checkpoint("multiline")
			// Enter submits both lines as one prompt.
			term.Send(harness.KeyEnter)
			term.WaitFlat("(fake) line-alpha")
			waitIdle(term)
		})
	}
	t.Run("paste", func(t *testing.T) {
		t.Parallel()
		f := newFixture(t)
		term := f.start(classic)
		// A short paste is inserted as typed text, newline included.
		term.Paste("paste-one\npaste-two")
		s := term.WaitFor("paste-two")
		if s.Contains(hintInterrupt) || len(f.turnStatuses(f.sessionID())) != 0 {
			t.Fatalf("a pasted newline submitted the prompt:\n%s", s.Framed())
		}
		// A long paste (more than 3 lines) collapses to a placeholder and
		// expands when sent (plan D4).
		term.Paste("\nbig-1\nbig-2\nbig-3\nbig-4\nbig-5-end")
		s = term.WaitFor(pastedPlaceholder)
		if s.Contains("big-5-end") {
			t.Fatalf("long paste shown in full next to its placeholder:\n%s", s.Framed())
		}
		term.Checkpoint("paste-collapsed")
		term.Send(harness.KeyEnter)
		term.WaitFlat("(fake) paste-one")
		waitIdle(term)
		c, id := f.d.Dial("e2e-history"), f.sessionID()
		eventually(t, "the expanded paste to reach the daemon", func() bool {
			h := history(t, c, id)
			return strings.Contains(h, "big-5-end") && strings.Contains(h, "paste-one")
		})
	})
}

// Scenario 10: the slash command menu.
func TestSlashCommandMenu(t *testing.T) {
	atSizes(t, []size{normal, small}, func(t *testing.T, sz size) {
		f := newFixture(t)
		term := f.start(sz)

		// "/" opens the menu as Claude Code 2.1.337's fullscreen renderer
		// draws it: command rows with descriptions in an overlay right above
		// the composer, five rows at most, no "↓ N more" row.
		term.Type("/")
		s := term.WaitFor(slashRow)
		rows := slashRow.FindAllStringIndex(s.String(), -1)
		if n := len(rows); n < 3 || n > 5 {
			t.Fatalf("the menu shows %d commands:\n%s", n, s.Framed())
		}
		if slashMore.MatchString(s.String()) {
			t.Fatalf("Claude Code's overlay has no \"more\" row:\n%s", s.Framed())
		}
		if c := strings.LastIndex(s.String(), promptGlyph+" /"); c < rows[len(rows)-1][1] {
			t.Fatalf("the menu must be above the composer:\n%s", s.Framed())
		}
		term.Checkpoint("menu")

		// Typing filters the list (fuzzy): /model stays, /help goes.
		term.Type("mo")
		// Wait for the typed text too: "/m" alone already shows /model and
		// hides /help, so a loaded machine could be caught before the "o".
		// The description names the model once the session's model is
		// known (it can arrive after the menu opens).
		s = term.WaitFor(harness.All(slashModel, harness.Not(slashHelp), promptGlyph+" /mo", "Switch model (currently"))
		if !s.Contains(promptGlyph + " /mo") {
			t.Fatalf("composer should show the typed filter %q:\n%s", "/mo", s.Framed())
		}
		// Claude Code's /model names the current model.
		if !s.Contains("Switch model (currently") {
			t.Fatalf("/model's description must name the current model:\n%s", s.Framed())
		}
		term.Checkpoint("filtered")

		// Esc closes the menu and keeps the draft.
		term.Send(harness.KeyEsc)
		s = term.WaitFor(harness.Not(slashModel))
		if !s.Contains(promptGlyph + " /mo") {
			t.Fatalf("Esc on the menu must keep the draft %q:\n%s", "/mo", s.Framed())
		}
		if len(f.turnStatuses(f.sessionID())) != 0 {
			t.Fatal("the slash menu started a turn")
		}

		// Running a command opens its dialog; Esc closes it and the
		// composer is back, empty.
		term.Send(harness.KeyBackspace, harness.KeyBackspace)
		term.Type("help")
		term.WaitFor(slashHelp)
		term.Send(harness.KeyEnter)
		s = term.WaitFor(harness.All(helpDialog, harness.Not(slashHelp)))
		term.Checkpoint("help")
		if s.Contains(promptGlyph + " /help") {
			t.Fatalf("/help stayed in the composer:\n%s", s.Framed())
		}
		term.Send(harness.KeyEsc)
		waitIdle(term)
		if len(f.turnStatuses(f.sessionID())) != 0 {
			t.Fatal("/help was sent to the model as a prompt")
		}
	})
}

// findString returns the first string stored under key anywhere in a
// decoded JSON value.
func findString(v any, key string) string {
	switch x := v.(type) {
	case map[string]any:
		if s, ok := x[key].(string); ok {
			return s
		}
		for _, child := range x {
			if s := findString(child, key); s != "" {
				return s
			}
		}
	case []any:
		for _, child := range x {
			if s := findString(child, key); s != "" {
				return s
			}
		}
	}
	return ""
}
