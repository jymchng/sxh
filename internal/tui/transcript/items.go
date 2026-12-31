package transcript

import (
	"encoding/json"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// Built-in item renderers (design §2.3). Each is registered under its item
// type and can be replaced with RegisterItemRenderer.

func init() {
	RegisterItemRenderer(state.ItemUser, renderUser)
	RegisterItemRenderer(state.ItemAssistant, renderAssistant)
	RegisterItemRenderer(state.ItemToolCall, renderToolCall)
	RegisterItemRenderer(state.ItemToolResult, renderOrphanResult)
	RegisterItemRenderer(state.ItemReasoning, renderReasoning)
	RegisterItemRenderer(state.ItemSystem, renderSystem)
	RegisterItemRenderer(state.ItemAPISystem, func(*state.Item, RenderCtx) []string { return nil })
	RegisterItemOverride(ItemContext, hideModelOnlyContext)
	RegisterItemOverride(ItemContext, renderRecalled)
	RegisterItemOverride(ItemContext, renderApprovalNote)
}

// recalledPathRE finds the header of each memory of a recall item.
var recalledPathRE = regexp.MustCompile(`(?m)^Memory: (.+):$`)

// renderRecalled is the row of a memory recall (the daemon's context
// item of source "relevant_memories"), as Claude Code shows its
// relevant_memories attachment: "Recalled N memories", the count in
// bold, and in the detailed transcript the files below.
// renderApprovalNote draws the note a person gave with their "Yes" to a
// tool call as their prompt ("❯ and be careful"), as Claude Code 2.1.351
// does (live 2026-12-17, captures cc-2.1.351/r3-tui).
func renderApprovalNote(it *state.Item, c RenderCtx) ([]string, bool) {
	var v struct {
		Text   string `json:"text"`
		Source string `json:"source"`
	}
	if json.Unmarshal(it.Content, &v) != nil || v.Source != "approval_note" {
		return nil, false
	}
	return UserPrompt(v.Text, c.W, c.O, UserPromptStyle{Glyph: true}), true
}

func renderRecalled(it *state.Item, c RenderCtx) ([]string, bool) {
	var v struct {
		Text   string `json:"text"`
		Source string `json:"source"`
	}
	if json.Unmarshal(it.Content, &v) != nil || v.Source != "relevant_memories" {
		return nil, false
	}
	found := recalledPathRE.FindAllStringSubmatch(v.Text, -1)
	if len(found) == 0 {
		return nil, true
	}
	dim := c.O.Theme.Spec(theme.Subtle)
	bold := dim
	bold.Bold = true
	noun := "memories"
	if len(found) == 1 {
		noun = "memory"
	}
	ls := []sline{{span{text: "  Recalled ", sp: dim}, span{text: strconv.Itoa(len(found)), sp: bold}, span{text: " " + noun, sp: dim}}}
	if c.O.Detailed {
		for _, f := range found {
			l := connector(c).prefixed()
			ls = append(ls, append(l, span{text: term.Sanitize(f[1], term.Inline), sp: dim}))
		}
	}
	return fitLines(ls, c.W), true
}

// ItemContext is the daemon's extra-context item ({text, source}).
const ItemContext = "context"

// modelOnlySources are the sources of the context items only the model
// reads. Claude Code renders their attachments as nothing, in the
// detailed (ctrl+o) transcript too: total_tokens_reminder is one of the
// attachment types its message list drops (bundle: $Ki over the OE
// list, filtered out by Ii before rendering); "interrupt" is the
// interruption a refused call records and "tool_followup" a tool's
// follow-up text; "resume" the meta prompt of a turn resumed after a
// crash (Claude Code's isMeta "Continue from where you left off. …").
var modelOnlySources = map[string]bool{
	"total_tokens_reminder": true,
	"interrupt":             true,
	"tool_followup":         true,
	"resume":                true,
	// The hook's text after a prompt it stopped (the notice below shows
	// it) and the notes of a retried refusal.
	"prompt_hook":   true,
	"refusal_retry": true,
	// The instruction files as first sent, and what a resume re-read
	// (sxh-daemon's record; Claude Code keeps them as attachments).
	"instructions":        true,
	"instructions_reread": true,
}

// hideModelOnlyContext keeps the context items only the model reads out
// of every view of the transcript.
func hideModelOnlyContext(it *state.Item, _ RenderCtx) ([]string, bool) {
	var v struct {
		Source string `json:"source"`
	}
	if json.Unmarshal(it.Content, &v) != nil || !modelOnlySources[v.Source] {
		return nil, false
	}
	return nil, true
}

// interruptedText is the row under a tool or turn the user interrupted.
const interruptedText = "What should sxh do instead?"

// renderItem dispatches to the registered renderer. A Missing stub (the
// content could not be fetched) renders as a dim placeholder.
func renderItem(it *state.Item, c RenderCtx) []string {
	ls := renderItemRows(it, c)
	if it.Type == state.ItemToolCall && !it.Missing && c.S != nil {
		if cid, _, _ := it.ToolCall(); cid != "" {
			ls = append(ls, loadedRows(c.S.LoadedBy(cid), c)...)
		}
	}
	return ls
}

// loadedRows are Claude Code's `⎿  Loaded <path>` rows (MEM-04): the
// instruction files a tool call loaded, the path in bold.
func loadedRows(paths []string, c RenderCtx) []string {
	var out []string
	for _, p := range paths {
		l := connector(c).prefixed()
		l = append(l, plainSpan("Loaded "), span{text: term.Sanitize(p, term.Inline), sp: theme.Spec{Bold: true}})
		out = append(out, fitLines([]sline{l}, c.W)...)
	}
	return out
}

func renderItemRows(it *state.Item, c RenderCtx) []string {
	if it.Missing {
		return renderMissing(c)
	}
	switch it.Type {
	case state.ItemToolCall:
		if ls, ok := renderBrief(it, c); ok {
			return ls
		}
	case state.ItemUser:
		if _, _, channel := channelOfUser(c.S, it); channel {
			break
		}
		if _, retry := retryOfUser(it); !retry && chatView(c) {
			return renderChatPrompt(it, c)
		}
	}
	for _, o := range overridesFor(it.Type) {
		if lines, ok := o(it, c); ok {
			return lines
		}
	}
	if r := itemRenderer(it.Type); r != nil {
		return r(it, c)
	}
	return renderUnknown(it, c)
}

func renderMissing(c RenderCtx) []string {
	l := connector(c).prefixed()
	l = append(l, tokSpan(c.O.Theme, theme.Subtle, "(content unavailable)"))
	return fitLines([]sline{l}, c.W)
}

// renderUser renders a user message (REND-02): `❯ ` then the text, with
// continuation lines indented two columns, every row on the
// UserMessageBg band at the full width.
func renderUser(it *state.Item, c RenderCtx) []string {
	if g, ok := retryOfUser(it); ok {
		if g.Drawn {
			return nil
		}
		return RetryNotice(g, c)
	}
	if server, content, ok := channelOfUser(c.S, it); ok {
		return channelRow(server, content, c)
	}
	rows := UserPrompt(it.Text(), c.W, c.O, UserPromptStyle{Glyph: true})
	if c.O.FromLabel != "" && firstUserItem(c.S) == it {
		// An agent's view opens with who sent its prompt (Claude Code
		// 2.1.339, live: `› From main`, subtle, right above the prompt).
		o := c.O.withDefaults()
		head := sline{tokSpan(o.Theme, theme.Subtle, o.Glyphs.Message+" From "+term.Sanitize(c.O.FromLabel, term.Inline))}
		rows = append(fitLines([]sline{head}, c.W), rows...)
	}
	if by := promptClient(it); by != "" && c.O.ClientID != "" && by != c.O.ClientID {
		// Sent by another client attached to the session (several
		// clients on one session is sxh's design, SESS-02).
		o := c.O.withDefaults()
		head := sline{tokSpan(o.Theme, theme.Subtle, o.Glyphs.Message+" from "+term.Sanitize(by, term.Inline))}
		rows = append(fitLines([]sline{head}, c.W), rows...)
	}
	rows = append(rows, unusableImageRows(it, c)...)
	rows = append(rows, imageRows(it, c)...)
	return append(rows, mentionRows(it, c)...)
}

// unusableImageRows are the prompt rows Claude Code 2.1.354 shows for the
// images the model did not get (live, captures
// cc-2.1.354/damaged-images): the text it got instead.
func unusableImageRows(it *state.Item, c RenderCtx) []string {
	var rows []string
	for _, im := range it.PromptImages() {
		if im.Error != "" {
			rows = append(append(rows, ""), UserPrompt("[Image could not be processed: "+im.Error+"]", c.W, c.O, UserPromptStyle{Glyph: true})...)
		}
	}
	return rows
}

// imageRows are the rows Claude Code 2.1.351 shows right under a prompt
// sent with images (live, captures cc-2.1.351/r3-tui): one
// "  ⎿  [Image #N]" row per image, the connector dim and the chip in
// the text colour, a link to the file the image was saved to. Where
// thumbnails are on, the picture's box follows its row.
func imageRows(it *state.Item, c RenderCtx) []string {
	images := it.PromptImages()
	if len(images) == 0 {
		return nil
	}
	th := c.O.withDefaults().Theme
	var rows []string
	for _, im := range images {
		if im.Error != "" {
			continue
		}
		chip := span{text: "[Image #" + strconv.Itoa(im.N) + "]", sp: th.Spec(theme.Text)}
		if c.O.Hyperlinks && strings.HasPrefix(im.Path, "/") {
			chip.link = linkTarget((&url.URL{Scheme: "file", Path: im.Path}).String())
		}
		rows = append(rows, fitLines([]sline{sline{chip}.prefixed(connector(c)...)}, c.W)...)
		rows = append(rows, thumbBox(im.Path, c)...)
	}
	return rows
}

// mentionRows are the rows Claude Code 2.1.339 shows right under a prompt
// for what its "@" mentions read (the item's "mentions", written by the
// daemon): "⎿  Read README.md (5 lines)", "Listed directory src/",
// "Referenced huge.txt (not read: too large, 394.5KB)", "Read MCP
// resource todo from docs", dim with the path or name bold.
func mentionRows(it *state.Item, c RenderCtx) []string {
	var content struct {
		Mentions []struct {
			Type   string `json:"type"`
			Path   string `json:"path"`
			Detail string `json:"detail"`
			Server string `json:"server"`
			Name   string `json:"name"`
		} `json:"mentions"`
	}
	if json.Unmarshal(it.Content, &content) != nil || len(content.Mentions) == 0 {
		return nil
	}
	th := c.O.withDefaults().Theme
	dim := th.Spec(theme.Subtle)
	bold := dim.Merge(theme.Spec{Bold: true})
	text := func(s string) span { return span{text: term.Sanitize(s, term.Inline), sp: dim} }
	strong := func(s string) span { return span{text: term.Sanitize(s, term.Inline), sp: bold} }
	var lines []sline
	for _, m := range content.Mentions {
		var l sline
		switch m.Type {
		case "file":
			l = sline{text("Read "), strong(m.Path)}
			if m.Detail != "" {
				l = append(l, text(" ("+m.Detail+")"))
			}
		case "directory":
			l = sline{text("Listed directory "), strong(m.Path)}
		case "too_large":
			l = sline{text("Referenced "), strong(m.Path), text(" (not read: too large, " + m.Detail + ")")}
		case "mcp_resource":
			verb := "Read"
			if m.Detail != "" {
				verb = "Did not read"
			}
			l = sline{text(verb + " MCP resource "), strong(m.Name), text(" from " + m.Server)}
			switch m.Detail {
			case "denied":
				l = append(l, text(" (blocked by permission settings)"))
			case "needs_permission":
				l = append(l, text(" (Claude must ask first)"))
			}
		case "ide_selection":
			// The editor selection the prompt was sent with (Claude Code
			// 2.1.346: "⧉ Selected 2 lines from a.txt in Visual Studio
			// Code", the count and path bold).
			num, unit, _ := strings.Cut(m.Detail, " ")
			l = sline{text("⧉ Selected "), strong(num), text(" " + unit + " from "), strong(m.Path), text(" in " + m.Name)}
		default:
			continue
		}
		lines = append(lines, l.prefixed(connector(c)...))
	}
	return fitLines(lines, c.W)
}

// promptClient is the client that sent a prompt ("" when the item does
// not say: an older daemon, or an input that came from no client).
func promptClient(it *state.Item) string {
	var c struct {
		Client string `json:"client"`
	}
	_ = json.Unmarshal(it.Content, &c)
	return c.Client
}

// firstUserItem is the first user message of the session (an agent's
// prompt in its own session).
func firstUserItem(s *state.Session) *state.Item {
	if s == nil || s.HasOlder() {
		return nil // the session's first items are not loaded (PERF-HIST-05)
	}
	for _, it := range s.Items() {
		if it.Type == state.ItemUser {
			return it
		}
	}
	return nil
}

// UserPromptStyle varies a user prompt drawn outside the transcript.
type UserPromptStyle struct {
	// Glyph starts the first row with the prompt glyph; without it the
	// first row is indented like the others (a second queued prompt).
	Glyph bool
	// Dim draws the text in the subtle colour on the band (queued).
	Dim bool
	// Selected draws the text and glyph in the suggestion colour (the
	// queued prompt chosen with Up, COMP-36).
	Selected bool
	// MaxLines keeps the first n lines of the text and adds
	// "… +N lines" (0 keeps all).
	MaxLines int
	// Bang draws a user "!" command: the `!` glyph in the shell colour
	// on the bash band (Claude Code's bashBorder on
	// bashMessageBackgroundColor), the text as typed.
	Bang bool
	// Plain draws the text as typed, without inline-code colouring (a
	// recorded slash command, "❯ /export notes").
	Plain bool
}

// UserPrompt renders text the way the transcript draws a user message:
// the prompt glyph, the text wrapped to w with a two-column indent,
// backticked spans coloured as inline code, and every row padded to w on
// the UserMessageBg band. Under NO_COLOR the band is empty and the glyph
// is bold. The app uses it for prompts that are sent or queued but not
// yet in the transcript, so they do not change look when they land.
func UserPrompt(text string, w int, o Options, st UserPromptStyle) []string {
	o = o.withDefaults()
	th, g := o.Theme, o.Glyphs
	txt := strings.TrimRight(term.Sanitize(text, term.Prose), "\n ")
	if st.MaxLines > 0 {
		if ls := strings.Split(txt, "\n"); len(ls) > st.MaxLines {
			txt = strings.Join(ls[:st.MaxLines], "\n") + "\n… +" + itoa(len(ls)-st.MaxLines) + " lines"
		}
	}
	glyph := g.Prompt
	bandTok := theme.UserMessageBg
	spans := userSpans(txt, th)
	if st.Plain {
		spans = []span{plainSpan(txt)}
	}
	if st.Bang {
		glyph, bandTok = "!", theme.BashMessageBg
		spans = []span{plainSpan(txt)}
	}
	pw := term.Width(glyph) + 1
	lines := wrapSpans(spans, w-pw, w-pw)
	band := th.Spec(bandTok)
	if st.Dim {
		// Subtle text on the band; in 16 colours subtle is bright black,
		// the band itself, so the text is faint instead.
		if sub := th.Spec(theme.Subtle).FG; sub != nil && !th.ANSI16 {
			band.FG = sub
		} else {
			band.Faint = true
		}
	}
	prompt := theme.Spec{}
	if th.NoColor {
		prompt.Bold = true
	} else if st.Bang {
		prompt.FG = th.Spec(theme.ShellBorder).FG
	}
	if st.Selected {
		if fg := th.Spec(theme.Suggestion).FG; fg != nil {
			band.FG, prompt.FG = fg, fg
		}
		band.Bold = th.NoColor
	}
	out := make([]string, len(lines))
	for i, l := range lines {
		if i == 0 && st.Glyph {
			l = l.prefixed(span{text: glyph, sp: prompt}, plainSpan(" "))
		} else {
			l = l.prefixed(plainSpan(strings.Repeat(" ", pw)))
		}
		if !band.IsZero() {
			l = l.pad(w)
		}
		out[i] = truncSpans(l, w, "").render(band)
	}
	return out
}

// userSpans colours backticked runs as inline code (as Markdown code
// spans in answers), keeping the backticks: the text stays what the user
// typed. A run closes at the next run of the same length on the same
// line; an unmatched run is plain text.
func userSpans(txt string, th *theme.Theme) []span {
	code := th.Spec(theme.Suggestion)
	var out []span
	plain := 0
	for i := 0; i < len(txt); {
		if txt[i] != '`' {
			i++
			continue
		}
		n := 1
		for i+n < len(txt) && txt[i+n] == '`' {
			n++
		}
		end := closeTicks(txt, i+n, n)
		if end < 0 {
			i += n
			continue
		}
		if plain < i {
			out = append(out, span{text: txt[plain:i]})
		}
		out = append(out, span{text: txt[i:end], sp: code})
		plain, i = end, end
	}
	if plain < len(txt) {
		out = append(out, span{text: txt[plain:]})
	}
	return out
}

// closeTicks returns the end of the run of exactly n backticks closing a
// code span opened before from, or -1 when the line has none.
func closeTicks(txt string, from, n int) int {
	for j := from; j < len(txt) && txt[j] != '\n'; {
		if txt[j] != '`' {
			j++
			continue
		}
		k := j
		for k < len(txt) && txt[k] == '`' {
			k++
		}
		if k-j == n {
			return k
		}
		j = k
	}
	return -1
}

// renderAssistant renders "● <markdown>" with continuation indent 2. The
// detailed view stamps it first, right-aligned: "12:58 PM <model>"
// (server time, REND-15).
func renderAssistant(it *state.Item, c RenderCtx) []string {
	txt := it.Text()
	if it.Display != nil {
		txt = *it.Display // a MessageDisplay hook's text, on screen only
	}
	if strings.TrimSpace(txt) == "" {
		return nil
	}
	out := bulletMarkdown(txt, c)
	switch {
	case it.CreatedAt.IsZero():
	case c.O.Detailed:
		out = append([]string{stampRow(it, c)}, out...)
	case c.O.Timestamps:
		stamp := term.Truncate(c.O.Clock.Format(it.CreatedAt), c.W)
		out = append([]string{c.O.Theme.Render(theme.Subtle, term.PadLeft(stamp, c.W))}, out...)
	}
	return out
}

// stampRow is the right-aligned "09:54 AM gpt-6-luna" row of the
// detailed view: a two-digit hour, one free column at the right edge
// (Claude Code 2.1.358, live; captures cc-2.1.358/composer).
func stampRow(it *state.Item, c RenderCtx) string {
	stamp := c.O.Clock.FormatPadded(it.CreatedAt)
	model := ""
	if c.S != nil {
		if t := c.S.Turn(it.TurnID); t != nil && t.Model != "" {
			model = t.Model
		} else {
			model = c.S.Model()
		}
	}
	if model = term.Sanitize(model, term.Inline); model != "" {
		stamp += " " + model
	}
	stamp = term.Truncate(stamp, max(c.W-1, 1))
	return c.O.Theme.Render(theme.Subtle, term.PadLeft(stamp, max(c.W-1, 1)))
}

// bulletMarkdown renders Markdown after a TextStrong bullet.
func bulletMarkdown(txt string, c RenderCtx) []string {
	return bulletLines(bulletMD(txt, c), true, c)
}

// bulletMD renders sanitised Markdown at the width left beside the bullet.
func bulletMD(txt string, c RenderCtx) []sline {
	bw := term.Width(c.O.Glyphs.Bullet) + 1
	return renderMarkdown(term.Sanitize(txt, term.Markdown), c.W-bw, c.O.Theme, c.O.Glyphs, mdOpts{links: c.O.Hyperlinks, noSyntax: c.O.NoSyntax, prose: c.O.MaxProseWidth, live: c.live, wide: c.wide})
}

// bulletLines puts the bullet before the first line (when first) and
// indents the others, then fits them to the width.
func bulletLines(md []sline, first bool, c RenderCtx) []string {
	if len(md) == 0 {
		return nil
	}
	th, g := c.O.Theme, c.O.Glyphs
	indent := plainSpan(strings.Repeat(" ", term.Width(g.Bullet)+1))
	for i, l := range md {
		switch {
		case i == 0 && first:
			md[i] = l.prefixed(tokSpan(th, theme.TextStrong, g.Bullet), plainSpan(" "))
		case len(l) > 0:
			md[i] = l.prefixed(indent)
		}
	}
	return fitLines(md, c.W)
}

// renderReasoning renders a reasoning item: one collapsed dim row, or in
// Detailed mode the thinking text (thinkingRows).
func renderReasoning(it *state.Item, c RenderCtx) []string {
	th, g := c.O.Theme, c.O.Glyphs
	sub := th.Spec(theme.Subtle)
	if !c.O.Detailed {
		if d, ok := reasoningTime(c.S, it); ok && d >= time.Second {
			return thoughtForRow(anim.FormatElapsed(d.Truncate(time.Second)), c)
		}
		return fitLines([]sline{{plainSpan("  "), span{text: g.Reasoning + " Thinking", sp: sub}}}, c.W)
	}
	return thinkingRows(it.ReasoningText(), c)
}

// thinkingRows is a thinking block in the detailed view, as Claude Code
// 2.1.341 draws it (capture cc-2.1.341/prose-cap/expanded.txt): the dim
// `∴` and the text as dim Markdown beside it, capped at maxProseWidth as
// an answer is; there is no `Thought for` row above it, and a block
// without text draws nothing.
func thinkingRows(text string, c RenderCtx) []string {
	th, g := c.O.Theme, c.O.Glyphs
	txt := strings.TrimSpace(term.Sanitize(text, term.Markdown))
	if txt == "" {
		return nil
	}
	gw := term.Width(g.Reasoning) + 1
	md := renderMarkdown(txt, c.W-gw, th, g, mdOpts{links: c.O.Hyperlinks, noSyntax: c.O.NoSyntax, prose: c.O.MaxProseWidth, cols: c.W, wide: c.wide})
	out := make([]string, len(md))
	lead := th.Render(theme.Subtle, g.Reasoning) + " "
	for i, l := range md {
		if l.width() > c.W-gw {
			l = truncSpans(l, c.W-gw, "")
		}
		if len(l) > 0 || i == 0 {
			out[i] = lead + l.render(theme.Spec{Faint: true})
		}
		lead = strings.Repeat(" ", gw)
	}
	return out
}

// reasoningDuration reads an optional duration from the item content
// (duration_ms, or started_at/ended_at). Today's daemon stores only the
// summary, so the collapsed row usually reads "∴ Thinking".
func reasoningDuration(it *state.Item) (time.Duration, bool) {
	var c struct {
		DurationMs int64      `json:"duration_ms"`
		StartedAt  *time.Time `json:"started_at"`
		EndedAt    *time.Time `json:"ended_at"`
	}
	if json.Unmarshal(it.Content, &c) != nil {
		return 0, false
	}
	switch {
	case c.DurationMs > 0:
		return time.Duration(c.DurationMs) * time.Millisecond, true
	case c.StartedAt != nil && c.EndedAt != nil && c.EndedAt.After(*c.StartedAt):
		return c.EndedAt.Sub(*c.StartedAt), true
	}
	return 0, false
}

// LevelGlyphNotice is the level of a system item drawn as Claude Code's
// "∷ <text>" notice row.
const LevelGlyphNotice = "glyph_notice"

// LevelAttached is the level of a dim "⎿  …" system row that hangs
// under the row before it with no blank row between them, as Claude Code
// 2.1.341 draws "⎿  1 agent type available" and "⎿  2 skills
// available" right under the prompt (captures cc-2.1.341/slash-a-l
// add-dir-skills.txt, skill-invocation/13-queued-done.txt).
const LevelAttached = "attached"

// attachedRow reports a system item drawn as a LevelAttached row.
func attachedRow(it *state.Item) bool {
	if it == nil || it.Type != state.ItemSystem {
		return false
	}
	var lv struct {
		Level string `json:"level"`
	}
	return json.Unmarshal(it.Content, &lv) == nil && lv.Level == LevelAttached
}

// commandOutputRow reports the output a built-in command sent to the
// model as its prompt (`/plan <description>`: a context item of source
// "command" holding <local-command-stdout>). Claude Code 2.1.358 draws
// it right under the command's line (live, captures
// cc-2.1.358/slash-5/plan-description.txt).
func commandOutputRow(it *state.Item) bool {
	if it == nil || it.Type != "context" {
		return false
	}
	var v struct {
		Source string `json:"source"`
		Text   string `json:"text"`
	}
	return json.Unmarshal(it.Content, &v) == nil && v.Source == "command" && strings.HasPrefix(v.Text, "<local-command-stdout>")
}

// renderSystem renders a system item as dim text indented 2.
func renderSystem(it *state.Item, c RenderCtx) []string {
	var lv struct {
		Level   string `json:"level"`
		Subtype string `json:"subtype"`
	}
	_ = json.Unmarshal(it.Content, &lv)
	if lv.Subtype == "away_summary" {
		return recapLine(it.Text(), c)
	}
	if lv.Level == "warning" {
		return warningLine(it.Text(), c)
	}
	if lv.Level == LevelGlyphNotice {
		return NoticeRow(it.Text(), c)
	}
	if lv.Level == LevelGlyphError {
		return ErrorNoticeRow(it.Text(), c)
	}
	return dimIndented(it.Text(), c)
}

// recapLine is the session recap as Claude Code 2.1.337 draws it:
// "※ recap: <text>" at column 0, the label bold and the text italic, all
// dim.
func recapLine(txt string, c RenderCtx) []string {
	txt = strings.TrimSpace(term.Sanitize(txt, term.Inline))
	if txt == "" {
		return nil
	}
	sub := c.O.Theme.Spec(theme.Subtle)
	label, body := sub, sub
	label.Bold, body.Italic = true, true
	mark := "※ "
	if c.O.Glyphs.ASCII {
		mark = "* "
	}
	// Column 0, not indented: wrapped lines continue under column 2
	// (Claude Code 2.1.339, captured live).
	// The text beside the mark is at most maxProseWidth wide (Claude
	// Code: the recap's box has maxWidth maxProseWidth).
	tw := c.W - 2
	if p := c.O.MaxProseWidth; p > 0 {
		tw = max(min(tw, p), 1)
	}
	ls := wrapSpans([]span{{text: mark, sp: sub}, {text: "recap: ", sp: label}, {text: txt, sp: body}}, tw+2, tw)
	for i, l := range ls {
		if i > 0 && len(l) > 0 {
			ls[i] = l.prefixed(plainSpan("  "))
		}
	}
	return fitLines(ls, c.W)
}

// warningLine is a warning system line, as Claude Code shows one: "⚠" and
// the text in the warning colour, wrapped under its first column.
func warningLine(txt string, c RenderCtx) []string {
	txt = strings.TrimSpace(term.Sanitize(txt, term.Inline))
	if txt == "" {
		return nil
	}
	sp := c.O.Theme.Spec(theme.Warning)
	mark := "⚠ "
	if c.O.Glyphs.ASCII {
		mark = "! "
	}
	ls := wrapSpans([]span{{text: mark + txt, sp: sp}}, c.W-2, c.W-4)
	for i, l := range ls {
		pad := "  "
		if i > 0 {
			pad = "    "
		}
		if len(l) > 0 {
			ls[i] = l.prefixed(plainSpan(pad))
		}
	}
	return fitLines(ls, c.W)
}

// renderUnknown renders an item type this client does not know as a
// generic dim line (older clients must still show newer kinds).
func renderUnknown(it *state.Item, c RenderCtx) []string {
	if strings.TrimSpace(it.Text()) != "" {
		return dimIndented(it.Text(), c)
	}
	return dimIndented("("+term.Sanitize(it.Type, term.Inline)+")", c)
}

func dimIndented(txt string, c RenderCtx) []string {
	txt = strings.TrimSpace(term.Sanitize(txt, term.Prose))
	if txt == "" {
		return nil
	}
	sub := c.O.Theme.Spec(theme.Subtle)
	ls := wrapSpans([]span{{text: txt, sp: sub}}, c.W-2, c.W-2)
	for i, l := range ls {
		if len(l) > 0 {
			ls[i] = l.prefixed(plainSpan("  "))
		}
	}
	return fitLines(ls, c.W)
}

// renderHeader renders the welcome header: the logo in the accent colour
// beside the version, model and directory lines.
func renderHeader(h Header, c RenderCtx) []string {
	if ls, ok := welcomeOverride(c.W); ok {
		return ls
	}
	if h.IsZero() {
		return nil
	}
	th, g := c.O.Theme, c.O.Glyphs
	var texts []sline
	join := func(a, b string) string {
		switch {
		case a == "":
			return b
		case b == "":
			return a
		}
		return a + " " + g.Sep + " " + b
	}
	ver := ""
	if h.Version != "" {
		ver = "sxh v" + strings.TrimPrefix(term.Sanitize(h.Version, term.Inline), "v")
	}
	// Claude Code names one version ("Claude Code v2.1.351"); the
	// daemon's is added only when it is not the client's (a daemon left
	// running across an upgrade).
	dver := ""
	if dv := strings.TrimPrefix(term.Sanitize(h.DaemonVersion, term.Inline), "v"); dv != "" && dv != strings.TrimPrefix(term.Sanitize(h.Version, term.Inline), "v") {
		dver = "sxh-daemon v" + dv
	}
	model := term.Sanitize(h.Model, term.Inline)
	if e := term.Sanitize(h.Effort, term.Inline); model != "" && e != "" {
		model += " with " + e + " effort"
	}
	logoW := 0
	for _, l := range g.Logo {
		logoW = max(logoW, term.Width(l))
	}
	const gap = 2
	// Claude Code 2.1.341 (live, captures cc-2.1.341/small): under 43
	// columns each part of the header takes its own lines, wrapped at
	// words and cut inside a word too long, beside the logo centred on
	// them; under 14 columns there is no header.
	narrow := c.W < headerNarrowW
	useLogo := logoW > 0 && c.W-logoW-gap >= 16
	if narrow {
		useLogo = logoW > 0 && c.W-logoW-gap >= 4
	}
	tw := c.W
	if useLogo {
		tw = c.W - logoW - gap
	}
	add := func(tok theme.Token, l string) {
		if l == "" {
			return
		}
		if !narrow {
			texts = append(texts, sline{tokSpan(th, tok, l)})
			return
		}
		for _, w := range wrapHard(l, tw) {
			texts = append(texts, sline{tokSpan(th, tok, w)})
		}
	}
	if narrow {
		add(theme.TextStrong, ver)
		add(theme.TextStrong, dver)
		add(theme.Subtle, model)
		add(theme.Subtle, term.Sanitize(h.Provider, term.Inline))
		if h.Cwd != "" {
			// The mark and the folder are one text, wrapped as the other
			// parts are (Claude Code 2.1.358, live, captures
			// cc-2.1.358/session-marks/agent-long-narrow.txt:
			// "@claude-code-guide ·" over "~/ws/proj" at 40 columns,
			// "@claude · ~/ws/proj" on one row at 30).
			add(theme.Subtle, join(term.Sanitize(h.Mark, term.Inline), elideNarrow(term.Sanitize(h.Cwd, term.Inline), tw-8)))
		}
	} else {
		add(theme.TextStrong, join(ver, dver))
		add(theme.Subtle, join(model, term.Sanitize(h.Provider, term.Inline)))
		if h.Cwd != "" {
			// Claude Code 2.1.341 (live, 60 to 43 columns) shortens the
			// path four cells before the edge: whole at 56 columns,
			// "/…/<user>/…" at 55.
			mark := term.Sanitize(h.Mark, term.Inline)
			room := tw - 4
			if mark != "" {
				room -= term.Width(join(mark, " ")) - 1
			}
			add(theme.Subtle, join(mark, term.ElidePath(term.Sanitize(h.Cwd, term.Inline), room)))
		}
	}
	if c.W < headerMinW {
		texts, useLogo = nil, false
	}
	n := len(texts)
	if useLogo {
		n = max(n, len(g.Logo))
	}
	logoAt := 0 // the logo's first row
	if useLogo && narrow && n > len(g.Logo) {
		logoAt = (n - len(g.Logo) + 1) / 2
	}
	if n == 0 && h.Notice == "" && h.Announcement == "" && h.SafeMode == "" && !h.AutoModeNotice && h.CodeMode == "" && h.Channels == "" && h.MemoryOver == "" && h.ModelWarning == "" {
		return nil
	}
	out := make([]sline, n)
	for i := range n {
		var l sline
		if useLogo {
			logo := ""
			if k := i - logoAt; k >= 0 && k < len(g.Logo) {
				logo = g.Logo[k]
			}
			l = sline{tokSpan(th, theme.Accent, logo), plainSpan(strings.Repeat(" ", logoW-term.Width(logo)+gap))}
		}
		if i < len(texts) {
			l = append(l, truncSpans(texts[i], tw, g.Ellipsis)...)
		}
		out[i] = trimRightSpaces(l)
	}
	lines := fitLines(out, c.W)
	if len(lines) > 0 {
		// Claude Code 2.1.341 leaves an empty row above its logo.
		lines = append([]string{""}, lines...)
	}
	if h.CodeMode != "" {
		// Claude Code 2.1.346's Code Mode line (captures/cc-2.1.346/
		// code-mode/start-gateway-refused.ansi): the ⚠ form in the
		// warning colour (256-colour 220), first above the notices.
		if len(lines) > 0 {
			lines = append(lines, "")
		}
		text, tok := term.Sanitize(h.CodeMode, term.Inline), theme.Subtle
		if h.CodeModeWarning {
			text, tok = "⚠ "+text, theme.Warning
		}
		var sl []sline
		for _, l := range term.WrapIndent(text, c.W, "", "  ") {
			sl = append(sl, sline{tokSpan(th, tok, l)})
		}
		lines = append(lines, fitLines(sl, c.W)...)
	}
	if h.ModelWarning != "" {
		// The colour was not captured: the warning colour, as the
		// other ⚠ rows.
		if len(lines) > 0 {
			lines = append(lines, "")
		}
		var sl []sline
		for _, l := range term.WrapIndent("⚠ "+term.Sanitize(h.ModelWarning, term.Inline), c.W, "", "  ") {
			sl = append(sl, sline{tokSpan(th, theme.Warning, l)})
		}
		lines = append(lines, fitLines(sl, c.W)...)
	}
	if h.SafeMode != "" {
		// Claude Code's safe-mode notice: the warning sign and the
		// sentence in the warning colour, the way out dimmed under it.
		if len(lines) > 0 {
			lines = append(lines, "")
		}
		var sl []sline
		for i, l := range term.WrapIndent("⚠ "+SafeModeNotice, c.W, "", "  ") {
			_ = i
			sl = append(sl, sline{tokSpan(th, theme.Warning, l)})
		}
		for _, l := range term.WrapIndent(term.Sanitize(h.SafeMode, term.Inline), c.W, "  ", "  ") {
			sl = append(sl, sline{tokSpan(th, theme.Subtle, l)})
		}
		lines = append(lines, fitLines(sl, c.W)...)
	}
	if h.MemoryOver != "" {
		if len(lines) > 0 {
			lines = append(lines, "")
		}
		lines = append(lines, memoryOverRows(h.MemoryOver, c)...)
	}
	if h.Channels != "" {
		if len(lines) > 0 {
			lines = append(lines, "")
		}
		lines = append(lines, channelsNoticeRows(h, c)...)
	}
	if h.AutoModeNotice {
		if len(lines) > 0 {
			lines = append(lines, "")
		}
		lines = append(lines, autoModeNoticeRows(c)...)
	}
	lines = append(lines, headerNotice(h.Notice, len(lines) > 0, c)...)
	if a := strings.TrimSpace(term.Sanitize(h.Announcement, term.Inline)); a != "" {
		// companyAnnouncements: the chosen line under the header.
		if len(lines) > 0 {
			lines = append(lines, "")
		}
		for _, l := range term.Wrap(a, c.W) {
			lines = append(lines, th.Render(theme.Text, l))
		}
	}
	return lines
}

// headerNarrowW and headerMinW are Claude Code 2.1.341's header widths
// (live): the narrow header under 43 columns, none under 14.
const (
	headerNarrowW = 43
	headerMinW    = 14
)

// wrapHard wraps text at spaces to w cells; a word that does not fit on
// a line of its own fills the rest of the current line and goes on
// below, as Claude Code's wrap (wrap-ansi, hard) does ("Code v2" /
// ".1.341").
func wrapHard(text string, w int) []string { return term.WrapHard(text, w) }

// elideNarrow shortens a path as Claude Code's narrow header does: the
// leading folders go until it fits in w, keeping at least the last
// three (`/…/runs/m3/ws`).
func elideNarrow(p string, w int) string {
	if term.Width(p) <= w {
		return p
	}
	parts := strings.Split(p, "/")
	head := ""
	switch {
	case strings.HasPrefix(p, "~/"):
		head, parts = "~/", parts[1:]
	case strings.HasPrefix(p, "/"):
		head, parts = "/", parts[1:]
	}
	for k := 1; k < len(parts); k++ {
		cand := head + "…/" + strings.Join(parts[k:], "/")
		if term.Width(cand) <= w || len(parts)-k <= 3 {
			return cand
		}
	}
	return p
}

// memoryOverRows renders Header.MemoryOver as Claude Code 2.1.354 draws
// it (captures cc-2.1.354/memory-over-limit): the finding in the warning
// colour with the file's name bold, what to do about it dimmed.
func memoryOverRows(limit string, c RenderCtx) []string {
	th := c.O.Theme
	name := tokSpan(th, theme.Warning, "MEMORY.md")
	name.sp.Bold = true
	mark := tokSpan(th, theme.Warning, c.O.Glyphs.Warning+" ")
	mw := term.Width(mark.text)
	var out []sline
	for i, l := range wrapSpans([]span{
		tokSpan(th, theme.Warning, "Auto-memory\u2019s "), name, tokSpan(th, theme.Warning, " is over "+limit),
		tokSpan(th, theme.Subtle, " \u00b7 the end won\u2019t load \u00b7 ask sxh to move detail to topic files"),
	}, max(c.W-mw, 1), max(c.W-mw, 1)) {
		lead := mark
		if i > 0 {
			lead = plainSpan(strings.Repeat(" ", mw))
		}
		out = append(out, append(sline{lead}, l...))
	}
	return fitLines(out, c.W)
}

// autoModeNoticeRows renders the auto-mode notice (Header.AutoModeNotice).
func autoModeNoticeRows(c RenderCtx) []string {
	th, g := c.O.Theme, c.O.Glyphs
	bar := "▎"
	if g.ASCII {
		bar = "|"
	}
	lead := sline{tokSpan(th, theme.Accent, bar), plainSpan(" ")}
	bw := term.Width(bar) + 1
	var out []sline
	for _, l := range term.Wrap(AutoModeNoticeTitle, max(c.W-bw, 1)) {
		out = append(out, append(append(sline{}, lead...), span{text: l, sp: theme.Spec{Bold: true}}))
	}
	for _, l := range term.Wrap(AutoModeNoticeText, max(c.W-bw, 1)) {
		out = append(out, append(append(sline{}, lead...), tokSpan(th, theme.Subtle, l)))
	}
	link := tokSpan(th, theme.Subtle, AutoModeNoticeURL)
	if c.O.Hyperlinks {
		link.link = AutoModeNoticeURL
	}
	out = append(out, append(append(sline{}, lead...), link))
	return fitLines(out, c.W)
}

// headerNotice renders Header.Notice: wrapped lines under a blank line.
func headerNotice(notice string, sep bool, c RenderCtx) []string {
	if notice == "" {
		return nil
	}
	th := c.O.Theme
	var out []sline
	if sep {
		out = append(out, sline{})
	}
	for i, raw := range strings.Split(term.Sanitize(notice, term.Prose), "\n") {
		tok := theme.Text
		if i == 0 {
			tok = theme.Warning
		}
		if raw == "" {
			out = append(out, sline{})
			continue
		}
		indent := raw[:len(raw)-len(strings.TrimLeft(raw, " "))]
		for _, l := range term.WrapIndent(strings.TrimLeft(raw, " "), c.W, indent, indent) {
			out = append(out, sline{tokSpan(th, tok, l)})
		}
	}
	return fitLines(out, c.W)
}

// compactionTurn reports a turn that only wrote a compaction summary
// (a requested /compact).
func compactionTurn(s *state.Session, t *state.Turn) bool {
	if s == nil || t.Input != "" {
		return false
	}
	found := false
	for _, it := range s.Items() {
		if it.TurnID != t.ID {
			continue
		}
		if it.Type != "compaction" {
			return false
		}
		found = true
	}
	return found
}

// renderSummary renders the row after a finished turn.
func renderSummary(t *state.Turn, s *state.Session, c RenderCtx) []string {
	th, g := c.O.Theme, c.O.Glyphs
	sub := th.Spec(theme.Subtle)
	var out []sline
	elapsed := ""
	if started := goalRunStart(s, t); started != nil && t.CompletedAt != nil && !t.CompletedAt.Before(*started) {
		// The time a permission prompt or a question waited on the
		// user is left out, as Claude Code pauses its turn clock.
		elapsed = anim.FormatElapsed(t.CompletedAt.Sub(*started) - s.PausedBetween(*started, *t.CompletedAt))
	}
	switch t.Status {
	case state.TurnCompleted:
		if compactionTurn(s, t) {
			// A /compact is its record row and nothing else in Claude
			// Code 2.1.358 (live, captures cc-2.1.358/compact): no
			// `✻ … for 0s · done` row for the turn that wrote the summary.
			return nil
		}
		if goalContinues(s, t) {
			// `◯ Goal not yet met… continuing` stands for the row: the
			// goal's next turn belongs to the same run (BG-31).
			return nil
		}
		last := isLastTurn(s, t)
		if last && s != nil && s.Agents().RunningBackground()+s.RunningWorkflows() > 0 {
			// The app's live area reads "Waiting for N background agents
			// to finish" instead (REND-13).
			return nil
		}
		if s != nil && s.Agents().TeamActive() {
			// Claude Code 2.1.339 (teams capture): no summary row while
			// the session leads a team.
			return nil
		}
		if n := bgAtTurnEnd(s, t); n > 0 && !c.O.Detailed {
			// Claude Code 2.1.339 keeps the row it drew when the turn
			// ended with background agents running. Its detailed view
			// has the turn's time there instead (2.1.358, live, ctrl+o:
			// `✻ Baked for 0s · done 1:33 AM`).
			// A workflow counts beside the agents (2.1.358, live:
			// `Waiting for 1 background agent and 1 dynamic workflow to
			// finish`, then `Waiting for 1 dynamic workflow to finish`
			// after the turn the agent's end started).
			var parts []string
			if wf := wfAtTurnEnd(s, t); n-wf > 0 {
				parts = append(parts, plural(n-wf, "background agent"))
			}
			if wf := wfAtTurnEnd(s, t); wf > 0 {
				parts = append(parts, plural(wf, "dynamic workflow"))
			}
			txt := g.Summary + " Waiting for " + strings.Join(parts, " and ") + " to finish"
			return fitLines(wrapSpans([]span{{text: txt, sp: sub}}, c.W, c.W), c.W)
		}
		still := ""
		if last && !UserRecordAfter(s, t) {
			still = stillRunning(s, t)
		}
		if c.O.HideTurnDuration && still == "" {
			return nil
		}
		txt := g.Summary + " " + anim.VerbFor(t.ID, c.O.PlainVerbs).Past
		if elapsed != "" {
			txt += " for " + elapsed
		}
		if t.CompletedAt != nil {
			txt += " " + g.Sep + " done " + anim.FormatClock(*t.CompletedAt, c.O.Clock)
		}
		if c.O.HideTurnDuration {
			txt = g.Summary
		}
		// "· 1 shell still running" ends the row when it fits (tui/30),
		// else it has the next row.
		tail := ""
		if still != "" {
			if add := " " + g.Sep + " " + still; term.Width(txt+add) <= c.W {
				txt += add
			} else {
				tail = "  " + g.Sep + " " + still
			}
		}
		out = append(out, wrapSpans([]span{{text: txt, sp: sub}}, c.W, c.W)...)
		if tail != "" {
			out = append(out, wrapSpans([]span{{text: tail, sp: sub}}, c.W, c.W)...)
		}
	case state.TurnFailed:
		if msg := strings.TrimSpace(t.ErrorMessage); msg != "" {
			// A provider failure, worded by the daemon as Claude Code
			// words it.
			// Claude Code 2.1.339 adds no summary row: the error hangs
			// under the prompt (the block has no gap before it).
			if conversationEnded(t) {
				return fitLines(endedBoxRows(msg, c), c.W)
			}
			return fitLines(apiErrorRows(msg, c), c.W)
		} else if msg := strings.TrimSpace(t.Error); msg != "" {
			out = append(out, failureRows(msg, c)...)
		}
		txt := g.Summary + " Failed"
		if elapsed != "" {
			txt += " after " + elapsed
		}
		out = append(out, sline{span{text: txt, sp: sub}})
	case state.TurnCancelled, state.TurnInterrupted:
		// Send now cut the turn so the queued prompts run at once: Claude
		// Code draws no row for a cut response (the next prompt follows).
		// A prompt a hook stopped or blocked is no interruption: the
		// hook's notice says it (Claude Code 2.1.354).
		if turnShowedInterrupt(t, s) || t.CutBySendNow() || t.Metadata["prompt_hook"] != "" {
			return nil
		}
		// Claude Code 2.1.337: a turn interrupted with no tool call in
		// flight ends with the notice row
		// `∷ Interrupted · What should Claude do instead?` (dim italics,
		// at the left edge).
		out = append(out, noticeRows(c, true, "Interrupted "+g.Sep+" "+interruptedText)...)
	default:
		return nil
	}
	return fitLines(out, c.W)
}

// isLastTurn reports whether t is the session's newest turn.
func isLastTurn(s *state.Session, t *state.Turn) bool {
	if s == nil {
		return false
	}
	last := s.LastTurn()
	if last != nil && last.ID != t.ID && last.Status == state.TurnCancelled {
		// A turn cancelled before any output was taken out of the
		// conversation (session.rewound): the turn before it is the
		// last one shown. Without this the row `Waiting for 1
		// background agent to finish` of that turn showed beside the
		// live one after Esc (Claude Code 2.1.358, live: one row).
		ts := s.Turns()
		for i := len(ts) - 1; i >= 0; i-- {
			if ts[i].Status == state.TurnCancelled && !turnHasItems(s, ts[i].ID) {
				continue
			}
			return ts[i].ID == t.ID
		}
		return false
	}
	return last != nil && last.ID == t.ID
}

// turnHasItems reports a conversation item of the turn.
func turnHasItems(s *state.Session, turnID string) bool {
	items := s.Items()
	for i := len(items) - 1; i >= 0; i-- {
		if items[i].TurnID == turnID {
			return true
		}
	}
	return false
}

// UserRecordAfter reports a user record after turn t ended: a prompt, or
// a local command recorded as Claude Code records most of them, as user
// messages (`/effort`; not a display "system" record such as `/color`).
// Claude Code 2.1.341 then drops the done row's "· N still running"
// (its hasLaterTurn; live, cc-2.1.341/slash-a-l/bg-shell-group.txt).
func UserRecordAfter(s *state.Session, t *state.Turn) bool {
	if s == nil || t.CompletedAt == nil {
		return false
	}
	for _, it := range s.Items() {
		if !it.CreatedAt.After(*t.CompletedAt) {
			continue
		}
		switch it.Type {
		case state.ItemUser:
			return true
		case "local_command":
			var c struct {
				Display string `json:"display"`
			}
			if json.Unmarshal(it.Content, &c) == nil && c.Display == "" {
				return true
			}
		}
	}
	return false
}

// stillRunning is "1 shell still running" ("2 shells, 1 monitor still
// running", BG-17) for the background work started by the end of turn t
// that runs now, or "".
func stillRunning(s *state.Session, t *state.Turn) string {
	if s == nil || t.CompletedAt == nil {
		return ""
	}
	b := s.Background()
	shells, mons := 0, 0
	for _, p := range b.Processes() {
		if p.Running() && !p.StartedAt.After(*t.CompletedAt) && b.MonitorOfProcess(p.ID) == nil {
			shells++
		}
	}
	for _, m := range b.Monitors() {
		if m.Active() && !m.CreatedAt.After(*t.CompletedAt) {
			mons++
		}
	}
	var parts []string
	if shells > 0 {
		parts = append(parts, plural(shells, "shell"))
	}
	if mons > 0 {
		parts = append(parts, plural(mons, "monitor"))
	}
	if len(parts) == 0 {
		return ""
	}
	return strings.Join(parts, ", ") + " still running"
}

// summaryExtraRows are the registered extras of a turn, without a row
// that only repeats the "N shells still running" the summary row itself
// now carries (a producer written before REND-13 put it on that row).
func summaryExtraRows(t *state.Turn, s *state.Session, c RenderCtx) []string {
	rows := extrasFor(t, c)
	still := ""
	if t.Status == state.TurnCompleted && isLastTurn(s, t) && !UserRecordAfter(s, t) {
		still = stillRunning(s, t)
	}
	if still == "" {
		return rows
	}
	out := rows[:0:0]
	for _, r := range rows {
		if strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(term.StripANSI(r)), c.O.Glyphs.Sep)) == still {
			continue
		}
		out = append(out, r)
	}
	return out
}

// turnShowedInterrupt reports whether a tool row of the turn already
// carries the "Interrupted" row (a call without a result).
func turnShowedInterrupt(t *state.Turn, s *state.Session) bool {
	for _, it := range s.Items() {
		if it.TurnID != t.ID || it.Type != state.ItemToolCall || it.Missing || hiddenToolCall(s, it, false) {
			continue
		}
		// A call whose denial stopped the turn says so itself (as
		// interrupted, or with its own rejected rows).
		if v := inspectTool(s, it); v.phase == phaseInterrupted || v.phase == phaseDenied && v.stopTurn {
			return true
		}
	}
	return false
}

// ---- shared row helpers ----

// ResultIndent is the column where tool result text starts ("  ⎿  ").
const ResultIndent = 5

// ConnectorGap ends the result connector: Claude Code 2.1.351 writes
// "  ⎿ " and a no-break space before a result (its MessageResponse; live,
// captures/cc-2.1.351: "⎿ \u00a0Set model to…", "⎿ \u00a0Read f.txt…"),
// plain spaces only before the hint of a call still running ("⎿  $ npm
// run build").
const ConnectorGap = "\u00a0"

// Gap is ConnectorGap for glyph set g (a plain space with ASCII
// glyphs): what follows "⎿ " on a result row drawn outside this package.
func Gap(g *term.GlyphSet) string {
	if g != nil && g.ASCII {
		return " "
	}
	return ConnectorGap
}

// connector is the "  ⎿ \u00a0" prefix of a result row.
func connector(c RenderCtx) sline { return connectorWith(c, ConnectorGap) }

// connectorWith is the connector ending in gap.
func connectorWith(c RenderCtx, gap string) sline {
	g := c.O.Glyphs.Gutter
	if c.O.Glyphs.ASCII {
		gap = " " // ASCII-only output
	}
	pad := max(ResultIndent-2-term.Width(g), 1)
	return sline{plainSpan("  "), tokSpan(c.O.Theme, theme.Subtle, g), plainSpan(strings.Repeat(" ", pad-1) + gap)}
}

// resultBlock prefixes rows with the connector (first) or the result
// indent (rest). Empty rows stay empty.
func resultBlock(rows []sline, c RenderCtx) []sline { return resultBlockWith(rows, c, ConnectorGap) }

// hintBlock is resultBlock for the hint of a running call, whose
// connector ends in plain spaces (Claude Code 2.1.351).
func hintBlock(rows []sline, c RenderCtx) []sline { return resultBlockWith(rows, c, " ") }

func resultBlockWith(rows []sline, c RenderCtx, gap string) []sline {
	ind := plainSpan(strings.Repeat(" ", ResultIndent))
	out := make([]sline, len(rows))
	for i, r := range rows {
		switch {
		case i == 0:
			out[i] = r.prefixed(connectorWith(c, gap)...)
		case len(r) == 0:
			out[i] = r
		default:
			out[i] = r.prefixed(ind)
		}
	}
	return out
}

// ResultRows prefixes already rendered rows (each at most c.W-ResultIndent
// cells) with the result connector, for custom tool bodies.
func ResultRows(c RenderCtx, rows []string) []string {
	ls := make([]sline, len(rows))
	for i, r := range rows {
		ls[i] = sline{{text: r, raw: true}}
	}
	return fitLines(resultBlock(ls, c), c.W)
}

// ErrorResultRows is an error text as a result with no call row above
// it: "  ⎿  Error: <text>" in the error colour, wrapped at words under
// the result glyph, nothing cut.
func ErrorResultRows(text string, c RenderCtx) []string {
	avail := max(c.W-ResultIndent, 1)
	text = term.Sanitize(strings.TrimSpace(text), term.Inline)
	if !strings.HasPrefix(text, "Error: ") {
		text = "Error: " + text
	}
	return fitLines(resultBlock(wrapSpans([]span{{text: text, sp: c.O.Theme.Spec(theme.Error)}}, avail, avail), c), c.W)
}

// bareCall reports a tool call drawn without its header row: its first
// row is the result's "⎿". It hangs under the block before it with no
// blank row (Claude Code 2.1.358, live: ExitPlanMode outside plan mode,
// `❯ <prompt>` / `  ⎿  Error: You are not in plan mode. …`, the same
// under a text of the model, and `  ⎿  Error: No such tool available:
// <name>`; 2.1.341, captures plan-rows: `  ⎿  Rejected Claude's plan:`
// under the call before it).
func bareCall(it *state.Item, lines []string) bool {
	if it == nil || it.Type != state.ItemToolCall || len(lines) == 0 {
		return false
	}
	return strings.HasPrefix(strings.TrimLeft(term.StripANSI(lines[0]), " "), "⎿")
}

// interruptedRows is "  ⎿  Interrupted · What should sxh do instead?",
// or "  ⎿  Interrupted" alone when send now cut the turn (Claude Code's
// Fn({isBySendNow}): the queued prompt is the answer). The whole row is
// dim, as Claude Code's (tone dim; 2.1.337 capture
// docs/cc-parity/captures/wakeup-interrupt/claude-code/b2-esc.ansi).
func interruptedRows(c RenderCtx, bySendNow bool) []sline {
	txt := "Interrupted"
	if !bySendNow {
		txt += " " + c.O.Glyphs.Sep + " " + interruptedText
	}
	spans := []span{tokSpan(c.O.Theme, theme.Subtle, txt)}
	return resultBlock(wrapSpans(spans, c.W-ResultIndent, c.W-ResultIndent), c)
}

// noticeRows is a system notice row at the left edge, `∷ <text>`, in dim
// italics; wrapped rows hang under the text. glyphItalic draws the glyph
// in italics too (Claude Code: the interrupted row; its wake-up row
// keeps the glyph upright).
func noticeRows(c RenderCtx, glyphItalic bool, text string) []sline {
	sub := c.O.Theme.Spec(theme.Subtle)
	it := sub.Merge(theme.Spec{Italic: true})
	gsp := sub
	if glyphItalic {
		gsp = it
	}
	g := c.O.Glyphs.Notice
	hang := term.Width(g) + 1
	rows := wrapSpans([]span{{text: text, sp: it}}, max(c.W-hang, 1), max(c.W-hang, 1))
	for i, r := range rows {
		if i == 0 {
			rows[i] = r.prefixed(span{text: g, sp: gsp}, span{text: " ", sp: gsp})
		} else {
			rows[i] = r.prefixed(plainSpan(strings.Repeat(" ", hang)))
		}
	}
	return rows
}

// NoticeRow renders `∷ <text>` (dim italics, upright glyph) for rows
// other packages add, such as a wake-up's.
func NoticeRow(text string, c RenderCtx) []string {
	if !strings.Contains(text, "\n") {
		return fitLines(noticeRows(c, false, term.Sanitize(text, term.Inline)), c.W)
	}
	// Several lines (Claude Code's /release-notes notice): the glyph on
	// the first, the others under its text, blank lines kept.
	g := c.O.Glyphs.Notice
	hang := strings.Repeat(" ", term.Width(g)+1)
	var out []sline
	for i, l := range strings.Split(strings.TrimRight(text, "\n"), "\n") {
		l = term.Sanitize(l, term.Inline)
		if i == 0 {
			out = append(out, noticeRows(c, false, l)...)
			continue
		}
		if strings.TrimSpace(l) == "" {
			out = append(out, sline{})
			continue
		}
		it := c.O.Theme.Spec(theme.Subtle).Merge(theme.Spec{Italic: true})
		room := max(c.W-len(hang), 1)
		for _, r := range wrapSpans([]span{{text: l, sp: it}}, room, room) {
			out = append(out, r.prefixed(plainSpan(hang)))
		}
	}
	return fitLines(out, c.W)
}

// errorRows renders "  ⎿  Error: <first line>" and up to three more lines
// (all lines in Detailed mode) in the error colour.
func errorRows(msg string, c RenderCtx) []sline {
	lines := strings.Split(strings.TrimRight(term.Sanitize(msg, term.ToolOutput), "\n"), "\n")
	lines[0] = "Error: " + lines[0]
	return resultBlock(previewRows(lines, 4, c.O.Theme.Spec(theme.Error), c), c)
}

// previewRows shows the first limit lines (all in Detailed mode) at the
// result width, then "… +N lines (ctrl+o to expand)". Collapsed lines are
// truncated to one row each; detailed lines wrap at words.
func previewRows(lines []string, limit int, sp theme.Spec, c RenderCtx) []sline {
	avail := max(c.W-ResultIndent, 1)
	shown := lines
	if !c.O.Detailed && len(lines) > limit {
		shown = lines[:limit]
	}
	var out []sline
	for _, l := range shown {
		if c.O.Detailed {
			// Lines break at words (Claude Code 2.1.358, live: a
			// command's output and an error text); a word longer
			// than the row is cut.
			out = append(out, wrapSpansFill([]span{{text: l, sp: sp}}, avail, avail)...)
		} else {
			out = append(out, truncSpans(sline{{text: l, sp: sp}}, avail, c.O.Glyphs.Ellipsis))
		}
	}
	if hidden := len(lines) - len(shown); hidden > 0 {
		out = append(out, moreRow(hidden, c))
	}
	return out
}

// moreRow is "… +N lines (ctrl+o to expand)" in the subtle colour.
func moreRow(n int, c RenderCtx) sline {
	return sline{tokSpan(c.O.Theme, theme.Subtle, c.O.Glyphs.Ellipsis+" +"+plural(n, "line")+" (ctrl+o to expand)")}
}

func plural(n int, word string) string {
	s := itoa(n) + " " + word
	if n != 1 {
		s += "s"
	}
	return s
}

// fitLines renders lines and guarantees the width bound.
func fitLines(ls []sline, w int) []string {
	out := make([]string, len(ls))
	for i, l := range ls {
		if l.width() > w {
			l = truncSpans(l, w, "")
		}
		out[i] = l.render(theme.Spec{})
	}
	return out
}

func trimRightSpaces(l sline) sline {
	for len(l) > 0 {
		last := l[len(l)-1]
		t := strings.TrimRight(last.text, " ")
		if t != "" {
			last.text = t
			l[len(l)-1] = last
			return l
		}
		l = l[:len(l)-1]
	}
	return l
}

// wfAtTurnEnd counts the dynamic workflows that were running when the
// turn ended, whichever turn started them.
func wfAtTurnEnd(s *state.Session, t *state.Turn) int {
	if s == nil || t == nil || t.CompletedAt == nil {
		return 0
	}
	n := 0
	for _, w := range s.Workflows() {
		if w.StartedAt.IsZero() || w.StartedAt.After(*t.CompletedAt) {
			continue
		}
		ended := w.EndedAt
		if ended == nil && !w.Running() && w.DurationMs > 0 {
			e := w.StartedAt.Add(time.Duration(w.DurationMs) * time.Millisecond)
			ended = &e
		}
		if w.Running() || ended != nil && ended.After(*t.CompletedAt) {
			n++
		}
	}
	return n
}

// bgAtTurnEnd counts the turn's background agents and dynamic
// workflows that were still running when it ended.
func bgAtTurnEnd(s *state.Session, t *state.Turn) int {
	if s == nil || t == nil || t.CompletedAt == nil {
		return 0
	}
	n := wfAtTurnEnd(s, t)
	for _, a := range s.Agents().All() {
		// A turn waits for the agents of the turns before it too
		// (Claude Code 2.1.358, live: two agents, the first one's
		// wake-up turn ends with `Waiting for 1 background agent to
		// finish`; so does a prompt typed and answered while an agent
		// of an earlier turn runs).
		mine := a.TurnID == t.ID || (!a.StartedAt.IsZero() && a.StartedAt.Before(*t.CompletedAt))
		if mine && a.Background && !a.Teammate && (a.EndedAt.IsZero() || a.EndedAt.After(*t.CompletedAt)) {
			n++
		}
	}
	return n
}
