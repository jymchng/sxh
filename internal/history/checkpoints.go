package history

import (
	"sort"
	"time"

	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
)

// Turn metadata keys and values this package reads.
const (
	MetaKind       = turn.MetaKind       // turn kind; absent = an ordinary agent turn
	KindCompaction = turn.KindCompaction // session.compact turn
	MetaSource     = turn.MetaSource     // user (default), monitor, message, schedule, system
	SourceUser     = "user"
)

// TurnBounds is the sequence range of a turn's visible items.
type TurnBounds struct {
	First int64
	Last  int64
}

// Checkpoint is one row of the rewind picker: a turn the session can be
// rewound to.
type Checkpoint struct {
	TurnID string
	// Input is the turn's full input; InputPreview a one-line preview.
	Input        string
	InputPreview string
	Source       string
	Status       string
	// HasPrompt tells whether the turn was started by a user prompt.
	HasPrompt bool
	// FirstSeq/LastSeq bound the turn's visible conversation items.
	FirstSeq int64
	LastSeq  int64
	// FilesChanged lists the workspace-relative paths the turn's write
	// tools touched (sorted); Unrestorable the subset without a usable
	// pre-image.
	FilesChanged []string
	Unrestorable []string
	CreatedAt    time.Time
	// PermissionMode is the mode the turn started in ("" when it was not
	// recorded).
	PermissionMode string
	// Restore says what restoring the code to this checkpoint would
	// change now (Module.Checkpoints fills it; nil when not measured).
	Restore *RestoreStats
}

// BuildCheckpoints lists the turns a session can be rewound to, oldest
// first: turns that have visible conversation items and either a user
// prompt or file changes. Compaction turns, queued turns and turns whose
// items were all rewound are left out, so the picker never shows rows for
// slash commands or bookkeeping.
func BuildCheckpoints(turns []*turn.Turn, bounds map[string]TurnBounds, snaps []*sqlite.FileSnapshot, previewLen int) []Checkpoint {
	if previewLen <= 0 {
		previewLen = 120
	}
	type fileSet struct {
		all, bad map[string]bool
	}
	files := map[string]*fileSet{}
	for _, sn := range snaps {
		if sn.RestoredAt != nil {
			continue // consumed by an earlier rewind
		}
		fsn := files[sn.TurnID]
		if fsn == nil {
			fsn = &fileSet{all: map[string]bool{}, bad: map[string]bool{}}
			files[sn.TurnID] = fsn
		}
		fsn.all[sn.Path] = true
		if sn.Skipped != "" {
			fsn.bad[sn.Path] = true
		}
	}
	out := make([]Checkpoint, 0, len(turns))
	for _, tr := range turns {
		b, ok := bounds[tr.ID]
		if !ok || tr.Status == turn.Status("QUEUED") || tr.Metadata[MetaKind] == KindCompaction {
			continue
		}
		src := tr.Metadata[MetaSource]
		if src == "" {
			src = SourceUser
		}
		cp := Checkpoint{
			TurnID: tr.ID, Input: tr.Input, InputPreview: Preview(tr.Input, previewLen),
			Source: src, Status: tr.Status.String(), HasPrompt: src == SourceUser,
			FirstSeq: b.First, LastSeq: b.Last, CreatedAt: tr.CreatedAt,
			PermissionMode: tr.Metadata[turn.MetaPermissionMode],
		}
		if fsn := files[tr.ID]; fsn != nil {
			cp.FilesChanged = sortedKeys(fsn.all)
			cp.Unrestorable = sortedKeys(fsn.bad)
		}
		if !cp.HasPrompt && len(cp.FilesChanged) == 0 {
			continue
		}
		out = append(out, cp)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].FirstSeq < out[j].FirstSeq })
	return out
}

func sortedKeys(m map[string]bool) []string {
	if len(m) == 0 {
		return nil
	}
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Change statuses.
const (
	ChangeAdded    = "added"
	ChangeModified = "modified"
	ChangeDeleted  = "deleted"
	ChangeUnknown  = "unknown" // the state after the tool ran was not recorded
)

// FileChange describes what one turn did to one path, from the first
// pre-image to the last post state the turn recorded for it.
type FileChange struct {
	Path   string
	Status string
	// Before: the pre-image.
	BeforeExisted    bool
	BeforeArtifactID string
	BeforeSHA256     string
	BeforeSize       int64
	// After: the state right after the turn's last edit of the path.
	AfterState  string
	AfterSHA256 string
	// Calls counts the tool calls of the turn that touched the path.
	Calls int
	// Restorable is false when no pre-image was kept (Skipped names why).
	Restorable bool
	Skipped    string
	// Rewound is true when a rewind already consumed the snapshots.
	Rewound bool
}

// TurnChanges groups the file changes of one turn.
type TurnChanges struct {
	TurnID string
	Files  []FileChange
}

// BuildChanges folds snapshots (in capture order) into per-turn file
// changes, turns in order of their first snapshot and files sorted by
// path. Paths a turn touched without changing them are left out.
func BuildChanges(snaps []*sqlite.FileSnapshot) []TurnChanges {
	type key struct{ turn, path string }
	byKey := map[key]*FileChange{}
	var turnOrder []string
	paths := map[string][]string{}
	for _, sn := range snaps {
		k := key{sn.TurnID, sn.Path}
		fc, ok := byKey[k]
		if !ok {
			fc = &FileChange{
				Path: sn.Path, BeforeExisted: sn.Existed, BeforeArtifactID: sn.ArtifactID,
				BeforeSHA256: sn.SHA256, BeforeSize: sn.Size, Skipped: sn.Skipped, Restorable: sn.Skipped == "",
			}
			byKey[k] = fc
			if _, seen := paths[sn.TurnID]; !seen {
				turnOrder = append(turnOrder, sn.TurnID)
			}
			paths[sn.TurnID] = append(paths[sn.TurnID], sn.Path)
		}
		fc.Calls++
		fc.AfterState, fc.AfterSHA256 = sn.PostState, sn.PostSHA256
		fc.Rewound = sn.RestoredAt != nil
	}
	out := make([]TurnChanges, 0, len(turnOrder))
	for _, tid := range turnOrder {
		tc := TurnChanges{TurnID: tid}
		ps := paths[tid]
		sort.Strings(ps)
		for _, p := range ps {
			fc := byKey[key{tid, p}]
			switch {
			case fc.AfterState == sqlite.PostUnknown:
				fc.Status = ChangeUnknown
			case !fc.BeforeExisted && fc.AfterState == sqlite.PostFile:
				fc.Status = ChangeAdded
			case fc.BeforeExisted && fc.AfterState == sqlite.PostAbsent:
				fc.Status = ChangeDeleted
			case fc.BeforeExisted && fc.AfterState == sqlite.PostFile &&
				(fc.Skipped != "" || fc.BeforeSHA256 != fc.AfterSHA256):
				fc.Status = ChangeModified
			default:
				continue // no net change (absent -> absent, same content)
			}
			tc.Files = append(tc.Files, *fc)
		}
		if len(tc.Files) > 0 {
			out = append(out, tc)
		}
	}
	return out
}
