package app

import (
	"encoding/json"
	"github.com/sxh-io/sxh/internal/claudemodel"
	"github.com/sxh-io/sxh/internal/instructions"
	"math/rand/v2"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"

	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	cfgdlg "github.com/sxh-io/sxh/internal/tui/dialogs/config"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	styledlg "github.com/sxh-io/sxh/internal/tui/dialogs/outputstyle"
	"github.com/sxh-io/sxh/internal/tui/dialogs/themepick"
	"github.com/sxh-io/sxh/internal/tui/prefs"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/statusline"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// /config (alias /settings) as Claude Code 2.1.337 (CMD-30, CFG-01,
// CFG-02, CONF-125..129; docs/cc-parity/source-notes/
// configuration-2.1.337.md §9): the Config tab lists Claude Code's rows,
// in its order, with its labels and values, and each row writes where
// Claude Code writes it (internal/tui/prefs): the user settings, the
// local settings or the global state file ~/.sxh.json. The rows of
// Claude Code features sxh does not have (usage-limit continuation,
// flagged-message model switch, Artifacts, auto-update channel, Claude
// in Chrome, the custom API key approval) are not listed, as Claude Code
// hides rows of features that are off. sxh's own preferences (the
// "sxhTui" object) follow Claude Code's rows.
//
// `/config key=value …` sets rows by their Claude Code row id
// ("verbose=true", "editor=vim"), with Claude Code's messages.

// tuiSettings is the client settings state kept on the Model.
type tuiSettings struct {
	// themeName is the theme chosen in this run ("" = the start-up one).
	themeName string
	// hideRight hides the built-in right side of the footer
	// (footerStatus off).
	hideRight bool
	// started is set once the start-up-only settings were applied.
	started bool
	// picker holds the theme to restore when /theme is cancelled.
	picker *theme.Theme
	// themeFromConfig: the open theme picker came from the Theme row.
	themeFromConfig bool
	// styles is output_style.list as last read (the Output style row).
	styles []styledlg.Style
	sl     statuslineRun
	// only is the one row the next Config tab shows (cfgdlg.Settings.
	// Only): set by /notifications' "s".
	only string
}

// ConfigTabName is the settings tab of the /config dialog.
const ConfigTabName = "Config"

type configTab struct {
	name  string
	order int
	build func(m *Model) cfgdlg.TabView
}

var configTabs []configTab

// RegisterConfigTab adds a tab to the /config dialog (extension seam: the
// Status and Usage tabs). Tabs are shown in order; the Config tab has
// order 20. build runs each time the dialog opens. Call from init().
func RegisterConfigTab(name string, order int, build func(m *Model) cfgdlg.TabView) {
	configTabs = append(configTabs, configTab{name, order, build})
}

// configRow is one row of the Config tab.
type configRow struct {
	id    string // Claude Code's row id, the /config key
	label string
	// labelOf is the label when it depends on the session ("Teammate
	// mode [overridden: tmux]").
	labelOf func(m *Model) string
	kind    cfgdlg.Kind
	pref    prefs.Pref
	// def is the value while the key is unset.
	def string
	// opts are the values of an Enum or Menu row (options computes
	// them when they depend on the session).
	opts    []cfgdlg.Option
	options func(m *Model) []cfgdlg.Option
	// unset is shown while the key is unset ("medium (default)").
	unset string
	// remove is the value that removes the key instead of writing it
	// (Thinking mode on, Dialog expiry default).
	remove string
	// panelOnly rows refuse key=value (Claude Code's "can't be enabled
	// with key=value").
	panelOnly bool
	// title, desc, placeholder and footnote head a submenu.
	title, desc, placeholder, footnote string
	// value and display read the row (default: the preference).
	value   func(m *Model) string
	display func(m *Model) string
	// write lists the writes of a value (default: pref = value).
	write func(m *Model, v string) []prefs.Change
	// apply makes the change visible in this client at once; its
	// command runs after the write was started.
	apply func(m *Model, v string) tea.Cmd
	// hidden leaves the row out.
	hidden func(m *Model) bool
	// kindOf is the row's kind when it depends on its value.
	kindOf func(m *Model) cfgdlg.Kind
	// group gathers rows under one list row (Claude Code's
	// "Messaging  2 settings ›").
	group string
	// searchText is more text the search matches (Claude Code's
	// searchText).
	searchText string
	// consent: Claude Code's consentGated rows (and plugin options),
	// which a search leaves in list order.
	consent bool
	// confirm draws the submenu as a confirmation (Auto-update channel).
	confirm bool
}

// systemReducedMotion is the system's Reduce Motion setting (a seam of
// the tests).
var systemReducedMotion = prefs.SystemReducedMotion

func boolRow(id, label string, p prefs.Pref, def bool) configRow {
	return configRow{id: id, label: label, kind: cfgdlg.Bool, pref: p, def: cfgdlg.OnOff(def)}
}

func withHidden(r configRow, hidden func(m *Model) bool) configRow {
	r.hidden = hidden
	return r
}

// noPushChannel: no pushNotifications channel is configured.
func noPushChannel(m *Model) bool { return !m.prefs.IsSet(prefs.U("pushNotifications")) }

// acWindowPref is the auto-compact window of the session's model
// (modelSettings.<id>.autoCompactWindow), which /autocompact writes.
func acWindowPref(m *Model) prefs.Pref {
	return prefs.U("modelSettings", acModelKey(m.s, ""), "autoCompactWindow")
}

// alwaysDeliverRow is Claude Code 2.1.341's "Always deliver in this
// session": the session's always_deliver (feature
// session_always_deliver), off, from the user's sessions or from anyone.
func alwaysDeliverRow() configRow {
	return configRow{id: "alwaysDeliverInSession", label: "Always deliver in this session", kind: cfgdlg.Menu, def: "off", panelOnly: true,
		group: "messaging", consent: true,
		title: "Always deliver in this session",
		desc: "When on, messages that this session would hold reach the model without your review, and some modes edit files or run commands without asking. " +
			"\"Your sessions\" includes any program running as you on this computer. \"Anyone\" is any sender that reaches this session.",
		opts: opts("off", "off", "local", "from your sessions on this computer", "anyone", "from anyone"),
		value: func(m *Model) string {
			if v := m.s.Info().Config["always_deliver"]; v != "" {
				return v
			}
			return "off"
		},
		write: func(*Model, string) []prefs.Change { return nil }, // a session switch, never saved
		apply: func(m *Model, v string) tea.Cmd {
			if v == "off" {
				v = ""
			}
			return m.configure(map[string]any{"always_deliver": v}, nil)
		},
		// Claude Code 2.1.346 (live): listed in the Messaging group only
		// while "Messages from your other sessions" is default; any other
		// value takes it away (owner decision OWN-062, though in sxh the
		// row acts only with hold, D13).
		hidden: func(m *Model) bool {
			return !m.gate("session_always_deliver") || m.prefs.IsSet(prefs.CrossSession)
		}}
}

// agentsMDRow is the AGENTS.md plugin's option row, as Claude Code
// 2.1.341 lists a plugin option: "Project instructions ·
// cc-plugin-agents-md", key cc-plugin-agents-md.instructionFiles,
// stored in pluginConfigs (shown while the plugin is on).
func agentsMDRow() configRow {
	return configRow{id: "cc-plugin-agents-md.instructionFiles", label: "Project instructions", kind: cfgdlg.Menu,
		labelOf: func(*Model) string { return "Project instructions · cc-plugin-agents-md" },
		consent: true, // a plugin's option: never moved up by a search
		// The option's description, which a search matches (Claude Code
		// 2.1.346: "auto" finds this row by "auto-memory").
		searchText: `"claude-md-or-agents-md": AGENTS.md if a project has no CLAUDE.md. "managed-only": only auto-memory and your organization's files load at start.`,
		pref:       prefs.U("pluginConfigs", instructions.AgentsPluginID, "options", "instructionFiles"),
		def:        instructions.AgentsFallback,
		opts:       sameOpts(instructions.AgentsClaudeOnly, instructions.AgentsFallback, instructions.AgentsBoth, instructions.AgentsManagedOnly),
		hidden: func(m *Model) bool {
			return !m.prefs.Bool(prefs.U("enabledPlugins", instructions.AgentsPluginID), true)
		}}
}

func opts(pairs ...string) []cfgdlg.Option {
	var out []cfgdlg.Option
	for i := 0; i+1 < len(pairs); i += 2 {
		out = append(out, cfgdlg.Option{Value: pairs[i], Label: pairs[i+1]})
	}
	return out
}

// sameOpts are options shown as their values.
func sameOpts(vals ...string) []cfgdlg.Option {
	var out []cfgdlg.Option
	for _, v := range vals {
		out = append(out, cfgdlg.Option{Value: v, Label: v})
	}
	return out
}

// permissionModeLabels are the Default permission mode values, in
// Claude Code's cycle order.
var permissionModeLabels = opts("default", "Manual", "plan", "Plan", "acceptEdits", "Accept edits", "auto", "Auto", "dontAsk", "Don't Ask")

// notifChannelLabels are the Local notifications values.
var notifChannelLabels = opts("auto", "Auto", "iterm2", "iTerm2 (OSC 9)", "terminal_bell", "Terminal bell (\\a)",
	"iterm2_with_bell", "iTerm2 with bell", "kitty", "Kitty (OSC 99)", "ghostty", "Ghostty (OSC 777)",
	"notifications_disabled", "Disabled")

// configRows lists the rows in Claude Code's order, then sxh's own.
func configRows() []configRow {
	return []configRow{
		boolRow("autoCompact", "Auto-compact", prefs.AutoCompact, true),
		{id: "autoCompactWindow", label: "Auto-compact window", kind: cfgdlg.Menu, pref: prefs.AutoCompactWin, def: "auto",
			options: compactWindowOptions, desc: "", panelOnly: true,
			value: func(m *Model) string {
				if n, ok := m.prefs.Int(acWindowPref(m)); ok {
					return strconv.FormatInt(n, 10)
				}
				return "auto"
			},
			// The model's setting, as /autocompact writes it: "auto",
			// "500k tokens", or while unset "auto (400k tokens)" for a
			// model whose auto window Claude Code tunes (2.1.341, live
			// 2026-12-11).
			// The model's setting, as /autocompact writes it: "500k
			// tokens", or "auto (400k tokens)" for a model whose auto
			// window Claude Code tunes (2.1.346, live 2026-12-14: the
			// same label in the row and the picker, set or not).
			display: func(m *Model) string {
				if n, ok := m.prefs.Int(acWindowPref(m)); ok {
					return ccTokens(n) + " tokens"
				}
				return acAutoLabel(m)
			},
			searchText: "autocompact context size",
			write: func(m *Model, v string) []prefs.Change {
				p := acWindowPref(m)
				if v == "auto" {
					return []prefs.Change{{Pref: p, Value: "auto"}}
				}
				n, _ := strconv.ParseInt(v, 10, 64)
				return []prefs.Change{{Pref: p, Value: n}}
			}},
		boolRow("idleCompaction", "Idle compaction", prefs.IdleCompaction, true),
		boolRow("tips", "Show tips", prefs.SpinnerTips, true),
		// Unset, the row follows the system's setting (macOS, Claude
		// Code 2.1.353, D353-104; GNOME, 2.1.354, D354-137), so that turning it off writes
		// false and brings the animations back.
		{id: "reduceMotion", label: "Reduce motion", kind: cfgdlg.Bool, pref: prefs.ReducedMotion, def: cfgdlg.OnOff(systemReducedMotion()),
			apply: func(m *Model, v string) tea.Cmd {
				if !m.prefs.IsSet(prefs.Motion) {
					m.o.Motion = anim.MotionFull
					if v == cfgdlg.On {
						m.o.Motion = anim.MotionReduced
					}
				}
				return nil
			}},
		{id: "thinking", label: "Thinking mode", kind: cfgdlg.Bool, pref: prefs.AlwaysThinking, def: cfgdlg.On, remove: cfgdlg.On},
		// Claude Code 2.1.341 lists prompt suggestions only where they
		// are turned on (CLAUDE_CODE_ENABLE_PROMPT_SUGGESTION, or the
		// setting written).
		{id: "promptSuggestionEnabled", label: "Prompt suggestions", kind: cfgdlg.Bool, pref: prefs.PromptSuggest, def: promptSuggestDefault(), remove: promptSuggestDefault(),
			hidden: func(m *Model) bool {
				_, env := envPromptSuggestion()
				return !env && !m.prefs.IsSet(prefs.PromptSuggest)
			}},
		{id: "recap", label: "Session recap", kind: cfgdlg.Bool, pref: prefs.AwaySummary, def: cfgdlg.On, remove: cfgdlg.On},
		boolRow("checkpoints", "Rewind code (checkpoints)", prefs.Checkpointing, true),
		{id: "workflows", label: "Dynamic workflows", kind: cfgdlg.Bool, pref: prefs.EnableWorkflows, def: cfgdlg.On,
			value: func(m *Model) string {
				return cfgdlg.OnOff(m.prefs.Bool(prefs.EnableWorkflows, true) && !m.prefs.Bool(prefs.DisableWorkflow, false))
			},
			write: func(m *Model, v string) []prefs.Change {
				return []prefs.Change{{Pref: prefs.EnableWorkflows, Value: v == cfgdlg.On}, {Pref: prefs.DisableWorkflow}}
			}},
		boolRow("workflowKeywordTriggerEnabled", "Ultracode keyword trigger", prefs.WorkflowKeyword, true),
		{id: "workflowSizeGuideline", label: "Dynamic workflow size", kind: cfgdlg.Enum, pref: prefs.WorkflowSize, def: "medium",
			unset: "medium (default)",
			opts: opts("unrestricted", "unrestricted", "small", "small (aim for <5 agents)",
				"medium", "medium (aim for <10 agents)", "large", "large (aim for <50 agents)")},
		{id: "artifacts", label: "Artifacts", kind: cfgdlg.Bool, pref: prefs.EnableArtifact, def: cfgdlg.On,
			// Claude Code shows the row only once the feature is available:
			// here, when the daemon can serve the session's pages.
			hidden: func(m *Model) bool { return !artifactsAvailable(m) },
			value: func(m *Model) string {
				return cfgdlg.OnOff(m.prefs.Bool(prefs.EnableArtifact, true) && !m.prefs.Bool(prefs.DisableArtifact, false))
			},
			write: func(m *Model, v string) []prefs.Change {
				if v == cfgdlg.On {
					return []prefs.Change{{Pref: prefs.EnableArtifact}, {Pref: prefs.DisableArtifact}}
				}
				return []prefs.Change{{Pref: prefs.EnableArtifact, Value: false}, {Pref: prefs.DisableArtifact}}
			}},
		{id: "verbose", label: "Verbose output", kind: cfgdlg.Bool, pref: prefs.Verbose, def: cfgdlg.Off,
			value: func(m *Model) string { return cfgdlg.OnOff(m.verbose) },
			apply: func(m *Model, v string) tea.Cmd { m.verbose = v == cfgdlg.On; return nil }},
		{id: "progressBar", label: "Terminal progress bar", kind: cfgdlg.Bool, pref: prefs.ProgressBar, def: cfgdlg.On,
			apply: func(m *Model, v string) tea.Cmd { m.o.Progress = v == cfgdlg.On && m.o.Term.Progress; return nil }},
		{id: "turnDuration", label: "Show turn duration", kind: cfgdlg.Bool, pref: prefs.TurnDuration, def: cfgdlg.On,
			apply: func(m *Model, v string) tea.Cmd { display(m).hideTurnDuration = v != cfgdlg.On; return nil }},
		{id: "timeFormat", label: "Time format", kind: cfgdlg.Menu, pref: prefs.TimeFormat, def: "auto",
			opts: sameOpts("auto", "12-hour", "24-hour", "24-hour-utc"),
			apply: func(m *Model, v string) tea.Cmd {
				m.o.TimeFormat = ClockOf(v, m.prefs.String(prefs.TimeZone), os.Getenv)
				return nil
			}},
		{id: "permissionMode", label: "Default permission mode", kind: cfgdlg.Enum, pref: prefs.DefaultMode, def: "auto",
			unset: "Auto (default)", opts: permissionModeLabels},
		{id: "worktreeBaseRef", label: "Worktree base ref", kind: cfgdlg.Enum, pref: prefs.WorktreeBaseRef, def: "fresh",
			opts: sameOpts("fresh", "head")},
		boolRow("useAutoModeDuringPlan", "Use auto mode during plan", prefs.AutoModeInPlan, true),
		boolRow("gitignore", "Respect .gitignore in file picker", prefs.RespectGitignore, true),
		boolRow("copyFullResponse", "Skip the /copy picker", prefs.CopyFullResponse, false),
		{id: "copyOnSelect", label: "Copy on select", kind: cfgdlg.Bool, pref: prefs.CopyOnSelect, def: cfgdlg.On,
			apply: func(m *Model, v string) tea.Cmd { m.o.CopyOnSelect = v == cfgdlg.On; return nil }},
		boolRow("autoScroll", "Auto-scroll", prefs.AutoScroll, true),
		boolRow("defaultToAgentsView", "Open agents view by default", prefs.DefaultToAgents, false),
		boolRow("leftArrowOpensAgents", "← opens agents", prefs.LeftArrowAgents, true),
		autoUpdatesRow(),
		{id: "theme", label: "Theme", kind: cfgdlg.Open, pref: prefs.Theme, def: "auto",
			value:   func(m *Model) string { return m.themeName() },
			display: func(m *Model) string { return themepick.Label(m.themeName()) },
			apply:   (*Model).applyTheme},
		{id: "notifChannel", label: "Local notifications", kind: cfgdlg.Enum, pref: prefs.NotifChannel,
			// Owner decision D14: notifications are opt-in, so an unset
			// channel is Disabled (Claude Code: Auto).
			def: "notifications_disabled", opts: notifChannelLabels,
			apply: func(m *Model, v string) tea.Cmd { m.o.TurnNotify = NotifyChannelOf(v); return nil }},
		// The push rows show where pushes can go (Claude Code: with a
		// connected phone; sxh: pushNotifications channels).
		withHidden(boolRow("inputNeededNotifEnabled", "Push when actions required", prefs.InputNeededPush, false), noPushChannel),
		withHidden(boolRow("agentPushNotifEnabled", "Push when Claude decides", prefs.AgentPush, false), noPushChannel),
		{id: "outputStyle", label: "Output style", kind: cfgdlg.Menu, pref: prefs.OutputStyle, def: "default",
			title: "Output style", desc: "This changes how sxh communicates with you",
			options: styleOptions,
			value: func(m *Model) string {
				if v := m.prefs.String(prefs.OutputStyle); v != "" {
					return v
				}
				return "default"
			},
			display: func(m *Model) string {
				if v := m.prefs.String(prefs.OutputStyle); v != "" {
					return v
				}
				return "default"
			},
			write: func(m *Model, v string) []prefs.Change {
				return []prefs.Change{{Pref: prefs.OutputStyle, Value: v}}
			},
			apply: func(m *Model, v string) tea.Cmd {
				if !m.gate(string(daemonlink.GateSessionConfigure)) {
					return nil
				}
				return m.configure(map[string]any{"output_style": v}, nil)
			}},
		{id: "language", label: "Language", kind: cfgdlg.Text, pref: prefs.Language, def: "",
			unset: "Default (English)", desc: "Response and voice language",
			placeholder: "e.g., Japanese, 日本語, Español…", footnote: "Leave empty for default (English)", remove: ""},
		{id: "editor", label: "Editor mode", kind: cfgdlg.Enum, pref: prefs.EditorMode, def: "normal",
			opts: sameOpts("normal", "vim"),
			value: func(m *Model) string {
				if m.comp.VimEnabled() {
					return "vim"
				}
				return "normal"
			},
			apply: func(m *Model, v string) tea.Cmd { m.comp.SetVim(v == "vim", m.o.VimRemaps); return nil }},
		{id: "askUserQuestionTimeout", label: "Question auto-continue timeout", kind: cfgdlg.Enum, pref: prefs.QuestionTimeout,
			def: "never", opts: sameOpts("never", "60s", "5m", "10m"), panelOnly: true},
		boolRow("externalEditorContext", "Show last response in external editor", prefs.ExternalEditorCtx, false),
		boolRow("prStatus", "Show PR status footer", prefs.PRStatusFooter, true),
		{id: "model", label: "Model", kind: cfgdlg.Open, pref: prefs.Model,
			value: func(m *Model) string { return m.modelRowValue() }},
		// Claude Code's "Diff tool" row, shown while an editor is
		// connected: auto shows a proposed edit in the editor,
		// terminal keeps it in the prompt (ide_diff.go).
		withHidden(configRow{id: "diffTool", label: "Diff tool", kind: cfgdlg.Enum, pref: prefs.DiffTool, def: "auto", opts: sameOpts("terminal", "auto")},
			func(m *Model) bool { return !m.ideHasServer() }),
		boolRow("autoConnectIde", "Auto-connect to IDE (external terminal)", prefs.AutoConnectIDE, false),
		withHidden(boolRow("autoInstallIdeExtension", "Auto-install IDE extension", AutoInstallIDE, true),
			func(*Model) bool { in, _ := ideInTerminal(); return !in }),
		externalImportsRow(),
		{id: "dialogExpiry", label: "Dialog expiry", kind: cfgdlg.Enum, pref: prefs.DialogExpiry, def: "default",
			opts: sameOpts("default", "60s", "5m", "10m", "never"), remove: "default", panelOnly: true, consent: true},
		{id: "crossSessionInbound", label: "Messages from your other sessions", kind: cfgdlg.Menu, pref: prefs.CrossSession, def: "default",
			desc: "With accept, messages from any sender reach the model without your review, also in sessions that run commands without asking.",
			opts: sameOpts("default", "accept", "hold", "refuse"), remove: "default", panelOnly: true, group: "messaging", consent: true},
		// Claude Code 2.1.346's Messaging group: this row and Always
		// deliver in this session ("Messaging  2 settings ›").
		alwaysDeliverRow(),
		// Claude Code lists it with cloud or Remote Control sessions,
		// which sxh does not have: only a value already written shows it.
		{id: "remoteMessageReceipts", label: "Delivery notices to and from cloud and Remote Control sessions", kind: cfgdlg.Menu,
			hidden: func(m *Model) bool { return !m.prefs.IsSet(prefs.RemoteReceipts) },
			pref:   prefs.RemoteReceipts, def: "on", opts: sameOpts("on", "always", "off"), remove: "on", panelOnly: true, group: "messaging", consent: true,
			desc: "With always, there is no limit on how often delivery notices, local ones too, wake the model: two sessions can keep waking each other."},
		// Experimental: shown while the session has agent teams
		// (teammate_panes.go).
		{id: "teammateMode", label: "Teammate mode", kind: cfgdlg.Enum, pref: prefs.TeammateMode, def: "in-process",
			labelOf: teammateModeLabel,
			opts:    sameOpts(teammateModes...), hidden: func(m *Model) bool { return !agentTeamsOn(m) }},

		agentsMDRow(),

		// sxh's own preferences (the sxhTui object of the user settings).
		{id: "motion", label: "Motion", kind: cfgdlg.Enum, pref: prefs.Motion, def: "full",
			opts:  sameOpts("full", "reduced", "off"),
			value: func(m *Model) string { return m.o.Motion.String() },
			apply: func(m *Model, v string) tea.Cmd { m.o.Motion, _ = anim.ParseMotion(v); return nil }},
		{id: "spinnerVerbs", label: "Spinner verbs", kind: cfgdlg.Enum, pref: prefs.SpinnerVerbs, def: "whimsical",
			opts: sameOpts("whimsical", "plain"),
			value: func(m *Model) string {
				if m.o.PlainVerbs {
					return "plain"
				}
				return "whimsical"
			},
			apply: func(m *Model, v string) tea.Cmd { m.o.PlainVerbs = v == "plain"; return nil }},
		{id: "mouse", label: "Mouse", kind: cfgdlg.Bool, pref: prefs.Mouse, def: cfgdlg.On,
			value: func(m *Model) string { return cfgdlg.OnOff(m.o.Term.Mouse) },
			apply: func(m *Model, v string) tea.Cmd { m.o.Term.Mouse = v == cfgdlg.On; return nil }},
		{id: "title", label: "Terminal title", kind: cfgdlg.Bool, pref: prefs.Title, def: cfgdlg.On,
			value: func(m *Model) string { return cfgdlg.OnOff(m.o.Title) },
			apply: func(m *Model, v string) tea.Cmd { m.o.Title = v == cfgdlg.On; return nil }},
		{id: "footerStatus", label: "Footer status", kind: cfgdlg.Bool, pref: prefs.FooterStatus, def: cfgdlg.On,
			value: func(m *Model) string { return cfgdlg.OnOff(!m.cfg.hideRight) },
			apply: func(m *Model, v string) tea.Cmd {
				m.cfg.hideRight = v != cfgdlg.On
				m.s.SetExt(statusline.ExtHideRight, m.cfg.hideRight)
				return nil
			}},
		// Claude Code 2.1.346's setting for /plan's plan sidebar (OWN-044,
		// strings S346-09); its key is not in Claude Code's string table.
		// Shown where /plan can write plans for review.
		{id: "planSidebar", label: "Plans for review", kind: cfgdlg.Bool, pref: prefs.PlanSidebar, def: cfgdlg.On,
			desc: PlanSidebarDescription,
			hidden: func(m *Model) bool {
				return !m.gate(string(daemonlink.GatePlanFiles)) || !m.gate(gateCommandInvocation)
			}},
	}
}

// compactWindowOptions are auto and 100k steps up to the context window
// of the session's model (1m when it is unknown).
func compactWindowOptions(m *Model) []cfgdlg.Option {
	limit := int64(1000000)
	if p, name := state.EffectiveModel(m.s); name != "" {
		if info, ok := state.FindModel(state.ModelCatalog(m.s), p, name); ok && info.ContextWindow > 0 {
			limit = int64(info.ContextWindow)
		}
	}
	out := []cfgdlg.Option{{Value: "auto", Label: acAutoLabel(m)}}
	for n := int64(100000); n <= limit && n <= 1000000; n += 100000 {
		label := strconv.FormatInt(n/1000, 10) + "k tokens"
		if n == 1000000 {
			label = "1m tokens"
		}
		out = append(out, cfgdlg.Option{Value: strconv.FormatInt(n, 10), Label: label})
	}
	return out
}

// acAutoLabel is the auto value of Auto-compact window: "auto (400k
// tokens)" for a model whose auto window Claude Code tunes, else "auto".
func acAutoLabel(m *Model) string {
	if _, name := state.EffectiveModel(m.s); name != "" {
		if cw, ok := claudemodel.ClaudeContextWindows(name); ok && cw.Auto > 0 {
			return "auto (" + ccTokens(cw.Auto) + " tokens)"
		}
	}
	return "auto"
}

// styleOptions are the output styles the daemon lists (read when
// /config opens), Default first.
func styleOptions(m *Model) []cfgdlg.Option {
	out := []cfgdlg.Option{{Value: "default", Label: "Default", Desc: "The model completes coding tasks efficiently and provides concise responses"}}
	for _, s := range m.cfg.styles {
		if styledlg.Normalize(s.Name) == styledlg.Default {
			continue
		}
		out = append(out, cfgdlg.Option{Value: s.Name, Label: kit.Clean(s.Name), Desc: kit.Clean(s.Description)})
	}
	return out
}

// modelRowValue is the Model row: the session's own model (--model,
// /model), else the model setting, else the model the session uses.
func (m *Model) modelRowValue() string {
	if v := m.s.Info().Config["model"]; v != "" {
		return v
	}
	if v := m.prefs.String(prefs.Model); v != "" {
		return v
	}
	if _, name := state.EffectiveModel(m.s); name != "" {
		return name
	}
	return "Default (recommended)"
}

// findRow looks a row up by id.
func findRow(id string) (configRow, bool) {
	for _, r := range configRows() {
		if r.id == id {
			return r, true
		}
	}
	return configRow{}, false
}

// rowValue is the row's current value.
func (m *Model) rowValue(r configRow) string {
	if r.value != nil {
		return r.value(m)
	}
	switch r.kind {
	case cfgdlg.Bool:
		if !m.prefs.IsSet(r.pref) {
			return r.def
		}
		return cfgdlg.OnOff(m.prefs.Bool(r.pref, r.def == cfgdlg.On))
	}
	if v := m.prefs.String(r.pref); v != "" {
		return v
	}
	return r.def
}

// rowOptions are the row's values.
func (m *Model) rowOptions(r configRow) []cfgdlg.Option {
	if r.options != nil {
		return r.options(m)
	}
	return r.opts
}

// setting builds the dialog row of r.
func (m *Model) setting(r configRow) cfgdlg.Setting {
	label := r.label
	if r.labelOf != nil {
		label = r.labelOf(m)
	}
	s := cfgdlg.Setting{Key: r.id, Label: label, Kind: r.kind, Group: r.group, Value: m.rowValue(r), Options: m.rowOptions(r),
		Title: r.title, Desc: r.desc, Placeholder: r.placeholder, Footnote: r.footnote,
		SearchText: r.searchText, Consent: r.consent, Confirm: r.confirm}
	if r.kindOf != nil {
		s.Kind = r.kindOf(m)
	}
	switch {
	case r.display != nil:
		s.Display = r.display(m)
	case r.unset != "" && r.value == nil && !m.prefs.IsSet(r.pref):
		s.Display = r.unset
	case r.kind == cfgdlg.Open && r.id == "model":
		s.Display = s.Value
	}
	if r.id == "autoUpdatesChannel" {
		s.Desc = "The stable channel may be older than the version you're running (" + m.o.Version + ").\n\nWhich version do you want?"
	}
	if r.id == "autoCompactWindow" {
		_, name := state.EffectiveModel(m.s)
		if name != "" {
			s.Desc = "Applies to " + modelLabel(m.s, name) + ". Larger sizes use more tokens, especially when resuming long sessions."
			if !m.prefs.Bool(prefs.AutoCompact, true) {
				s.Desc = "Auto-compact is off, so the window has no effect. " + s.Desc
			}
		}
	}
	if r.id == "thinking" {
		// Claude Code 2.1.341: a dim note under the row, the value
		// fixed.
		s.Note = m.thinkingFixed()
	}
	if src := m.prefs.Source(r.pref); r.pref.Place != prefs.Global && src != "" && src != "user" && src != "local" && r.pref.Place == prefs.User {
		s.Locked = "set in " + src + " settings"
	}
	return s
}

// settingRows builds the Config tab rows from the live state.
func (m *Model) settingRows() []cfgdlg.Setting {
	var out []cfgdlg.Setting
	for _, r := range configRows() {
		if r.hidden != nil && r.hidden(m) {
			continue
		}
		out = append(out, m.setting(r))
	}
	return m.describedSettings(out) // mods: config.describe
}

func init() {
	RegisterConfigTab(ConfigTabName, 20, func(m *Model) cfgdlg.TabView {
		s := cfgdlg.NewSettings(m.settingRows())
		s.OnChange = m.applyConfigChange
		if m.cfg.only != "" {
			s.Only(m.cfg.only)
			m.cfg.only = ""
		}
		return s
	})
	commands.Register(&commands.Command{
		Name: "config", Aliases: []string{"settings"}, ArgHint: "[key=value]",
		Description: "Open settings",
		Run: func(h commands.Host, args string) tea.Cmd {
			m := modelOf(h)
			if m == nil {
				return nil
			}
			if strings.TrimSpace(args) == "" {
				m.openedBy(cfgdlg.ID, "config", "")
				return m.OpenConfig(ConfigTabName)
			}
			return m.setSettings(args)
		},
	})
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		switch msg.(type) {
		case cfgdlg.Changed:
			return func(m *Model, msg tea.Msg) tea.Cmd {
				return m.applyConfigChange(msg.(cfgdlg.Changed))
			}
		case cfgdlg.Opened:
			return func(m *Model, msg tea.Msg) tea.Cmd {
				switch msg.(cfgdlg.Opened).Key {
				case "theme":
					return m.fetchPluginThemes(func(m *Model) tea.Cmd {
						cmd := m.openThemePicker()
						m.cfg.themeFromConfig = true
						return cmd
					})
				case "model":
					if !m.gate(string(daemonlink.GateModelSwitch)) {
						return m.unavailable("switching models", string(daemonlink.GateModelSwitch))
					}
					feature[modelPickState](m, "modelpick").from = pickFromConfig
					return m.openModelPicker()
				case "showExternalIncludesDialog":
					return m.openExternalImports()
				}
				return nil
			}
		}
		return nil
	})
	// Start-up settings the app reads from the preferences itself.
	RegisterPrefHook(func(m *Model) {
		if !m.cfg.started {
			m.cfg.started = true
			if m.prefs.Bool(prefs.Verbose, false) {
				m.verbose = true
			}
			m.o.Header.Announcement = pickAnnouncement(m.prefs, rand.IntN)
			// Claude Code's viewMode (default, verbose, focus) is the
			// view at start-up; it wins over sxhTui.focusView.
			switch m.prefs.String(prefs.ViewMode) {
			case "verbose":
				m.verbose, m.ti.focusView = true, false
			case "focus":
				m.ti.focusView = true
			case "default":
				m.ti.focusView = false
			}
		}
		m.tr.SetAutoScroll(m.prefs.Bool(prefs.AutoScroll, true))
		m.comp.SetEmojiCompletion(m.prefs.Bool(prefs.EmojiCompletion, true))
		// Claude Code's spinnerVerbs {mode, verbs} wins over the sxhTui
		// alias ("whimsical" or "plain").
		var vs anim.VerbSet
		if raw, ok := m.prefs.Raw(prefs.CCSpinnerVerbs); ok && json.Unmarshal(raw, &vs) == nil && vs.Set() {
			m.o.SpinnerVerbs, m.o.PlainVerbs = vs, false
		} else {
			m.o.SpinnerVerbs = anim.VerbSet{}
		}
		// timeFormat and timeZone apply at once (a settings file edit too).
		if m.prefs.IsSet(prefs.TimeFormat) || m.prefs.IsSet(prefs.TimeZone) {
			m.o.TimeFormat = ClockOf(m.prefs.String(prefs.TimeFormat), m.prefs.String(prefs.TimeZone), os.Getenv)
		}
		m.cfg.hideRight = !m.prefs.Bool(prefs.FooterStatus, true)
		m.s.SetExt(statusline.ExtHideRight, m.cfg.hideRight)
	})
}

// noteConfigChange keeps one line per row for the record /config leaves
// when it closes: Claude Code lists each row it changed once, in the
// order they were first changed, with the final value.
func (m *Model) noteConfigChange(id, line string) {
	o := m.opener(cfgdlg.ID)
	if o == nil {
		return
	}
	for i, k := range o.keys {
		if k == id {
			o.changes[i] = line
			return
		}
	}
	o.keys = append(o.keys, id)
	o.changes = append(o.changes, line)
}

// setRow applies a value of r now and writes it.
func (m *Model) setRow(r configRow, v string) tea.Cmd {
	var changes []prefs.Change
	switch {
	case r.write != nil:
		changes = r.write(m, v)
	case v == r.remove && (r.remove != "" || r.kind == cfgdlg.Text):
		changes = []prefs.Change{{Pref: r.pref}}
	case r.kind == cfgdlg.Bool:
		changes = []prefs.Change{{Pref: r.pref, Value: v == cfgdlg.On}}
	default:
		changes = []prefs.Change{{Pref: r.pref, Value: v}}
	}
	if r.id == "model" {
		return m.saveModelSetting(v)
	}
	var after tea.Cmd
	if r.apply != nil {
		after = r.apply(m, v)
	}
	return tea.Batch(m.setPrefs(changes...), after)
}

// OpenConfig opens the /config dialog on the tab called tab.
func (m *Model) OpenConfig(tab string) tea.Cmd { return m.openConfigWith(tab, "") }

// openConfigWith is OpenConfig with a suggestion line above the tabs
// (/vim's redirect).
func (m *Model) openConfigWith(tab, notice string) tea.Cmd {
	var tabs []cfgdlg.Tab
	for _, t := range configTabs {
		if v := t.build(m); v != nil {
			tabs = append(tabs, cfgdlg.Tab{Name: t.name, Order: t.order, View: v})
		}
	}
	d := cfgdlg.New(tabs, tab)
	d.Notice = notice
	open := tea.Batch(m.Push(d), d.Activate(), m.pushConfigRows(), m.readExternalImports()) // mods: config.rows
	if !m.gate(string(daemonlink.GateOutputStyles)) {
		return open
	}
	// The Output style row lists the daemon's styles.
	return tea.Batch(open, call(m, "output_style.list", map[string]any{"session_id": m.sid()}, func(m *Model, l styledlg.List, err error) tea.Cmd {
		if err == nil {
			m.cfg.styles = l.Styles
			m.refreshSettings()
		}
		return nil
	}))
}

// refreshSettings pushes the live values back into an open dialog.
// applyConfigChange sets a row the Config tab changed, notes it for the
// close summary and refreshes the list.
func (m *Model) applyConfigChange(c cfgdlg.Changed) tea.Cmd {
	r, ok := findRow(c.Key)
	if !ok {
		return nil
	}
	if cmd, asked := m.modsConfigSet(r, c.Value); asked { // mods: config.set
		return cmd
	}
	before := m.rowValue(r)
	if r.id == "autoCompactWindow" && c.Value == before {
		// Claude Code: "… unchanged" unless the row was set before in
		// this dialog; nothing is written.
		if o := m.opener(cfgdlg.ID); o != nil && !slices.Contains(o.keys, r.id) {
			m.noteConfigChange(r.id, m.configChangeLine(r, before, c.Value))
		}
		return nil
	}
	cmd := m.setRow(r, c.Value)
	m.noteConfigChange(r.id, m.configChangeLine(r, before, c.Value))
	m.refreshSettings()
	return cmd
}

// configChangeLine is the line of the close record for a row set to v
// (Claude Code 2.1.346's Hu): "Set <label> to **<value>**"; the
// Auto-compact window row words it as /autocompact does, for the
// session's model ("Auto-compact window for Opus 5.5 set to 500k
// tokens", "… unchanged").
func (m *Model) configChangeLine(r configRow, before, v string) string {
	if r.id == "autoCompactWindow" {
		_, name := state.EffectiveModel(m.s)
		head := "Auto-compact window for " + modelLabel(m.s, name)
		if v == before {
			return head + " unchanged"
		}
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			return head + " set to " + ccTokens(n) + " tokens"
		}
		return head + " set to " + acAutoLabel(m)
	}
	label := r.label
	if r.labelOf != nil {
		label = r.labelOf(m)
	}
	return "Set " + label + " to **" + m.setting(r).Shown() + "**"
}

func (m *Model) refreshSettings() {
	d, ok := m.dlg.Get(cfgdlg.ID).(*cfgdlg.Dialog)
	if !ok {
		return
	}
	if s, ok := d.Tab(ConfigTabName).(*cfgdlg.Settings); ok {
		s.SetRows(m.settingRows())
	}
}

// parseBool reads a boolean of `/config key=value`.
func parseBool(v string) (bool, bool) {
	switch strings.ToLower(v) {
	case "on", "true", "yes", "1":
		return true, true
	case "off", "false", "no", "0":
		return false, true
	}
	return false, false
}

// configPair is one key=value of `/config key=value …`.
type configPair struct{ key, raw string }

// parseConfigPairs is Claude Code's FGo: with one "=" token the whole
// rest after the first "=" is the value (spaces allowed); with several,
// every token must be key=value. nil means the input is not key=value.
func parseConfigPairs(args string) []configPair {
	s := strings.TrimSpace(args)
	if !strings.Contains(s, "=") {
		return nil
	}
	toks := strings.Fields(s)
	n := 0
	for _, t := range toks {
		if strings.Contains(t, "=") {
			n++
		}
	}
	if n == 1 {
		i := strings.Index(s, "=")
		k := s[:i]
		if k == "" || strings.IndexFunc(k, unicode.IsSpace) >= 0 {
			return nil
		}
		return []configPair{{k, s[i+1:]}}
	}
	var out []configPair
	for _, t := range toks {
		i := strings.Index(t, "=")
		if i <= 0 {
			return nil
		}
		out = append(out, configPair{t[:i], t[i+1:]})
	}
	return out
}

// matchRow is Claude Code's xe: the row with id k, else the one row whose
// id matches k case-insensitively. matches lists every case-insensitive
// match (for the ambiguity message).
func (m *Model) matchRow(k string) (r configRow, ok bool, matches []string) {
	var ci []configRow
	for _, r := range configRows() {
		if r.hidden != nil && r.hidden(m) {
			continue
		}
		if r.id == k {
			return r, true, nil
		}
		if strings.EqualFold(r.id, k) {
			ci = append(ci, r)
			matches = append(matches, r.id)
		}
	}
	if len(ci) == 1 {
		return ci[0], true, nil
	}
	return configRow{}, false, matches
}

// configKey is a key `/config key=value` takes, with its values.
type configKey struct {
	id   string
	vals []string
}

// configKeys lists the keys of `/config key=value` that have a fixed set
// of values, sorted by id.
func (m *Model) configKeys() []configKey {
	var keys []configKey
	for _, r := range configRows() {
		if (r.hidden != nil && r.hidden(m)) || r.panelOnly {
			continue
		}
		kind := r.kind
		if r.kindOf != nil {
			kind = r.kindOf(m)
		}
		var vs []string
		switch {
		case kind == cfgdlg.Bool:
			vs = []string{"true", "false"}
		case kind == cfgdlg.Enum || kind == cfgdlg.Menu:
			for _, o := range m.rowOptions(r) {
				vs = append(vs, o.Value)
			}
		case r.id == "theme":
			vs = themeSettingNames
		case r.id == "model":
			vs = m.modelKeyValues()
		case kind == cfgdlg.Text:
			vs = []string{"<value>"} // Claude Code: language=<value>
		}
		if len(vs) > 0 {
			keys = append(keys, configKey{r.id, vs})
		}
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i].id < keys[j].id })
	return keys
}

// ccModelAliases are the values Claude Code 2.1.341's /config help lists
// for model.
var ccModelAliases = []string{"default", "sonnet", "opus", "haiku", "fable", "best", "sonnet[1m]", "opus[1m]", "fable[1m]", "opusplan"}

// modelKeyValues are the model values /config help lists: Claude Code's
// aliases for a Claude model, else default and the catalogue's models.
func (m *Model) modelKeyValues() []string {
	p, name := state.EffectiveModel(m.s)
	if strings.HasPrefix(claudemodel.Canonical(name), "claude-") {
		return ccModelAliases
	}
	vs := []string{"default"}
	for _, info := range state.ModelCatalog(m.s) {
		if info.Provider == p && info.Model != "" {
			vs = append(vs, info.Model)
		}
	}
	if len(vs) == 1 {
		vs = append(vs, "<value>")
	}
	return vs
}

// configHelp is Claude Code's /config help: the usage line and the keys
// with their values ("  verbose=true|false"), sorted.
func (m *Model) configHelp() string {
	var keys []string
	for _, k := range m.configKeys() {
		keys = append(keys, "  "+k.id+"="+strings.Join(k.vals, "|"))
	}
	return "Run /config to open settings, or /config key=value to set one directly.\n" + strings.Join(keys, "\n")
}

// setSettings handles `/config key=value …` with Claude Code's messages:
// each pair is set or refused on its own line, all of it one system
// record (Claude Code 2.1.337).
func (m *Model) setSettings(args string) tea.Cmd {
	args = strings.TrimSpace(args)
	rec := func(text string) tea.Cmd {
		return m.record("config", args, text, recSystem, toastFallback(text, 5*time.Second))
	}
	if low := strings.ToLower(args); slices.Contains(helpWords, low) || slices.Contains(listWords, low) {
		return rec(m.configHelp())
	}
	pairs := parseConfigPairs(args)
	if pairs == nil {
		return rec(`Expected key=value, got "` + kit.Clean(args) + `". Run /config to open settings.`)
	}
	var lines []string
	var cmds []tea.Cmd
	for _, p := range pairs {
		k, v := p.key, p.raw
		r, ok, matches := m.matchRow(k)
		if !ok {
			if len(matches) > 1 {
				lines = append(lines, kit.Clean(k)+" matches "+strings.Join(matches, " and ")+"; type one exactly.")
				continue
			}
			lines = append(lines, kit.Clean(k)+" isn't a /config setting. Run /config to see what's available.")
			continue
		}
		if r.panelOnly {
			lines = append(lines, r.label+" can't be enabled with key=value — open /config to change it from the panel.")
			continue
		}
		shown := v
		switch r.kind {
		case cfgdlg.Bool:
			b, ok := parseBool(v)
			if !ok {
				lines = append(lines, r.label+` takes true or false, not "`+kit.Clean(v)+`".`)
				continue
			}
			shown, v = strconv.FormatBool(b), cfgdlg.OnOff(b)
		case cfgdlg.Enum, cfgdlg.Menu:
			if msg := m.checkEnum(r, v); msg != "" {
				lines = append(lines, msg)
				continue
			}
		case cfgdlg.Open:
			if r.id == "theme" {
				if msg := m.checkTheme(v); msg != "" {
					lines = append(lines, msg)
					continue
				}
			}
		}
		cmds = append(cmds, m.setRow(r, v))
		lines = append(lines, "Set "+r.label+" to "+kit.Clean(shown))
	}
	m.refreshSettings()
	return tea.Batch(append(cmds, rec(strings.Join(lines, "\n")))...)
}

// checkEnum is Claude Code's refusal of a value an Enum or Menu row does
// not take ("" when it takes it).
func (m *Model) checkEnum(r configRow, v string) string {
	var vals []string
	for _, o := range m.rowOptions(r) {
		if o.Value == v {
			return ""
		}
		vals = append(vals, o.Value)
	}
	if r.id == "outputStyle" {
		// The daemon decides which styles exist.
		return ""
	}
	return r.label + " takes one of: " + strings.Join(vals, ", ") + "."
}

// themeSettingNames are the theme values /config key=value takes (Claude
// Code's list); custom and plugin themes are /theme's.
var themeSettingNames = []string{"auto", "dark", "light", "light-daltonized", "dark-daltonized", "light-ansi", "dark-ansi"}

func (m *Model) checkTheme(v string) string {
	for _, n := range themeSettingNames {
		if n == v {
			return ""
		}
	}
	return "Theme takes one of: " + strings.Join(themeSettingNames, ", ") + ". For custom themes, use /theme."
}

// /config's dialog closes with the settings it changed as one user record
// (Claude Code 2.1.337); unchanged, it keeps nothing ("Config dialog
// dismissed" is dropped in Claude Code's fullscreen presentation).
func init() {
	recordOnClose(cfgdlg.ID, func(m *Model, o *dialogOpener, _ string) (string, recOpts, bool) {
		if len(o.changes) == 0 {
			// Dismissed: nothing kept; while a turn runs Claude Code
			// 2.1.341 shows "<Settings|Stats|Config> dialog dismissed".
			m.midTurnDismissed(cfgdlg.ID, settingsDismissed(o.command))
		}
		return strings.Join(configRecordOrder(o.keys, o.changes), "\n"), recUser, len(o.changes) > 0
	})
}

// configRecordOrder is the order of Claude Code 2.1.346's close record:
// the model line first, the rows in the order they were first changed,
// the Auto-compact window line last.
func configRecordOrder(keys, lines []string) []string {
	var head, mid, tail []string
	for i, k := range keys {
		switch k {
		case "model":
			head = append(head, lines[i])
		case "autoCompactWindow":
			tail = append(tail, lines[i])
		default:
			mid = append(mid, lines[i])
		}
	}
	return append(append(head, mid...), tail...)
}

// themesDir holds the custom theme files.
func (m *Model) themesDir() string {
	if m.o.ConfigDir == "" || m.safeMode() {
		return "" // safe mode: no custom themes
	}
	return filepath.Join(m.o.ConfigDir, "themes")
}

// customThemes lists the custom theme files (names without .json).
func (m *Model) customThemes() []string {
	dir := m.themesDir()
	if dir == "" {
		return nil
	}
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range ents {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".json") {
			continue
		}
		name = strings.TrimSuffix(name, ".json")
		if _, builtin := theme.Builtin(name); !builtin {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

// settingsSource is the user settings file as shown to the user.
func (m *Model) settingsSource() string { return prefs.User.String() }

// savedTheme is the theme setting ("" when unset).
func (m *Model) savedTheme() string { return strings.TrimSpace(m.prefs.String(prefs.Theme)) }

// themeName is the theme in use, by its setting name.
func (m *Model) themeName() string {
	if m.cfg.themeName != "" {
		return m.cfg.themeName
	}
	if n := m.savedTheme(); n != "" {
		if t, _ := m.resolveTheme(n); t != nil && t.Name == m.th.Name {
			return n
		}
	}
	if m.th.Name == "ansi16" {
		return "dark-ansi"
	}
	return m.th.Name
}

// resolveTheme maps a theme setting to a theme. Auto follows the
// terminal: the 16-colour theme on 16-colour terminals, else dark (the
// terminal's background is not probed). The theme is always usable; the
// error is a diagnostic of a custom theme file.
func (m *Model) resolveTheme(name string) (*theme.Theme, error) {
	if p, ok := m.findPluginTheme(name); ok {
		return m.loadPluginTheme(p) // EXT-13 (plugin_themes.go)
	}
	if strings.EqualFold(strings.TrimSpace(name), "auto") && m.o.Term.Profile == colorprofile.ANSI {
		name = "ansi16"
	}
	if strings.EqualFold(strings.TrimSpace(name), "auto") && m.ti.lightBG {
		name = "light" // Auto on a light terminal (terminal.go followScheme)
	}
	return theme.Resolve(name, m.themesDir(), m.o.Term.NoColor)
}

// themeProblem words a theme file diagnostic without the directory.
func (m *Model) themeProblem(err error) string {
	if err == nil {
		return ""
	}
	return strings.ReplaceAll(err.Error(), m.themesDir()+string(filepath.Separator), "")
}

// showTheme switches the screen to t.
func (m *Model) showTheme(t *theme.Theme) {
	m.th = t
	m.comp.SetTheme(t)
}

// applyTheme shows the theme named v (the Theme row's apply).
func (m *Model) applyTheme(v string) tea.Cmd {
	t, err := m.resolveTheme(v)
	m.showTheme(t)
	m.cfg.themeName = v
	if err != nil {
		m.toast(m.themeProblem(err), 6*time.Second)
	}
	return nil
}

// setTheme applies and saves a theme; the note is a theme file problem.
func (m *Model) setTheme(name string) (note string, cmd tea.Cmd) {
	t, err := m.resolveTheme(name)
	m.showTheme(t)
	m.cfg.themeName = name
	if err != nil {
		note = m.themeProblem(err)
	}
	return note, m.setPref(prefs.Theme, name)
}

// autoUpdatesRow is Claude Code's "Auto-update channel" row: the user
// settings' autoUpdatesChannel, which sxh update follows. On latest,
// Enter asks "Switch to stable channel" (stable may be older than the
// running version: take it, or stay until stable catches up, which
// records minimumVersion); on stable, Enter goes back to latest and
// removes both keys.
func autoUpdatesRow() configRow {
	return configRow{id: "autoUpdatesChannel", label: "Auto-update channel", kind: cfgdlg.Menu, pref: prefs.AutoUpdatesChannel,
		def: "latest", panelOnly: true, title: "Switch to stable channel", confirm: true,
		kindOf: func(m *Model) cfgdlg.Kind {
			if m.rowValueOf("autoUpdatesChannel") == "latest" {
				return cfgdlg.Menu
			}
			return cfgdlg.Enum
		},
		options: func(m *Model) []cfgdlg.Option {
			if m.rowValueOf("autoUpdatesChannel") != "latest" {
				return sameOpts("latest")
			}
			return opts("downgrade", "Use the stable version, even if older",
				"stay", "Stay on "+m.o.Version+" until stable catches up")
		},
		display: func(m *Model) string {
			// Claude Code 2.1.341: "disabled (set by env: …)" while an
			// environment variable turns updates off.
			for _, k := range []string{"DISABLE_UPDATES", "DISABLE_AUTOUPDATER", "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC"} {
				if m.ccEnvTrue(k) {
					return "disabled (set by env: " + k + ")"
				}
			}
			return m.rowValueOf("autoUpdatesChannel")
		},
		write: func(m *Model, v string) []prefs.Change {
			switch v {
			case "downgrade":
				return []prefs.Change{{Pref: prefs.AutoUpdatesChannel, Value: "stable"}}
			case "stay":
				return []prefs.Change{{Pref: prefs.AutoUpdatesChannel, Value: "stable"}, {Pref: prefs.MinimumVersion, Value: m.o.Version}}
			}
			return []prefs.Change{{Pref: prefs.AutoUpdatesChannel}, {Pref: prefs.MinimumVersion}}
		},
	}
}

// rowValueOf is the current value of the row with Claude Code's id.
func (m *Model) rowValueOf(id string) string {
	r, ok := findRow(id)
	if !ok {
		return ""
	}
	if v := m.prefs.String(r.pref); v != "" {
		return v
	}
	return r.def
}

// Caps of companyAnnouncements (Claude Code 2.1.337).
const (
	announcementMax  = 10
	announcementRune = 500
)

var announcementCtl = regexp.MustCompile(`[\x00-\x1f\x7f-\x9f\x{00ad}\x{061c}\x{200b}-\x{200f}\x{2028}-\x{202e}\x{2060}-\x{2064}\x{feff}]`)

// pickAnnouncement chooses the start-up line of companyAnnouncements: the
// first one on the first start, a random one afterwards. Tabs and line
// breaks become spaces; empty entries are dropped.
func pickAnnouncement(v *prefs.Values, intn func(int) int) string {
	raw, ok := v.Raw(prefs.Announcements)
	if !ok {
		return ""
	}
	var list []any
	if json.Unmarshal(raw, &list) != nil {
		return ""
	}
	var keep []string
	for _, e := range list {
		s, ok := e.(string)
		if !ok {
			continue
		}
		s = announcementCtl.ReplaceAllString(regexp.MustCompile(`[\t\n\r]+`).ReplaceAllString(s, " "), "")
		if r := []rune(s); len(r) > announcementRune {
			s = string(r[:announcementRune])
		}
		if strings.TrimSpace(s) != "" {
			keep = append(keep, s)
		}
		if len(keep) == announcementMax {
			break
		}
	}
	if len(keep) == 0 {
		return ""
	}
	var n int
	if r, ok := v.Raw(prefs.NumStartups); ok {
		_ = json.Unmarshal(r, &n)
	}
	if n <= 1 {
		return keep[0]
	}
	return keep[intn(len(keep))]
}
