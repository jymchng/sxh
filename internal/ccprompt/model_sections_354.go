package ccprompt

import "github.com/sxh-io/sxh/internal/claudemodel"

// Per-model paragraphs of the main prompt that Claude Code 2.1.354 sends
// for claude-opus-5-6 and claude-sonnet-5-6 (live, 2026-12-22:
// docs/cc-parity/captures/cc-2.1.354/models/). Texts verbatim.

// training56 is the paragraph on a 5.6 model's training, after the
// privacy paragraph.
func training56(name string) string {
	return "The training of " + name + " included measures to limit advances in a narrow set of capabilities that could most directly accelerate AI development, like accelerator kernel optimization. When working in these areas, Claude should probably look up documentation more often than it otherwise would. Claude can otherwise help in these areas as usual. These training changes do not affect traditional ML. These changes are not, on their own, a reason to suggest a different model."
}

// originalWorks and legitimateWork close the claude-sonnet-5-6 prompt.
// The claude-opus-5-6 prompt closes with neither, nor with GamesNote.
const (
	originalWorks  = "If asked to build a copy of someone else's video game from scratch, make an original game instead, with its own name, characters, art, levels, and music. If asked to draw someone else's copyrighted character (e.g., from a film or book) from scratch, draw an original character instead. Either way, tell the user up front."
	legitimateWork = "The user knows their situation better than you do, so declining legitimate work fails them. When something about a request concerns you, state the specific consequence in a sentence or two and do the work. Where reasonable people could disagree, the call is theirs, even if you would choose differently. If they explain or accept the risk, that settles it; they don't need to convince you. Do what they asked, in full, rather than a version you'd prefer, and don't raise the concern again. The exceptions are a real risk of harm to other people, including anything that involves minors, a real person's likeness or weapons, and risk to anyone's life or physical safety, the user's included. If your concern is a loss that can't be undone, go ahead only once they've acknowledged that consequence; repeating the request or a plain yes isn't that."
)

// actionCaution is the paragraph on consequential actions for model: the
// 5.6 models are not told to confirm first.
func actionCaution(model string) string {
	switch claudemodel.Canonical(model) {
	case "claude-opus-5-6", "claude-sonnet-5-6":
		return PublishCaution
	}
	return ActionCaution
}
