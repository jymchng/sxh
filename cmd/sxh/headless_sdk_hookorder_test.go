package main

import (
	"bytes"
	"context"
	"io"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// TestSDKHookCallbackFollowsItsCall: the host is asked about a call by a
// PreToolUse callback only after the call's own line was written
// (Claude Code 2.1.358, live, parity run sdk/hookfail); a subagent's
// call, whose line comes later, is asked about at once.
func TestSDKHookCallbackFollowsItsCall(t *testing.T) {
	out := &syncBuffer{}
	c := newSDKCtl(headlessRun{out: out, errw: io.Discard}, true, false, nil)
	c.out, c.errw = out, io.Discard
	c.hooks = &sdkHooks{ids: map[string]bool{"hk": true}, block: map[string]bool{}, display: map[string]map[string]any{}}
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	defer wg.Wait()
	defer cancel()
	ask := func(body string) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c.serveHook(httptest.NewRecorder(), httptest.NewRequest("POST", "/", strings.NewReader(body)).WithContext(ctx), "hk")
		}()
	}
	written := func(what string, within time.Duration) bool {
		for end := time.Now().Add(within); ; time.Sleep(5 * time.Millisecond) {
			if strings.Contains(out.String(), what) {
				return true
			}
			if time.Now().After(end) {
				return false
			}
		}
	}
	ask(`{"hook_event_name":"PreToolUse","tool_use_id":"call_sub","agent_id":"a1"}`)
	if !written("call_sub", callLineWait/2) {
		t.Error("the callback of a subagent's call waited")
	}
	ask(`{"hook_event_name":"PreToolUse","tool_use_id":"call_main"}`)
	if written("call_main", 200*time.Millisecond) {
		t.Fatalf("the host was asked before the call's line was written: %s", out)
	}
	c.noteCall("call_main")
	if !written("call_main", 10*time.Second) {
		t.Errorf("the host was not asked: %s", out)
	}
	c.noteCall("call_main") // a line written again does no harm
}
