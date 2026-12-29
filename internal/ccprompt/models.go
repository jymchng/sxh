package ccprompt

import (
	"regexp"
	"strings"

	"github.com/sxh-io/sxh/internal/claudemodel"
)

// claudeModels is Claude Code 2.1.337's model catalog: the model id, its
// first-party id, display name and knowledge cutoff.
var claudeModels = [][4]string{
	{"claude-3-5-haiku", "claude-3-5-haiku-20241022", "Haiku 3.5", ""},
	{"claude-haiku-4-5", "claude-haiku-4-5-20251001", "Haiku 4.5", "February 2025"},
	{"claude-haiku-5-5", "claude-haiku-5-5", "Haiku 5.5", "June 2026"},
	{"claude-3-5-sonnet", "claude-3-5-sonnet-20241022", "Sonnet 3.5", ""},
	{"claude-3-7-sonnet", "claude-3-7-sonnet-20250219", "Sonnet 3.7", ""},
	{"claude-sonnet-4-0", "claude-sonnet-4-20250514", "Sonnet 4", "January 2025"},
	{"claude-sonnet-4-5", "claude-sonnet-4-5-20250929", "Sonnet 4.5", "January 2025"},
	{"claude-sonnet-4-6", "claude-sonnet-4-6", "Sonnet 4.6", "August 2025"},
	{"claude-sonnet-5", "claude-sonnet-5", "Sonnet 5", "January 2026"},
	{"claude-sonnet-5-5", "claude-sonnet-5-5", "Sonnet 5.5", "June 2026"},
	{"claude-sonnet-5-6", "claude-sonnet-5-6", "Sonnet 5.6", "October 2026"},
	{"claude-opus-4-0", "claude-opus-4-20250514", "Opus 4", "January 2025"},
	{"claude-opus-4-1", "claude-opus-4-1-20250805", "Opus 4.1", "January 2025"},
	{"claude-opus-4-5", "claude-opus-4-5-20251101", "Opus 4.5", "May 2025"},
	{"claude-opus-4-6", "claude-opus-4-6", "Opus 4.6", "May 2025"},
	{"claude-opus-4-7", "claude-opus-4-7", "Opus 4.7", "January 2026"},
	{"claude-opus-4-8", "claude-opus-4-8", "Opus 4.8", "January 2026"},
	{"claude-opus-5", "claude-opus-5", "Opus 5", "May 2026"},
	{"claude-opus-5-5", "claude-opus-5-5", "Opus 5.5", "June 2026"},
	{"claude-opus-5-6", "claude-opus-5-6", "Opus 5.6", "October 2026"},
	{"claude-fable-5", "claude-fable-5", "Fable 5", "January 2026"},
	{"claude-fable-5-1", "claude-fable-5-1", "Fable 5.1", "June 2026"},
	{"claude-fable-5-2", "claude-fable-5-2", "Fable 5.2", "June 2026"},
	{"claude-mythos-5", "claude-mythos-5", "Mythos 5", "January 2026"},
	{"claude-mythos-5-1", "claude-mythos-5-1", "Mythos 5.1", "June 2026"},
	{"claude-mythos-5-2", "claude-mythos-5-2", "Mythos 5.2", "June 2026"},
}

// ClaudeModel is a model of Claude Code's catalog.
type ClaudeModel struct {
	ID, Name, KnowledgeCutoff string
}

var modelDate = regexp.MustCompile(`-\d{8}$`)

// LookupClaudeModel finds model in the catalog: by id or first-party id,
// with a date suffix, a [1m] suffix or a cloud prefix ("us.anthropic.")
// allowed.
func LookupClaudeModel(model string) (ClaudeModel, bool) {
	m := strings.ToLower(strings.TrimSpace(model))
	m = strings.TrimSuffix(m, "[1m]")
	if i := strings.LastIndex(m, "claude-"); i > 0 {
		m = m[i:]
	}
	m = strings.TrimSuffix(strings.SplitN(m, "@", 2)[0], "-v1:0")
	switch m {
	case "claude-opus-4", "claude-sonnet-4":
		// The id without a minor version (Claude Code 2.1.358, live:
		// --model claude-opus-4 is told as "Opus 4").
		m += "-0"
	}
	for pass := 0; pass < 2; pass++ {
		for _, r := range claudeModels {
			if m == r[0] || m == r[1] {
				return ClaudeModel{ID: m, Name: r[2], KnowledgeCutoff: r[3]}, true
			}
		}
		m = modelDate.ReplaceAllString(m, "")
	}
	return ClaudeModel{}, false
}

// ModelName names a model id as Claude Code 2.1.351's /model does: the
// catalog's name ("Sonnet 4.6"), with " (1M context)" when the [1m] tag
// asks for a window the model does not have by itself ("Sonnet 4.6 (1M
// context)"; sonnet[1m] is plain "Sonnet 5.5"), else the id as it is
// ("x-opus[1m]").
func ModelName(id string) string {
	cm, ok := LookupClaudeModel(id)
	if !ok {
		return id
	}
	if _, long := claudemodel.StripLong(id); long {
		return cm.Name + " (1M context)"
	}
	return cm.Name
}

// OpusPlanName is how Claude Code 2.1.351 names the opusplan setting in
// /model's messages ("Set model to Opus in plan mode, else Sonnet").
const OpusPlanName = "Opus in plan mode, else Sonnet"

// ModelNotice is the model attachment (bundle z7t): the model's name and
// id, and its knowledge cutoff when known.
func ModelNotice(model string) string {
	cm, ok := LookupClaudeModel(model)
	if !ok {
		return "You are powered by the model " + model + "."
	}
	// The name as /model gives it: "Opus 4.6 (1M context)" for
	// claude-opus-4-6[1m] (live 2.1.351, parity model/opus-4-6-1m).
	// Claude Code 2.1.358 (live, parity runs oddcli/model-odd3, odd8 and
	// oddcli2/model-retired): the 3.5 models are named "Claude 3.5
	// Sonnet" and "Claude 3.5 Haiku" here (the banner keeps "Haiku
	// 3.5"), and a model whose window is 1M by itself is given its id
	// without the [1m] tag (claude-opus-5-6[1m] is "claude-opus-5-6").
	name, id := ModelName(model), model
	if v, family, old := strings.Cut(cm.Name, " 3."); old && !strings.Contains(family, " ") {
		name = "Claude 3." + family + " " + v
	}
	if base, long := claudemodel.StripLong(model); base != model && !long {
		id = base
	}
	s := "You are powered by the model named " + name + ". The exact model ID is " + id + "."
	if cm.KnowledgeCutoff != "" {
		s += " Assistant knowledge cutoff is " + cm.KnowledgeCutoff + "."
	}
	return s
}

// ParallelNudgeText is what Claude Code 2.1.351 adds, on
// claude-fable-5-1 and claude-mythos-5-1, to the system message that
// follows tool results, in that request only (live, 2026-12-20:
// docs/cc-parity/captures/cc-2.1.351/close351/after-tool-results.txt).
const ParallelNudgeText = "First privately list what you need next; then request every item that doesn't depend on another's result in this one response."

// ParallelNudge reports whether model gets ParallelNudgeText. A date, a
// [1m] tag or a cloud prefix does not matter.
func ParallelNudge(model string) bool {
	m, ok := LookupClaudeModel(model)
	return ok && (m.ID == "claude-fable-5-1" || m.ID == "claude-mythos-5-1")
}

// silenceNudgeModels are the models Claude Code 2.1.341 tells, after
// five tool steps without a word to the user, that the user has not
// heard from it (live: Opus 5.5, Sonnet 5.5, Fable 5.1 and Mythos 5.1
// do; Opus 4.8, Opus 5, Sonnet 5, Haiku 5.5, Fable 5, Fable 5.2,
// Mythos 5, Mythos 5.2, older models and other providers' models do
// not; 2.1.354, 2026-12-22: Opus 5.6 and Sonnet 5.6 do).
var silenceNudgeModels = map[string]bool{
	"claude-opus-5-6": true, "claude-sonnet-5-6": true,
	"claude-opus-5-5": true, "claude-sonnet-5-5": true, "claude-fable-5-1": true, "claude-mythos-5-1": true,
}

// SilenceNudge reports whether model gets Claude Code's silence nudge
// (agent.SilenceNudgeText). A date, a [1m] tag or a cloud prefix does
// not matter.
func SilenceNudge(model string) bool {
	m, ok := LookupClaudeModel(model)
	return ok && silenceNudgeModels[m.ID]
}

// autoModeBashParagraphs is the paragraph Claude Code 2.1.351 adds to
// its auto-mode notice for some models (live, parity harness
// 2026-12-18, docs/cc-parity/captures/cc-2.1.351/attrib/NOTES.md):
// claude-opus-5-5 gets "You can do much of your work through the Bash
// tool…", claude-fable-5-1 and claude-mythos-5-1 "Do your work through
// the Bash tool…"; claude-sonnet-5-5, claude-haiku-5-5, claude-opus-5,
// claude-opus-4-8, claude-fable-5, claude-fable-5-2 and
// claude-mythos-5-2 get none. 2.1.354 (2026-12-22): claude-opus-5-6 gets
// claude-opus-5-5's, claude-sonnet-5-6 none.
var autoModeBashParagraphs = map[string]string{
	"claude-opus-5-6":   autoModeBashSimple,
	"claude-opus-5-5":   autoModeBashSimple,
	"claude-fable-5-1":  autoModeBashEverywhere,
	"claude-mythos-5-1": autoModeBashEverywhere,
}

const autoModeBashSimple = "You can do much of your work through the Bash tool when it is the simpler route: read files with cat, head, or sed -n, search with grep and find, and make small, mechanical file changes with sed, heredocs, or short scripts instead of the dedicated Read, Edit, or Write tools. The choice is yours: prefer Edit or Write when a shell edit would be fragile, such as exact or multi-line replacements, or sed/awk flags that differ between GNU and BSD/macOS."

const autoModeBashEverywhere = "Do your work through the Bash tool wherever it can accomplish the job: read files with cat, head, or sed -n, search with grep and find, and make file changes with sed, heredocs, or short scripts, rather than using the dedicated Read, Edit, or Write tools. Fall back to a dedicated tool only when Bash genuinely cannot do the job."

// AutoModeBashParagraph is the Bash paragraph of the auto-mode notice
// for model ("" for none). A date, a [1m] tag or a cloud prefix does not
// matter.
func AutoModeBashParagraph(model string) string {
	m, ok := LookupClaudeModel(model)
	if !ok {
		return ""
	}
	return autoModeBashParagraphs[m.ID]
}
