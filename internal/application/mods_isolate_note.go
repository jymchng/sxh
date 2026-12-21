package application

import (
	"fmt"
	"path/filepath"
	"regexp"
	"sync"

	"github.com/sxh-io/sxh/internal/providers"
)

// The label of a working copy that a mod made for an agent (the `branch`
// of a vcs.isolate hook's answer). Claude Code 2.1.353 tells the agent at
// its start, in a text block after its prompt (capture
// docs/cc-parity/captures/cc-2.1.353/mods-vcs-isolate-branch):
//
//	Note: the worktree you were started in was already given acme branch or label "feat/acme-7".
//
// An agent isolated in place (the answer's path is the parent's folder)
// is not told, and neither is one in the engine's own Git worktree.

// isolationNotes holds the note of each mod-made folder, by its path,
// until the folder is released.
var isolationNotes sync.Map

// isolationLabel is a label that may be shown: one token of 1 to 100
// ASCII letters, digits and `._/@#:+-`.
var isolationLabel = regexp.MustCompile(`^[A-Za-z0-9._/@#:+-]{1,100}$`)

// ModsNoteIsolation records that a mod's vcs.isolate hook made the folder
// path for an agent and named its work branch under the system vcs. A
// label that may not be shown records nothing.
func ModsNoteIsolation(path, vcs, branch string) {
	if path == "" || vcs == "" || !isolationLabel.MatchString(branch) {
		return
	}
	isolationNotes.Store(filepath.Clean(path), fmt.Sprintf("Note: the worktree you were started in was already given %s branch or label %q.", vcs, branch))
}

// ModsForgetIsolation drops the note of a released folder.
func ModsForgetIsolation(path string) {
	if path != "" {
		isolationNotes.Delete(filepath.Clean(path))
	}
}

// isolationNote is the note of the agent working in path, "" when none.
func isolationNote(path string) string {
	if path == "" {
		return ""
	}
	if v, ok := isolationNotes.Load(filepath.Clean(path)); ok {
		return v.(string)
	}
	return ""
}

// addIsolationNote puts note after the agent's prompt: the last block of
// the request's first user message, on every call of the agent so that
// the message reads the same each time.
func addIsolationNote(req *providers.Request, note string) {
	if req == nil || note == "" {
		return
	}
	for i := range req.Messages {
		msg := &req.Messages[i]
		if msg.Role != providers.RoleUser {
			continue
		}
		for _, b := range msg.Blocks {
			if t, ok := b.(providers.TextBlock); ok && t.Text == note {
				return
			}
		}
		blocks := make([]providers.ContentBlock, 0, len(msg.Blocks)+1)
		msg.Blocks = append(append(blocks, msg.Blocks...), providers.TextBlock{Text: note})
		return
	}
}
