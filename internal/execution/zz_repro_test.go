package execution

import (
	"context"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestZZRepro(t *testing.T) {
	shell := os.Getenv("REPRO_SHELL")
	script := os.Getenv("REPRO_SCRIPT")
	for i := 0; i < 60; i++ {
		var mu sync.Mutex
		var all strings.Builder
		term := make(chan *PTY, 1)
		sent := false
		var p *PTY
		done := make(chan PTYResult, 1)
		start := time.Now()
		go func() {
			res, _ := RunPTY(context.Background(), shell, []string{"-c", script}, PTYOptions{Timeout: 8 * time.Second,
				OnStart: func(x *PTY) { term <- x },
				OnOutput: func(b []byte) {
					mu.Lock()
					defer mu.Unlock()
					all.Write(b)
					if !sent && strings.Contains(all.String(), "up") {
						if p == nil {
							p = <-term
						}
						sent = true
						_, _ = p.Write([]byte{3})
					}
				}})
			done <- res
		}()
		res := <-done
		if res.Signal != "INT" {
			t.Errorf("run %d: exit %d signal %q timedout %v after %s out %q", i, res.ExitCode, res.Signal, res.TimedOut, time.Since(start), res.Stdout)
		}
	}
}
