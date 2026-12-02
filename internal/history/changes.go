package history

import (
	"context"
	"fmt"

	"github.com/sxh-io/sxh/internal/storage/sqlite"
)

// ChangeEntry is one file change of session.changes, optionally with its
// unified diff.
type ChangeEntry struct {
	Path            string `json:"path"`
	Status          string `json:"status"`
	BeforeExisted   bool   `json:"before_existed"`
	BeforeSHA256    string `json:"before_sha256,omitempty"`
	BeforeSize      int64  `json:"before_size"`
	AfterState      string `json:"after_state"`
	AfterSHA256     string `json:"after_sha256,omitempty"`
	Calls           int    `json:"calls"`
	Restorable      bool   `json:"restorable"`
	Skipped         string `json:"skipped,omitempty"`
	Rewound         bool   `json:"rewound"`
	Diff            string `json:"diff,omitempty"`
	DiffUnavailable string `json:"diff_unavailable,omitempty"`
}

// TurnChangeSet groups a turn's changes.
type TurnChangeSet struct {
	TurnID string        `json:"turn_id"`
	Files  []ChangeEntry `json:"files"`
}

// ChangesOptions is one session.changes request.
type ChangesOptions struct {
	SessionID    string
	TurnID       string
	Diff         bool
	ContextLines int
}

// Changes lists the per-turn file changes recorded by the snapshots.
func (m *Module) Changes(ctx context.Context, opts ChangesOptions) ([]TurnChangeSet, error) {
	sess, err := m.svc.SessionGet(ctx, opts.SessionID)
	if err != nil {
		return nil, err
	}
	db := m.svc.DB().SQL()
	all, err := m.snaps.ListBySessionTx(ctx, db, sess.ID)
	if err != nil {
		return nil, err
	}
	if opts.TurnID != "" {
		tr, err := m.svc.TurnLookup(ctx, opts.TurnID)
		if err != nil || tr.SessionID != sess.ID {
			return nil, fmt.Errorf("%w: turn %s is not a turn of session %s", errInvalid, opts.TurnID, sess.ID)
		}
	}
	ctxLines := opts.ContextLines
	if ctxLines <= 0 {
		ctxLines = 3
	}
	out := []TurnChangeSet{}
	for _, tc := range BuildChanges(all) {
		if opts.TurnID != "" && tc.TurnID != opts.TurnID {
			continue
		}
		set := TurnChangeSet{TurnID: tc.TurnID, Files: []ChangeEntry{}}
		for _, fc := range tc.Files {
			e := ChangeEntry{
				Path: fc.Path, Status: fc.Status, BeforeExisted: fc.BeforeExisted, BeforeSHA256: fc.BeforeSHA256,
				BeforeSize: fc.BeforeSize, AfterState: fc.AfterState, AfterSHA256: fc.AfterSHA256, Calls: fc.Calls,
				Restorable: fc.Restorable, Skipped: fc.Skipped, Rewound: fc.Rewound,
			}
			if opts.Diff {
				e.Diff, e.DiffUnavailable = m.diffOf(ctx, sess.WorkspacePath, tc.TurnID, fc, all, ctxLines)
			}
			set.Files = append(set.Files, e)
		}
		out = append(out, set)
	}
	return out, nil
}

// diffOf renders the net change of one turn on one path. The "before"
// side is the turn's first pre-image; the "after" side is a later
// pre-image with the recorded post hash, or the current file when it
// still has that hash.
func (m *Module) diffOf(ctx context.Context, root, turnID string, fc FileChange, all []*sqlite.FileSnapshot, ctxLines int) (string, string) {
	if fc.Skipped != "" {
		return "", "no pre-image was kept: " + fc.Skipped
	}
	var before []byte
	if fc.BeforeExisted {
		if fc.BeforeArtifactID == "" {
			return "", "no pre-image was kept"
		}
		data, err := m.snap.Blobs.Get(ctx, fc.BeforeArtifactID)
		if err != nil {
			return "", "pre-image unreadable: " + err.Error()
		}
		before = data
	}
	var after []byte
	afterExists := false
	switch fc.AfterState {
	case sqlite.PostAbsent:
	case sqlite.PostFile:
		afterExists = true
		data, ok := m.laterImage(ctx, root, turnID, fc, all)
		if !ok {
			return "", "the file changed since and no later snapshot holds the turn's version"
		}
		after = data
	default:
		return "", "the state after the turn was not recorded"
	}
	return UnifiedDiff(fc.Path, string(before), string(after), fc.BeforeExisted, afterExists, ctxLines), ""
}

func (m *Module) laterImage(ctx context.Context, root, turnID string, fc FileChange, all []*sqlite.FileSnapshot) ([]byte, bool) {
	seenTurn := false
	for _, sn := range all {
		if sn.TurnID == turnID && sn.Path == fc.Path {
			seenTurn = true
			continue
		}
		if !seenTurn || sn.Path != fc.Path || sn.ArtifactID == "" || sn.SHA256 != fc.AfterSHA256 {
			continue
		}
		if data, err := m.snap.Blobs.Get(ctx, sn.ArtifactID); err == nil {
			return data, true
		}
	}
	if state, sha := Probe(root, fc.Path); state == StateFile && sha == fc.AfterSHA256 {
		if data, err := ReadFile(root, fc.Path, m.snap.maxBytes()); err == nil {
			return data, true
		}
	}
	return nil, false
}
