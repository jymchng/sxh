package main

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
)

type rewindFakeLink struct {
	daemonlink.Link
	files string
}

func (f *rewindFakeLink) Attach(context.Context, string, daemonlink.Role) (state.Snapshot, error) {
	return state.Snapshot{}, nil
}

func (f *rewindFakeLink) Call(_ context.Context, _ string, _, out any) error {
	return json.Unmarshal([]byte(`{"files":`+f.files+`}`), out)
}

// D347-19 (live 2.1.351): --rewind-files that restores no file fails
// with Claude Code's error and exit 1; otherwise it prints Claude
// Code's line.
func TestRewindFilesNothingRestored(t *testing.T) {
	o := &options{}
	o.rewindFiles = "trn_1"
	var out, errw bytes.Buffer
	l := &rewindFakeLink{files: `[{"path":"w.txt","action":"failed","reason":"read-only"}]`}
	if code, done := applyResumeAt(context.Background(), l, daemonlink.Capabilities{}, "s", o, &out, &errw); code != exitError || !done ||
		errw.String() != "Error: Failed to rewind: No files were restored: 1 file failed (backup missing, or the file could not be updated)\n" || out.Len() != 0 {
		t.Fatalf("%d %v %q %q", code, done, out.String(), errw.String())
	}
	out.Reset()
	errw.Reset()
	l.files = `[]`
	if code, _ := applyResumeAt(context.Background(), l, daemonlink.Capabilities{}, "s", o, &out, &errw); code != exitOK || out.String() != "Files rewound to state at message trn_1\n" {
		t.Fatalf("%d %q %q", code, out.String(), errw.String())
	}
	if got := rewindNothingRestored(2, 0); got != "Error: Failed to rewind: No files were restored: 2 files failed (backup missing, or the file could not be updated)" {
		t.Fatal(got)
	}
	// Claude Code 2.1.351 (live, file-history unwritable at the edit).
	out.Reset()
	errw.Reset()
	l.files = `[{"path":"a.txt","action":"skipped","reason":"no snapshot was kept: store"}]`
	if code, _ := applyResumeAt(context.Background(), l, daemonlink.Capabilities{}, "s", o, &out, &errw); code != exitError ||
		errw.String() != "Error: Failed to rewind: No files were restored: 1 file left unchanged because a backup failed. Run with --debug for the paths.\n" {
		t.Fatalf("%d %q %q", code, out.String(), errw.String())
	}
}
