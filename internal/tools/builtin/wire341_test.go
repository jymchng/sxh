package builtin

import (
	"context"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/tools"
)

type timeoutRunner struct {
	stubRunner
	got *time.Duration
}

func (r timeoutRunner) StartBackground(ctx context.Context, req ShellRequest) (*BackgroundProcess, error) {
	*r.got = req.Timeout
	return r.stubRunner.StartBackground(ctx, req)
}

// Claude Code 2.1.341: in a session with a background time limit a
// longer `timeout` is cut to the max, and the result says so in
// backgroundTimeoutCutToMs; a timeout within the max leaves it out.
func TestBackgroundTimeoutCut341(t *testing.T) {
	ws, _ := testWorkspace(t)
	var got time.Duration
	sh := &executeShell{ws: ws, cfg: ShellConfig{Runner: timeoutRunner{got: &got}, BackgroundLimit: 10 * time.Minute, BackgroundMax: 2 * time.Hour}}
	cc := tools.CallContext{SessionID: "s1"}
	res, err := sh.startBackground(context.Background(), cc, shellArgs{Command: "true", RunInBackground: true, Timeout: 3 * 3600 * 1000})
	if err != nil || got != 2*time.Hour || res.Data["backgroundTimeoutCutToMs"] != int64(7200000) {
		t.Fatalf("cut: %v %v %+v", err, got, res.Data)
	}
	res, _ = sh.startBackground(context.Background(), cc, shellArgs{Command: "true", RunInBackground: true, Timeout: 60000})
	if _, ok := res.Data["backgroundTimeoutCutToMs"]; ok || got != time.Minute {
		t.Fatalf("within the max: %v %+v", got, res.Data)
	}
}
