package term

// GlyphSet is the set of symbols the UI draws with (design §3.4). Two sets
// exist: Unicode (default) and ASCII (SXH_TUI_ASCII=1, ui.glyphs "ascii",
// or ambiguous-wide locales). Every glyph is one cell wide in both sets
// except where the ASCII spelling is longer (for example "...").
type GlyphSet struct {
	Name        string
	Prompt      string   // ❯ prompt and selected row
	Bullet      string   // ● assistant/tool bullet
	Gutter      string   // ⎿ tool result connector
	Sep         string   // · separator (used as " · ")
	Ellipsis    string   // …
	Rule        string   // ─ solid rule cell
	Dashed      string   // ╌ dashed pane rule cell
	Bar         string   // │ gutter bar
	UpperRule   string   // ▔
	Quote       string   // ▎ blockquote bar
	Close       string   // ✕
	Spinner     []string // ping-pong base frames · ✢ * ✶ ✻ ✽
	Summary     string   // ✻ turn summary
	Reasoning   string   // ∴
	Recap       string   // ※
	Notice      string   // ∷ system notice row (interrupted turn, wake-up)
	Message     string   // ›
	AcceptEdits string   // ⏵⏵
	Pause       string   // ⏸
	Warning     string   // ⚠
	Check       string   // ✔
	Cross       string   // ✘
	RadioOn     string   // ◉
	RadioOff    string   // ◯
	TodoPending string   // ◻
	TodoActive  string   // ◼
	Box         string   // ☐
	Fork        string   // ⑂
	Exited      string   // ∙
	Used        string   // ⛁
	Free        string   // ⛶
	Buffer      string   // ⛝
	Search      string   // ⌕
	Up          string   // ↑
	Down        string   // ↓
	Left        string   // ←
	Right       string   // →
	Tokens      string   // ↓ (tokens)
	Caret       string   // ▍ end of the item still streaming (sxh addition)
	// Box drawing for tables and panels.
	BoxH, BoxV                         string
	BoxTL, BoxTR, BoxBL, BoxBR         string
	BoxT, BoxB, BoxL, BoxR, BoxX       string
	RoundTL, RoundTR, RoundBL, RoundBR string
	Logo                               []string // block wordmark rows
	ASCII                              bool     // true for the ASCII fallback set
}

// Unicode is the default glyph set.
var Unicode = &GlyphSet{
	Name: "unicode", Prompt: "❯", Bullet: "●", Gutter: "⎿", Sep: "·", Ellipsis: "…",
	Rule: "─", Dashed: "╌", Bar: "│", UpperRule: "▔", Quote: "▎", Close: "✕",
	Spinner: []string{"·", "✢", "*", "✶", "✻", "✽"},
	Summary: "✻", Reasoning: "∴", Recap: "※", Notice: "∷", Message: "›", AcceptEdits: "⏵⏵", Pause: "⏸",
	Warning: "⚠", Check: "✔", Cross: "✘", RadioOn: "◉", RadioOff: "◯",
	TodoPending: "◻", TodoActive: "◼", Box: "☐", Fork: "⑂", Exited: "∙",
	Used: "⛁", Free: "⛶", Buffer: "⛝", Search: "⌕",
	Up: "↑", Down: "↓", Left: "←", Right: "→", Tokens: "↓", Caret: "▍",
	BoxH: "─", BoxV: "│", BoxTL: "┌", BoxTR: "┐", BoxBL: "└", BoxBR: "┘",
	BoxT: "┬", BoxB: "┴", BoxL: "├", BoxR: "┤", BoxX: "┼",
	RoundTL: "╭", RoundTR: "╮", RoundBL: "╰", RoundBR: "╯",
	Logo: []string{
		"▄▀▀▀ ▀▄ ▄▀ █   ",
		" ▀▀▄   █   █▀▀▄",
		"▀▀▀  ▄▀ ▀▄ ▀  ▀",
	},
}

// Ghostty is the Unicode set with Claude Code 2.1.337's spinner frames
// for TERM=xterm-ghostty (· ✢ ✳ ✶ ✻ ✻): Ghostty draws * narrower.
var Ghostty = func() *GlyphSet {
	g := *Unicode
	g.Name = "ghostty"
	g.Spinner = []string{"·", "✢", "✳", "✶", "✻", "✻"}
	return &g
}()

// ASCIIGlyphs is the fallback set for terminals or locales where the
// Unicode glyphs would render at the wrong width.
var ASCIIGlyphs = &GlyphSet{
	Name: "ascii", ASCII: true, Prompt: ">", Bullet: "*", Gutter: "L", Sep: "-", Ellipsis: "...",
	Rule: "-", Dashed: "-", Bar: "|", UpperRule: "-", Quote: "|", Close: "x",
	Spinner: []string{"-", "\\", "|", "/", "-", "\\"},
	Summary: "*", Reasoning: ":", Recap: "#", Notice: "::", Message: ">", AcceptEdits: ">>", Pause: "||",
	Warning: "!", Check: "+", Cross: "x", RadioOn: "(*)", RadioOff: "( )",
	TodoPending: "[ ]", TodoActive: "[~]", Box: "[ ]", Fork: "Y", Exited: ".",
	Used: "#", Free: ".", Buffer: "x", Search: "/",
	Up: "^", Down: "v", Left: "<", Right: ">", Tokens: "v", Caret: "_",
	BoxH: "-", BoxV: "|", BoxTL: "+", BoxTR: "+", BoxBL: "+", BoxBR: "+",
	BoxT: "+", BoxB: "+", BoxL: "+", BoxR: "+", BoxX: "+",
	RoundTL: "+", RoundTR: "+", RoundBL: "+", RoundBR: "+",
	Logo: []string{"sxh"},
}
