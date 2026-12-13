package settings

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// The keys the terminal client keeps in the settings files: the display
// preferences Claude Code 2.1.337 writes to the user settings.json from
// /config, /model, /theme and /vim (docs/cc-parity/source-notes/
// configuration-2.1.337.md sections 4.3 and 9.2), with Claude Code's
// names, and KeyTUI, the one object that holds the preferences only sxh
// has. The daemon validates, merges, serves and writes them like every
// other key; the client reads them with settings.get and writes them
// with settings.update.
//
// This file adds its keys in init, and only the names the registry does
// not have yet, so a key registered elsewhere keeps that definition.

// Key names of the client preferences.
const (
	// KeyTUI is the object of sxh-only terminal preferences (TUIKeys).
	// Claude Code's own key "tui" is an enum ("default" | "fullscreen",
	// its renderer), so the object has another name.
	KeyTUI = "sxhTui"

	KeyTheme            = "theme"
	KeyEditorMode       = "editorMode"
	KeyVerbose          = "verbose"
	KeyNotifChannel     = "preferredNotifChannel"
	KeyAutoCompact      = "autoCompactEnabled"
	KeyAutoCompactWin   = "autoCompactWindow"
	KeyIdleCompaction   = "idleCompaction"
	KeySpinnerTips      = "spinnerTipsEnabled"
	KeyReducedMotion    = "prefersReducedMotion"
	KeyAlwaysThinking   = "alwaysThinkingEnabled"
	KeyPromptSuggestion = "promptSuggestionEnabled"
	KeyAwaySummary      = "awaySummaryEnabled"
	KeyCheckpointing    = "fileCheckpointingEnabled"
	KeyEnableWorkflows  = "enableWorkflows"
	KeyDisableWorkflows = "disableWorkflows"
	KeyWorkflowKeyword  = "workflowKeywordTriggerEnabled"
	KeyProgressBar      = "terminalProgressBarEnabled"
	KeyTurnDuration     = "showTurnDuration"
	KeyTimeFormat       = "timeFormat"
	KeyWorktree         = "worktree"
	KeyAutoModeInPlan   = "useAutoModeDuringPlan"
	KeyAutoScroll       = "autoScrollEnabled"
	KeyQuestionTimeout  = "askUserQuestionTimeout"
	KeyDialogExpiry     = "dialogExpiry"
	KeyCrossSession     = "crossSessionInbound"
	KeyVimRemaps        = "vimInsertModeRemaps"
	KeySyntaxOff        = "syntaxHighlightingDisabled"
	KeyTimestamps       = "showMessageTimestamps"
	KeyDefaultView      = "defaultView"
	KeySkipDangerous    = "skipDangerousModePermissionPrompt"
)

// NotifChannels are the values of preferredNotifChannel, in the order
// /config cycles through them.
var NotifChannels = []string{"auto", "iterm2", "terminal_bell", "iterm2_with_bell", "kitty", "ghostty", "notifications_disabled"}

// TUIKey describes one member of the KeyTUI object.
type TUIKey struct {
	Name string
	Type Type
	Enum []string
	// Description says what the member does, for the reference.
	Description string
}

// TUIKeys lists the members of the KeyTUI object: the preferences of the
// terminal client that Claude Code has no key for.
var TUIKeys = []TUIKey{
	{Name: "motion", Type: TypeEnum, Enum: []string{"full", "reduced", "off"},
		Description: "Animation level. Unset: reduced when prefersReducedMotion is true, else full."},
	{Name: "mouse", Type: TypeBool, Description: "Mouse reporting (wheel scrolling, selection by the client). Default true."},
	{Name: "title", Type: TypeBool, Description: "Set the terminal window title from the session name. Default true."},
	{Name: "footerStatus", Type: TypeBool, Description: "Show the model and context on the right of the footer. Default true."},
	{Name: "planSidebar", Type: TypeBool, Description: "/plan has sxh write a plan that you can comment on before it starts. Turn this off to use plan mode instead. Default true."},
	{Name: "spinnerVerbs", Type: TypeEnum, Enum: []string{"whimsical", "plain"},
		Description: "The word beside the spinner: changing verbs or a plain label. Default whimsical."},
	{Name: "screenReader", Type: TypeBool, Description: "Start in the linear, append-only mode (as --linear). Default false."},
	{Name: "autostart", Type: TypeBool, Description: "Start sxh-daemon when it is not running. Default true."},
	{Name: "approvalNotify", Type: TypeEnum, Enum: []string{"off", "bell", "osc9", "osc777"},
		Description: "Alert when a request waits for a decision. Default off."},
	{Name: "approvalTitleBadge", Type: TypeBool, Description: "Prefix the window title with the number of waiting requests. Default false."},
	{Name: "focusView", Type: TypeBool, Description: "Start in the /focus view. Written by /focus."},
	{Name: "highContrast", Type: TypeBool, Description: "Stronger dim text and rules. Default false."},
	{Name: "hyperlinks", Type: TypeBool, Description: "Force OSC 8 hyperlinks on or off instead of probing the terminal."},
	{Name: "synchronizedOutput", Type: TypeBool, Description: "Wrap frames in synchronized output (mode 2026). Default true."},
}

func boolKey(name, desc string) *Key {
	return &Key{Name: name, Type: TypeBool, Status: StatusStored, Note: clientNote, Description: desc}
}

func enumKey(name string, values []string, desc string) *Key {
	return &Key{Name: name, Type: TypeEnum, Enum: values, Status: StatusStored, Note: clientNote, Description: desc}
}

const clientNote = "Read by the terminal client; the daemon stores and serves it."

func shortText(what string, max int) func(v any) error {
	return func(v any) error {
		s := v.(string)
		if strings.TrimSpace(s) == "" || len(s) > max || strings.ContainsAny(s, "\n\r\t\x00") {
			return fmt.Errorf("invalid %s", what)
		}
		return nil
	}
}

// clientKeys are added to the registry by init, in this order.
var clientKeys = []*Key{
	{Name: KeyTheme, Type: TypeString, Status: StatusStored, Note: clientNote, check: shortText("theme name", 128),
		Description: "Colour theme of the terminal client: auto, dark, light, dark-daltonized, light-daltonized, dark-ansi, light-ansi, or the name of a custom theme."},
	enumKey(KeyEditorMode, []string{"normal", "vim"}, "Editing mode of the prompt."),
	boolKey(KeyVerbose, "Show the detailed transcript (full tool output)."),
	enumKey(KeyNotifChannel, NotifChannels, "How the terminal client notifies when a turn ends or a request waits while the terminal is not focused."),
	boolKey(KeyAutoCompact, "Compact the conversation automatically when the context fills up."),
	{Name: KeyAutoCompactWin, Type: TypeInt, Status: StatusStored, Note: clientNote,
		check: func(v any) error {
			if v.(int64) < 100000 {
				return fmt.Errorf("must be at least 100000")
			}
			return nil
		},
		Description: "Auto-compact window size, in tokens."},
	boolKey(KeyIdleCompaction, "Compact a long conversation while the session is idle."),
	boolKey(KeySpinnerTips, "Show tips beside the spinner."),
	boolKey(KeyReducedMotion, "Reduce animations (spinner shimmer, flashes)."),
	boolKey(KeyAlwaysThinking, "When false, thinking is disabled."),
	boolKey(KeyPromptSuggestion, "When false, prompt suggestions are disabled."),
	boolKey(KeyAwaySummary, "When false, the session recap shown after a time away is disabled."),
	boolKey(KeyCheckpointing, "Keep file versions so that /rewind can restore code."),
	boolKey(KeyEnableWorkflows, "Enable dynamic workflows."),
	boolKey(KeyDisableWorkflows, "Disable dynamic workflows."),
	boolKey(KeyWorkflowKeyword, "When false, the ultracode keyword does not start a workflow."),
	boolKey(KeyProgressBar, "Report progress to the terminal (OSC 9;4) while a turn runs."),
	boolKey(KeyTurnDuration, "Show how long a turn took after it ends."),
	{Name: KeyTimeFormat, Type: TypeString, Status: StatusStored, Note: clientNote, check: shortText("time format", 64),
		Description: "Clock format of the times shown: auto, 12-hour, 24-hour, 24-hour-utc, or a strftime pattern."},
	{Name: KeyWorktree, Type: TypeObject, Status: StatusStored, Note: clientNote,
		check: func(v any) error {
			var w struct {
				BaseRef *string `json:"baseRef"`
			}
			if err := json.Unmarshal(v.(json.RawMessage), &w); err != nil {
				return fmt.Errorf("baseRef must be a string")
			}
			if w.BaseRef != nil && *w.BaseRef != "fresh" && *w.BaseRef != "head" {
				return fmt.Errorf("baseRef must be one of: fresh, head")
			}
			return nil
		},
		Description: "Worktree settings: {baseRef: \"fresh\" | \"head\"}, where a new worktree branch starts."},
	boolKey(KeyAutoModeInPlan, "Use auto mode while in plan mode."),
	boolKey(KeyAutoScroll, "Follow the end of the conversation as output arrives."),
	{Name: KeyLanguage, Type: TypeString, Status: StatusStored, Note: clientNote, check: shortText("language", 64),
		Description: "Preferred language of the replies."},
	enumKey(KeyQuestionTimeout, []string{"60s", "5m", "10m", "never"}, "Idle time before a question continues with the answers selected so far."),
	enumKey(KeyDialogExpiry, []string{"60s", "5m", "10m", "never"}, "How long a forwarded dialog or a held message waits for an answer."),
	enumKey(KeyCrossSession, []string{"accept", "hold", "refuse"}, "What happens to messages from the user's other sessions."),
	{Name: KeyVimRemaps, Type: TypeObject, Status: StatusStored, Note: clientNote,
		check: func(v any) error {
			var m map[string]string
			if err := json.Unmarshal(v.(json.RawMessage), &m); err != nil {
				return fmt.Errorf("must map two-character sequences to \"<Esc>\"")
			}
			for seq := range m {
				if len([]rune(seq)) != 2 {
					return fmt.Errorf("%q: a sequence is exactly two characters", seq)
				}
			}
			return nil
		},
		Description: "Vim INSERT-mode sequences, for example {\"jj\": \"<Esc>\"}."},
	boolKey(KeySyntaxOff, "Disable syntax highlighting."),
	boolKey(KeyTimestamps, "Stamp each message with its arrival time."),
	{Name: KeyModelSettings, Type: TypeObject, Status: StatusStored, Note: clientNote, check: checkModelSettings,
		Description: "Per-model settings by canonical model id: {effortLevel, maxEffortLevel, autoCompactWindow}."},
	enumKey(KeyDefaultView, []string{"chat", "transcript"}, "Default transcript view."),
	boolKey(KeySkipDangerous, "The bypassPermissions mode warning was accepted: a launch in that mode does not ask again."),
	{Name: KeyTUI, Type: TypeObject, Status: StatusStored, Note: clientNote, check: checkTUI,
		Description: "Preferences of the sxh terminal client that Claude Code has no key for: " + tuiKeyNames() + "."},
}

func init() {
	for _, k := range clientKeys {
		if _, ok := keyIndex[k.Name]; ok {
			continue
		}
		// A registry that already addresses a member ("worktree.baseRef")
		// keeps the object to itself.
		taken := false
		for name := range keyIndex {
			if strings.HasPrefix(name, k.Name+".") {
				taken = true
			}
		}
		// So does Claude Code's schema table, which also defines its own
		// keys ("language", "modelSettings.<model>.…") better than a
		// client entry could.
		for _, row := range schemaTable {
			if row.Name == k.Name || strings.HasPrefix(row.Name, k.Name+".") {
				taken = true
			}
		}
		if taken {
			continue
		}
		keys = append(keys, k)
		keyIndex[k.Name] = k
	}
}

func tuiKeyNames() string {
	names := make([]string, 0, len(TUIKeys))
	for _, k := range TUIKeys {
		names = append(names, k.Name)
	}
	sort.Strings(names)
	return strings.Join(names, ", ")
}

// checkTUI validates the KeyTUI object: known members have their type,
// unknown members are refused (the object is sxh's own).
func checkTUI(v any) error {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(v.(json.RawMessage), &m); err != nil {
		return fmt.Errorf("must be an object")
	}
	names := make([]string, 0, len(m))
	for name := range m {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		var def *TUIKey
		for i := range TUIKeys {
			if TUIKeys[i].Name == name {
				def = &TUIKeys[i]
			}
		}
		if def == nil {
			return fmt.Errorf("%s: unknown key (known: %s)", name, tuiKeyNames())
		}
		raw := bytes.TrimSpace(m[name])
		switch def.Type {
		case TypeBool:
			var b bool
			if json.Unmarshal(raw, &b) != nil {
				return fmt.Errorf("%s: must be true or false", name)
			}
		case TypeEnum:
			var s string
			ok := json.Unmarshal(raw, &s) == nil
			if ok {
				ok = false
				for _, e := range def.Enum {
					ok = ok || e == s
				}
			}
			if !ok {
				return fmt.Errorf("%s: must be one of: %s", name, strings.Join(def.Enum, ", "))
			}
		}
	}
	return nil
}

// checkModelSettings validates modelSettings: an object per model id;
// effortLevel and maxEffortLevel are effort levels, autoCompactWindow is
// "auto" or at least 100000. Other members are kept.
func checkModelSettings(v any) error {
	var m map[string]map[string]json.RawMessage
	if err := json.Unmarshal(v.(json.RawMessage), &m); err != nil {
		return fmt.Errorf("must map a model id to an object")
	}
	level := func(raw json.RawMessage, allowed ...string) bool {
		var s string
		if json.Unmarshal(raw, &s) != nil {
			return false
		}
		for _, a := range allowed {
			if a == s {
				return true
			}
		}
		return false
	}
	for id, o := range m {
		if strings.TrimSpace(id) == "" {
			return fmt.Errorf("empty model id")
		}
		if raw, ok := o["effortLevel"]; ok && !level(raw, "low", "medium", "high", "xhigh", "max") {
			return fmt.Errorf("%s.effortLevel must be one of: low, medium, high, xhigh, max", id)
		}
		if raw, ok := o["maxEffortLevel"]; ok && !level(raw, "low", "medium", "high", "xhigh", "max") {
			return fmt.Errorf("%s.maxEffortLevel must be one of: low, medium, high, xhigh, max", id)
		}
		if raw, ok := o["autoCompactWindow"]; ok {
			var n int64
			if !level(raw, "auto") && (json.Unmarshal(raw, &n) != nil || n < 100000) {
				return fmt.Errorf("%s.autoCompactWindow must be \"auto\" or at least 100000", id)
			}
		}
	}
	return nil
}
