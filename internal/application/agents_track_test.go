package application

import (
	"context"
	"sync"
	"testing"
	"time"
)

// Work may start while Close waits for the module's goroutines: it is
// either waited for or not started (a WaitGroup race in ci, v0.1.131).
func TestTrackWhileClosing(t *testing.T) {
	for i := 0; i < 200; i++ {
		m := &AgentsModule{}
		m.ctx, m.cancel = context.WithCancel(context.Background())
		var starters sync.WaitGroup
		for j := 0; j < 4; j++ {
			starters.Add(1)
			go func() {
				defer starters.Done()
				if m.track() {
					go func() { defer m.wg.Done(); <-m.ctx.Done() }()
				}
			}()
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		if err := m.Close(ctx); err != nil || ctx.Err() != nil {
			t.Fatalf("close: %v, %v", err, ctx.Err())
		}
		cancel()
		starters.Wait()
		if m.track() {
			t.Fatal("work counted after Close")
		}
	}
}
