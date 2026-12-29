// Package transcript renders the conversation: the welcome header, every
// durable item of the session mirror (internal/tui/state), turn summaries
// and the live streaming block, inside a virtualised, anchored viewport
// (design §2.3, §3.3, §4).
//
// Views are pure. Every timestamp comes from Options.Now, every string the
// daemon sent goes through term.Sanitize, and every rendered line is at
// most the requested width with its styles closed on the same line.
//
// Extension seams (for later implementers):
//
//   - RegisterItemRenderer replaces or adds the renderer of an item type.
//   - RegisterTool sets the header title, argument summary and optional
//     result body of a tool; built-in tools are registered in tool_*.go.
//   - Edit diffs take file line numbers and context from the daemon's
//     edit hunks (the result's "edit", or the tool.preview before it).
//   - ResultRows and OutputPreview build the "  ⎿  " rows used by the
//     default tool body, for custom bodies that want the same look.
package transcript

import (
	"encoding/json"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// Header is the welcome header, the first block of the transcript (design
// M1): the logo in the accent colour, then "sxh v<Version>" (with
// " · sxh-daemon v<DaemonVersion>" when the daemon's version is not the
// client's), "<Model> · <Provider>" and "<Cwd>". Cwd is already
// home-relative; it is elided to fit. Lines whose values are all empty are
// omitted. A zero Header renders no header block.
//
// Notice is an optional message shown under the header, separated by a
// blank line (the first-run "no model provider is configured" text). Its
// first line is drawn in the warning colour; lines are wrapped, and lines
// that start with a space keep their indentation (examples).
type Header struct {
	Version, DaemonVersion, Model, Provider, Cwd string
	Notice                                       string
	// Mark stands before the folder: "@" and the agent the session runs
	// as ("@rev · ~/ws/proj" under --agent rev; "@sxh" in a session the
	// agents view started, where Claude Code 2.1.358 writes "@claude";
	// captures cc-2.1.358/session-marks, state.SessionAgent).
	Mark string
	// Effort is the effort level set for the session (the --effort flag,
	// /effort, the effortLevel settings, the environment variable); ""
	// when none is set (the model's default). The model line then reads
	// "<Model> with <Effort> effort · <Provider>", as Claude Code's
	// "Opus 5.5 with high effort · API Usage Billing" (LAUNCH-17).
	Effort string
	// Announcement is the companyAnnouncements line chosen at start-up.
	Announcement string
	// SafeMode is set in a safe-mode session (--safe-mode): the line
	// under the notice that says how to leave it ("Restart without
	// --safe-mode to turn customizations back on"). The header then
	// shows Claude Code's two lines:
	//
	//	⚠ Safe mode: all customizations are off (CLAUDE.md, skills, plugins, hooks, MCP, agents, and more)
	//	  Restart without --safe-mode to turn customizations back on
	SafeMode string
	// CodeMode is Code Mode's start-up line (CODEMODE-03): "Code Mode
	// (experimental) is on · …", or with CodeModeWarning the ⚠ line
	// "Code Mode (experimental) isn't available: <reason>. Starting with
	// the ordinary tools." in the warning colour, wrapped with a
	// two-space hanging indent, above the other start-up notices.
	CodeMode        string
	CodeModeWarning bool
	// Channels are the entries of --channels and
	// --dangerously-load-development-channels of this launch, and
	// ChannelsFlag the flag the notice names (Claude Code 2.1.351,
	// signed in, captures/cc-2.1.351/signedin 27): behind a dim ▎ bar,
	// dimmed,
	//
	//	▎ Channels (experimental) messages from server:chan inject directly in this session · restart without
	//	▎ --dangerously-load-development-channels to stop
	// (Channels: the entries joined with ", ".)
	Channels     string
	ChannelsFlag string
	// ChannelsMissing are the "server:<name>" entries that name no
	// configured MCP server: one warning row each under the notice,
	// "<entry> · no MCP server configured with that name".
	// (One entry per line.)
	ChannelsMissing string
	// MemoryOver is the load limit the auto memory's MEMORY.md is over
	// ("200 lines", "its size limit"; "" = none): one warning above the
	// other notices (Claude Code 2.1.354, D354-21).
	MemoryOver string
	// AutoModeNotice adds Claude Code 2.1.339's auto-mode notice under
	// the header (shown once per install; AutoModeNoticeLines).
	AutoModeNotice bool
	// ModelWarning is the warning about the session's model (Claude
	// Code 2.1.358, live, parity runs oddcli2/model-*-tui): a row under
	// the header, above the other notices, behind the warning sign,
	// wrapped with a two-space hanging indent:
	//
	//	⚠ Claude 3.5 Haiku retired February 19, 2026 · /model to switch
	//	⚠ Model "x" isn't recognized · context assumed to be 1m tokens · …
	ModelWarning string
}

// The auto-mode notice (Claude Code 2.1.339's "auto-mode-default"
// notification, with sxh's name): a bold first row, the explanation and
// the documentation link dimmed, each row behind an accent ▎ bar.
const (
	AutoModeNoticeTitle = "Auto mode is now sxh's default permission mode."
	AutoModeNoticeText  = "Auto mode lets sxh handle permission prompts automatically. sxh checks each tool call for risky actions and prompt injection before executing, runs the ones it assesses as lower-risk, and blocks the rest."
	AutoModeNoticeURL   = "https://code.claude.com/docs/en/permission-modes"
)

// SafeModeNotice is the first line of the safe-mode notice (Claude Code
// 2.1.339, word for word: CLAUDE.md is the instruction file sxh loads
// too, with AGENTS.md and .sxh/instructions.md; no SXH.md exists).
const SafeModeNotice = "Safe mode: all customizations are off (CLAUDE.md, skills, plugins, hooks, MCP, agents, and more)"

// IsZero reports a header with no values.
func (h Header) IsZero() bool { return h == Header{} }

// Options are the render inputs that do not live in the session mirror.
type Options struct {
	Theme    *theme.Theme
	Glyphs   *term.GlyphSet
	Now      time.Time // views are pure: all time comes from here
	Motion   anim.Motion
	Detailed bool // ctrl+o: every item expanded (full tool output, reasoning text, diffs untruncated)
	// NoJumpPill leaves out `Jump to bottom (ctrl+End) ↓` when scrolled
	// (the detailed transcript: Claude Code 2.1.358, live, shows none).
	NoJumpPill bool
	Header     Header
	Clock      anim.TimeFormat
	// Timestamps is showMessageTimestamps: a dim arrival time above
	// each assistant message outside the detailed view.
	Timestamps bool
	// MaxProseWidth is maxProseWidth (0 = the full width; at least 40).
	MaxProseWidth int
	// Home is the user's home directory: paths under it show with "~".
	Home string
	// FromLabel names who sent the first prompt of the viewed agent
	// ("main"): its view opens with `› From main` above that prompt, as
	// Claude Code's ("" = not an agent's view).
	FromLabel string
	// ClientID is this client's id at the daemon. A prompt another
	// client of the session sent (its item names that client) opens with
	// `› from <client>` ("" = no marks).
	ClientID   string
	PlainVerbs bool
	// Auto tracks the "Allowed by auto mode" rows that show (nil: none).
	Auto *AutoRows
	// ShowAll (ctrl+e in transcript mode) also shows what stays summarised
	// in the detailed view, such as the content of files read.
	ShowAll bool
	// Hyperlinks emits OSC 8 links; without it a link reads "text (url)".
	Hyperlinks bool
	// NoSyntax turns code highlighting off (the syntax-highlighting toggle).
	NoSyntax bool
	// Focus is the focus view (/focus): only the current turn.
	Focus bool
	// Chat is the chat view of a session in brief mode (defaultView
	// "chat", --brief; chat.go). The detailed view leaves it.
	Chat bool
	// HideTurnDuration drops the "Worked for 10s · done 12:58" row of a
	// finished turn (showTurnDuration false, Claude Code's
	// showTurnDuration). Failures, interruptions and "N shells still
	// running" still show.
	HideTurnDuration bool
	// Sideways keeps the lines of wide tables and code blocks whole, for
	// the mouse's sideways wheel (ScrollSideways), instead of wrapping.
	Sideways bool
	// Thumbs draws pictures under the images of prompts and image reads
	// (nil: none).
	Thumbs *Thumbs
	// Workspace is the session's working directory: the detailed view
	// shows a refused write with its absolute path, as Claude Code's.
	Workspace string
	// BackgroundHint is the hint under a command that has run for
	// BackgroundHintAfter, such as "ctrl+b ctrl+b (twice) to run in
	// background" (the key comes from the keymap); "" shows none.
	BackgroundHint string
	// AutoCompactOff: the user turned auto-compact off; the context
	// limit row says so (Claude Code's " · auto-compact is off · /config
	// to turn it on").
	AutoCompactOff bool
}

// BackgroundHintAfter is how long a command runs before the hint to move
// it to the background appears (Claude Code 2.1.339: about 3 s, the moment the command row shows its
// elapsed time; research working-line.md).
const BackgroundHintAfter = 3 * time.Second

// withDefaults fills a nil theme or glyph set.
func (o Options) withDefaults() Options {
	if o.Theme == nil {
		o.Theme = theme.Default()
	}
	if o.Glyphs == nil {
		o.Glyphs = term.Unicode
	}
	return o
}

// RenderCtx is what an item renderer gets: the session (for linked items
// such as tool results and approvals), the block width and the options.
type RenderCtx struct {
	S *state.Session
	W int
	O Options
	// flash: the tool call ended moments ago (REND-18 completion flash).
	flash bool
	// live: the text rendered is the open end of the streaming message.
	live bool
	// wide: wide tables and code blocks are cut, not wrapped (wide.go).
	wide *wideSites
}

// ItemRenderer renders one item as lines of at most c.W cells, without a
// trailing blank line (the viewport adds the spacing between blocks). It
// returns nil to hide the item.
type ItemRenderer func(it *state.Item, c RenderCtx) []string

// ToolRenderer describes how one tool's calls look.
type ToolRenderer struct {
	// Title is the header name, for example "Bash" in "● Bash(make test)".
	Title string
	// TitleFor, when set, builds the header name from the call's
	// arguments (Claude Code's userFacingName(input)); Title stays the
	// name used where there are no arguments (the spinner).
	TitleFor func(args json.RawMessage) string
	// Arg summarises the arguments for the parentheses ("" = no
	// parentheses). The result is sanitised by the caller.
	Arg func(args json.RawMessage) string
	// ArgDetailed, when set, gives the parentheses of the detailed view
	// (ctrl+o), shown as it is: paths are not made relative.
	ArgDetailed func(args json.RawMessage) string
	// Body renders a custom result body (diffs, written files) for a call
	// whose result succeeded. nil, or a nil return, means the default
	// output preview.
	Body func(call, result *state.Item, c RenderCtx) []string
	// Denied renders the rows of a call whose approval was denied
	// ("Rejected update to <file>" and the refused diff). The reviewer's
	// comment is not drawn (it went to the model; Claude Code draws
	// none). nil, or a nil return, means "Not run · rejected".
	Denied func(call, result *state.Item, c RenderCtx) []string
	// Failed renders the rows of a call whose result is an error, outside
	// the detailed view. nil, or a nil return, means "Error: <output>".
	Failed func(call, result *state.Item, c RenderCtx) []string
	// Whole, when set, renders a finished call with its header (Claude
	// Code's `● Answered Claude's questions:`); a nil return means the
	// usual header and body.
	Whole func(call, result *state.Item, c RenderCtx) []string
	// WholeAlways asks Whole in every phase of the call, not only for a
	// successful result (its nil return keeps the usual rows): Claude
	// Code's ExitPlanMode draws `Rejected Claude's plan:` for an error
	// result, with no call row.
	WholeAlways bool
	// Hidden draws nothing for the tool's calls, in the detailed view
	// too (Claude Code's ScheduleWakeup: renderToolUseMessage is null).
	Hidden bool
	// HiddenUntilDone draws nothing while the call waits or runs (Claude
	// Code 2.1.341, live: AskUserQuestion has no row while its question
	// is open; `● Answered Claude's questions:` comes with the answer).
	HiddenUntilDone bool
	// BriefHidden draws nothing outside the detailed view, where the
	// bare "● <Tool>" row shows.
	BriefHidden bool
	// BriefShow, with BriefHidden, draws a call in the brief view after
	// all when it reports true (Code Mode's failed script, CODEMODE-12).
	BriefShow func(s *state.Session, call *state.Item) bool
}

// LookupTool returns a tool's registered renderer (to wrap it).
func LookupTool(name string) (ToolRenderer, bool) { return toolRenderer(name) }

// SummaryExtra adds rows under a finished turn's summary row (facts that
// belong to the turn but are not items: a goal evaluation, a background
// task stopped during the turn). Producers must Touch an item of the turn
// when their data changes so the block re-renders.
type SummaryExtra func(t *state.Turn, c RenderCtx) []string

var summaryExtras []SummaryExtra

// RegisterSummaryExtra adds a SummaryExtra.
func RegisterSummaryExtra(fn SummaryExtra) {
	regMu.Lock()
	defer regMu.Unlock()
	summaryExtras = append(summaryExtras, fn)
}

// summaryLeads are rows drawn above a finished turn's summary row, with a
// blank row between (Claude Code draws the goal evaluation row before
// the `✻ Worked for …` row).
var summaryLeads []SummaryExtra

// RegisterSummaryLead adds a producer of rows shown above a finished
// turn's summary row. The Touch rule of SummaryExtra applies.
func RegisterSummaryLead(fn SummaryExtra) {
	regMu.Lock()
	defer regMu.Unlock()
	summaryLeads = append(summaryLeads, fn)
}

func leadsFor(t *state.Turn, c RenderCtx) []string {
	regMu.RLock()
	fns := summaryLeads
	regMu.RUnlock()
	var out []string
	for _, fn := range fns {
		out = append(out, fn(t, c)...)
	}
	return out
}

func extrasFor(t *state.Turn, c RenderCtx) []string {
	regMu.RLock()
	fns := summaryExtras
	regMu.RUnlock()
	var out []string
	for _, fn := range fns {
		out = append(out, fn(t, c)...)
	}
	return out
}

// ItemOverride renders an item instead of its type's renderer when ok is
// true (for example a user_message whose turn was started by a monitor or
// a background notice, which is not user text).
type ItemOverride func(it *state.Item, c RenderCtx) (lines []string, ok bool)

var itemOverrides = map[string][]ItemOverride{}

// RegisterItemOverride adds an override for an item type; overrides run
// in registration order before the type's renderer.
func RegisterItemOverride(itemType string, fn ItemOverride) {
	regMu.Lock()
	defer regMu.Unlock()
	itemOverrides[itemType] = append(itemOverrides[itemType], fn)
}

func overridesFor(itemType string) []ItemOverride {
	regMu.RLock()
	defer regMu.RUnlock()
	return itemOverrides[itemType]
}

var (
	regMu         sync.RWMutex
	itemRenderers = map[string]ItemRenderer{}
	toolRenderers = map[string]ToolRenderer{}
)

// RegisterItemRenderer sets the renderer for an item type, replacing any
// earlier one (built-ins included).
func RegisterItemRenderer(itemType string, r ItemRenderer) {
	regMu.Lock()
	defer regMu.Unlock()
	if r == nil {
		delete(itemRenderers, itemType)
		return
	}
	itemRenderers[itemType] = r
}

// RegisterTool sets the renderer for a tool name, replacing any earlier one.
func RegisterTool(name string, r ToolRenderer) {
	regMu.Lock()
	defer regMu.Unlock()
	toolRenderers[name] = r
}

func itemRenderer(itemType string) ItemRenderer {
	regMu.RLock()
	defer regMu.RUnlock()
	return itemRenderers[itemType]
}

// ToolDisplayName is the header title of a tool ("Bash" for
// Bash), the name itself for unknown tools.
func ToolDisplayName(name string) string {
	if r, ok := toolRenderer(name); ok && r.Title != "" {
		return r.Title
	}
	if title, _, ok := mcpTitle(name, nil); ok {
		return term.Sanitize(title, term.Inline)
	}
	return term.Sanitize(name, term.Inline)
}

func toolRenderer(name string) (ToolRenderer, bool) {
	regMu.RLock()
	defer regMu.RUnlock()
	r, ok := toolRenderers[name]
	return r, ok
}
