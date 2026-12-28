package transcript

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// longSession adds n completed turns: each is a user prompt, a two
// paragraph answer and a summary (8 rows with spacing).
func longSession(t testing.TB, m *Model, n int) *fx {
	f := newFx(t).withModel(m)
	f.at = t0.Add(-time.Hour)
	for i := 1; i <= n; i++ {
		id := fmt.Sprintf("T%02d", i)
		f.startTurn(id, fmt.Sprintf("question %d", i))
		f.tick(3 * time.Second)
		f.assistant(id, fmt.Sprintf("answer %d line one\n\nanswer %d line two", i, i))
		f.finish(id, state.TurnCompleted, "")
		f.tick(time.Minute)
	}
	return f
}

func strip(lines []string) []string {
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = ansi.Strip(l)
	}
	return out
}

func optionVariants() map[string]Options {
	base := opts()
	detailed := base
	detailed.Detailed = true
	ascii := base
	ascii.Glyphs = term.ASCIIGlyphs
	noColor := base
	noColor.Theme = theme.Default().WithNoColor()
	light, _ := theme.Builtin("light")
	lightO := base
	lightO.Theme = light
	reduced := base
	reduced.Motion = anim.MotionReduced
	reduced.Clock, reduced.PlainVerbs = anim.Clock24(), true
	return map[string]Options{"default": base, "detailed": detailed, "ascii": ascii, "nocolor": noColor, "light": lightO, "reduced": reduced}
}

// TestViewShape checks that View returns exactly h lines of at most w
// cells with no style left open, for every scenario, many sizes (odd and
// tiny ones included), every option variant, following and scrolled up.
func TestViewShape(t *testing.T) {
	sizes := [][2]int{{120, 40}, {80, 24}, {60, 20}, {40, 12}, {1, 1}, {7, 3}, {13, 5}, {200, 2}, {33, 9}}
	for _, sc := range scenarios {
		for name, o := range optionVariants() {
			m, s, so := buildScenario(t, sc)
			o.Header = so.Header
			o.Detailed = o.Detailed || so.Detailed
			for _, sz := range sizes {
				t.Run(fmt.Sprintf("%s/%s/%dx%d", sc.name, name, sz[0], sz[1]), func(t *testing.T) {
					m.Bottom()
					assertViewShape(t, m.View(s, sz[0], sz[1], o), sz[0], sz[1])
					m.PageUp()
					assertViewShape(t, m.View(s, sz[0], sz[1], o), sz[0], sz[1])
					m.Top()
					assertViewShape(t, m.View(s, sz[0], sz[1], o), sz[0], sz[1])
				})
			}
		}
	}
}

// TestRenderersRespectWidth renders every block directly (without the
// viewport's safety truncation) and checks the width bound.
func TestRenderersRespectWidth(t *testing.T) {
	for _, sc := range scenarios {
		for name, o := range optionVariants() {
			m, s, so := buildScenario(t, sc)
			o.Header = testHeader
			o.Detailed = o.Detailed || so.Detailed
			m.View(s, 80, 24, o)
			for _, w := range []int{120, 80, 60, 40, 21, 9, 3} {
				c := RenderCtx{S: s, W: w, O: o.withDefaults()}
				for _, b := range m.blocks {
					var ls []string
					switch b.kind {
					case blockHeader:
						ls = renderHeader(o.Header, c)
					case blockItem:
						ls = renderItem(b.item, c)
					case blockSummary:
						ls = renderSummary(s.Turn(b.turnID), s, c)
					case blockStream:
						ls = m.renderStream(s.Stream(b.turnID), c)
					}
					for i, l := range ls {
						if got := term.Width(l); got > w {
							t.Errorf("%s/%s w=%d block %s line %d: %d cells: %q", sc.name, name, w, b.key, i, got, ansi.Strip(l))
						}
						if strings.Contains(l, "\n") || openStyle(l) {
							t.Errorf("%s/%s w=%d block %s line %d: newline or open style: %q", sc.name, name, w, b.key, i, l)
						}
					}
				}
			}
		}
	}
}

func TestFollowScrollAndBottom(t *testing.T) {
	m := New()
	f := longSession(t, m, 12)
	o := opts()
	const w, h = 60, 10
	bottom := strip(m.View(f.s, w, h, o))
	if !m.Following() {
		t.Fatal("a new transcript should follow")
	}
	if !strings.HasPrefix(bottom[h-1], "✻ ") {
		t.Fatalf("following view should end with the last summary, got %q", bottom[h-1])
	}

	m.ScrollBy(-1)
	if m.Following() {
		t.Fatal("scrolling up must disable follow")
	}
	up1 := strip(m.View(f.s, w, h, o))
	if got, want := strings.Join(up1[1:h-1], "\n"), strings.Join(bottom[:h-2], "\n"); got != want {
		t.Errorf("one line up:\n%s\nwant rows shifted down by one:\n%s", got, want)
	}

	m.ScrollBy(1)
	if !m.Following() {
		t.Fatal("scrolling back to the bottom must re-enable follow")
	}

	m.PageUp()
	half := strip(m.View(f.s, w, h, o))
	if got, want := strings.Join(half[h/2:h-1], "\n"), strings.Join(bottom[:h/2-1], "\n"); got != want {
		t.Errorf("page up should scroll half a viewport:\n%s\nwant:\n%s", got, want)
	}
	m.PageDown()
	if !m.Following() {
		t.Fatal("page down back to the bottom must follow")
	}

	m.Top()
	top := strip(m.View(f.s, w, h, o))
	if m.Following() || !strings.HasPrefix(top[0], "❯ question 1") {
		t.Fatalf("Top: following=%v first row %q", m.Following(), top[0])
	}
	m.ScrollBy(2)
	down2 := strip(m.View(f.s, w, h, o))
	// The prompt scrolled away: the sticky header covers the first row.
	if !strings.HasPrefix(down2[0], "❯ question 1") || m.HitTest(0).Kind != HitSticky {
		t.Errorf("sticky header missing: %q", down2[0])
	}
	if got, want := strings.Join(down2[1:h-3], "\n"), strings.Join(top[3:h-1], "\n"); got != want {
		t.Errorf("two lines down from the top:\n%s\nwant:\n%s", got, want)
	}
	m.ScrollBy(-100)
	if got := strip(m.View(f.s, w, h, o)); got[0] != top[0] {
		t.Errorf("scrolling past the top should stop at the top, got %q", got[0])
	}
	m.ScrollBy(10_000)
	if !m.Following() {
		t.Fatal("scrolling past the bottom must follow")
	}
	m.Top()
	m.Bottom()
	if !m.Following() {
		t.Fatal("Bottom must follow")
	}
}

func TestShortTranscriptKeepsFollowing(t *testing.T) {
	m := New()
	f := newFx(t).withModel(m)
	f.at = t0.Add(-time.Minute)
	f.startTurn("T1", "hello")
	o := opts()
	o.Header = testHeader
	lines := strip(m.View(f.s, 80, 24, o))
	if lines[0] != "" || !strings.Contains(lines[1], "sxh v0.1.0") || lines[4] != "" || lines[5] != "" || !strings.HasPrefix(lines[6], "❯ hello") {
		t.Fatalf("short content must be top-aligned with two blank rows after the header:\n%s", strings.Join(lines, "\n"))
	}
	m.ScrollBy(-5)
	m.PageUp()
	m.Top()
	if !m.Following() {
		t.Fatal("a transcript that fits has nothing to scroll: keep following")
	}
}

func TestPillAndNewMessages(t *testing.T) {
	m := New()
	f := longSession(t, m, 6)
	o := opts()
	const w, h = 60, 10
	m.View(f.s, w, h, o)
	m.PageUp()
	scrolled := strip(m.View(f.s, w, h, o))
	jump := "Jump to bottom (ctrl+End) ↓"
	if !strings.HasSuffix(scrolled[h-1], jump) {
		t.Fatalf("scrolled up without news: want %q at the right edge, got %q", jump, scrolled[h-1])
	}

	f.startTurn("T99", "a new question from another client")
	if got := m.NewMessages(); got != 1 {
		t.Fatalf("NewMessages = %d, want 1", got)
	}
	after := strip(m.View(f.s, w, h, o))
	if after[0] != scrolled[0] {
		t.Errorf("new items must not move a scrolled view: %q became %q", scrolled[0], after[0])
	}
	pill := "1 new message (ctrl+End) ↓"
	checkCentred(t, after[h-1], pill, w)

	f.assistant("T99", "first")
	f.assistant("T99", "second")
	pill = "3 new messages (ctrl+End) ↓"
	checkCentred(t, strip(m.View(f.s, w, h, o))[h-1], pill, w)

	m.Bottom()
	if m.NewMessages() != 0 || !m.Following() {
		t.Fatal("Bottom must clear the count and follow")
	}
	f.assistant("T99", "third")
	if m.NewMessages() != 0 {
		t.Fatal("items that arrive while following are not counted")
	}
	if last := strip(m.View(f.s, w, h, o)); strings.Contains(strings.Join(last, "\n"), "ctrl+End") {
		t.Fatal("no pill while following")
	}
}

func checkCentred(t *testing.T, row, pill string, w int) {
	t.Helper()
	i := strings.Index(row, pill)
	if i < 0 {
		t.Fatalf("pill %q missing from %q", pill, row)
	}
	col := term.Width(row[:i]) - 1 // the pill has one space of padding
	want := (w - term.Width(pill) - 2) / 2
	if col != want {
		t.Errorf("pill at column %d, want centred at %d: %q", col, want, row)
	}
}

func TestAnchorSurvivesResize(t *testing.T) {
	m := New()
	f := longSession(t, m, 12)
	o := opts()
	m.View(f.s, 80, 12, o)
	m.ScrollBy(-30)
	at80 := strip(m.View(f.s, 80, 12, o))
	key, off := m.anchorKey, m.anchorOff
	if key == "" {
		t.Fatal("scrolling up must set an anchor")
	}

	narrow := m.View(f.s, 30, 12, o)
	if m.anchorKey != key || m.anchorOff != off {
		t.Fatalf("resize changed the anchor: %s+%d → %s+%d", key, off, m.anchorKey, m.anchorOff)
	}
	i := m.index[key]
	if len(m.visible) == 0 || m.visible[0] != key {
		t.Fatalf("first visible block after resize = %v, want %s", m.visible, key)
	}
	row, p := 0, pos{i, min(off, m.slot(i)-1)}
	if m.HitTest(0).Kind == HitSticky {
		row, p = 1, m.move(p, 1) // the sticky header covers the first row
	}
	if want := m.slotLine(p.i, p.off); narrow[row] != want {
		t.Errorf("row %d after resize = %q, want line %d of block %d: %q", row, narrow[row], p.off, p.i, want)
	}

	back := strip(m.View(f.s, 80, 12, o))
	if strings.Join(back, "\n") != strings.Join(at80, "\n") {
		t.Errorf("resizing back must restore the same view:\n%s\nwant:\n%s", strings.Join(back, "\n"), strings.Join(at80, "\n"))
	}
}

func TestRenderCache(t *testing.T) {
	sc := scenarios[4] // tools: a running and a pending tool
	if sc.name != "tools" {
		t.Fatal("scenario order changed")
	}
	m := New()
	f := newFx(t).withModel(m)
	o := opts()
	sc.build(f, &o)
	m.View(f.s, 80, 40, o)
	r0 := m.renders
	m.View(f.s, 80, 40, o)
	if m.renders != r0 {
		t.Fatalf("unchanged revisions re-rendered %d blocks", m.renders-r0)
	}

	f.toolOutput("c5", "tick 5\n") // bumps the running call's revision only
	m.View(f.s, 80, 40, o)
	if d := m.renders - r0; d != 1 {
		t.Fatalf("one changed item re-rendered %d blocks, want 1", d)
	}

	r1 := m.renders
	o.Now = o.Now.Add(anim.BlinkPeriod) // blink phase flips for the pending and running bullets
	m.View(f.s, 80, 40, o)
	if d := m.renders - r1; d != 1 {
		t.Fatalf("a blink flip re-rendered %d blocks, want 1 (the group of the running and pending calls)", d)
	}

	r2 := m.renders
	m.View(f.s, 81, 40, o)
	if m.renders-r2 < len(m.blocks) {
		t.Fatalf("a width change must re-render every visible block (got %d of %d)", m.renders-r2, len(m.blocks))
	}
}

// TestViewRendersOnlyVisibleBlocks checks virtualisation: a long
// transcript renders the blocks in the viewport (plus the one above, for
// the spacing rule), not the whole history.
func TestViewRendersOnlyVisibleBlocks(t *testing.T) {
	m := New()
	f := longSession(t, m, 60)
	m.View(f.s, 80, 10, opts())
	if len(m.blocks) < 150 || m.renders > 6 {
		t.Fatalf("%d blocks, %d rendered for a 10-row view", len(m.blocks), m.renders)
	}
	m.Top()
	r := m.renders
	m.View(f.s, 80, 10, opts())
	if d := m.renders - r; d > 5 {
		t.Fatalf("the top of the history rendered %d blocks", d)
	}
}

func TestAnimating(t *testing.T) {
	m, s, o := buildScenario(t, scenarios[4]) // tools
	m.View(s, 80, 40, o)
	if !m.Animating(s, o) {
		t.Fatal("a visible running tool animates")
	}
	reduced := o
	reduced.Motion = anim.MotionReduced
	if !m.Animating(s, reduced) {
		t.Fatal("a running tool's elapsed time ticks even with reduced motion")
	}

	m, s, o = buildScenario(t, scenarios[3]) // markdown: finished
	m.View(s, 80, 40, o)
	if m.Animating(s, o) {
		t.Fatal("a finished transcript does not animate")
	}

	m = New()
	f := newFx(t).withModel(m)
	f.at = t0.Add(-time.Second)
	f.startTurn("T1", "list it")
	f.call("T1", "c1", "Bash", map[string]any{"command": "ls"})
	o = opts()
	m.View(f.s, 80, 24, o)
	if !m.Animating(f.s, o) {
		t.Fatal("a pending tool blinks with full motion")
	}
	o.Motion = anim.MotionReduced
	if m.Animating(f.s, o) {
		t.Fatal("a pending tool is static with reduced motion")
	}
}

func TestToolBulletBlinks(t *testing.T) {
	m := New()
	f := newFx(t).withModel(m)
	f.at = t0
	f.startTurn("T1", "list it")
	f.call("T1", "c1", "Bash", map[string]any{"command": "ls"})
	o := opts()
	o.Detailed = true // collapsed, the call is a group (TestGroupRunningShowsLatest)
	row := func(o Options) string {
		for _, l := range strip(m.View(f.s, 80, 24, o)) {
			if strings.Contains(l, "Bash(ls)") {
				return l
			}
		}
		t.Fatal("tool row missing")
		return ""
	}
	if got := row(o); got != "● Bash(ls)" {
		t.Errorf("on phase: %q", got)
	}
	o.Now = t0.Add(anim.BlinkPeriod)
	if got := row(o); got != "  Bash(ls)" {
		t.Errorf("off phase: %q", got)
	}
	o.Motion = anim.MotionReduced
	if got := row(o); got != "● Bash(ls)" {
		t.Errorf("reduced motion never blinks: %q", got)
	}
}

func TestToolHeaderWrapsAndCuts(t *testing.T) {
	m := New()
	f := newFx(t).withModel(m)
	f.at = t0.Add(-time.Minute)
	f.startTurn("T1", "x")
	f.runTool("T1", "c1", "Deploy", map[string]any{"target": strings.Repeat("echo word; ", 30) + "true"}, "ok", false)
	header := func(o Options) []string {
		t.Helper()
		lines := strip(m.View(f.s, 60, 24, o))
		for i, l := range lines {
			if strings.HasPrefix(l, "● Deploy(") {
				return lines[i:]
			}
		}
		t.Fatalf("no header in\n%s", strings.Join(lines, "\n"))
		return nil
	}
	hdr := header(opts())
	if !strings.HasPrefix(hdr[1], "      ") || strings.HasPrefix(hdr[1], "       ") || !strings.HasSuffix(hdr[1], "…)") {
		t.Errorf("second header row must hang at 6 columns and end in …): %q", hdr[1])
	}
	if !strings.HasPrefix(hdr[2], "  ⎿ \u00a0ok") {
		t.Errorf("the header is cut to two rows, then the result: %q", hdr[2])
	}
	// The detailed view shows all of it, under the bracket (Claude Code
	// 2.1.358, live, OWN-122).
	o := opts()
	o.Detailed = true
	hdr = header(o)
	n := 0
	for n < len(hdr) && !strings.HasPrefix(hdr[n], "  ⎿") {
		n++
	}
	if n < 6 || !strings.HasPrefix(hdr[1], "        ") || strings.HasPrefix(hdr[1], "         ") || strings.HasSuffix(hdr[1], "…)") || !strings.HasSuffix(hdr[n-1], `true"})`) {
		t.Errorf("the detailed header shows every row under the bracket: %q", hdr[:n])
	}
}

func TestTurnSummaryVariants(t *testing.T) {
	m := New()
	f := newFx(t).withModel(m)
	f.at = t0.Add(-time.Hour)
	f.startTurn("T1", "x")
	f.tick(28 * time.Second)
	f.finish("T1", state.TurnCompleted, "")
	o := opts()
	o.Clock, o.PlainVerbs = anim.Clock24(), true
	got := strip(m.View(f.s, 80, 24, o))[2]
	if want := "✻ Worked for 28s · done 11:00"; got != want {
		t.Errorf("summary = %q, want %q", got, want)
	}
	o.Clock, o.PlainVerbs = anim.TimeFormat{}, false
	got = strip(m.View(f.s, 80, 24, o))[2]
	if want := "✻ " + anim.VerbFor("T1", false).Past + " for 28s · done 11:00 AM"; got != want {
		t.Errorf("summary = %q, want %q", got, want)
	}
}

func TestStreamReplacedByDurableItem(t *testing.T) {
	m := New()
	f := newFx(t).withModel(m)
	f.at = t0.Add(-time.Minute)
	f.startTurn("T1", "x")
	f.delta("T1", "The answer is 42.\n")
	view := strings.Join(strip(m.View(f.s, 80, 24, opts())), "\n")
	if strings.Count(view, "The answer is 42.") != 1 {
		t.Fatalf("streamed text should show once:\n%s", view)
	}
	f.assistant("T1", "The answer is 42.")
	view = strings.Join(strip(m.View(f.s, 80, 24, opts())), "\n")
	if strings.Count(view, "The answer is 42.") != 1 {
		t.Fatalf("the durable item replaces the stream, no duplicate:\n%s", view)
	}
}

func TestUntrustedTextNeutralised(t *testing.T) {
	m, s, o := buildScenario(t, scenarios[8])
	if scenarios[8].name != "untrusted" {
		t.Fatal("scenario order changed")
	}
	// The shell call folds into a group: check the detailed view too, which
	// shows its command and output, and a running group's hint.
	o2 := o
	o2.Detailed = true
	f := newFx(t)
	f.startTurn("T1", "x")
	f.call("T1", "c1", "Bash", map[string]any{"command": "echo \x1b[2J\x1b]0;pwned\x07 ⁦x⁩\n‮evil‬ \u009b31m"})
	m3 := New()
	views := [][]string{}
	for _, sz := range goldenSizes {
		views = append(views, m.View(s, sz[0], sz[1], o), m.View(s, sz[0], sz[1], o2), m3.View(f.s, sz[0], sz[1], o))
	}
	if hint := strings.Join(strip(views[2]), "\n"); !strings.Contains(hint, "⎿  $ echo") || !strings.Contains(hint, "evil") {
		t.Fatalf("running group hint:\n%s", hint)
	}
	for _, v := range views {
		for _, l := range v {
			// Remove the sequences sxh itself emits: SGR and OSC 8.
			rest := sgrRE(l)
			if strings.ContainsAny(rest, "\x1b\x07\u009b‮‬⁦⁩​") {
				t.Errorf("untrusted control survived: %q", l)
			}
			if strings.Contains(l, "evil") && strings.Contains(l, "\x1b]8;;http://evil") {
				t.Errorf("a hyperlink from model text was passed through: %q", l)
			}
			if strings.Contains(l, "javascript:") {
				t.Errorf("javascript: link emitted: %q", l)
			}
		}
	}
}

// sgrRE strips SGR sequences and OSC 8 hyperlinks (the only escapes the
// transcript may emit).
func sgrRE(l string) string {
	var b strings.Builder
	for i := 0; i < len(l); {
		switch {
		case strings.HasPrefix(l[i:], "\x1b["):
			j := i + 2
			for j < len(l) && (l[j] == ';' || (l[j] >= '0' && l[j] <= '9')) {
				j++
			}
			if j < len(l) && l[j] == 'm' {
				i = j + 1
				continue
			}
		case strings.HasPrefix(l[i:], "\x1b]8;"):
			if k := strings.IndexByte(l[i:], '\x07'); k >= 0 {
				i += k + 1
				continue
			}
		}
		b.WriteByte(l[i])
		i++
	}
	return b.String()
}

// CONF-164: autoScrollEnabled false: new content leaves a view at the
// bottom where it is; the pill counts it; Bottom follows again.
func TestAutoScrollOffKeepsTheView(t *testing.T) {
	m := New()
	m.SetAutoScroll(false)
	f := longSession(t, m, 6)
	o := opts()
	const w, h = 60, 10
	before := strip(m.View(f.s, w, h, o))
	f.startTurn("T99", "a new question")
	if m.Following() || m.NewMessages() != 1 {
		t.Fatalf("following %v, new %d", m.Following(), m.NewMessages())
	}
	after := strip(m.View(f.s, w, h, o))
	// Row 0 carries the sticky prompt header and the last row the pill.
	if strings.Join(after[1:h-1], "\n") != strings.Join(before[1:h-1], "\n") {
		t.Fatalf("the view moved:\n%s\nbecame\n%s", strings.Join(before, "\n"), strings.Join(after, "\n"))
	}
	m.SetAutoScroll(true)
	m.Bottom()
	f.assistant("T99", "x")
	if !m.Following() {
		t.Fatal("auto-scroll on: the view must follow")
	}
}
