package permissions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/sxh-io/sxh/internal/storage/sqlite"
)

// Reads outside the working directories in auto mode (Claude Code
// 2.1.337, docs/cc-parity/permission-modes.md §2.1).
//
// Auto mode lets the file tools read outside the working directories
// without asking. The first such read of a user asks once, with a choice
// of its own:
//
//	Yes, and keep allowing any reads outside the working directories
//	No, and block reads outside the working directories from now on
//	No, and ask again next time
//	Yes, but ask again next time
//
// "Keep allowing" is remembered for the user (the daemon's database, as
// Claude Code keeps it in its global configuration). "Block" writes
// permissions.blockReadsOutsideWorkingDirectories to the user settings:
// from then on the file tools refuse such reads in every mode and every
// project. Either "Yes" ends the asking for the session; "No, and ask
// again next time" refuses this read only.

// ScopeOutsideReads is the approval scope of "Yes, and keep allowing any
// reads outside the working directories".
const ScopeOutsideReads = "outside_reads"

// DenyBlockOutsideReads is the deny option of "No, and block reads
// outside the working directories from now on" (permission.deny
// block_outside_reads).
const DenyBlockOutsideReads = "block_outside_reads"

// Texts of the choice: Claude Code's words.
const (
	OutsideReadsTitle     = "Read outside the working directories"
	OutsideReadsExplainer = "Auto mode and the sandbox read outside the working directories without asking. Yes or No answers for this read; the rest is for later reads. Block: the file tools refuse reads outside the working directories in every project. " +
		"The sandbox doesn't enforce it on this machine (off, filesystem rules relaxed, managed read-path lock on, or working directory name has glob characters). Auto mode asks before each shell command it can't check." +
		" To undo, remove permissions.blockReadsOutsideWorkingDirectories from your user settings; file tools follow next session, sandboxed commands at once."
	outsideReadsKeep  = "Yes, and keep allowing any reads outside the working directories"
	outsideReadsBlock = "No, and block reads outside the working directories from now on"
	outsideReadsAgain = "No, and ask again next time"
	outsideReadsOnce  = "Yes, but ask again next time"

	autoOutsideReadReason = "auto mode reads outside the working directories without asking"
	// OutsideReadsDeclined and OutsideReadsBlocked are what the model is
	// told after the two "No" answers.
	OutsideReadsDeclined = "The user did not allow this read outside the working directories."
	OutsideReadsBlocked  = "The user chose to block reads outside the working directories (permissions.blockReadsOutsideWorkingDirectories). Ask the user to add the directory with /add-dir, or to remove that setting."
)

// outsideReadTools are the file tools that read: Claude Code's Read,
// Glob and Grep (and sxh's directory listing).
var outsideReadTools = map[string]bool{"Read": true, "Glob": true, "Grep": true}

// outsideRead reports a file tool's read outside the working directories.
func outsideRead(q Query) bool {
	return outsideReadTools[q.Tool] && outsidePath(q) && !q.Path.Write && !mutates(q.Effects)
}

// blockedReadReason is the denial of a read the setting blocks.
func blockedReadReason(q Query) string {
	by := q.BlockSource
	if by == "" {
		by = "user"
	}
	return fmt.Sprintf("%s is outside the working directories; the %s settings block reads outside the working directories (permissions.blockReadsOutsideWorkingDirectories). Ask the user to add the directory with /add-dir, or to remove that setting.", q.Path.Abs, by)
}

// blockedShellReadReason is the prompt reason of a command that names a
// path outside the working directories while reads there are blocked.
func blockedShellReadReason(why string) string {
	return why + " The read block does not allow that without asking (permissions.blockReadsOutsideWorkingDirectories). Add the directory with /add-dir, or remove that setting."
}

// outsideReadsOptions are the grant options of the choice.
func outsideReadsOptions() []GrantOption {
	return []GrantOption{
		{Scope: ScopeOutsideReads, Label: outsideReadsKeep},
		{Scope: ScopeOnce, Label: outsideReadsOnce},
	}
}

// DenyOption is one way to refuse an approval beyond the plain "No".
type DenyOption struct {
	// ID is the permission.deny parameter to set ("" for the plain
	// refusal).
	ID    string `json:"id"`
	Label string `json:"label"`
}

// offersOutsideReads reports whether an approval is the choice about
// reads outside the working directories.
func offersOutsideReads(d *sqlite.ApprovalDetail) bool {
	if d == nil {
		return false
	}
	var opts []GrantOption
	_ = json.Unmarshal(d.GrantOptions, &opts)
	for _, o := range opts {
		if o.Scope == ScopeOutsideReads {
			return true
		}
	}
	return false
}

// DenyOptions lists the refusals an approval offers beyond the plain
// one, in the order to show them (empty for an ordinary prompt).
func DenyOptions(d *sqlite.ApprovalDetail) []DenyOption {
	if !offersOutsideReads(d) {
		return []DenyOption{}
	}
	return []DenyOption{
		{ID: DenyBlockOutsideReads, Label: outsideReadsBlock},
		{ID: "", Label: outsideReadsAgain},
	}
}

// The user's "keep allowing" answer: one document in client_prefs, for
// every principal (the daemon serves one user).
const (
	outsideReadsPrefKey   = "auto_mode"
	outsideReadsPrefValue = `{"outside_reads_seen":true}`
)

// outsideReadsSeen reports whether the user already chose to keep
// allowing reads outside the working directories.
func (s *Service) outsideReadsSeen(ctx context.Context) bool {
	p, err := sqlite.PrefsRepo{}.GetTx(ctx, s.db.SQL(), "", outsideReadsPrefKey)
	if err != nil {
		return false
	}
	var v struct {
		Seen bool `json:"outside_reads_seen"`
	}
	return json.Unmarshal([]byte(p.Value), &v) == nil && v.Seen
}

func markOutsideReadsSeenTx(ctx context.Context, tx *sqlite.Tx, by string) error {
	_, err := sqlite.PrefsRepo{}.SetTx(ctx, tx, &sqlite.ClientPref{Key: outsideReadsPrefKey, Value: outsideReadsPrefValue, UpdatedBy: by}, -1)
	if errors.Is(err, sqlite.ErrRevisionMismatch) {
		return nil
	}
	return err
}

// outsideReadsAnswered reports whether auto mode reads outside the
// working directories without the choice: the user keeps allowing them,
// or answered "Yes" in this session.
func (s *Service) outsideReadsAnswered(ctx context.Context, sessionID string) bool {
	s.mu.Lock()
	answered := s.outsideAnswered[sessionID]
	s.mu.Unlock()
	return answered || s.outsideReadsSeen(ctx)
}

// BlockOutsideReadsFor fences the file tools of one session to the
// working directories until the daemon stops: what remains of "block
// reads from now on" when the user settings could not be written.
func (s *Service) BlockOutsideReadsFor(sessionID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.outsideBlocked == nil {
		s.outsideBlocked = map[string]bool{}
	}
	s.outsideBlocked[sessionID] = true
}

// OffersOutsideReads reports whether a pending approval is the choice
// about reads outside the working directories.
func (s *Service) OffersOutsideReads(ctx context.Context, approvalID string) bool {
	d, err := sqlite.ApprovalDetailRepo{}.GetTx(ctx, s.db.SQL(), approvalID)
	return err == nil && offersOutsideReads(d)
}

// userConfigRead reports a read of the user's own configuration in
// ~/.sxh: the user memory file (AGENTS.md) and the files of the user's
// skills, plugins, rules, agents and commands. Claude Code 2.1.346 lets
// "The user memory file" and "User skills/plugins/rules/agents/commands
// files" be read only while reads outside the working directories are
// blocked (`lHe`); otherwise they are ordinary outside reads.
func userConfigRead(q Query) bool {
	if q.Path == nil || q.Home == "" {
		return false
	}
	dir := filepath.Join(q.Home, SettingsFolderName)
	for _, p := range pathSpellings(q) {
		rel, err := filepath.Rel(dir, filepath.Clean(p))
		if err != nil || strings.HasPrefix(rel, "..") {
			return false
		}
		first, _, _ := strings.Cut(filepath.ToSlash(rel), "/")
		if rel != "AGENTS.md" && !(oneOf(first, "skills", "plugins", "rules", "agents", "commands") && rel != first) {
			return false
		}
	}
	return len(pathSpellings(q)) > 0
}
