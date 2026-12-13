package history

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/storage/sqlite"
)

type mapBlobs map[string][]byte

func (b mapBlobs) Put(_ context.Context, _ string, data []byte, _ string) (string, error) {
	return "", errors.New("read only")
}

func (b mapBlobs) Get(_ context.Context, id string) ([]byte, error) {
	d, ok := b[id]
	if !ok {
		return nil, errors.New("no blob " + id)
	}
	return d, nil
}

// TestRestoreStats: what restoring the code to a checkpoint would change
// now, for Claude Code's rewind counts (`N files changed +A -R`, `, can't
// restore N more`): the files now against their first pre-image at or
// after the checkpoint's turn.
func TestRestoreStats(t *testing.T) {
	root := t.TempDir()
	write := func(name, text string) {
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("a.txt", "one\ntwo\nthree\nfour\n") // was "one\ntwo\n" before t1, "one\ntwo\nthree\n" before t2
	write("new.txt", "x\ny\n")                // created in t2
	write("same.txt", "kept\n")               // touched in t2, back to its pre-image
	blobs := mapBlobs{"a1": []byte("one\ntwo\n"), "a2": []byte("one\ntwo\nthree\n"), "s": []byte("kept\n"), "gone": []byte("1\n2\n3\n")}
	m := &Module{snap: &Snapshotter{Blobs: blobs}}
	snaps := []*sqlite.FileSnapshot{
		{ID: "1", TurnID: "t1", Path: "a.txt", Existed: true, ArtifactID: "a1"},
		{ID: "2", TurnID: "t2", Path: "a.txt", Existed: true, ArtifactID: "a2"},
		{ID: "3", TurnID: "t2", Path: "new.txt"},
		{ID: "4", TurnID: "t2", Path: "same.txt", Existed: true, ArtifactID: "s"},
		{ID: "5", TurnID: "t2", Path: "big.bin", Skipped: SkipTooLarge},
		{ID: "6", TurnID: "t3", Path: "gone.txt", Existed: true, ArtifactID: "gone"}, // deleted since
	}
	cps := []Checkpoint{{TurnID: "t0"}, {TurnID: "t1"}, {TurnID: "t2"}, {TurnID: "t3"}}
	m.restoreStats(context.Background(), root, cps, snaps)
	check := func(i int, files string, added, removed, bad int) {
		t.Helper()
		r := cps[i].Restore
		if r == nil || strings.Join(r.Files, ",") != files || r.Added != added || r.Removed != removed || r.Unrestorable != bad || r.Unknown {
			t.Fatalf("checkpoint %d: %+v", i, r)
		}
	}
	check(3, "gone.txt", 0, 3, 0)
	check(2, "a.txt,gone.txt,new.txt", 1+2, 3, 1)
	check(1, "a.txt,gone.txt,new.txt", 2+2, 3, 1) // the older pre-image of a.txt
	check(0, "a.txt,gone.txt,new.txt", 2+2, 3, 1)

	// A pre-image that cannot be read: the counts are not complete.
	delete(blobs, "gone")
	cps = []Checkpoint{{TurnID: "t3"}}
	m.restoreStats(context.Background(), root, cps, snaps)
	if r := cps[0].Restore; r == nil || !r.Unknown || len(r.Files) != 0 {
		t.Fatalf("unreadable pre-image: %+v", r)
	}
}
