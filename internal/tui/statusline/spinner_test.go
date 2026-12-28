package statusline

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

func row(start time.Time, at time.Duration) SpinnerRow {
	return SpinnerRow{
		Theme: theme.Default(), Glyphs: term.Unicode, Now: start.Add(at), Verb: "Whittling",
		Anim: anim.Spinner{Start: start, Motion: anim.MotionFull, Colorful: true, LastActivity: start.Add(at)},
	}
}

func TestSpinnerRowFormat(t *testing.T) {
	// Before output, a phrase or 16 s: the verb alone (Claude Code 2.1.339).
	if got := ansi.Strip(row(now, 3*time.Second).Render(80)); !strings.HasSuffix(got, "Whittling…") {
		t.Fatalf("early: %q", got)
	}
	r := row(now, 41*time.Second)
	if got := ansi.Strip(r.Render(80)); !strings.HasSuffix(got, "Whittling… (41s)") {
		t.Fatalf("no data: %q", got)
	}
	r.Tokens, r.TokensKnown = 1234, true
	r.Phase = "running Bash"
	if got := ansi.Strip(r.Render(80)); !strings.HasSuffix(got, "Whittling… (41s · ↓ 1.2k tokens · running Bash)") {
		t.Fatalf("full row: %q", got)
	}
	if got := r.Render(20); ansi.StringWidth(got) > 20 {
		t.Fatalf("width %d", ansi.StringWidth(got))
	}
	if strings.Contains(ansi.Strip(r.Render(80)), "interrupt") {
		t.Fatal("the interrupt hint lives in the footer (design §4.4)")
	}
}

func TestSpinnerRowThinkingPhraseAndRamp(t *testing.T) {
	r := row(now, 25*time.Second)
	r.Anim.ThinkingFrom = now.Add(10 * time.Second) // thinking for 15s
	if got := ansi.Strip(r.Render(80)); !strings.HasSuffix(got, "(25s · still thinking)") {
		t.Fatalf("thinking phrase: %q", got)
	}
	// REND-23: the session's effort follows the phrase (Claude Code's
	// "thinking with high effort").
	r.EffortSuffix = " with high effort"
	if got := ansi.Strip(r.Render(80)); !strings.HasSuffix(got, "(25s · still thinking with high effort)") {
		t.Fatalf("thinking phrase with effort: %q", got)
	}
	r.EffortSuffix = ""
	r.Anim.ThinkingFrom = now.Add(-30 * time.Second) // 55s
	if got := ansi.Strip(r.Render(80)); !strings.HasSuffix(got, "deep in thought)") {
		t.Fatalf("long thinking: %q", got)
	}
	// From 18.6 s the glyph and verb are the last ramp colour (220 bold).
	ramp := theme.Default().Spec(theme.ThinkRamp[4])
	if got := r.Render(80); !strings.Contains(got, ramp.Render("Whittling…")) && !strings.Contains(got, "38;5;220") {
		t.Fatalf("ramp colour missing: %q", got)
	}
}

// Claude Code 2.1.351 tells a silence by colour only: "Forming… (43s)"
// after 43 s without a byte (captures cc-2.1.351/tui/spinner-35.ansi).
func TestSpinnerRowStall(t *testing.T) {
	r := row(now, 43*time.Second)
	r.Anim.Stallable = true
	r.Anim.LastActivity = now.Add(time.Second) // 42 s of silence
	got := r.Render(80)
	if !strings.HasSuffix(ansi.Strip(got), "Whittling… (43s)") {
		t.Fatalf("stall row: %q", ansi.Strip(got))
	}
	if !strings.Contains(got, "38;5;211") {
		t.Fatalf("stall colour missing: %q", got)
	}
	// On the way there the colour stays in the 256-colour palette.
	mid := row(now, 43*time.Second)
	mid.Anim.Stallable = true
	mid.Anim.LastActivity = now.Add(28 * time.Second) // 15 s of silence
	if got := mid.Render(80); strings.Contains(got, "38;2;") || strings.Contains(got, "38;5;211") || !strings.Contains(got, "38;5;") {
		t.Fatalf("a half-stalled row of a 256-colour theme: %q", got)
	}
	r.Anim.Stallable = false // waiting on the user: never a stall
	if got := r.Render(80); strings.Contains(got, "38;5;211") {
		t.Fatalf("not stallable: %q", got)
	}
}

func TestSpinnerRowMotionAndColour(t *testing.T) {
	full := row(now, 2400*time.Millisecond) // the shimmer sweep is on the verb
	reduced := full
	reduced.Anim.Motion = anim.MotionReduced
	if full.Render(80) == reduced.Render(80) {
		t.Fatal("full motion shimmers the verb, reduced does not")
	}
	text := func(r SpinnerRow) string { return strings.SplitN(ansi.Strip(r.Render(80)), " ", 2)[1] }
	if text(full) != text(reduced) {
		t.Fatal("motion never changes the text (only the glyph is static)")
	}
	nc := full
	nc.Theme = theme.Default().WithNoColor()
	if got := nc.Render(80); strings.Contains(got, "38;5;") || strings.Contains(got, "38;2;") {
		t.Fatalf("NO_COLOR: %q", got)
	}
}

// A running tool swells the verb between its colour and the shimmer
// colour (Claude Code 2.1.358, live).
func TestSpinnerRowToolSwell(t *testing.T) {
	r := row(now, 2500*time.Millisecond)
	r.Anim.ToolRunning = true
	hi := theme.Default().Spec(theme.AccentShimmer)
	if got := r.Render(80); !strings.Contains(got, hi.Render("Whittling…")) {
		t.Fatalf("the verb at the top of the swell is not in the shimmer colour: %q", got)
	}
	r.Now = now.Add(3500 * time.Millisecond)
	base := theme.Default().Spec(theme.Accent)
	if got := r.Render(80); !strings.Contains(got, base.Render("Whittling…")) {
		t.Fatalf("the verb at the bottom of the swell is not in its colour: %q", got)
	}
}
