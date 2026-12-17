package builtin

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/sxh-io/sxh/internal/tools"
)

// D348-20: a Read stopped while it reads leaves the file unread for the
// write guard (Claude Code 2.1.348), and puts back what an earlier read
// recorded.
func TestStoppedReadRecordsNothing(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "n.ipynb")
	if err := os.WriteFile(p, []byte(`{"cells":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	p = realPath(t, p)
	const sid = "ses_stopped_read"
	t.Cleanup(func() { ForgetFileReads(sid) })

	// Stopped before the bytes are recorded.
	ctx, cancel := context.WithCancel(tools.WithCall(context.Background(), tools.CallContext{SessionID: sid}))
	cancel()
	r := &reader{ctx: ctx, statePath: p}
	r.record([]byte(`{"cells":[]}`), 0, 0, false)
	r.undoIfStopped()
	if FileWasRead(sid, p) {
		t.Fatal("a stopped Read counted the file as read")
	}

	// Stopped after recording, before the result reached the model.
	ctx, cancel = context.WithCancel(tools.WithCall(context.Background(), tools.CallContext{SessionID: sid}))
	r = &reader{ctx: ctx, statePath: p}
	r.record([]byte(`{"cells":[]}`), 0, 0, false)
	if !FileWasRead(sid, p) {
		t.Fatal("a Read did not record the file")
	}
	cancel()
	r.undoIfStopped()
	if FileWasRead(sid, p) {
		t.Fatal("a Read stopped after recording still counts the file as read")
	}

	// An earlier, finished read survives a later stopped one.
	ctx = tools.WithCall(context.Background(), tools.CallContext{SessionID: sid})
	(&reader{ctx: ctx, statePath: p}).record([]byte(`{"cells":[]}`), 0, 0, false)
	ctx2, cancel2 := context.WithCancel(ctx)
	r = &reader{ctx: ctx2, statePath: p}
	r.record([]byte(`{"cells":[]}`), 0, 0, false)
	cancel2()
	r.undoIfStopped()
	if !FileWasRead(sid, p) {
		t.Fatal("a stopped Read erased an earlier finished read")
	}
}
