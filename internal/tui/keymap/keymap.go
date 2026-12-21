// Package keymap turns key presses into named actions (design §5).
//
// Every remappable key of sxh is a Binding of a keystroke (or a chord of
// keystrokes such as "ctrl+x ctrl+k") to an Action inside a Context. The app
// resolves a key against its active context stack (innermost first, then
// each context's parents, then Global); the first match wins. Fixed
// text-editing keys (cursor motion, kill/yank, …) are not bindings: they
// belong to the composer and are not remappable, as in Claude Code.
//
// Extension seams (call from init() in the package that owns the feature):
//
//	keymap.RegisterContext("resume", keymap.Select) // a new context and its parent
//	keymap.RegisterAction(keymap.ActionInfo{Name: "resume:rename", Description: "Rename the session"})
//	keymap.RegisterBinding(keymap.Binding{Context: "resume", Keys: "ctrl+r", Action: "resume:rename"})
//	keymap.RegisterHint(keymap.Hint{Keys: "&", Text: "for background", Feature: "background", Order: 25})
//
// Order places a hint in the ? panel: the built-in entries use 10, 20, …
// in the order of design §2.4.6 (see defaults.go).
//
// User overrides come from keybindings.json (Claude Code shape, see
// ApplyJSON). /help and the ? panel are generated from the effective table
// (Hints), so they never disagree with the bindings.
//
// This package imports nothing else from internal/tui.
package keymap

import (
	"sort"
	"strings"
	"sync"
)

// Context names a key context (design §5.9 table).
type Context string

// Built-in contexts. Parents (see defaults.go): composer, select and
// transcript fall back to global; autocomplete, historySearch and the vim
// contexts (vimInsert, vimNormal, vimVisual) to composer; confirm, tabs, tasks, agents, diff, question and
// hub to select; plan to confirm.
const (
	Global        Context = "global"
	Composer      Context = "composer"
	Autocomplete  Context = "autocomplete"
	HistorySearch Context = "historySearch"
	Transcript    Context = "transcript"
	Confirm       Context = "confirm"
	Select        Context = "select"
	Tabs          Context = "tabs"
	Tasks         Context = "tasks"
	Agents        Context = "agents"
	Diff          Context = "diff"
	Plan          Context = "plan"
	Question      Context = "question"
	Hub           Context = "hub"
	VimInsert     Context = "vimInsert"
	VimNormal     Context = "vimNormal"
	VimVisual     Context = "vimVisual"

	// Claude Code's contexts of surfaces sxh has: the focused footer
	// pill and panel, the model picker, the /effort slider, the theme
	// picker, /help, the rewind list, the side diff panel and the image
	// chips of an input.
	Settings        Context = "settings" // the /config dialog
	Footer          Context = "footer"
	ModelPicker     Context = "modelPicker"
	EffortSlider    Context = "effortSlider"
	ThemePicker     Context = "themePicker"
	Help            Context = "help"
	MessageSelector Context = "messageSelector"
	DiffPanel       Context = "diffPanel"
	Attachments     Context = "attachments"
	// Selection: the keyboard cursor of the fullscreen view (Claude Code
	// 2.1.348: Shift+Left at an empty prompt).
	Selection Context = "selection"
	// AfterCard: while a blocked command or site can be allowed or
	// denied (the prompt under a call the sandbox blocked a site of,
	// the card after a turn that ended on a command auto mode blocked).
	// It is Claude Code's PermissionPrompt context ("When you can report
	// a permission prompt as unwanted, or allow or deny a blocked
	// command or site", 2.1.353's keybindings-help); keybindings.json
	// names it so, in any case. sxh's name before 2.1.353, `afterCard`,
	// is still read.
	AfterCard Context = "permissionPrompt"
)

// Action is a "<namespace>:<action>" name, or "command:<name>" to run a
// slash command.
type Action string

// CommandPrefix marks actions that run a slash command ("command:status").
const CommandPrefix = "command:"

// IsCommand reports a "command:<name>" action.
func (a Action) IsCommand() bool { return strings.HasPrefix(string(a), CommandPrefix) }

// Command returns the slash command name of a "command:<name>" action.
func (a Action) Command() string {
	if !a.IsCommand() {
		return ""
	}
	return string(a)[len(CommandPrefix):]
}

// Built-in actions (design §5.1, §5.2, §5.8) with their default keys.
const (
	AppInterrupt        Action = "app:interrupt"        // ctrl+c (fixed)
	AppExit             Action = "app:exit"             // ctrl+d (fixed)
	AppEscape           Action = "app:escape"           // esc
	AppToggleTranscript Action = "app:toggleTranscript" // ctrl+o
	AppToggleTodos      Action = "app:toggleTodos"      // ctrl+t
	AppCycleMode        Action = "app:cycleMode"        // shift+tab
	AppModelPicker      Action = "app:modelPicker"      // alt+p
	AppToggleThinking   Action = "app:toggleThinking"   // alt+t
	AppFastMode         Action = "app:fastMode"         // alt+o (Claude Code's chat:fastMode)
	AppRedraw           Action = "app:redraw"           // ctrl+l
	AppSuspend          Action = "app:suspend"          // ctrl+z
	AppShortcuts        Action = "app:shortcuts"        // ? (the app honours it on an empty composer only)
	AppOpenArtifact     Action = "app:openArtifact"     // ctrl+] (the session's most recent artifact, Claude Code 2.1.351)

	AgentsStopAll   Action = "agents:stopAll"   // ctrl+x ctrl+k
	ComposerSendNow Action = "composer:sendNow" // ctrl+x ctrl+s, alt+s (turn.send_now; turn.steer on older daemons)

	ScrollTop          Action = "scroll:top"          // ctrl+home
	ScrollBottom       Action = "scroll:bottom"       // ctrl+end
	ScrollHalfPageUp   Action = "scroll:halfPageUp"   // pgup
	ScrollHalfPageDown Action = "scroll:halfPageDown" // pgdown
	SelectionCopy      Action = "selection:copy"      // ctrl+shift+c

	// The keyboard cursor (Selection context, Claude Code 2.1.348).
	SelectionOpenLink Action = "selection:openLink" // ctrl+]
	// Claude Code's names (2.1.352: allowBlocked, allowBlockedOnce;
	// 2.1.353: denyBlocked). sxh's names before, afterCard:allowAlways
	// and afterCard:allowOnce, are still read (config.go).
	AfterCardAllowOnce       Action = "permissionPrompt:allowBlockedOnce" // ctrl+x o (once; a site: for the session)
	AfterCardAllowAlways     Action = "permissionPrompt:allowBlocked"     // ctrl+x y (a rule in the project's local settings)
	AfterCardDeny            Action = "permissionPrompt:denyBlocked"      // ctrl+x d (deny, and go on to the next prompt)
	SelectionClear           Action = "selection:clear"                   // backspace, esc
	SelectionExtendLeft      Action = "selection:extendLeft"              // shift+left
	SelectionExtendRight     Action = "selection:extendRight"             // shift+right
	SelectionExtendUp        Action = "selection:extendUp"                // shift+up
	SelectionExtendDown      Action = "selection:extendDown"              // shift+down
	SelectionExtendLineStart Action = "selection:extendLineStart"         // shift+home
	SelectionExtendLineEnd   Action = "selection:extendLineEnd"           // shift+end
	FooterFocus              Action = "footer:focus"                      // (no default key)

	ComposerSubmit         Action = "composer:submit"         // enter
	ComposerNewline        Action = "composer:newline"        // ctrl+j, alt+enter, shift+enter
	ComposerQueueSubmit    Action = "composer:queueSubmit"    // ctrl+x enter
	ComposerUndo           Action = "composer:undo"           // ctrl+_ (= ctrl+shift+_, ctrl+shift+-), ctrl+/
	ComposerRedo           Action = "composer:redo"           // alt+/ (vim NORMAL: ctrl+r)
	ComposerExternalEditor Action = "composer:externalEditor" // ctrl+g, ctrl+x ctrl+e
	ComposerStash          Action = "composer:stash"          // ctrl+s
	ComposerPasteImage     Action = "composer:pasteImage"     // ctrl+v
	ComposerExpandPaste    Action = "composer:expandPaste"    // alt+v
	// ComposerIncreaseEffort and ComposerDecreaseEffort step the
	// session's effort (Claude Code's chat:increaseEffort and
	// chat:decreaseEffort); ComposerWorkflowKeyword drops or restores
	// the draft's ultracode keyword (chat:workflowKeywordToggle).
	ComposerIncreaseEffort  Action = "composer:increaseEffort"        // shift+up, ctrl+x =, ctrl+x ctrl+=
	ComposerDecreaseEffort  Action = "composer:decreaseEffort"        // shift+down, ctrl+x -, ctrl+x ctrl+-, ctrl+x ctrl+_
	ComposerWorkflowKeyword Action = "composer:workflowKeywordToggle" // alt+w
	HistoryPrev             Action = "history:prev"                   // ctrl+p
	HistoryNext             Action = "history:next"                   // ctrl+n
	// HistorySearchAction is "history:search" (ctrl+r). The identifier
	// HistorySearch is taken by the context of the same name.
	HistorySearchAction Action = "history:search"

	AutocompleteAccept  Action = "autocomplete:accept"  // tab
	AutocompletePrev    Action = "autocomplete:prev"    // up, ctrl+p
	AutocompleteNext    Action = "autocomplete:next"    // down, ctrl+n
	AutocompleteDismiss Action = "autocomplete:dismiss" // esc

	// Ctrl+R reverse search (context historySearch).
	HistorySearchNext   Action = "historySearch:next"   // ctrl+r
	HistorySearchPrev   Action = "historySearch:prev"   // (no default key; down works)
	HistorySearchScope  Action = "historySearch:scope"  // ctrl+s
	HistorySearchAccept Action = "historySearch:accept" // enter, tab
	HistorySearchCancel Action = "historySearch:cancel" // esc

	// Vim mode (contexts vimInsert, vimNormal, vimVisual).
	VimNormalMode Action = "vim:normal" // esc in INSERT and VISUAL

	TranscriptExit          Action = "transcript:exit"              // q, ctrl+o, esc
	TranscriptScrollUp      Action = "transcript:scrollUp"          // up, k
	TranscriptScrollDown    Action = "transcript:scrollDown"        // down, j
	TranscriptHalfPageUp    Action = "transcript:halfPageUp"        // ctrl+u
	TranscriptHalfPageDown  Action = "transcript:halfPageDown"      // ctrl+d
	TranscriptPageUp        Action = "transcript:pageUp"            // b
	TranscriptPageDown      Action = "transcript:pageDown"          // space
	TranscriptTop           Action = "transcript:top"               // g
	TranscriptBottom        Action = "transcript:bottom"            // G
	TranscriptPrevPrompt    Action = "transcript:prevPrompt"        // {
	TranscriptNextPrompt    Action = "transcript:nextPrompt"        // }
	TranscriptSearch        Action = "transcript:search"            // /
	TranscriptNextMatch     Action = "transcript:nextMatch"         // n
	TranscriptPrevMatch     Action = "transcript:prevMatch"         // N
	TranscriptPrint         Action = "transcript:printToScrollback" // [
	TranscriptOpenInEditor  Action = "transcript:openInEditor"      // v
	TranscriptToggleShowAll Action = "transcript:toggleShowAll"     // ctrl+e
	TranscriptHelp          Action = "transcript:help"              // ?
	TranscriptCopyItem      Action = "transcript:copyItem"          // y

	SelectPrev   Action = "select:prev"   // up, ctrl+p, k
	SelectNext   Action = "select:next"   // down, ctrl+n, j
	SelectAccept Action = "select:accept" // enter
	SelectCancel Action = "select:cancel" // esc
	SelectChoose Action = "select:choose" // 1..9 (the digit is Result.Key)

	// Claude Code's select:pageUp, pageDown, first and last.
	SelectPageUp   Action = "select:pageUp"   // pgup
	SelectPageDown Action = "select:pageDown" // pgdown
	SelectFirst    Action = "select:first"    // home
	SelectLast     Action = "select:last"     // end

	TabsPrev     Action = "tabs:prev"     // left, shift+tab
	TabsNext     Action = "tabs:next"     // right, tab
	ConfirmAmend Action = "confirm:amend" // tab

	// The focused footer (Claude Code's Footer context).
	FooterUp             Action = "footer:up"             // up, ctrl+p
	FooterDown           Action = "footer:down"           // down, ctrl+n
	FooterNext           Action = "footer:next"           // right
	FooterPrevious       Action = "footer:previous"       // left
	FooterOpenSelected   Action = "footer:openSelected"   // enter
	FooterClearSelection Action = "footer:clearSelection" // esc
	FooterClose          Action = "footer:close"          // x

	// Pickers (Claude Code's ModelPicker, EffortSlider and ThemePicker).
	ModelPickerDecreaseEffort Action = "modelPicker:decreaseEffort"     // left
	ModelPickerIncreaseEffort Action = "modelPicker:increaseEffort"     // right
	ModelPickerSessionOnly    Action = "modelPicker:thisSessionOnly"    // s
	EffortSliderDecrease      Action = "effortSlider:decreaseEffort"    // left
	EffortSliderIncrease      Action = "effortSlider:increaseEffort"    // right
	EffortSliderToggleUltra   Action = "effortSlider:toggleUltracode"   // tab
	EffortSliderSessionOnly   Action = "effortSlider:thisSessionOnly"   // s
	ThemeToggleSyntax         Action = "theme:toggleSyntaxHighlighting" // ctrl+t
	ThemeEditCustom           Action = "theme:editCustom"               // ctrl+e
	AttachmentsNext           Action = "attachments:next"               // right
	AttachmentsPrevious       Action = "attachments:previous"           // left
	AttachmentsRemove         Action = "attachments:remove"             // backspace, delete
	AttachmentsExit           Action = "attachments:exit"               // down, esc
	AppCycleDiffBase          Action = "app:cycleDiffBase"              // ctrl+x b (diff panel)
	AppDiffFileListUp         Action = "app:diffFileListUp"             // ctrl+up, alt+up
	AppDiffFileListDown       Action = "app:diffFileListDown"           // ctrl+down, alt+down
)

// Feature gate names used by default hints. The app decides availability
// (daemon capabilities or local implementation status) through the avail
// callback of Hints.
const (
	// Daemon gates (daemonlink.Gate names): the hint shows only when the
	// daemon serves the feature.
	FeatureFileList    = "workspace_files" // "@ for file paths"
	FeatureTodos       = "todos"           // "ctrl+t to toggle tasks"
	FeatureModelSwitch = "model_switch"    // "alt+p to switch model"
	FeaturePasteImages = "image_input"     // "ctrl+v to paste images"
	FeatureShellMode   = "user_shell"      // "! for shell mode"
	// FeatureSideQuestion gates "/btw for side question".
	FeatureSideQuestion = "side_query"

	// Client features: always available in this build. They keep their
	// names for callers that still pass them.
	FeatureHistorySearch      = ""
	FeatureStash              = ""
	FeatureExternalEditor     = ""
	FeatureKeybindingsCommand = ""
)

// Binding binds a keystroke or chord to an action in a context.
type Binding struct {
	Context Context
	Keys    string // canonical; chords space-separated, e.g. "ctrl+x ctrl+k"
	Action  Action
	Help    string // ? panel text, e.g. "to see full transcript" (defaults only)
	Feature string // optional feature gate of the Help hint
	Order   int    // ? panel position of the Help hint (0 = after the ordered ones)
}

// ActionInfo describes an action for validation and /keybindings.
type ActionInfo struct {
	Name        Action
	Description string
	Fixed       bool // not remappable (app:interrupt, app:exit)
}

// Hint is one ? panel / help entry, rendered "<Keys> <Text>".
type Hint struct {
	Keys    string
	Text    string
	Feature string // omitted when the feature is unavailable
	Order   int    // ascending; 0 sorts after every ordered entry
}

// hintSpec is a hint whose keys come from the effective bindings of
// actions as seen from context view (so rebinding updates /help), or a
// static hint (keys set, no actions).
type hintSpec struct {
	view    Context
	actions []Action
	keys    string
	text    string
	feature string
	order   int
	seq     int
}

// hintView is the context a binding hint is resolved from. The ? panel and
// /help describe the prompt view, so a global action's hint shows the key
// that works while typing (a composer override of a global key wins).
func hintView(c Context) Context {
	if c == Global || c == "" {
		return Composer
	}
	return c
}

// registry holds everything registered from init() functions.
type registry struct {
	mu       sync.RWMutex
	contexts []Context // registration order, Global excluded
	parents  map[Context]Context
	actions  map[Action]ActionInfo
	defaults []Binding
	hints    []hintSpec
	seq      int
}

var reg = &registry{
	parents: map[Context]Context{},
	actions: map[Action]ActionInfo{},
}

// RegisterContext adds a context with its parent (empty parent = Global).
// Re-registering updates the parent.
func RegisterContext(c Context, parent Context) {
	reg.mu.Lock()
	defer reg.mu.Unlock()
	reg.addContext(c, parent)
}

func (r *registry) addContext(c, parent Context) {
	if c == Global || c == "" {
		return
	}
	if parent == "" || parent == c {
		parent = Global
	}
	if _, ok := r.parents[c]; !ok {
		r.contexts = append(r.contexts, c)
	}
	r.parents[c] = parent
}

// RegisterAction declares an action so keybindings.json can bind it.
// Re-registering replaces the description.
func RegisterAction(a ActionInfo) {
	reg.mu.Lock()
	defer reg.mu.Unlock()
	reg.actions[a.Name] = a
}

// RegisterBinding adds a default binding. Keys use the config grammar and
// are stored canonically; an invalid key panics (a programming error in a
// default). An unknown context is registered with parent Global and an
// unknown action is registered without a description. A non-empty Help
// also adds a ? panel hint for the action (one per action and context).
func RegisterBinding(b Binding) {
	keys, err := ParseKeys(b.Keys)
	if err != nil {
		panic("keymap: bad default binding " + b.Keys + ": " + err.Error())
	}
	b.Keys = keys
	if b.Context == "" {
		b.Context = Global
	}
	reg.mu.Lock()
	defer reg.mu.Unlock()
	if _, ok := reg.parents[b.Context]; !ok {
		reg.addContext(b.Context, Global)
	}
	if _, ok := reg.actions[b.Action]; !ok && !b.Action.IsCommand() {
		reg.actions[b.Action] = ActionInfo{Name: b.Action}
	}
	reg.defaults = append(reg.defaults, b)
	if b.Help == "" {
		return
	}
	view := hintView(b.Context)
	for _, h := range reg.hints {
		if h.view == view && len(h.actions) == 1 && h.actions[0] == b.Action {
			return // an action with several default keys gets one hint
		}
	}
	reg.addHint(hintSpec{view: view, actions: []Action{b.Action}, text: b.Help, feature: b.Feature, order: b.Order})
}

// RegisterHint adds a static ? panel entry whose keys are shown literally
// ("/ for commands", "esc esc to clear input").
func RegisterHint(h Hint) {
	reg.mu.Lock()
	defer reg.mu.Unlock()
	reg.addHint(hintSpec{keys: h.Keys, text: h.Text, feature: h.Feature, order: h.Order})
}

// RegisterActionHint adds a ? panel entry whose keys are the effective
// keys of the given actions in context ctx, joined by "/" (h.Keys is
// ignored): RegisterActionHint(Global, Hint{Text: "to scroll"},
// ScrollHalfPageUp, ScrollHalfPageDown) shows "pgup/pgdn to scroll". The
// entry is omitted when any of the actions is unbound.
func RegisterActionHint(ctx Context, h Hint, actions ...Action) {
	reg.mu.Lock()
	defer reg.mu.Unlock()
	reg.addHint(hintSpec{view: hintView(ctx), actions: actions, text: h.Text, feature: h.Feature, order: h.Order})
}

func (r *registry) addHint(h hintSpec) {
	r.seq++
	h.seq = r.seq
	r.hints = append(r.hints, h)
}

// Contexts lists the registered contexts, Global first.
func Contexts() []Context {
	reg.mu.RLock()
	defer reg.mu.RUnlock()
	return append([]Context{Global}, reg.contexts...)
}

// Actions lists the registered actions sorted by name.
func Actions() []ActionInfo {
	reg.mu.RLock()
	defer reg.mu.RUnlock()
	out := make([]ActionInfo, 0, len(reg.actions))
	for _, a := range reg.actions {
		out = append(out, a)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// LookupAction returns a registered action's info.
func LookupAction(a Action) (ActionInfo, bool) {
	reg.mu.RLock()
	defer reg.mu.RUnlock()
	info, ok := reg.actions[a]
	return info, ok
}
