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
		help: "to see full transcript", order: 70},
	{ctx: Global, action: AppToggleTodos, keys: []string{"ctrl+t"}, desc: "Show or hide the todo list",
		help: "to toggle tasks", feature: FeatureTodos, order: 80},
	{ctx: Global, action: AppCycleMode, keys: []string{"shift+tab"}, desc: "Cycle permission modes"},
	{ctx: Global, action: AppModelPicker, keys: []string{"alt+p"}, desc: "Open the model picker",
		help: "to switch model", feature: FeatureModelSwitch, order: 130},
	{ctx: Global, action: AppToggleThinking, keys: []string{"alt+t"}, desc: "Turn thinking on or off for this session"},
	{ctx: Global, action: AppRedraw, keys: []string{"ctrl+l"}, desc: "Clear and redraw the screen"},
	{ctx: Global, action: AppSuspend, keys: []string{"ctrl+z"}, desc: "Suspend to the shell",
		help: "to suspend", order: 120},
	{ctx: Global, action: CommandPrefix + "help", keys: []string{"f1"}, desc: "Open help"},
	{ctx: Global, action: AppShortcuts, keys: []string{"?"}, desc: "Toggle the shortcuts panel (empty composer)"},
	{ctx: Global, action: AppOpenArtifact, keys: []string{"ctrl+]"}, desc: "Open the most recent artifact from this session"},
	{ctx: Global, action: AgentsStopAll, keys: []string{"ctrl+x ctrl+k"}, desc: "Stop background agents (press twice)"},
	{ctx: Global, action: ComposerSendNow, keys: []string{"ctrl+x ctrl+s", "ctrl+enter", "alt+s"}, desc: "Send the queued messages (or the draft) to the running turn now"},
	{ctx: Global, action: ScrollTop, keys: []string{"ctrl+home"}, desc: "Scroll to the top"},
	{ctx: Global, action: ScrollBottom, keys: []string{"ctrl+end"}, desc: "Scroll to the bottom and follow",
		help: "to jump to bottom", order: 50},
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
		help: "to undo", order: 110},
	{ctx: Composer, action: ComposerRedo, keys: []string{"alt+/"}, desc: "Redo"},
	{ctx: Composer, action: ComposerExternalEditor, keys: []string{"ctrl+g", "ctrl+x ctrl+e"}, desc: "Edit the draft in $VISUAL/$EDITOR",
		help: "to edit in $EDITOR", feature: FeatureExternalEditor, order: 140},
	{ctx: Composer, action: ComposerExpandPaste, keys: []string{"alt+v"}, desc: "Expand a collapsed paste in place"},
	{ctx: Composer, action: ComposerIncreaseEffort, keys: []string{"shift+up", "ctrl+x =", "ctrl+x ctrl+="}, desc: "Raise the session's effort one level"},
	{ctx: Composer, action: ComposerDecreaseEffort, keys: []string{"shift+down", "ctrl+x -", "ctrl+x ctrl+-", "ctrl+x ctrl+_"}, desc: "Lower the session's effort one level"},
	{ctx: Composer, action: ComposerWorkflowKeyword, keys: []string{"alt+w"}, desc: "Ignore or use the draft's ultracode keyword"},
	{ctx: Composer, action: ComposerStash, keys: []string{"ctrl+s"}, desc: "Stash or restore the draft",
		help: "to stash prompt", feature: FeatureStash, order: 100},
	{ctx: Composer, action: ComposerPasteImage, keys: []string{"ctrl+v"}, desc: "Paste an image",
		help: "to paste images", feature: FeaturePasteImages, order: 125},
	{ctx: Composer, action: HistoryPrev, keys: []string{"ctrl+p"}, desc: "Previous prompt in history"},
	{ctx: Composer, action: HistoryNext, keys: []string{"ctrl+n"}, desc: "Next prompt in history"},
	{ctx: Composer, action: HistorySearchAction, keys: []string{"ctrl+r"}, desc: "Search prompt history",
		help: "to search prompts", feature: FeatureHistorySearch, order: 40},

	// Menus over the composer.
	{ctx: Autocomplete, action: AutocompleteAccept, keys: []string{"tab"}, desc: "Accept the suggestion"},
	{ctx: Autocomplete, action: AutocompletePrev, keys: []string{"up", "ctrl+p"}, desc: "Previous suggestion"},
	{ctx: Autocomplete, action: AutocompleteNext, keys: []string{"down", "ctrl+n"}, desc: "Next suggestion"},
	{ctx: Autocomplete, action: AutocompleteDismiss, keys: []string{"esc"}, desc: "Close the suggestions and keep the text"},

	// Ctrl+R reverse search (§5.4).
	{ctx: HistorySearch, action: HistorySearchNext, keys: []string{"ctrl+r"}, desc: "Next older match"},
	{ctx: HistorySearch, action: HistorySearchPrev, desc: "Next newer match"},
	{ctx: HistorySearch, action: HistorySearchScope, keys: []string{"ctrl+s"}, desc: "Cycle the scope: this workspace, this session, all sessions"},
	{ctx: HistorySearch, action: HistorySearchAccept, keys: []string{"enter", "tab"}, desc: "Put the match in the composer"},
	{ctx: HistorySearch, action: HistorySearchCancel, keys: []string{"esc"}, desc: "Cancel and restore the draft"},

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
	{ctx: Tabs, action: TabsPrev, keys: []string{"left"}, desc: "Previous tab"},
	{ctx: Tabs, action: TabsNext, keys: []string{"right"}, desc: "Next tab"},
	{ctx: Confirm, action: ConfirmAmend, keys: []string{"tab"}, desc: "Amend the answer with feedback"},
}

// defaultHints are the static ? panel entries and the multi-action entry
// (§2.4.6). Keys that come from bindings are in defaultBindings.
var defaultHints = []Hint{
	{Keys: "!", Text: "for shell mode", Feature: FeatureShellMode, Order: 5},
	{Keys: "/", Text: "for commands", Order: 10},
	{Keys: "@", Text: "for file paths", Feature: FeatureFileList, Order: 20},
	{Keys: "esc esc", Text: "to clear input", Order: 60},
	{Keys: `\ then enter`, Text: "for newline", Order: 90},
	{Keys: "/keybindings", Text: "to customize", Feature: FeatureKeybindingsCommand, Order: 150},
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
	RegisterActionHint(Global, Hint{Text: "to scroll", Order: 30}, ScrollHalfPageUp, ScrollHalfPageDown)
}
