package permissions

import (
	"context"
	"strings"
)

// A refusal at a prompt that carried a warning (Claude Code 2.1.352,
// D352-48): after "No", the model is also told the warning the prompt
// showed, since the user may refer to it, and that a changed version of
// the action is not wanted either unless they ask for it. Claude Code
// does so on Opus 5.5 and later models and on Fable; the application
// says which sessions those are (SetWarningNote).
//
// Seen live for the prompt that confirms a critical removal, whose
// warning is RemovalWarning's line; the changelog also names auto
// mode's prompt after repeated blocks, whose warning is the prompt's
// reason.

// WarningNotePrefix and WarningNoteSuffix surround the warning in what
// the model is told (Claude Code 2.1.352's words, live 2026-12-20:
// docs/cc-parity/captures/cc-2.1.353/refusal-warning-note).
const (
	WarningNotePrefix = "\n\nNote: The permission prompt had this warning, which the user may refer to:\n"
	WarningNoteSuffix = "\n\nWhatever they asked for earlier, they may not want this action in any form now, and a changed version could run without asking them. So run one only if they now explicitly ask for the suggestion, a safer version or the action itself. If they just tell you to go on, in whatever words, they may mean without this step, so ask first."
)

// WarningNote is the paragraph appended to a refusal for a prompt that
// showed warning ("" for no warning).
func WarningNote(warning string) string {
	if strings.TrimSpace(warning) == "" {
		return ""
	}
	return WarningNotePrefix + warning + WarningNoteSuffix
}

// WithoutWarningNote returns a refusal text without the note.
func WithoutWarningNote(text string) string {
	if i := strings.Index(text, WarningNotePrefix); i >= 0 {
		return text[:i]
	}
	return text
}

// WarningNoteFunc reports whether the model of a session is told the
// warning of a prompt the user refused (Opus 5.5 and later, Fable).
type WarningNoteFunc func(ctx context.Context, sessionID string) bool

// SetWarningNote installs the model test. Call it during wiring.
func (s *Service) SetWarningNote(f WarningNoteFunc) { s.warningNote = f }

// promptWarning is the warning the prompt of a verdict carries ("" for
// none).
func promptWarning(q Query, v Verdict) string {
	if v.Floor != "" && criticalFloor(q) != "" {
		return RemovalWarning(q.Resource, q.WorkspaceRoot, q.Cwd, q.Home)
	}
	if v.Source == SourceClassifier && strings.HasPrefix(v.Reason, AutoConfirmPrefix) {
		// The prompt raised after repeated blocks.
		return v.Reason
	}
	return ""
}

type warningSlotKey struct{}

// withWarningSlot gives check a place to leave the warning of the
// prompt the user refused.
func withWarningSlot(ctx context.Context, slot *string) context.Context {
	return context.WithValue(ctx, warningSlotKey{}, slot)
}

func setRefusedWarning(ctx context.Context, warning string) {
	if slot, ok := ctx.Value(warningSlotKey{}).(*string); ok && slot != nil {
		*slot = warning
	}
}
