package app

import (
	"encoding/json"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/composer"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/theme"
	"github.com/sxh-io/sxh/internal/tui/transcript"
)

// Commands that cannot run (CMD-49). Claude Code 2.1.339 answers locally
// with a notice row in the conversation and never contacts the model
// (live capture 2026-12-09; bundle 2.1.337 `It(text,"notice")`, I6l):
//
//	∷ Unknown command: /foobar
//	∷ Unknown command: /stop. Did you mean /loop?
//	∷ /skill-doctor isn't available with <provider>. See https://code.claude.com/docs/en/feature-availability
//
// The glyph is in the warning colour, the text in dim italics; the rows
// stay in the transcript.

// unknownCommandText is Claude Code's wording.
func unknownCommandText(name, suggestion string) string {
	if suggestion != "" {
		return "Unknown command: /" + name + ". Did you mean /" + suggestion + "?"
	}
	return "Unknown command: /" + name
}

// ccServiceCommands are the commands of Claude Code's availability table
// (bundle 2.1.337, `m` next to I6l): each needs Anthropic's API, a Claude
// subscription or Anthropic's feature flags. Claude Code names why one
// cannot run instead of calling it unknown; with another provider than
// Anthropic's own every one of them answers "/<name> isn't available with
// <provider>. See …/feature-availability". sxh has none of those
// services (nothing is sent to Anthropic, and account, login and
// telemetry stay unwired), so it gives that answer for the names it does
// not implement itself.
var ccServiceCommands = map[string]bool{
	"advisor": true, "artifact-capabilities": true,
	"chrome": true, "claude-in-chrome": true, "design": true,
	"desktop": true, "import": true, "install-github-app": true,
	"install-slack-app": true, "logout": true, "privacy-settings": true, "rate-limit-options": true,
	"remote-control": true, "remote-env": true, "schedule": true, "slides": true,
	"teleport": true, "ultrareview": true, "upgrade": true, "usage-credits": true, "voice": true,
	"web-setup": true,
	// The other commands Claude Code 2.1.339 runs in a session with
	// another provider that need Anthropic's account, apps or models
	// (live check, docs/cc-parity/commands-audit.md §10): sign-in, guest
	// passes, the plan-trial options, the mobile app's QR code, and the
	// Bedrock and Vertex set-up of Anthropic's models.
	"login": true, "mobile": true, "ios": true, "android": true, "passes": true,
	"pro-trial-expired": true, "setup-bedrock": true, "setup-vertex": true,
	// Not here, because sxh implements them with any provider: /artifacts
	// (cmd_artifacts.go) and the bundled skills artifact-diagramming,
	// design-sync, claude-api and plugin-authoring (internal/
	// bundledskills). Where a session does not offer one of them (a
	// reduced mode, its built-in plugin switched off) the name is an
	// unknown command, not a service the provider lacks.
}

// modelOnlyText is Claude Code 2.1.339's answer to /name for a skill only
// the model may invoke (user-invocable: false, such as
// keybindings-help): "This skill can only be invoked by Claude, not
// directly by users. Ask Claude to use the "<name>" skill for you.", with
// "the model" for Claude (the assistant), as differences-from-cc.md §9
// substitutes in slash-command texts. "" for any other name.
func (m *Model) modelOnlyText(name string) string {
	st := feature[customCmds](m, "custom")
	skill, ok := st.modelOnly[name]
	if !ok {
		return ""
	}
	return ModelOnlyText(skill)
}

// DisabledSkillText is Claude Code 2.1.358's answer to /name for a skill
// that skillOverrides turns off (live, capture
// cc-2.1.358/extensions-runtime, case sk4); skill is the folder's name.
func DisabledSkillText(skill string) string {
	return "Skill \"" + skill + "\" is disabled via skillOverrides. Remove the override from your settings to run it. If your organization set it, only an admin can remove it."
}

// disabledSkillText is DisabledSkillText for a typed name, "" for any
// other name.
func (m *Model) disabledSkillText(name string) string {
	st := feature[customCmds](m, "custom")
	skill, ok := st.disabled[name]
	if !ok {
		return ""
	}
	return DisabledSkillText(skill)
}

// ModelOnlyText is modelOnlyText for a skill known to be model-only
// (print mode asks the daemon itself).
func ModelOnlyText(skill string) string {
	return "This skill can only be invoked by the model, not directly by users. Ask the model to use the \"" + skill + "\" skill for you."
}

// featureAvailabilityURL is Claude Code's page on what each provider
// offers.
const featureAvailabilityURL = "https://code.claude.com/docs/en/feature-availability"

// serviceCommandText is Claude Code's reason for a command of its
// availability table ("" for any other name).
func (m *Model) serviceCommandText(name string) string {
	if !ccServiceCommands[name] {
		return ""
	}
	provider, _ := state.EffectiveModel(m.s)
	provider = kit.Clean(provider)
	if provider == "" {
		provider = "this provider"
	}
	return "/" + name + " isn't available with " + provider + ". See " + featureAvailabilityURL
}

// itemCommandNotice is the subtype of the local notice rows.
const itemCommandNotice = "command_notice"

func init() {
	transcript.RegisterItemOverride(state.ItemSystem, func(it *state.Item, c transcript.RenderCtx) ([]string, bool) {
		var v struct {
			Text    string `json:"text"`
			Subtype string `json:"subtype"`
		}
		if json.Unmarshal(it.Content, &v) != nil || v.Subtype != itemCommandNotice {
			return nil, false
		}
		return transcript.NoticeRowGlyph(v.Text, theme.Warning, c), true
	})
}

// commandNotice adds Claude Code's notice row to the transcript. It is a
// row of this client only: nothing is sent to the daemon or the model.
func (m *Model) commandNotice(text string) {
	// The row stays where it was written: it takes the highest sequence
	// so far (items without one are kept last, and an earlier notice of
	// an empty session is such an item), 1 in an empty session, so what
	// comes later is drawn under it, as in Claude Code (2.1.358, live).
	seq := int64(1)
	for _, it := range m.s.Items() {
		seq = max(seq, it.Seq)
	}
	content, _ := json.Marshal(map[string]string{"text": text, "subtype": itemCommandNotice})
	it := state.Item{ID: "command-notice-" + newQueryID(), SessionID: m.sid(), Type: state.ItemSystem,
		Content: content, Seq: seq, CreatedAt: m.now}
	m.tr.Sync(m.s, m.s.PutLocalItem(&it))
	m.tr.Bottom()
}

// unknownCommand reports a submitted /name that no command, custom
// command or skill answers to. Nothing is sent to the daemon; the
// composer is left empty (Up recalls the text from history).
func (m *Model) unknownCommand(sub composer.Submission) tea.Cmd {
	name := strings.ToLower(sub.Command)
	text := m.serviceCommandText(name)
	off := m.disabledSkillText(name)
	if off == "" {
		off = m.disabledSkillText(sub.Command) // as typed: the names keep their case
	}
	if off != "" {
		m.comp.CloseMenu()
		return m.recordLocalCommand(sub.Command, sub.Args, off, false, func(m *Model) tea.Cmd {
			m.commandNotice(off)
			return nil
		})
	}
	if text := m.modelOnlyText(name); text != "" {
		m.comp.CloseMenu()
		return m.recordLocalCommand(sub.Command, sub.Args, text, false, func(m *Model) tea.Cmd {
			m.commandNotice(text)
			return nil
		})
	}
	unknown := text == ""
	if unknown {
		text = unknownCommandText(sub.Command, composer.Suggest(sub.Command, m.comp.MenuItems()))
	}
	m.comp.CloseMenu()
	m.commandNotice(text)
	// Claude Code 2.1.341 adds a second notice row with the arguments of
	// an unknown command (live 2026-12-10, captures/cc-2.1.341/buddy:
	// `/buddy play` gives `∷ Unknown command: /buddy` and
	// `∷ Args from unknown skill: play`).
	// One that is known but not available names itself: `∷ Args from
	// /design: consent` (live 2.1.354).
	if args := strings.TrimSpace(sub.Args); args != "" {
		from := "/" + sub.Command
		if unknown {
			from = "unknown skill"
		}
		m.commandNotice("Args from " + from + ": " + args)
	}
	return nil
}
