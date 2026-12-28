package statusline

import (
	"image/color"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// SpinnerRow is the live area's activity row (design §4.4):
//
//	<glyph> <Verb>… (<elapsed> · ↓ <tokens> tokens · <phase>)
//
// with the shimmer sweep over the verb, the pulse on a thinking phrase, the
// thinking escalation ramp and the stall recolouring (design §4.3). The
// interrupt hint is a footer segment, not part of this row.
type SpinnerRow struct {
	Theme  *theme.Theme
	Glyphs *term.GlyphSet
	Now    time.Time // on the same clock as Start (server time)
	Anim   anim.Spinner
	// Verb is the present-tense verb without the ellipsis ("Whittling").
	Verb string
	// Tokens is the output token count; shown only when Known.
	Tokens      int64
	TokensKnown bool
	// Phase is the trailing phrase ("waiting for approval", "running
	// Bash"); a thinking turn gets the escalating thinking phrase instead.
	Phase string
	// EffortSuffix follows the thinking phrase: " with high effort"
	// (Claude Code's wzn), "" when the session sets no effort.
	EffortSuffix string
	// Compacting uses the compaction colours.
	Compacting bool
}

// TimerAfter is how long a turn runs before the row shows its elapsed
// time with no tokens and no phrase (Claude Code 2.1.339: 16 s).
const TimerAfter = 16 * time.Second

// Render draws the row in at most w cells.
func (r SpinnerRow) Render(w int) string {
	th, g := r.Theme, r.Glyphs
	if th == nil {
		th = theme.Default()
	}
	if g == nil {
		g = term.Unicode
	}
	sp := r.Anim
	verb := term.Sanitize(r.Verb, term.Inline) + g.Ellipsis
	sp.VerbCells = term.Width(verb)
	sp.Colorful = sp.Colorful && th.Colorful()
	f := sp.At(r.Now)
	glyph := anim.SpinnerGlyph(g.Spinner, f.Elapsed, sp.Motion)

	// Base colour of the glyph and verb: accent (or the compaction
	// colour), the ramp step while reasoning escalates, faded towards the
	// stall colour after a silence.
	base := th.Spec(theme.Accent)
	hi := th.Spec(theme.AccentShimmer)
	if r.Compacting {
		base, hi = th.Spec(theme.CompactShimmer), th.Spec(theme.CompactShimmerHi)
	}
	if f.Ramp > 0 {
		base = th.Spec(theme.ThinkRamp[f.Ramp-1])
	}
	if f.Stall > 0 {
		base = mixSpec(base, th.Spec(theme.Stall), f.Stall)
	}

	var b strings.Builder
	if sp.Motion != anim.MotionFull && anim.ReducedPulse(f.Elapsed) < 0.5 {
		gs := base
		gs.Faint = true // the reduced-motion glyph breathes (Claude Code's Wkt)
		b.WriteString(gs.Render(glyph) + base.Render(" "))
	} else {
		b.WriteString(base.Render(glyph + " "))
	}
	if f.ShimmerLo < f.ShimmerHi {
		pre := ansi.Truncate(verb, f.ShimmerLo, "")
		mid := ansi.Cut(verb, f.ShimmerLo, f.ShimmerHi)
		post := ansi.TruncateLeft(verb, f.ShimmerHi, "")
		b.WriteString(base.Render(pre) + hi.Render(mid) + base.Render(post))
	} else if f.Flash > 0 {
		// A tool runs: the verb swells towards the shimmer colour
		// (Claude Code 2.1.358, live; anim.FlashLevel).
		b.WriteString(mixSpec(base, hi, f.Flash).Render(verb))
	} else {
		b.WriteString(base.Render(verb))
	}

	sub := th.Spec(theme.Subtle)
	phrase := r.Phase
	thinking := phrase == "" && f.Thinking > 0
	if thinking {
		phrase = anim.ThinkingPhrase(f.Thinking) + r.EffortSuffix
	}
	phrase = term.Sanitize(phrase, term.Inline)
	// tail draws "(<elapsed> · ↓ N tokens · <phrase>)"; the
	// token count and then the phrase are dropped when the row is too
	// narrow for them (REND-14).
	tail := func(tokens, withPhrase bool) string {
		parts := []string{anim.FormatElapsed(f.Elapsed.Truncate(time.Second))}
		if tokens && r.TokensKnown && r.Tokens > 0 {
			parts = append(parts, g.Tokens+" "+anim.FormatTokens(r.Tokens)+" tokens")
		}
		// No words for a silence: Claude Code 2.1.351 shows
		// "Forming… (43s)" after 43 s without a byte, the stall told
		// by the colour alone (captures cc-2.1.351/tui/spinner-*.ansi).
		if !(r.TokensKnown && r.Tokens > 0) && phrase == "" && f.Elapsed <= TimerAfter {
			// Nothing but the time: Claude Code 2.1.339 shows the
			// parenthesis only once output came ("Swirling…", then
			// "Swirling… (3s · ↓ 38 tokens)"), a phrase applies, or
			// the turn has run for 16 s (its RDl).
			return ""
		}
		head := "(" + strings.Join(parts, " "+g.Sep+" ")
		if phrase == "" || !withPhrase {
			return sub.Render(head + ")")
		}
		ps := sub
		if thinking && f.PulseHigh {
			ps = th.Spec(theme.PulseHigh)
		} else if thinking {
			ps = th.Spec(theme.PulseLow)
		}
		return sub.Render(head+" "+g.Sep+" ") + ps.Render(phrase) + sub.Render(")")
	}
	lead := b.String()
	with := func(t string) string {
		if t == "" {
			return lead
		}
		return lead + " " + t
	}
	row := with(tail(true, true))
	if term.Width(row) > w {
		row = with(tail(false, true))
	}
	if term.Width(row) > w {
		row = with(tail(false, false))
	}
	if term.Width(row) > w {
		row = term.Truncate(row, w)
	}
	return row
}

// mixSpec blends a's foreground towards b's by t (0…1) in RGB. Between two
// palette colours the result is a palette colour; otherwise it is a true
// colour.
func mixSpec(a, b theme.Spec, t float64) theme.Spec {
	if t >= 1 {
		out := a
		out.FG = b.FG
		return out
	}
	if a.FG == nil || b.FG == nil {
		return a
	}
	ar, ag, ab := rgb(a.FG)
	br, bg, bb := rgb(b.FG)
	lerp := func(x, y uint32) uint32 { return uint32(float64(x) + (float64(y)-float64(x))*t + 0.5) } // rounded, as Claude Code does
	out := a
	r, g, bl := lerp(ar, br), lerp(ag, bg), lerp(ab, bb)
	_, ai := a.FG.(ansi.IndexedColor)
	_, bi := b.FG.(ansi.IndexedColor)
	if ai && bi {
		// A 256-colour theme stays in the palette: the index Claude
		// Code makes of a blended value (theme.Ansi256), not a true
		// colour left to the renderer's nearest match.
		out.FG = ansi.IndexedColor(theme.Ansi256(uint8(r), uint8(g), uint8(bl)))
		return out
	}
	out.FG = ansi.TrueColor(r<<16 | g<<8 | bl)
	return out
}

func rgb(c color.Color) (r, g, b uint32) {
	r, g, b, _ = c.RGBA()
	return r >> 8, g >> 8, b >> 8
}
