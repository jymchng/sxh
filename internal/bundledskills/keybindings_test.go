package bundledskills_test

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	// Every TUI package registers its contexts, actions and bindings in
	// init(); the app imports all of them.
	_ "github.com/sxh-io/sxh/internal/tui/app"
	"github.com/sxh-io/sxh/internal/tui/keymap"
)

var updateKeybindings = flag.Bool("update-keybindings", false, "rewrite the tables of skills/keybindings-help/prompt.md")

// contextDescriptions describe sxh's key contexts for keybindings-help
// (Claude Code's "Available Contexts" table). Every registered context
// needs one.
var contextDescriptions = map[keymap.Context]string{
	keymap.Global:          "Active everywhere, regardless of focus",
	keymap.Composer:        "When the prompt input is focused (Claude Code's `Chat`)",
	keymap.Autocomplete:    "When the autocomplete menu is visible",
	keymap.HistorySearch:   "When searching prompt history (ctrl+r)",
	keymap.VimInsert:       "In vim INSERT mode in the prompt input",
	keymap.VimNormal:       "In vim NORMAL mode in the prompt input",
	keymap.VimVisual:       "In vim VISUAL mode in the prompt input",
	keymap.Transcript:      "When viewing the transcript (ctrl+o)",
	keymap.Select:          "When a select/list component is focused",
	keymap.Confirm:         "When a permission dialog is shown (Claude Code's `Confirmation`)",
	keymap.Plan:            "When the plan approval dialog is shown",
	keymap.Tabs:            "When tab navigation is active",
	keymap.Tasks:           "When the background tasks or workflows dialog is open",
	keymap.Agents:          "Accepted (Claude Code's `Pane` maps here); no sxh surface reads it yet",
	keymap.Diff:            "Accepted (Claude Code's `DiffDialog` maps here); no sxh surface reads it yet",
	keymap.Question:        "When the model asks a question (Claude Code's `AbovePromptSelect` maps here)",
	keymap.Hub:             "Accepted; no sxh surface reads it yet",
	keymap.Settings:        "When the settings menu (/config) is open",
	keymap.Footer:          "When footer indicators are focused",
	keymap.ModelPicker:     "When the model picker is open",
	keymap.EffortSlider:    "When the effort slider is open",
	keymap.ThemePicker:     "When the theme picker is open",
	keymap.Help:            "When the help overlay is open",
	keymap.MessageSelector: "When the message selector (rewind) is open",
	keymap.DiffPanel:       "When the diff sidebar panel is open",
	keymap.AfterCard:       "When you can report a permission prompt as unwanted, or allow or deny a blocked command or site",
	keymap.Attachments:     "When navigating image attachments in a select dialog",
	keymap.Selection:       "While the keyboard cursor is shown (Shift+Left at an empty prompt)",
	"permissions":          "When the permission rules dialog (/permissions) is open",
	"btw":                  "When the side question panel (/btw) is open",
	"tui4Input":            "When a one-line input dialog is open",
	"resume":               "When the session picker (/resume) is open",
	"rewind-confirm":       "When the rewind confirmation is shown",
	"agentsHub":            "When the agents hub is open",
	"feedback":             "When the feedback dialog (/feedback) is open",
}

// keybindingTables renders the "Available Contexts" and "Available
// Actions" tables from sxh's registered keymap.
func keybindingTables(t *testing.T) string {
	k := keymap.Default()
	var b strings.Builder
	b.WriteString("## Available Contexts\n\n")
	b.WriteString("Context names are matched case-insensitively. Claude Code's names are accepted too: `Chat` is `composer`, `Confirmation` is `confirm`, `Config` is `settings`, `Scroll` and `Task` are `global`, `Pane` is `agents`, `DiffDialog` is `diff`, `AbovePromptSelect` is `question`. A block for one of Claude Code's contexts sxh has no surface for (`HeldMessage`, `FeedbackSurvey`, `AbovePrompt`, `AbovePromptInput`, `PaneField`, `SessionTabs`, `ProactivityMenu`, `Plugin`) is read and ignored.\n\n")
	b.WriteString("A key not bound in a context falls back to its parent context.\n\n")
	b.WriteString("| Context | Parent | Description |\n| --- | --- | --- |\n")
	for _, c := range k.Contexts() {
		d, ok := contextDescriptions[c]
		if !ok {
			t.Errorf("context %q has no description in contextDescriptions", c)
		}
		parent := "—"
		if p := k.Parent(c); p != "" {
			parent = "`" + string(p) + "`"
		}
		b.WriteString("| `" + string(c) + "` | " + parent + " | " + d + " |\n")
	}
	b.WriteString("\n## Available Actions\n\n")
	b.WriteString("Besides these, `\"command:<name>\"` runs the slash command `/<name>` (for example `\"command:status\"`). Claude Code's action names are accepted for the actions sxh has (`chat:submit` is `composer:submit`, `chat:cancel` is `app:escape`, `chat:killAgents` is `agents:stopAll`, `scroll:lineUp` is `transcript:scrollUp`, …). `app:interrupt` (ctrl+c) and `app:exit` (ctrl+d) cannot be rebound.\n\n")
	b.WriteString("| Action | Default Key(s) | Context | Description |\n| --- | --- | --- | --- |\n")
	bound := map[keymap.Action]bool{}
	for _, c := range k.Contexts() {
		var order []keymap.Action
		keys := map[keymap.Action][]string{}
		for _, bd := range k.Bindings(c) {
			if _, ok := keys[bd.Action]; !ok {
				order = append(order, bd.Action)
			}
			keys[bd.Action] = append(keys[bd.Action], "`"+bd.Keys+"`")
		}
		for _, a := range order {
			bound[a] = true
			b.WriteString("| `" + string(a) + "` | " + strings.Join(keys[a], ", ") + " | `" + string(c) + "` | " + actionDescription(a) + " |\n")
		}
	}
	for _, a := range keymap.Actions() {
		if !bound[a.Name] {
			b.WriteString("| `" + string(a.Name) + "` | (none) | — | " + actionDescription(a.Name) + " |\n")
		}
	}
	return b.String()
}

func actionDescription(a keymap.Action) string {
	info, _ := keymap.LookupAction(a)
	d := strings.TrimSpace(info.Description)
	if d == "" {
		d = "—"
	}
	return strings.ReplaceAll(d, "|", "\\|")
}

// TestKeybindingsHelpTables keeps keybindings-help's tables equal to
// sxh's keymap (go test -run TestKeybindingsHelpTables
// -update-keybindings rewrites them).
func TestKeybindingsHelpTables(t *testing.T) {
	path := filepath.Join("skills", "keybindings-help", "prompt.md")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(b)
	i := strings.Index(text, "## Available Contexts")
	if i < 0 {
		t.Fatal("prompt.md has no Available Contexts section")
	}
	want := keybindingTables(t)
	if *updateKeybindings {
		if err := os.WriteFile(path, []byte(text[:i]+want), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	if text[i:] != want {
		t.Fatal("keybindings-help tables differ from sxh's keymap; run go test ./internal/bundledskills -run TestKeybindingsHelpTables -update-keybindings")
	}
}
