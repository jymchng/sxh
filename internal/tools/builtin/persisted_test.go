package builtin

import (
	"strconv"
	"strings"
	"testing"
	"time"
)

// Claude Code's byte formatter (TOOL-30).
func TestFormatFileSize(t *testing.T) {
	for n, want := range map[int64]string{0: "0 bytes", 1023: "1023 bytes", 1024: "1KB", 108851: "106.3KB", 1 << 20: "1MB", 1536 << 20: "1.5GB"} {
		if got := formatFileSize(n); got != want {
			t.Errorf("%d: %q, want %q", n, got, want)
		}
	}
}

// The <persisted-output> block (Claude Code 2.1.339, parity harness
// longoutput/bash): path, a blank line, the first 2000 characters cut at
// a line end, "...", and angle brackets escaped with a note (TOOL-30).
func TestPersistedOutput(t *testing.T) {
	var b strings.Builder
	for i := 1; i <= 30000; i++ {
		b.WriteString(strconv.Itoa(i) + "\n")
	}
	all := b.String()
	got := persistedOutput(int64(len(all)), "/tmp/o.log", all[:5000], all[len(all)-5000:])
	want := "<persisted-output>\nOutput too large (164.9KB). Full output saved to: /tmp/o.log\n\nPreview (first 2KB):\n" +
		strings.TrimSuffix(all[:2000], "\n") + "\n...\n</persisted-output>"
	if got != want {
		t.Fatalf("block:\n%s", got)
	}
	if strings.Contains(got, "added by sxh") {
		t.Fatal("escape note without brackets")
	}
	esc := persistedOutput(10000, "/tmp/o.log", "<tag>"+strings.Repeat("a", 3000)+"</persisted-output>", "")
	if strings.Count(esc, "</persisted-output>") != 1 || !strings.Contains(esc, "<\\tag\\>") || !strings.Contains(esc, "added by sxh") {
		t.Fatalf("escaping:\n%s", esc)
	}
}

// The call aliases are Claude Code's legacy names of its tools.
func TestClaudeCodeLegacyAliases(t *testing.T) {
	for name, target := range map[string]string{"Task": "Agent", "KillShell": "TaskStop", "KillBash": "TaskStop", "ListPeers": "ListAgents"} {
		if a, ok := claudeCodeAliases[name]; !ok || a.Target != target {
			t.Errorf("alias %s = %+v, want %s", name, a, target)
		}
	}
}

// background texts (TOOL-31).
func TestBackgroundTexts(t *testing.T) {
	bg := &BackgroundProcess{ID: "prc_1", LogPath: "/d/prc_1.log"}
	// Claude Code 2.1.337, interactive session (BG-33): the model is
	// told to trust the notification and not to poll or sleep.
	if got := backgroundStartText(bg, false); got != "Command running in background with ID: prc_1. Output is being written to: /d/prc_1.log. You will be notified when it completes \u2014 do not poll that file or sleep while waiting. Read the file only if the user asks for progress, or if you need a line it prints before you can go on, such as a server's ready line or port." {
		t.Fatal(got)
	}
	// Claude Code 2.1.351 in -p (parity harness bgbash, 2026-12-17).
	if got := backgroundStartText(bg, true); got != "Command running in background with ID: prc_1. Output is being written to: /d/prc_1.log. You will be notified when it completes. To check interim output, use Read on that file path." {
		t.Fatal(got)
	}
	if got := backgroundStartText(&BackgroundProcess{ID: "prc_9"}, false); !strings.Contains(got, "You will be notified when it completes \u2014 do not poll it or sleep while waiting.") || strings.Contains(got, "To check interim output") {
		t.Fatal(got)
	}
	if got := backgroundedText(bg, ""); got != "Command was manually backgrounded by user with ID: prc_1. Output is being written to: /d/prc_1.log." {
		t.Fatal(got)
	}
	// Moved for a message the user sent now (Claude Code 2.1.337, live).
	msg := &BackgroundProcess{ID: "prc_3", LogPath: "/d/l", ForMessage: true}
	if got := backgroundedText(msg, ""); got != "Command was moved to the background (ID: prc_3) so that a message that arrived while it was running can reach you; it was not interrupted. Output is being written to: /d/l. You will be notified when it completes. Until then it has not finished, whatever its output shows, so do not start a step that needs its result. It is running now: do not start a second copy while it runs. To check interim output, use Read on that file path." {
		t.Fatal(got)
	}
	if got := backgroundCwdHint("cd /tmp && make", "/w"); got != "\nSession cwd remains /w; directory changes made by the backgrounded command do not apply to subsequent commands." {
		t.Fatal(got)
	}
	if got := backgroundCwdHint("make -C /tmp; echo cd", "/w"); got != "" {
		t.Fatal(got)
	}
	auto := &BackgroundProcess{ID: "prc_2", LogPath: "/d/l", Auto: true, After: 1500 * 1e6, Timeout: 120 * 1e9}
	if got := backgroundedText(&BackgroundProcess{ID: "prc_4", LogPath: "/d/l", Auto: true, Timeout: 5 * time.Millisecond}, ""); !strings.HasPrefix(got, "Command did not complete within its 1s timeout and was moved to the background (ID: prc_4).") {
		t.Fatalf("a timeout of 5 ms: %q", got)
	}
	if got := backgroundedText(auto, "so far"); !strings.HasPrefix(got, "so far\nCommand was moved to the background (ID: prc_2) after running for 2s. Output is being written to: /d/l. You will be notified") ||
		strings.Contains(got, "No output had been read") || strings.Contains(got, "TaskStop") {
		t.Fatal(got)
	}
}
