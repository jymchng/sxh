// Package ghproc runs the GitHub CLI without stopping it midway.
//
// gh 2.103 and later renews its token while it runs; a gh process killed
// at that moment can leave the person signed out of gh. Claude Code
// 2.1.348: "Fixed Claude Code signing you out of the GitHub CLI (gh
// 2.103+) by stopping a gh call while it renewed your token". So when the
// caller stops waiting (its context ends), the gh process is left to
// finish on its own; only one that is still running after Grace gets
// SIGTERM, never SIGKILL.
package ghproc

import (
	"bytes"
	"context"
	"os/exec"
	"syscall"
	"time"
)

// Grace is how long a gh process the caller stopped waiting for may run
// before it is asked to stop.
var Grace = 5 * time.Minute

// Output starts cmd (a gh command whose Stdout and Stderr are not set)
// and waits for it or for ctx. When ctx ends first it returns ctx's
// error at once, without output, and gh goes on in the background. The
// command must not be built with exec.CommandContext.
func Output(ctx context.Context, cmd *exec.Cmd) (stdout, stderr []byte, err error) {
	var so, se bytes.Buffer
	cmd.Stdout, cmd.Stderr = &so, &se
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, nil, err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		return so.Bytes(), se.Bytes(), err
	case <-ctx.Done():
		go func() {
			t := time.NewTimer(Grace)
			defer t.Stop()
			select {
			case <-done:
			case <-t.C:
				_ = cmd.Process.Signal(syscall.SIGTERM)
				<-done
			}
		}()
		return nil, nil, ctx.Err()
	}
}
