// Package theme defines sxh's colour tokens and built-in themes
// (design §3.1). Components never use raw colours: they ask the active
// *Theme for a token's style. Themes are values; switching theme bumps
// Gen() so render caches keyed by it invalidate.
package theme

import (
	"image/color"
	"strings"
	"sync/atomic"

	"github.com/charmbracelet/x/ansi"
)

// Token names a semantic colour role.
type Token uint8

// Tokens. Add new ones before numTokens and give them a name in tokenNames
// and a value in every built-in (see builtins.go).
const (
	Accent            Token = iota // logo, spinner glyph and verb
	AccentShimmer                  // 3-cell sweep highlight
	Text                           // body text (terminal default)
	TextStrong                     // assistant ●, emphasis
	Subtle                         // hints, summaries, footer, dim items
	Rule                           // composer rules
	RuleDashed                     // ╌ rules in panes
	Suggestion                     // selected option, inline code
	Link                           // OSC 8 links
	Success                        // tool bullet ok, ✔
	Error                          // tool bullet failed, errors
	Warning                        // ⚠, needs-input
	ModeAuto                       // ⏵⏵ auto mode on
	ModeAcceptEdits                // ⏵⏵ accept edits on
	ModePlan                       // ⏸ plan mode on
	ModeManual                     // ⏸ manual mode on
	ShellBorder                    // composer rules in ! mode
	DiffAddedBg                    // added line background
	DiffAddedMarker                // + and line number of added lines
	DiffAddedWord                  // changed words in an added line
	DiffRemovedBg                  // removed line background
	DiffRemovedMarker              // - and line number of removed lines
	DiffRemovedWord                // changed words in a removed line
	DiffContext                    // context lines
	UserMessageBg                  // band behind user prompts
	SelectionBg                    // mouse selection, search match
	SearchCurrent                  // current search match
	Stall                          // spinner when the stream stalls
	CodeKeyword                    // syntax: keyword
	CodeFunction                   // syntax: function name
	CodeString                     // syntax: string literal
	CodeNumber                     // syntax: number literal
	CodeBuiltin                    // syntax: builtin / macro
	CodeComment                    // syntax: comment
	Heading1                       // # heading
	Heading                        // ##..###### heading
	Quote                          // blockquote text
	ThinkRamp1                     // thinking escalation step 1 (from 10.8 s)
	ThinkRamp2                     // thinking escalation step 2
	ThinkRamp3                     // thinking escalation step 3
	ThinkRamp4                     // thinking escalation step 4
	ThinkRamp5                     // thinking escalation step 5 (from 18.6 s)
	PulseLow                       // thinking phrase pulse, low end
	PulseHigh                      // thinking phrase pulse, high end
	CompactShimmer                 // compaction spinner and verb
	CompactShimmerHi               // compaction sweep highlight
	Agent1                         // sub-agent colours, Claude Code's order: red, blue, green, yellow, purple, orange, pink, cyan
	Agent2
	Agent3
	Agent4
	Agent5
	Agent6
	Agent7
	Agent8
	RateFill  // usage bar, filled
	RateEmpty // usage bar, empty
	// BashMessageBg is the band behind a user "!" command (Claude Code's
	// bashMessageBackgroundColor: rgb(65,60,65) dark, rgb(250,245,250)
	// light, ANSI black / bright white).
	BashMessageBg
	// BriefLabelYou and BriefLabelClaude are the "You" and "Claude"
	// labels of the chat view (brief mode; Claude Code's briefLabelYou
	// and briefLabelClaude).
	BriefLabelYou
	BriefLabelClaude
	// Background is the background-tasks pill of the footer (Claude
	// Code's `background`: rgb(0,204,204) dark, rgb(0,153,153) light,
	// ANSI bright cyan / cyan).
	Background
	// DiffPanelBg is the background of the side diff panel (Claude
	// Code 2.1.339: 235 on the dark theme).
	DiffPanelBg
	// IDE is the connected editor's colour (Claude Code's `ide`:
	// rgb(71,130,200) in every theme; 74 in a 256-colour terminal, live
	// 2.1.346): the composer's selection pill.
	IDE
	numTokens
)

// NumTokens is the number of defined tokens.
const NumTokens = int(numTokens)

var tokenNames = [numTokens]string{
	Accent: "accent", AccentShimmer: "accentShimmer", Text: "text", TextStrong: "textStrong",
	Subtle: "subtle", Rule: "rule", RuleDashed: "ruleDashed", Suggestion: "suggestion",
	Link: "link", Success: "success", Error: "error", Warning: "warning",
	ModeAuto: "modeAuto", ModeAcceptEdits: "modeAcceptEdits", ModePlan: "modePlan",
	ModeManual: "modeManual", ShellBorder: "shellBorder",
	DiffAddedBg: "diffAddedBg", DiffAddedMarker: "diffAddedMarker", DiffAddedWord: "diffAddedWord",
	DiffRemovedBg: "diffRemovedBg", DiffRemovedMarker: "diffRemovedMarker", DiffRemovedWord: "diffRemovedWord",
	DiffContext: "diffContext", UserMessageBg: "userMessageBg", SelectionBg: "selectionBg",
	SearchCurrent: "searchCurrent", Stall: "stall",
	CodeKeyword: "codeKeyword", CodeFunction: "codeFunction", CodeString: "codeString",
	CodeNumber: "codeNumber", CodeBuiltin: "codeBuiltin", CodeComment: "codeComment",
	Heading1: "heading1", Heading: "heading", Quote: "quote",
	ThinkRamp1: "thinkingRamp1", ThinkRamp2: "thinkingRamp2", ThinkRamp3: "thinkingRamp3",
	ThinkRamp4: "thinkingRamp4", ThinkRamp5: "thinkingRamp5",
	PulseLow: "pulseLow", PulseHigh: "pulseHigh",
	CompactShimmer: "compactShimmer", CompactShimmerHi: "compactShimmerHighlight",
	Agent1: "red_FOR_SUBAGENTS_ONLY", Agent2: "blue_FOR_SUBAGENTS_ONLY", Agent3: "green_FOR_SUBAGENTS_ONLY",
	Agent4: "yellow_FOR_SUBAGENTS_ONLY", Agent5: "purple_FOR_SUBAGENTS_ONLY", Agent6: "orange_FOR_SUBAGENTS_ONLY",
	Agent7: "pink_FOR_SUBAGENTS_ONLY", Agent8: "cyan_FOR_SUBAGENTS_ONLY",
	RateFill: "rateFill", RateEmpty: "rateEmpty", BashMessageBg: "bashMessageBg",
	BriefLabelYou: "briefLabelYou", BriefLabelClaude: "briefLabelClaude",
	Background: "background", DiffPanelBg: "diffPanelBg", IDE: "ide",
}

// ThinkRamp lists the thinking escalation steps in order (design §4.3).
var ThinkRamp = [5]Token{ThinkRamp1, ThinkRamp2, ThinkRamp3, ThinkRamp4, ThinkRamp5}

// Agents lists the sub-agent colours in Claude Code's order.
var Agents = [8]Token{Agent1, Agent2, Agent3, Agent4, Agent5, Agent6, Agent7, Agent8}

// AgentColorNames are the colours an agent definition's color key may
// name (Claude Code 2.1.337), in the order of Agents.
var AgentColorNames = [8]string{"red", "blue", "green", "yellow", "purple", "orange", "pink", "cyan"}

// AgentColor returns the token of an agent colour name (ok=false for an
// unknown name or "").
func AgentColor(name string) (Token, bool) {
	for i, n := range AgentColorNames {
		if n == name {
			return Agents[i], true
		}
	}
	return 0, false
}

// String returns the token's config name (camelCase, as in theme files).
func (t Token) String() string {
	if int(t) < NumTokens {
		return tokenNames[t]
	}
	return "token?"
}

// ParseToken maps a config name back to a Token.
func ParseToken(name string) (Token, bool) {
	// The agent colours were agent1…agent8 before they took Claude
	// Code's names.
	if len(name) == 6 && strings.HasPrefix(strings.ToLower(name), "agent") && name[5] >= '1' && name[5] <= '8' {
		return Agents[name[5]-'1'], true
	}
	for i, n := range tokenNames {
		if strings.EqualFold(n, name) {
			return Token(i), true
		}
	}
	return 0, false
}

// Spec is one token's style: colours plus attributes. A nil colour means
// the terminal default.
type Spec struct {
	FG, BG                                             ansi.Color
	Bold, Faint, Italic, Underline, Reverse, Strikeout bool
}

// IsZero reports a spec with no colour and no attribute.
func (s Spec) IsZero() bool {
	return s.FG == nil && s.BG == nil && !s.Bold && !s.Faint && !s.Italic && !s.Underline && !s.Reverse && !s.Strikeout
}

// Merge overlays o on s: o's colours win when set, attributes are OR-ed.
func (s Spec) Merge(o Spec) Spec {
	if o.FG != nil {
		s.FG = o.FG
	}
	if o.BG != nil {
		s.BG = o.BG
	}
	// Bold over dim text is bold alone: in the ANSI themes grey text is
	// white and dim, and its bold words are white and bold (Claude Code
	// 2.1.358, live: `Read 1 file` with a bold, not dim, number).
	if o.Bold && !o.Faint {
		s.Faint = false
	}
	s.Bold = s.Bold || o.Bold
	s.Faint = s.Faint || o.Faint
	s.Italic = s.Italic || o.Italic
	s.Underline = s.Underline || o.Underline
	s.Reverse = s.Reverse || o.Reverse
	s.Strikeout = s.Strikeout || o.Strikeout
	return s
}

// Style converts the spec to an ANSI SGR style.
func (s Spec) Style() ansi.Style {
	var st ansi.Style
	if s.Bold {
		st = st.Bold()
	}
	if s.Faint {
		st = st.Faint()
	}
	if s.Italic {
		st = st.Italic(true)
	}
	if s.Underline {
		st = st.Underline(true)
	}
	if s.Reverse {
		st = st.Reverse(true)
	}
	if s.Strikeout {
		st = st.Strikethrough(true)
	}
	if s.FG != nil {
		st = st.ForegroundColor(s.FG)
	}
	if s.BG != nil {
		st = st.BackgroundColor(s.BG)
	}
	return st
}

// Render styles s with the spec. Multi-line strings are styled per line so
// a reset never leaks across the layout's line joins.
func (s Spec) Render(str string) string {
	if s.IsZero() || str == "" {
		return str
	}
	st := s.Style()
	if !strings.Contains(str, "\n") {
		return st.Styled(str)
	}
	lines := strings.Split(str, "\n")
	for i, l := range lines {
		if l != "" {
			lines[i] = st.Styled(l)
		}
	}
	return strings.Join(lines, "\n")
}

var genCounter atomic.Uint64

// Theme is an immutable set of token specs. Construct with Builtin, Load
// or derive with WithOverrides / WithNoColor.
type Theme struct {
	Name    string
	Dark    bool
	NoColor bool // colours stripped: renderers add non-colour cues
	ANSI16  bool // only the 16 named colours: no shimmer/pulse/ramp
	// HighContrast is set by WithHighContrast.
	HighContrast bool
	// TrueColor: the theme carries Claude Code's RGB values, for a
	// 24-bit terminal (truecolor.go); else the 256-colour table.
	TrueColor bool
	specs     [numTokens]Spec
	gen       uint64
}

// Colorful reports whether colour animation (shimmer, pulse, ramp, stall
// recolouring) applies: not under NO_COLOR or ANSI-16 (design §3.4, §4.3).
func (t *Theme) Colorful() bool { return !t.NoColor && !t.ANSI16 }

func newTheme(name string, dark bool, specs [numTokens]Spec) *Theme {
	return &Theme{Name: name, Dark: dark, specs: specs, gen: genCounter.Add(1)}
}

// Gen identifies this theme value; caches key on it.
func (t *Theme) Gen() uint64 { return t.gen }

// Spec returns a token's spec.
func (t *Theme) Spec(tok Token) Spec {
	if int(tok) >= NumTokens {
		return Spec{}
	}
	return t.specs[tok]
}

// Style returns a token's SGR style.
func (t *Theme) Style(tok Token) ansi.Style { return t.Spec(tok).Style() }

// Render styles s with a token.
func (t *Theme) Render(tok Token, s string) string { return t.Spec(tok).Render(s) }

// RenderMerged styles s with several tokens merged left to right (later
// colours win), for example a diff marker over a diff background.
func (t *Theme) RenderMerged(s string, toks ...Token) string {
	var sp Spec
	for _, tok := range toks {
		sp = sp.Merge(t.Spec(tok))
	}
	return sp.Render(s)
}

// Color returns a token's foreground colour (nil = terminal default).
func (t *Theme) Color(tok Token) color.Color {
	if c := t.Spec(tok).FG; c != nil {
		return c
	}
	return nil
}

// WithOverrides returns a copy with some token specs replaced.
func (t *Theme) WithOverrides(name string, ov map[Token]Spec) *Theme {
	specs := t.specs
	for tok, sp := range ov {
		if int(tok) < NumTokens {
			specs[tok] = sp
		}
	}
	nt := newTheme(name, t.Dark, specs)
	nt.NoColor, nt.ANSI16, nt.HighContrast, nt.TrueColor = t.NoColor, t.ANSI16, t.HighContrast, t.TrueColor
	return nt
}

// WithHighContrast returns a copy with the ui.highContrast overlay
// (design §3.1): brighter hints and rules, and diff backgrounds with more
// contrast. ANSI-16 and NO_COLOR themes keep their values (the terminal
// palette decides).
func (t *Theme) WithHighContrast() *Theme {
	if t.ANSI16 || t.NoColor {
		return t
	}
	specs := t.specs
	hint, rule, dashed := uint8(250), uint8(250), uint8(244)
	if !t.Dark {
		hint, rule, dashed = 240, 240, 245
	}
	specs[Subtle].FG = ansi.IndexedColor(hint)
	specs[ModeManual].FG = ansi.IndexedColor(hint)
	specs[Rule].FG = ansi.IndexedColor(rule)
	specs[RuleDashed].FG = ansi.IndexedColor(dashed)
	specs[Suggestion] = specs[Suggestion].Merge(Spec{Bold: true, Underline: true})
	if t.Dark && !strings.HasSuffix(t.Name, "-daltonized") {
		specs[DiffAddedBg].BG = ansi.IndexedColor(28)
		specs[DiffRemovedBg].BG = ansi.IndexedColor(88)
	}
	nt := newTheme(t.Name, t.Dark, specs)
	nt.NoColor, nt.ANSI16, nt.HighContrast, nt.TrueColor = t.NoColor, t.ANSI16, true, t.TrueColor
	return nt
}

// WithNoColor returns a copy with every colour removed (NO_COLOR). Status
// stays readable through attributes: the user band becomes a bold prompt,
// selection and search use reverse video, changed diff words underline.
func (t *Theme) WithNoColor() *Theme {
	specs := t.specs
	for i := range specs {
		specs[i].FG, specs[i].BG = nil, nil
	}
	specs[SelectionBg] = Spec{Reverse: true}
	specs[SearchCurrent] = Spec{Reverse: true, Bold: true}
	specs[CodeComment] = Spec{Italic: true} // a comment's cue without its colour
	specs[DiffAddedWord] = Spec{Underline: true}
	specs[DiffRemovedWord] = Spec{Underline: true}
	specs[UserMessageBg] = Spec{}
	specs[BashMessageBg] = Spec{}
	specs[TextStrong] = Spec{Bold: true}
	nt := newTheme(t.Name, t.Dark, specs)
	nt.NoColor, nt.ANSI16, nt.HighContrast = true, t.ANSI16, t.HighContrast // no colour: no RGB table
	return nt
}
