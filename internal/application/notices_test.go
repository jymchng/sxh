package application

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/runtime/agent"
)

// CACHE-12: Claude Code's environment, model and date texts.
func TestNoticeTexts(t *testing.T) {
	ws := t.TempDir()
	env := EnvironmentText(ws, []string{"/extra"}, "bash")
	if !strings.HasPrefix(env, " - Primary working directory: "+ws+"\n - Is a git repository: false\n - Additional working directories:\n  - /extra\n - Platform: "+runtime.GOOS) {
		t.Fatalf("environment = %q", env)
	}
	if err := os.Mkdir(filepath.Join(ws, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(ws, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(EnvironmentText(sub, nil, "bash"), " - Is a git repository: true\n") {
		t.Fatal("git repository not found from a subdirectory")
	}

	info := agent.TurnInfo{Model: "gpt-6-luna"}
	if text, state, _ := modelNotice(context.Background(), info, ""); text != "You are powered by the model gpt-6-luna." || state != "gpt-6-luna" {
		t.Fatalf("model = %q %q", text, state)
	}
	if text, _, _ := modelNotice(context.Background(), info, "gpt-6-luna"); text != "" {
		t.Fatalf("unchanged model announced: %q", text)
	}

	defer func(f func() time.Time) { noticeNow = f }(noticeNow)
	noticeNow = func() time.Time { return time.Date(2026, 12, 7, 23, 0, 0, 0, time.Local) }
	if text, state, _ := dateNotice(context.Background(), info, ""); text != "Today's date is 2026-12-07." || state != "2026-12-07" {
		t.Fatalf("date = %q %q", text, state)
	}
	if text, _, _ := dateNotice(context.Background(), info, "2026-12-07"); text != "" {
		t.Fatalf("same day announced: %q", text)
	}
	noticeNow = func() time.Time { return time.Date(2026, 12, 8, 0, 1, 0, 0, time.Local) }
	if text, _, _ := dateNotice(context.Background(), info, "2026-12-07"); text != "The date has changed. Today's date is now 2026-12-08. No need to announce the new date — the user's own clock shows it." {
		t.Fatalf("date change = %q", text)
	}
}
