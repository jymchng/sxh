package history

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/sxh-io/sxh/internal/storage/sqlite"
)

// DefaultSnapshotMaxFileBytes is the default per-file pre-image cap.
const DefaultSnapshotMaxFileBytes = 8 << 20

// Reasons a pre-image was not kept (FileSnapshot.Skipped).
const (
	SkipTooLarge   = "too_large"
	SkipNotRegular = "not_regular"
	SkipSymlink    = "symlink"
	SkipUnreadable = "unreadable"
	SkipStore      = "store_failed"
)

// Path states reported by Probe.
const (
	StateFile   = sqlite.PostFile   // regular file
	StateAbsent = sqlite.PostAbsent // nothing at the path
	StateOther  = "other"           // directory, symlink, device, unreadable
)

// BlobStore keeps pre-image bytes, deduplicated by content hash.
type BlobStore interface {
	// Put stores data for the session and returns the blob id.
	Put(ctx context.Context, sessionID string, data []byte, contentType string) (id string, err error)
	// Get returns the bytes of a blob.
	Get(ctx context.Context, id string) ([]byte, error)
}

// Snapshotter captures file pre-images and restores them. Every file
// access goes through os.Root, so a path can never leave the workspace
// root, not even through a symlink swapped in concurrently.
type Snapshotter struct {
	Blobs BlobStore
	// MaxFileBytes caps one pre-image (0 = DefaultSnapshotMaxFileBytes).
	// Larger files are recorded as skipped and cannot be restored.
	MaxFileBytes int64
}

func (s *Snapshotter) maxBytes() int64 {
	if s.MaxFileBytes > 0 {
		return s.MaxFileBytes
	}
	return DefaultSnapshotMaxFileBytes
}

// RelPath maps a tool path (relative to root, or absolute inside it) to
// the slash-separated workspace-relative form stored in snapshots.
func RelPath(root, p string) (string, error) {
	if strings.TrimSpace(p) == "" {
		return "", errors.New("history: empty path")
	}
	full := p
	if !filepath.IsAbs(full) {
		full = filepath.Join(root, full)
	}
	rel, err := filepath.Rel(filepath.Clean(root), filepath.Clean(full))
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("history: path %q is not a file inside the workspace", p)
	}
	return filepath.ToSlash(rel), nil
}

// PreImage is the captured state of one path.
type PreImage struct {
	Path       string
	Existed    bool
	ArtifactID string
	SHA256     string
	Size       int64
	Mode       uint32
	Skipped    string
}

// Capture records the current state of rel (workspace-relative) under
// root. A file that cannot be kept is reported through Skipped, not as an
// error; the error is reserved for an unusable root.
func (s *Snapshotter) Capture(ctx context.Context, sessionID, root, rel string) (PreImage, error) {
	pre := PreImage{Path: rel}
	r, err := os.OpenRoot(root)
	if err != nil {
		return pre, fmt.Errorf("history: open workspace root: %w", err)
	}
	defer r.Close()
	name := filepath.FromSlash(rel)
	info, err := r.Lstat(name)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return pre, nil // did not exist: restore deletes it
		}
		pre.Skipped = SkipUnreadable
		return pre, nil
	}
	pre.Existed = true
	pre.Size = info.Size()
	pre.Mode = uint32(info.Mode().Perm())
	switch {
	case info.Mode()&fs.ModeSymlink != 0:
		pre.Skipped = SkipSymlink
		return pre, nil
	case !info.Mode().IsRegular():
		pre.Skipped = SkipNotRegular
		return pre, nil
	case info.Size() > s.maxBytes():
		pre.Skipped = SkipTooLarge
		return pre, nil
	}
	data, err := readRoot(r, name, s.maxBytes())
	if err != nil {
		if errors.Is(err, errTooLarge) {
			pre.Skipped = SkipTooLarge
		} else {
			pre.Skipped = SkipUnreadable
		}
		return pre, nil
	}
	pre.Size = int64(len(data))
	pre.SHA256 = hashBytes(data)
	id, err := s.Blobs.Put(ctx, sessionID, data, "application/octet-stream")
	if err != nil {
		pre.Skipped = SkipStore
		return pre, nil
	}
	pre.ArtifactID = id
	return pre, nil
}

var errTooLarge = errors.New("history: file exceeds the snapshot cap")

func readRoot(r *os.Root, name string, max int64) ([]byte, error) {
	f, err := r.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > max {
		return nil, errTooLarge
	}
	return data, nil
}

func hashBytes(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// Probe reports what is at rel under root right now: StateFile with the
// content hash, StateAbsent, or StateOther.
func Probe(root, rel string) (state, sha string) {
	r, err := os.OpenRoot(root)
	if err != nil {
		return StateOther, ""
	}
	defer r.Close()
	return probeRoot(r, rel)
}

func probeRoot(r *os.Root, rel string) (state, sha string) {
	name := filepath.FromSlash(rel)
	info, err := r.Lstat(name)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return StateAbsent, ""
		}
		return StateOther, ""
	}
	if !info.Mode().IsRegular() {
		return StateOther, ""
	}
	f, err := r.Open(name)
	if err != nil {
		return StateOther, ""
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return StateOther, ""
	}
	return StateFile, hex.EncodeToString(h.Sum(nil))
}

// ReadFile returns the bytes of rel under root when it is a regular file
// of at most max bytes (symlink-safe).
func ReadFile(root, rel string, max int64) ([]byte, error) {
	r, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	name := filepath.FromSlash(rel)
	info, err := r.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("history: %s is not a regular file", rel)
	}
	return readRoot(r, name, max)
}

// RestoreOp is the planned restore of one path: bring it back to the
// pre-image, provided the file still is what the agent left behind.
type RestoreOp struct {
	Path string
	// Pre-image (from the earliest snapshot of the path in the range).
	Existed    bool
	ArtifactID string
	SHA256     string
	Mode       uint32
	Skipped    string
	// Expected current state (from the newest snapshot of the path).
	ExpectState string
	ExpectSHA   string
	// SnapshotIDs are the rows this op consumes; TurnIDs the turns that
	// touched the path.
	SnapshotIDs []string
	TurnIDs     []string
}

// PlanRestore folds snapshots (in capture order) into one RestoreOp per
// path: the earliest pre-image is the state to return to, the newest
// post state is what the file is expected to be now. Ops are sorted by
// path.
func PlanRestore(snaps []*sqlite.FileSnapshot) []RestoreOp {
	byPath := map[string]*RestoreOp{}
	var order []string
	for _, sn := range snaps {
		op, ok := byPath[sn.Path]
		if !ok {
			op = &RestoreOp{
				Path: sn.Path, Existed: sn.Existed, ArtifactID: sn.ArtifactID,
				SHA256: sn.SHA256, Mode: sn.Mode, Skipped: sn.Skipped,
			}
			byPath[sn.Path] = op
			order = append(order, sn.Path)
		}
		op.ExpectState, op.ExpectSHA = sn.PostState, sn.PostSHA256
		op.SnapshotIDs = append(op.SnapshotIDs, sn.ID)
		if len(op.TurnIDs) == 0 || op.TurnIDs[len(op.TurnIDs)-1] != sn.TurnID {
			op.TurnIDs = append(op.TurnIDs, sn.TurnID)
		}
	}
	sort.Strings(order)
	out := make([]RestoreOp, 0, len(order))
	for _, p := range order {
		out = append(out, *byPath[p])
	}
	return out
}

// Restore actions.
const (
	ActionRestored  = "restored"  // content written back
	ActionDeleted   = "deleted"   // file removed (it did not exist before)
	ActionUnchanged = "unchanged" // already equal to the pre-image
	ActionConflict  = "conflict"  // changed since the agent's edit; left alone
	ActionSkipped   = "skipped"   // no pre-image was kept
	ActionFailed    = "failed"    // I/O error
)

// FileResult is the outcome of one RestoreOp.
type FileResult struct {
	Path   string `json:"path"`
	Action string `json:"action"`
	Reason string `json:"reason,omitempty"`
}

// Applied reports whether the path now equals its pre-image.
func (f FileResult) Applied() bool {
	return f.Action == ActionRestored || f.Action == ActionDeleted || f.Action == ActionUnchanged
}

// Check evaluates ops against the workspace without writing: it returns
// the result each op would have (restored/deleted results mean "would be
// applied").
func (s *Snapshotter) Check(ctx context.Context, root string, ops []RestoreOp, force bool) ([]FileResult, error) {
	return s.run(ctx, root, ops, force, true)
}

// Restore applies ops under root. Without force, a path whose current
// content differs from what the agent left is reported as a conflict and
// not touched. The error is reserved for an unusable root; per-file
// failures are reported in the results.
func (s *Snapshotter) Restore(ctx context.Context, root string, ops []RestoreOp, force bool) ([]FileResult, error) {
	return s.run(ctx, root, ops, force, false)
}

func (s *Snapshotter) run(ctx context.Context, root string, ops []RestoreOp, force, dry bool) ([]FileResult, error) {
	r, err := os.OpenRoot(root)
	if err != nil {
		return nil, fmt.Errorf("history: open workspace root: %w", err)
	}
	defer r.Close()
	out := make([]FileResult, 0, len(ops))
	for _, op := range ops {
		if err := ctx.Err(); err != nil {
			out = append(out, FileResult{Path: op.Path, Action: ActionFailed, Reason: err.Error()})
			continue
		}
		out = append(out, s.restoreOne(ctx, r, op, force, dry))
	}
	return out, nil
}

func (s *Snapshotter) restoreOne(ctx context.Context, r *os.Root, op RestoreOp, force, dry bool) FileResult {
	res := FileResult{Path: op.Path}
	if op.Skipped != "" {
		res.Action, res.Reason = ActionSkipped, "no snapshot was kept: "+op.Skipped
		return res
	}
	state, sha := probeRoot(r, op.Path)
	if (op.Existed && state == StateFile && sha == op.SHA256) || (!op.Existed && state == StateAbsent) {
		res.Action = ActionUnchanged
		return res
	}
	if state == StateOther {
		res.Action, res.Reason = ActionConflict, "the path is no longer a regular file"
		return res
	}
	if !force {
		switch {
		case op.ExpectState == sqlite.PostUnknown:
			res.Action, res.Reason = ActionConflict, "the state after the agent's edit is unknown"
			return res
		case state != op.ExpectState || (state == StateFile && sha != op.ExpectSHA):
			res.Action, res.Reason = ActionConflict, "changed since the agent's last edit"
			return res
		}
	}
	name := filepath.FromSlash(op.Path)
	if !op.Existed {
		res.Action = ActionDeleted
		if dry {
			return res
		}
		if err := r.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
			res.Action, res.Reason = ActionFailed, err.Error()
		}
		return res
	}
	res.Action = ActionRestored
	data, err := s.Blobs.Get(ctx, op.ArtifactID)
	if err != nil {
		res.Action, res.Reason = ActionFailed, "read snapshot: "+err.Error()
		return res
	}
	if hashBytes(data) != op.SHA256 {
		res.Action, res.Reason = ActionFailed, "snapshot content does not match its hash"
		return res
	}
	if dry {
		return res
	}
	if err := writeRoot(r, name, data, fs.FileMode(op.Mode)); err != nil {
		res.Action, res.Reason = ActionFailed, err.Error()
	}
	return res
}

// writeRoot replaces name atomically: the bytes land in a sibling temp
// file that is renamed over the target. A symlink at the target is
// replaced, never followed.
func writeRoot(r *os.Root, name string, data []byte, mode fs.FileMode) error {
	if mode == 0 {
		mode = 0o644
	}
	dir := filepath.Dir(name)
	if dir != "." {
		if err := r.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("create parent directory: %w", err)
		}
	}
	var rnd [6]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		return err
	}
	tmp := filepath.Join(dir, ".sxh-restore-"+hex.EncodeToString(rnd[:])+"-"+path.Base(filepath.ToSlash(name)))
	f, err := r.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode.Perm())
	if err != nil {
		return err
	}
	_, werr := f.Write(data)
	if werr == nil {
		werr = f.Chmod(mode.Perm())
	}
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = r.Rename(tmp, name)
	}
	if werr != nil {
		_ = r.Remove(tmp)
		return werr
	}
	return nil
}
