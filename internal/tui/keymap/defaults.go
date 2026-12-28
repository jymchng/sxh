package keymap

// Built-in contexts, actions, default bindings and ? panel hints. Packages
// that add features register their own in init() (see the package doc);
// this file only holds what design §5 and §2.4.6 define.

// defaultContexts lists the built-in contexts with their parents (§5.9).
var defaultContexts = []struct{ ctx, parent Context }{
	{Composer, Global},
	{Autocomplete, Composer},
	{HistorySearch, Composer},
	{VimInsert, Composer},
	{VimNormal, Composer},
	{VimVisual, Composer},
	{Transcript, Global},
	{Select, Global},
	{Confirm, Select},
	{Plan, Confirm},
	{Tabs, Select},
	{Tasks, Select},
	{Agents, Select},
	{Diff, Select},
	{Question, Select},
	{Hub, Select},
	{Settings, Global},
	{Footer, Global},
	{ModelPicker, Select},
	{EffortSlider, Select},
	{ThemePicker, Select},
	{Help, Tabs},
	{MessageSelector, Select},
	{DiffPanel, Global},
	{Attachments, Global},
	{Selection, Global},
	{AfterCard, Global},
}

// defaultBinding is one row of the default table: an action, its default
// keys in one context, and an optional ? panel hint.
type defaultBinding struct {
	ctx     Context
	action  Action
	desc    string
	keys    []string
	help    string // ? panel text ("" = no hint)
	feature string // gate of the hint
	order   int    // ? panel position (§2.4.6 order, in tens)
	fixed   bool
}

var defaultBindings = []defaultBinding{
	// §5.1 Global.
	{ctx: Global, action: AppInterrupt, keys: []string{"ctrl+c"}, fixed: true,
		desc: "Copy selection, interrupt the turn, clear the draft, or exit (press twice)"},
	{ctx: Global, action: AppExit, keys: []string{"ctrl+d"}, fixed: true,
		desc: "Exit on an empty composer (press twice)"},
	{ctx: Global, action: AppEscape, keys: []string{"esc"}, desc: "Close, cancel or interrupt (the Esc stack)"},
	{ctx: Global, action: AppToggleTranscript, keys: []string{"ctrl+o"}, desc: "Toggle transcript mode",
		help: "to see full transcript", order: 230},
	{ctx: Global, action: AppToggleTodos, keys: []string{"ctrl+t"}, desc: "Show or hide the todo list",
		help: "to toggle tasks", feature: FeatureTodos, order: 240},
	{ctx: Global, action: AppCycleMode, keys: []string{"shift+tab"}, desc: "Cycle permission modes",
		help: "to cycle modes", order: 220},
	{ctx: Global, action: AppModelPicker, keys: []string{"alt+p"}, desc: "Open the model picker",
		help: "to switch model", feature: FeatureModelSwitch, order: 340},
	{ctx: Global, action: AppToggleThinking, keys: []string{"alt+t"}, desc: "Turn thinking on or off for this session"},
	{ctx: Global, action: AppFastMode, keys: []string{"alt+o"}, desc: "Show or hide the fast mode panel"},
	{ctx: Global, action: AppRedraw, keys: []string{"ctrl+l"}, desc: "Clear and redraw the screen"},
	{ctx: Global, action: AppSuspend, keys: []string{"ctrl+z"}, desc: "Suspend to the shell",
		help: "to suspend", order: 320},
	{ctx: Global, action: CommandPrefix + "help", keys: []string{"f1"}, desc: "Open help"},
	{ctx: Global, action: AppShortcuts, keys: []string{"?"}, desc: "Toggle the shortcuts panel (empty composer)"},
	// Claude Code binds app:openArtifact to ctrl+]; sxh gives ctrl+] to
	// the keyboard cursor's links (owner, 2026-12-17; docs/differences-from-cc.md).
	{ctx: Global, action: AppOpenArtifact, keys: []string{"ctrl+]"}, desc: "Open the most recent artifact from this session"},
	{ctx: Global, action: AgentsStopAll, keys: []string{"ctrl+x ctrl+k"}, desc: "Stop background agents (press twice)"},
	{ctx: Global, action: ComposerSendNow, keys: []string{"ctrl+x ctrl+s", "ctrl+enter", "alt+s"}, desc: "Send the queued messages (or the draft) to the running turn now"},
	{ctx: Global, action: ScrollTop, keys: []string{"ctrl+home"}, desc: "Scroll to the top"},
	{ctx: Global, action: ScrollBottom, keys: []string{"ctrl+end"}, desc: "Scroll to the bottom and follow"},
	{ctx: Global, action: ScrollHalfPageUp, keys: []string{"pgup"}, desc: "Scroll up half a page"},
	{ctx: Global, action: ScrollHalfPageDown, keys: []string{"pgdown"}, desc: "Scroll down half a page"},
	{ctx: Global, action: SelectionCopy, keys: []string{"ctrl+shift+c"}, desc: "Copy the selection"},
	{ctx: Global, action: FooterFocus, desc: "Focus the footer tasks/agents pill"},

	// §5.2 Composer (remappable keys only; text editing keys are fixed).
	{ctx: Composer, action: ComposerSubmit, keys: []string{"enter"}, desc: "Submit, or queue while a turn runs"},
	{ctx: Composer, action: ComposerNewline, keys: []string{"ctrl+j", "alt+enter", "shift+enter"}, desc: "Insert a newline"},
	{ctx: Composer, action: ComposerQueueSubmit, keys: []string{"ctrl+x enter"}, desc: "Queue the draft even when idle"},
	// Legacy terminals send 0x1f for ctrl+_, ctrl+shift+- and ctrl+/; kitty
	// reports ctrl+shift+- (normalised to ctrl+_) and ctrl+/ separately.
	{ctx: Composer, action: ComposerUndo, keys: []string{"ctrl+_", "ctrl+/"}, desc: "Undo",
		help: "to undo", order: 310},
	{ctx: Composer, action: ComposerRedo, keys: []string{"alt+/"}, desc: "Redo"},
	{ctx: Composer, action: ComposerExternalEditor, keys: []string{"ctrl+g", "ctrl+x ctrl+e"}, desc: "Edit the draft in $VISUAL/$EDITOR",
		help: "to edit in $EDITOR", feature: FeatureExternalEditor, order: 360},
	{ctx: Composer, action: ComposerExpandPaste, keys: []string{"alt+v"}, desc: "Expand a collapsed paste in place"},
	{ctx: Composer, action: ComposerIncreaseEffort, keys: []string{"shift+up", "ctrl+x =", "ctrl+x ctrl+="}, desc: "Raise the session's effort one level"},
	{ctx: Composer, action: ComposerDecreaseEffort, keys: []string{"shift+down", "ctrl+x -", "ctrl+x ctrl+-", "ctrl+x ctrl+_"}, desc: "Lower the session's effort one level"},
	{ctx: Composer, action: ComposerWorkflowKeyword, keys: []string{"alt+w"}, desc: "Ignore or use the draft's ultracode keyword"},
	{ctx: Composer, action: ComposerStash, keys: []string{"ctrl+s"}, desc: "Stash or restore the draft",
		help: "to stash prompt", feature: FeatureStash, order: 350},
	{ctx: Composer, action: ComposerPasteImage, keys: []string{"ctrl+v"}, desc: "Paste an image",
		help: "to paste images", feature: FeaturePasteImages, order: 330},
	{ctx: Composer, action: HistoryPrev, keys: []string{"ctrl+p"}, desc: "Previous prompt in history"},
	{ctx: Composer, action: HistoryNext, keys: []string{"ctrl+n"}, desc: "Next prompt in history"},
	{ctx: Composer, action: HistorySearchAction, keys: []string{"ctrl+r"}, desc: "Search prompt history"},

	// Menus over the composer.
	{ctx: Autocomplete, action: AutocompleteAccept, keys: []string{"tab"}, desc: "Accept the suggestion"},
	{ctx: Autocomplete, action: AutocompletePrev, keys: []string{"up", "ctrl+p"}, desc: "Previous suggestion"},
	{ctx: Autocomplete, action: AutocompleteNext, keys: []string{"down", "ctrl+n"}, desc: "Next suggestion"},
	{ctx: Autocomplete, action: AutocompleteDismiss, keys: []string{"esc"}, desc: "Close the suggestions and keep the text"},

	// Ctrl+R reverse search (§5.4).
	{ctx: HistorySearch, action: HistorySearchNext, keys: []string{"ctrl+r"}, desc: "Older prompt"},
	{ctx: HistorySearch, action: HistorySearchPrev, desc: "Newer prompt"},
	{ctx: HistorySearch, action: HistorySearchScope, keys: []string{"ctrl+s"}, desc: "Change scope: session, project, everywhere"},
	{ctx: HistorySearch, action: HistorySearchAccept, keys: []string{"enter", "tab"}, desc: "Use the prompt (put it in the composer)"},
	{ctx: HistorySearch, action: HistorySearchCancel, keys: []string{"esc"}, desc: "Close the picker, keep the draft"},

	// Vim mode (§5.8): Esc leaves INSERT and VISUAL; NORMAL Esc is the Esc
	// stack. Motions and operators are fixed keys.
	{ctx: VimInsert, action: VimNormalMode, keys: []string{"esc"}, desc: "Leave INSERT mode (vim)"},
	{ctx: VimVisual, action: VimNormalMode, keys: []string{"esc"}, desc: "Leave VISUAL mode (vim)"},
	{ctx: VimNormal, action: ComposerRedo, keys: []string{"ctrl+r"}, desc: "Redo (vim)"},

	// §5.8 Transcript mode.
	{ctx: Transcript, action: TranscriptExit, keys: []string{"q", "ctrl+o", "esc"}, desc: "Leave transcript mode"},
	{ctx: Transcript, action: TranscriptScrollUp, keys: []string{"up", "k"}, desc: "Scroll up one row"},
	{ctx: Transcript, action: TranscriptScrollDown, keys: []string{"down", "j"}, desc: "Scroll down one row"},
	{ctx: Transcript, action: TranscriptHalfPageUp, keys: []string{"ctrl+u"}, desc: "Scroll up half a page"},
	{ctx: Transcript, action: TranscriptHalfPageDown, keys: []string{"ctrl+d"}, desc: "Scroll down half a page"},
	{ctx: Transcript, action: TranscriptPageUp, keys: []string{"b"}, desc: "Scroll up a page"},
	{ctx: Transcript, action: TranscriptPageDown, keys: []string{"space"}, desc: "Scroll down a page"},
	{ctx: Transcript, action: TranscriptTop, keys: []string{"g"}, desc: "Go to the top"},
	{ctx: Transcript, action: TranscriptBottom, keys: []string{"G"}, desc: "Go to the bottom"},
	{ctx: Transcript, action: TranscriptPrevPrompt, keys: []string{"{"}, desc: "Previous prompt"},
	{ctx: Transcript, action: TranscriptNextPrompt, keys: []string{"}"}, desc: "Next prompt"},
	{ctx: Transcript, action: TranscriptSearch, keys: []string{"/"}, desc: "Search the transcript"},
	{ctx: Transcript, action: TranscriptNextMatch, keys: []string{"n"}, desc: "Next match"},
	{ctx: Transcript, action: TranscriptPrevMatch, keys: []string{"N"}, desc: "Previous match"},
	{ctx: Transcript, action: TranscriptPrint, keys: []string{"["}, desc: "Print the transcript to the scrollback"},
	{ctx: Transcript, action: TranscriptOpenInEditor, keys: []string{"v"}, desc: "Open the transcript in $EDITOR"},
	{ctx: Transcript, action: TranscriptToggleShowAll, keys: []string{"ctrl+e"}, desc: "Expand or collapse every item"},
	{ctx: Transcript, action: TranscriptHelp, keys: []string{"?"}, desc: "Show transcript keys"},
	{ctx: Transcript, action: TranscriptCopyItem, keys: []string{"y"}, desc: "Copy the item under the cursor"},

	// §5.8 Lists and panes.
	{ctx: Select, action: SelectPrev, keys: []string{"up", "ctrl+p", "k"}, desc: "Previous option"},
	{ctx: Select, action: SelectNext, keys: []string{"down", "ctrl+n", "j"}, desc: "Next option"},
	{ctx: Select, action: SelectAccept, keys: []string{"enter"}, desc: "Choose the highlighted option"},
	{ctx: Select, action: SelectCancel, keys: []string{"esc"}, desc: "Cancel"},
	{ctx: Select, action: SelectChoose, keys: []string{"1", "2", "3", "4", "5", "6", "7", "8", "9"}, desc: "Choose option N"},
	{ctx: Select, action: SelectPageUp, keys: []string{"pgup"}, desc: "Up one page of options"},
	{ctx: Select, action: SelectPageDown, keys: []string{"pgdown"}, desc: "Down one page of options"},
	{ctx: Select, action: SelectFirst, keys: []string{"home"}, desc: "First option"},
	{ctx: Select, action: SelectLast, keys: []string{"end"}, desc: "Last option"},
	{ctx: Tabs, action: TabsPrev, keys: []string{"left", "shift+tab"}, desc: "Previous tab"},
	{ctx: Tabs, action: TabsNext, keys: []string{"right", "tab"}, desc: "Next tab"},

	// The focused footer pill and panel (Claude Code's Footer context).
	{ctx: Footer, action: FooterUp, keys: []string{"up", "ctrl+p"}, desc: "Previous row, or back to the prompt from the first"},
	{ctx: Footer, action: FooterDown, keys: []string{"down", "ctrl+n"}, desc: "Next row"},
	{ctx: Footer, action: FooterNext, keys: []string{"right"}, desc: "Next pill"},
	{ctx: Footer, action: FooterPrevious, keys: []string{"left"}, desc: "Previous pill"},
	{ctx: Footer, action: FooterOpenSelected, keys: []string{"enter"}, desc: "Open the selected pill or row"},
	{ctx: Footer, action: FooterClearSelection, keys: []string{"esc"}, desc: "Back to the prompt"},
	{ctx: Footer, action: FooterClose, keys: []string{"x"}, desc: "Stop or remove the selected row"},

	// Pickers.
	{ctx: ModelPicker, action: ModelPickerDecreaseEffort, keys: []string{"left"}, desc: "Lower the highlighted model's effort"},
	{ctx: ModelPicker, action: ModelPickerIncreaseEffort, keys: []string{"right"}, desc: "Raise the highlighted model's effort"},
	{ctx: ModelPicker, action: ModelPickerSessionOnly, keys: []string{"s"}, desc: "Use the model for this session only"},
	{ctx: EffortSlider, action: EffortSliderDecrease, keys: []string{"left"}, desc: "Lower the effort"},
	{ctx: EffortSlider, action: EffortSliderIncrease, keys: []string{"right"}, desc: "Raise the effort"},
	{ctx: EffortSlider, action: EffortSliderToggleUltra, keys: []string{"tab"}, desc: "Turn Ultracode on or off"},
	{ctx: EffortSlider, action: EffortSliderSessionOnly, keys: []string{"s"}, desc: "Use the effort for this session only"},
	{ctx: ThemePicker, action: ThemeToggleSyntax, keys: []string{"ctrl+t"}, desc: "Turn syntax highlighting on or off"},
	{ctx: ThemePicker, action: ThemeEditCustom, keys: []string{"ctrl+e"}, desc: "Edit the highlighted custom theme"},

	// Image chips of an input (Claude Code's Attachments context).
	{ctx: Attachments, action: AttachmentsNext, keys: []string{"right"}, desc: "Next image"},
	{ctx: Attachments, action: AttachmentsPrevious, keys: []string{"left"}, desc: "Previous image"},
	{ctx: Attachments, action: AttachmentsRemove, keys: []string{"backspace", "delete"}, desc: "Remove the image"},
	{ctx: Attachments, action: AttachmentsExit, keys: []string{"down", "esc"}, desc: "Back to the text"},

	// The side diff panel (/diff).
	{ctx: DiffPanel, action: AppCycleDiffBase, keys: []string{"ctrl+x b"}, desc: "Diff panel: this session, uncommitted, branch"},
	{ctx: Global, action: AppDiffFileListUp, keys: []string{"ctrl+up", "alt+up"}, desc: "Scroll the diff panel's file list up"},
	{ctx: Global, action: AppDiffFileListDown, keys: []string{"ctrl+down", "alt+down"}, desc: "Scroll the diff panel's file list down"},

	// Transcript mode, Claude Code's other keys.
	{ctx: Transcript, action: TranscriptPageUp, keys: []string{"ctrl+b"}, desc: "Scroll up a page"},
	{ctx: Transcript, action: TranscriptPageDown, keys: []string{"ctrl+f"}, desc: "Scroll down a page"},
	{ctx: Transcript, action: TranscriptScrollUp, keys: []string{"ctrl+p"}, desc: "Scroll up one row"},
	{ctx: Transcript, action: TranscriptScrollDown, keys: []string{"ctrl+n"}, desc: "Scroll down one row"},
	{ctx: Transcript, action: TranscriptTop, keys: []string{"home"}, desc: "Go to the top"},
	{ctx: Transcript, action: TranscriptBottom, keys: []string{"end"}, desc: "Go to the bottom"},
	{ctx: Confirm, action: ConfirmAmend, keys: []string{"tab"}, desc: "Amend the answer with feedback"},

	// The keyboard cursor (Claude Code 2.1.348; live 2.1.351, captures
	// cc-2.1.351/tui/sel-*): Shift+Left at an empty prompt starts it,
	// arrows move it, Shift+arrows select from it.
	{ctx: AfterCard, action: AfterCardAllowAlways, keys: []string{"ctrl+x y"}, desc: "Always allow the blocked command or site in this project"},
	{ctx: AfterCard, action: AfterCardAllowOnce, keys: []string{"ctrl+x o"}, desc: "Allow the blocked command once (a site: for this session)"},
	{ctx: AfterCard, action: AfterCardDeny, keys: []string{"ctrl+x d"}, desc: "Deny the blocked command or site and go on to the next prompt"},
	{ctx: Selection, action: SelectionOpenLink, keys: []string{"ctrl+]"}, desc: "Open the link at the cursor",
		help: "to open the link at the cursor", order: 150},
	{ctx: Selection, action: SelectionClear, keys: []string{"backspace", "esc"}, desc: "Leave the keyboard cursor"},
	{ctx: Selection, action: SelectionExtendLeft, keys: []string{"shift+left"}, desc: "Select a cell to the left"},
	{ctx: Selection, action: SelectionExtendRight, keys: []string{"shift+right"}, desc: "Select a cell to the right"},
	{ctx: Selection, action: SelectionExtendUp, keys: []string{"shift+up"}, desc: "Select a row up"},
	{ctx: Selection, action: SelectionExtendDown, keys: []string{"shift+down"}, desc: "Select a row down"},
	{ctx: Selection, action: SelectionExtendLineStart, keys: []string{"shift+home"}, desc: "Select to the start of the row"},
	{ctx: Selection, action: SelectionExtendLineEnd, keys: []string{"shift+end"}, desc: "Select to the end of the row"},
}

// defaultHints are the static ? panel entries. The panel has Claude
// Code's three columns (2.1.339): an entry's Order names its column
// (1xx, 2xx, 3xx) and its place in it. Keys that come from bindings are
// in defaultBindings.
//
//	! for shell mode        esc twice to clear input           ctrl+shift+_ to undo
//	/ for commands          shift+tab to cycle modes           ctrl+z to suspend
//	@ for file paths        ctrl+o to see full transcript      ctrl+v to paste images
//	/btw for side question  ctrl+t to toggle tasks             alt+p to switch model
//	shift+← to select text  backslash (\) then enter to add a  ctrl+s to stash prompt
//	ctrl+] to open the      line                               ctrl+g to edit in $EDITOR
//	link at the cursor                                         /keybindings to customize
//
// BackslashNewlineKeys is the keys text of the new-line hint.
const BackslashNewlineKeys = `backslash (\) then enter`

var defaultHints = []Hint{
	{Keys: "!", Text: "for shell mode", Feature: FeatureShellMode, Order: 105},
	{Keys: "/", Text: "for commands", Order: 110},
	{Keys: "@", Text: "for file paths", Feature: FeatureFileList, Order: 120},
	{Keys: "/btw", Text: "for side question", Feature: FeatureSideQuestion, Order: 130},
	// Claude Code 2.1.348 (live 2.1.351, captures cc-2.1.351/tui/shortcuts-help).
	{Keys: "shift+←", Text: "to select text", Order: 140},
	{Keys: "esc twice", Text: "to clear input", Order: 210},
	{Keys: BackslashNewlineKeys, Text: "to add a line", Order: 290},
	{Keys: "/keybindings", Text: "to customize", Feature: FeatureKeybindingsCommand, Order: 370},
}

// HintColumn is the ? panel column (1 to 3) of a hint's Order; an entry
// without one goes to the last column.
func HintColumn(order int) int {
	if c := order / 100; c >= 1 && c <= 3 {
		return c
	}
	return 3
}

func init() {
	for _, c := range defaultContexts {
		RegisterContext(c.ctx, c.parent)
	}
	for _, d := range defaultBindings {
		RegisterAction(ActionInfo{Name: d.action, Description: d.desc, Fixed: d.fixed})
		for _, keys := range d.keys {
			RegisterBinding(Binding{Context: d.ctx, Keys: keys, Action: d.action,
				Help: d.help, Feature: d.feature, Order: d.order})
		}
	}
	for _, h := range defaultHints {
		RegisterHint(h)
	}
}
