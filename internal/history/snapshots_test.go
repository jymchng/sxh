package history

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/storage/sqlite"
)

// memBlobs is an in-memory BlobStore deduplicating by content.
type memBlobs struct {
	byID  map[string][]byte
	bySHA map[string]string
	fail  bool
}

func newMemBlobs() *memBlobs {
	return &memBlobs{byID: map[string][]byte{}, bySHA: map[string]string{}}
}

func (m *memBlobs) Put(_ context.Context, _ string, data []byte, _ string) (string, error) {
	if m.fail {
		return "", errors.New("store down")
	}
	sha := hashBytes(data)
	if id, ok := m.bySHA[sha]; ok {
		return id, nil
	}
	id := fmt.Sprintf("art_%d", len(m.byID)+1)
	m.byID[id] = append([]byte(nil), data...)
	m.bySHA[sha] = id
	return id, nil
}

func (m *memBlobs) Get(_ context.Context, id string) ([]byte, error) {
	b, ok := m.byID[id]
	if !ok {
		return nil, errors.New("no such blob")
	}
	return b, nil
}

func write(t *testing.T, root, rel, content string, mode os.FileMode) {
	t.Helper()
	full := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(full, mode); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, root, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, rel))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// edit simulates one write-tool call: capture, mutate, record post state.
func edit(t *testing.T, s *Snapshotter, root, rel, turnID string, mutate func()) *sqlite.FileSnapshot {
	t.Helper()
	pre, err := s.Capture(context.Background(), "ses_x", root, rel)
	if err != nil {
		t.Fatal(err)
	}
	mutate()
	state, sha := Probe(root, rel)
	return &sqlite.FileSnapshot{
		ID: "fsn_" + rel + turnID, TurnID: turnID, Path: pre.Path, Existed: pre.Existed, ArtifactID: pre.ArtifactID,
		SHA256: pre.SHA256, Size: pre.Size, Mode: pre.Mode, Skipped: pre.Skipped, PostState: state, PostSHA256: sha,
	}
}

func resultMap(rs []FileResult) map[string]FileResult {
	out := map[string]FileResult{}
	for _, r := range rs {
		out[r.Path] = r
	}
	return out
}

func TestRelPath(t *testing.T) {
	root := t.TempDir()
	cases := map[string]string{
		"a.txt":                             "a.txt",
		"./dir/../dir/b.txt":                "dir/b.txt",
		filepath.Join(root, "sub", "c.txt"): "sub/c.txt",
	}
	for in, want := range cases {
		if got, err := RelPath(root, in); err != nil || got != want {
			t.Errorf("RelPath(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "  ", "..", "../x", "/etc/passwd", ".", root} {
		if got, err := RelPath(root, bad); err == nil {
			t.Errorf("RelPath(%q) = %q, want an error", bad, got)
		}
	}
}

func TestCaptureAndRestoreRoundTrip(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	blobs := newMemBlobs()
	s := &Snapshotter{Blobs: blobs}
	write(t, root, "keep.txt", "original\n", 0o640)
	write(t, root, "dir/gone.txt", "to be deleted", 0o644)

	var snaps []*sqlite.FileSnapshot
	// Turn 1 edits keep.txt twice, creates new.txt and deletes dir/gone.txt.
	snaps = append(snaps, edit(t, s, root, "keep.txt", "t1", func() { write(t, root, "keep.txt", "v1\n", 0o600) }))
	snaps = append(snaps, edit(t, s, root, "keep.txt", "t1", func() { write(t, root, "keep.txt", "v2\n", 0o600) }))
	snaps = append(snaps, edit(t, s, root, "sub/new.txt", "t1", func() { write(t, root, "sub/new.txt", "fresh", 0o644) }))
	snaps = append(snaps, edit(t, s, root, "dir/gone.txt", "t2", func() { _ = os.Remove(filepath.Join(root, "dir/gone.txt")) }))

	if snaps[0].SHA256 == "" || snaps[0].ArtifactID == "" || !snaps[0].Existed || snaps[0].Mode != 0o640 {
		t.Fatalf("pre-image = %+v", snaps[0])
	}
	if snaps[2].Existed || snaps[2].ArtifactID != "" || snaps[2].PostState != sqlite.PostFile {
		t.Fatalf("new file snapshot = %+v", snaps[2])
	}
	if snaps[3].PostState != sqlite.PostAbsent {
		t.Fatalf("deleted file snapshot = %+v", snaps[3])
	}

	ops := PlanRestore(snaps)
	if len(ops) != 3 || ops[0].Path != "dir/gone.txt" || ops[1].Path != "keep.txt" || len(ops[1].SnapshotIDs) != 2 ||
		ops[1].SHA256 != snaps[0].SHA256 || ops[1].ExpectSHA != snaps[1].PostSHA256 || strings.Join(ops[1].TurnIDs, ",") != "t1" {
		t.Fatalf("plan = %+v", ops)
	}

	// Check is a dry run.
	dry, err := s.Check(ctx, root, ops, false)
	if err != nil {
		t.Fatal(err)
	}
	if m := resultMap(dry); m["keep.txt"].Action != ActionRestored || m["sub/new.txt"].Action != ActionDeleted || read(t, root, "keep.txt") != "v2\n" {
		t.Fatalf("dry run = %+v", dry)
	}

	res, err := s.Restore(ctx, root, ops, false)
	if err != nil {
		t.Fatal(err)
	}
	m := resultMap(res)
	if m["keep.txt"].Action != ActionRestored || m["sub/new.txt"].Action != ActionDeleted || m["dir/gone.txt"].Action != ActionRestored {
		t.Fatalf("restore = %+v", res)
	}
	for _, r := range res {
		if !r.Applied() {
			t.Fatalf("%s not applied: %+v", r.Path, r)
		}
	}
	if read(t, root, "keep.txt") != "original\n" || read(t, root, "dir/gone.txt") != "to be deleted" {
		t.Fatal("content not restored")
	}
	if _, err := os.Stat(filepath.Join(root, "sub/new.txt")); !os.IsNotExist(err) {
		t.Fatalf("created file still there: %v", err)
	}
	if info, _ := os.Stat(filepath.Join(root, "keep.txt")); info.Mode().Perm() != 0o640 {
		t.Fatalf("mode = %v, want 0640", info.Mode().Perm())
	}
	// No temp files are left behind.
	entries, _ := os.ReadDir(root)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".sxh-restore-") {
			t.Fatalf("temp file left: %s", e.Name())
		}
	}
	// Restoring again is a no-op.
	again, _ := s.Restore(ctx, root, ops, false)
	for _, r := range again {
		if r.Action != ActionUnchanged {
			t.Fatalf("second restore of %s = %+v", r.Path, r)
		}
	}
}

func TestRestoreConflictAndForce(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	s := &Snapshotter{Blobs: newMemBlobs()}
	write(t, root, "a.txt", "before", 0o644)
	var snaps []*sqlite.FileSnapshot
	snaps = append(snaps, edit(t, s, root, "a.txt", "t1", func() { write(t, root, "a.txt", "agent", 0o644) }))
	snaps = append(snaps, edit(t, s, root, "b.txt", "t1", func() { write(t, root, "b.txt", "agent made", 0o644) }))
	snaps = append(snaps, edit(t, s, root, "c.txt", "t1", func() { write(t, root, "c.txt", "agent made", 0o644) }))
	// A crashed call: no post state was recorded.
	crashed := edit(t, s, root, "d.txt", "t1", func() { write(t, root, "d.txt", "half", 0o644) })
	crashed.PostState, crashed.PostSHA256 = sqlite.PostUnknown, ""
	snaps = append(snaps, crashed)

	// The user edits a.txt, edits b.txt and deletes c.txt afterwards.
	write(t, root, "a.txt", "user edit", 0o644)
	write(t, root, "b.txt", "user edit", 0o644)
	_ = os.Remove(filepath.Join(root, "c.txt"))

	ops := PlanRestore(snaps)
	res, err := s.Restore(ctx, root, ops, false)
	if err != nil {
		t.Fatal(err)
	}
	m := resultMap(res)
	if m["a.txt"].Action != ActionConflict || m["b.txt"].Action != ActionConflict || m["d.txt"].Action != ActionConflict {
		t.Fatalf("expected conflicts: %+v", res)
	}
	if m["a.txt"].Applied() || !strings.Contains(m["a.txt"].Reason, "changed since") || !strings.Contains(m["d.txt"].Reason, "unknown") {
		t.Fatalf("conflict reasons: %+v", res)
	}
	// c.txt did not exist before and is gone now: already at the pre-image.
	if m["c.txt"].Action != ActionUnchanged {
		t.Fatalf("c.txt = %+v", m["c.txt"])
	}
	if read(t, root, "a.txt") != "user edit" || read(t, root, "b.txt") != "user edit" || read(t, root, "d.txt") != "half" {
		t.Fatal("a conflicting file was modified without force")
	}

	forced, err := s.Restore(ctx, root, ops, true)
	if err != nil {
		t.Fatal(err)
	}
	fm := resultMap(forced)
	if fm["a.txt"].Action != ActionRestored || fm["b.txt"].Action != ActionDeleted || fm["d.txt"].Action != ActionDeleted {
		t.Fatalf("forced = %+v", forced)
	}
	if read(t, root, "a.txt") != "before" {
		t.Fatal("force did not restore a.txt")
	}
	if _, err := os.Stat(filepath.Join(root, "b.txt")); !os.IsNotExist(err) {
		t.Fatal("force did not delete b.txt")
	}
}

func TestCaptureSkipsAndLimits(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	blobs := newMemBlobs()
	s := &Snapshotter{Blobs: blobs, MaxFileBytes: 8}
	write(t, root, "big.bin", "123456789", 0o644)
	write(t, root, "ok.txt", "12345678", 0o644)
	if err := os.Mkdir(filepath.Join(root, "adir"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("ok.txt", filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	for rel, want := range map[string]string{"big.bin": SkipTooLarge, "adir": SkipNotRegular, "link": SkipSymlink, "ok.txt": ""} {
		pre, err := s.Capture(ctx, "ses_x", root, rel)
		if err != nil || pre.Skipped != want || !pre.Existed {
			t.Errorf("capture %s = %+v, %v; want skipped=%q", rel, pre, err, want)
		}
	}
	// Identical content is stored once.
	write(t, root, "copy.txt", "12345678", 0o644)
	p1, _ := s.Capture(ctx, "ses_x", root, "ok.txt")
	p2, _ := s.Capture(ctx, "ses_x", root, "copy.txt")
	if p1.ArtifactID == "" || p1.ArtifactID != p2.ArtifactID || len(blobs.byID) != 1 {
		t.Fatalf("dedup failed: %q %q (%d blobs)", p1.ArtifactID, p2.ArtifactID, len(blobs.byID))
	}
	blobs.fail = true
	write(t, root, "other.txt", "abc", 0o644)
	if pre, _ := s.Capture(ctx, "ses_x", root, "other.txt"); pre.Skipped != SkipStore {
		t.Fatalf("store failure = %+v", pre)
	}
	// A skipped pre-image is reported, never restored.
	res, _ := s.Restore(ctx, root, []RestoreOp{{Path: "big.bin", Existed: true, Skipped: SkipTooLarge}}, true)
	if res[0].Action != ActionSkipped || res[0].Applied() {
		t.Fatalf("skipped op = %+v", res[0])
	}
	if _, err := s.Capture(ctx, "ses_x", filepath.Join(root, "missing-root"), "x"); err == nil {
		t.Fatal("missing root must be an error")
	}
	if data, err := ReadFile(root, "ok.txt", 100); err != nil || string(data) != "12345678" {
		t.Fatalf("ReadFile = %q, %v", data, err)
	}
	if _, err := ReadFile(root, "ok.txt", 3); err == nil {
		t.Fatal("ReadFile must enforce the cap")
	}
	if _, err := ReadFile(root, "link", 100); err == nil {
		t.Fatal("ReadFile must refuse a symlink")
	}
}

// Restore must never write through a symlink that leaves the workspace,
// neither at the target nor in a parent directory.
func TestRestoreIsSymlinkSafe(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	outside := t.TempDir()
	write(t, outside, "victim.txt", "do not touch", 0o644)
	blobs := newMemBlobs()
	s := &Snapshotter{Blobs: blobs}
	id, _ := blobs.Put(ctx, "ses_x", []byte("restored"), "")
	sha := hashBytes([]byte("restored"))

	// 1. The target itself was replaced by a symlink to an outside file.
	if err := os.Symlink(filepath.Join(outside, "victim.txt"), filepath.Join(root, "t.txt")); err != nil {
		t.Fatal(err)
	}
	// 2. A parent directory was replaced by a symlink to an outside dir.
	if err := os.Symlink(outside, filepath.Join(root, "esc")); err != nil {
		t.Fatal(err)
	}
	ops := []RestoreOp{
		{Path: "t.txt", Existed: true, ArtifactID: id, SHA256: sha, Mode: 0o644, ExpectState: StateFile, ExpectSHA: "x"},
		{Path: "esc/victim.txt", Existed: true, ArtifactID: id, SHA256: sha, Mode: 0o644, ExpectState: StateFile, ExpectSHA: "x"},
		{Path: "esc/new.txt", Existed: false, ExpectState: StateFile, ExpectSHA: "x"},
	}
	for _, force := range []bool{false, true} {
		res, err := s.Restore(ctx, root, ops, force)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range res {
			if r.Action == ActionRestored || r.Action == ActionDeleted {
				t.Fatalf("force=%v: %s was applied through a symlink: %+v", force, r.Path, r)
			}
		}
		if read(t, outside, "victim.txt") != "do not touch" {
			t.Fatalf("force=%v: a file outside the workspace was modified", force)
		}
	}
	if st, _ := Probe(root, "t.txt"); st != StateOther {
		t.Fatalf("probe of a symlink = %q", st)
	}
	if st, _ := Probe(root, "esc/victim.txt"); st != StateOther {
		t.Fatalf("probe through an escaping symlink = %q", st)
	}
	if pre, _ := s.Capture(ctx, "ses_x", root, "esc/victim.txt"); pre.ArtifactID != "" || pre.Skipped == "" {
		t.Fatalf("capture through an escaping symlink = %+v", pre)
	}
}

func TestRestoreDetectsCorruptSnapshot(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	blobs := newMemBlobs()
	s := &Snapshotter{Blobs: blobs}
	write(t, root, "a.txt", "now", 0o644)
	id, _ := blobs.Put(ctx, "ses_x", []byte("stored"), "")
	_, nowSHA := Probe(root, "a.txt")
	res, _ := s.Restore(ctx, root, []RestoreOp{
		{Path: "a.txt", Existed: true, ArtifactID: id, SHA256: "not-the-hash", ExpectState: StateFile, ExpectSHA: nowSHA},
		{Path: "b.txt", Existed: true, ArtifactID: "art_missing", SHA256: "x", ExpectState: StateAbsent},
	}, false)
	if res[0].Action != ActionFailed || res[1].Action != ActionFailed || read(t, root, "a.txt") != "now" {
		t.Fatalf("corrupt snapshot results = %+v", res)
	}
	ctx2, cancel := context.WithCancel(ctx)
	cancel()
	res, _ = s.Restore(ctx2, root, []RestoreOp{{Path: "a.txt", Existed: false, ExpectState: StateFile, ExpectSHA: nowSHA}}, false)
	if res[0].Action != ActionFailed || read(t, root, "a.txt") != "now" {
		t.Fatalf("cancelled restore = %+v", res)
	}
}

func TestUnifiedDiff(t *testing.T) {
	before := "one\ntwo\nthree\nfour\nfive\nsix\nseven\neight\nnine\nten\n"
	after := "one\ntwo\n3\nfour\nfive\nsix\nseven\neight\nnine\nten\neleven\n"
	got := UnifiedDiff("f.txt", before, after, true, true, 1)
	want := "--- a/f.txt\n+++ b/f.txt\n@@ -2,3 +2,3 @@\n two\n-three\n+3\n four\n@@ -10 +10,2 @@\n ten\n+eleven\n"
	if got != want {
		t.Fatalf("diff =\n%s\nwant\n%s", got, want)
	}
	if UnifiedDiff("f.txt", before, before, true, true, 3) != "" {
		t.Fatal("equal texts must give an empty diff")
	}
	created := UnifiedDiff("n.txt", "", "a\nb", false, true, 3)
	if created != "--- /dev/null\n+++ b/n.txt\n@@ -0,0 +1,2 @@\n+a\n+b\n\\ No newline at end of file\n" {
		t.Fatalf("created diff =\n%s", created)
	}
	deleted := UnifiedDiff("n.txt", "a\n", "", true, false, 3)
	if deleted != "--- a/n.txt\n+++ /dev/null\n@@ -1 +0,0 @@\n-a\n" {
		t.Fatalf("deleted diff =\n%s", deleted)
	}
	// Applying the edit script reproduces the target for assorted inputs.
	cases := [][2]string{
		{"a\nb\nc\n", "c\nb\na\n"}, {"x\n", "x\ny\nz\n"}, {"a\nb\nc\nd\ne\n", "a\nc\ne\n"},
		{"same\n", "same\n"}, {"", "new\n"}, {"old\n", ""}, {"a\nb\na\nb\na\n", "b\na\nb\na\nb\n"},
	}
	for _, c := range cases {
		a, _ := splitLines(c[0])
		b, _ := splitLines(c[1])
		var rebuiltA, rebuiltB []string
		for _, op := range diffLines(a, b) {
			if op.kind != '+' {
				rebuiltA = append(rebuiltA, op.line)
			}
			if op.kind != '-' {
				rebuiltB = append(rebuiltB, op.line)
			}
		}
		if strings.Join(rebuiltA, "\n") != strings.Join(a, "\n") || strings.Join(rebuiltB, "\n") != strings.Join(b, "\n") {
			t.Errorf("edit script for %q -> %q is wrong", c[0], c[1])
		}
	}
}
