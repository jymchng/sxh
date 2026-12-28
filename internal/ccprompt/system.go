// Package ccprompt holds the texts sxh sends to the model where Claude
// Code 2.1.337 sends its own: the system prompt, the subagent prompts,
// the user context and the side prompts. Every text is Claude Code's,
// word for word, with the product's own name adapted (Product). The
// golden tests compare them with the captured requests in
// docs/cc-parity/captures/prompts.
package ccprompt

import (
	"strings"

	"github.com/sxh-io/sxh/internal/claudemodel"
)

// Product is the name that stands for "Claude Code" where a text names
// the product itself.
const Product = "sxh"

// Main describes the session a main-conversation system prompt is built
// for.
type Main struct {
	// Interactive: the session is driven from the terminal UI (Claude
	// Code's "cli" entrypoint). A headless (-p) session is not.
	Interactive bool
	// OutputStyle: a non-default output style is active.
	OutputStyle bool
	// SystemTurns: the model takes mid-conversation system messages;
	// false when the notices reach it as <system-reminder> tags.
	SystemTurns bool
	// Skills: the Skill tool is offered and skills exist.
	Skills bool
	// Memory is the "# Memory" section ("" when auto memory is off).
	Memory string
	// Model is the session's model: some models' prompts end with
	// sections of their own (ModelSections).
	Model string
	// Legacy: the model is a Claude model that takes no
	// mid-conversation system message (providers.LegacyClaude), which
	// Claude Code 2.1.339 gives its older prompt (legacy_text.go).
	Legacy bool
	// Fork: the Agent tool offers the "fork" type (the older prompt's
	// fork bullet).
	Fork bool
	// NoDynamic leaves out the bullets on slash commands and fast mode
	// (--exclude-dynamic-system-prompt-sections; Claude Code 2.1.354,
	// live, zsys and zdis).
	NoDynamic bool
	// EndConversation: the EndConversation tool is offered, deferred
	// behind ToolSearch; the prompt then ends with
	// EndConversationDeferred.
	EndConversation bool
}

// EndConversationDeferred is the paragraph Claude Code 2.1.358 ends the
// system prompt with when EndConversation is a deferred tool (server
// flag tengu_umber_kestrel with tool search on; live, run ects of
// captures/cc-2.1.358/flags). With tool search off the tool's whole
// description is in the request and the paragraph is not.
const EndConversationDeferred = `EndConversation (deferred tool): for sustained user abuse directed at the assistant, after a warning, or when the user asks to end the conversation permanently. Load the full guidance via ToolSearch("select:EndConversation") before using it.`

// Identity returns the identity line: Claude Code's interactive line,
// or its SDK line for a headless session.
func Identity(interactive bool) string {
	if interactive {
		return IdentityInteractive
	}
	return IdentityAgent
}

// Static returns the static part of the prompt (bundle V$s, without its
// leading newline): the same bytes in every session of one kind.
func Static(m Main) string {
	opening := OpeningDefault
	if m.OutputStyle {
		opening = OpeningOutputStyle
	}
	if m.Legacy {
		body := legacyBody
		if claudemodel.Canonical(m.Model) == "claude-sonnet-5" {
			// Claude Code 2.1.351's older prompt for claude-sonnet-5 has
			// no TaskCreate bullet under "# Using your tools" (live,
			// 2026-12-20; claude-sonnet-4-6 and claude-haiku-4-5 have it).
			body = strings.Replace(body, legacyTaskCreateBullet, "", 1)
		}
		if m.movedMemory() {
			head, text, _ := strings.Cut(body, legacyTextOutput)
			body = head + strings.TrimRight(m.Memory, "\n") + "\n\n\n\n" + legacyTextOutput + text
		}
		return opening + LegacyOpeningSuffix + "\n\n" + Security + "\n" + LegacyURLWarning + "\n\n" + body
	}
	turns := ReminderTagsNote
	// Claude Code 2.1.339 describes reminder tags to claude-opus-4-8
	// although it sends it system turns (parity harness, 2026-12-10).
	if m.SystemTurns && claudemodel.Canonical(m.Model) != "claude-opus-4-8" {
		turns = SystemTurnsNote
	}
	return opening + "\n\n" + Security + "\n\n" + harnessHead + " - " + turns + hooksNote + "\n - " + PastedContentNote + harnessTail
}

// Sections returns the session's sections in Claude Code's order (bundle
// tUs U list); the prompt joins them with a blank line.
func Sections(m Main) []string {
	if m.Legacy {
		return legacySections(m)
	}
	var out []string
	if lead := ModelLead(m.Model); lead != "" {
		out = append(out, lead)
	}
	out = append(out, Pronouns, actionCaution(m.Model), Privacy)
	if intro := ModelIntro(m.Model); intro != "" {
		out = append(out, intro)
	}
	if g := SessionGuidance(m.Interactive, m.Skills && !m.NoDynamic); g != "" {
		out = append(out, g)
	}
	if m.Memory != "" {
		out = append(out, strings.TrimRight(m.Memory, "\n"))
	}
	out = append(out, m.environment(), ContextManagement, ActDontRederive)
	out = append(out, ModelSections(m.Model)...)
	if m.EndConversation {
		out = append(out, EndConversationDeferred)
	}
	return out
}

// SessionGuidance is the "# Session-specific guidance" section (bundle
// z$s): "" when it has no bullet.
func SessionGuidance(interactive, skills bool) string {
	var bullets []string
	if interactive {
		bullets = append(bullets, GuidanceShellEscape)
	}
	if skills {
		bullets = append(bullets, GuidanceSkills)
	}
	if len(bullets) == 0 {
		return ""
	}
	return sessionGuidanceHead + "\n - " + strings.Join(bullets, "\n - ")
}

// Environment is the static "# Environment" section (bundle sUs), with
// the fast mode bullet (sxh's /fast, docs/protocol/models.md).
func Environment() string {
	return environmentHead + "\n - " + LatestModels + "\n - " + ProductAvailability + "\n - " + FastModeNote
}

func (m Main) environment() string {
	if m.NoDynamic {
		return strings.TrimSuffix(Environment(), "\n - "+FastModeNote)
	}
	return Environment()
}

// FastModeNote is Claude Code's fast mode bullet (bundle sUs, the
// first-party text), the product name adapted.
const FastModeNote = "Fast mode for " + Product + " gives faster output on this session's model if it supports fast mode, and otherwise switches the session to Claude Opus. It can be toggled with /fast."

// MainPrompt returns the static part and the session's part of a main
// conversation's prompt. The system text is identity + "\n" + static +
// "\n\n" + session.
func MainPrompt(m Main) (static, session string) {
	return Static(m), strings.Join(Sections(m), "\n\n")
}

const legacyTextOutput = "# Text output (does not apply to tool calls)\n"

// movedMemory: the auto memory section without its directory is the same
// in every session, so it stands in the older prompt's static part, before
// "# Text output" (2.1.354, live, zdis).
func (m Main) movedMemory() bool { return m.Legacy && m.NoDynamic && m.Memory != "" }

// legacySections are the older prompt's session sections: the auto
// memory section ends with a blank line of its own.
func legacySections(m Main) []string {
	out := []string{Pronouns, Privacy}
	var bullets []string
	if m.Interactive {
		bullets = append(bullets, GuidanceShellEscape)
	}
	if m.Fork {
		if m.Interactive {
			bullets = append(bullets, LegacyGuidanceForkInteractive)
		} else {
			bullets = append(bullets, LegacyGuidanceForkHeadless)
		}
	}
	if m.Skills && !m.NoDynamic {
		bullets = append(bullets, GuidanceSkills)
	}
	if len(bullets) > 0 {
		out = append(out, sessionGuidanceHead+"\n - "+strings.Join(bullets, "\n - "))
	}
	if m.Memory != "" && !m.movedMemory() {
		out = append(out, strings.TrimRight(m.Memory, "\n")+"\n\n")
	}
	out = append(out, m.environment(), ContextManagement, ActDontRederive)
	out = append(out, ModelSections(m.Model)...)
	if m.EndConversation {
		out = append(out, EndConversationDeferred)
	}
	return out
}
