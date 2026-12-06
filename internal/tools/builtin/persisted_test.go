package builtin

import (
	"encoding/json"
	"strings"
	"testing"
)

// Claude Code's byte formatter (TOOL-30).
func TestFormatFileSize(t *testing.T) {
	for n, want := range map[int64]string{0: "0 bytes", 1023: "1023 bytes", 1024: "1KB", 108851: "106.3KB", 1 << 20: "1MB", 1536 << 20: "1.5GB"} {
		if got := formatFileSize(n); got != want {
			t.Errorf("%d: %q, want %q", n, got, want)
		}
	}
}

// The <persisted-output> block: path, 500 characters of the start cut
// at a line end, 1500 of the end, the omitted size, and angle brackets
// escaped with a note (TOOL-30).
func TestPersistedOutput(t *testing.T) {
	var lines []string
	for i := 0; i < 2000; i++ {
		lines = append(lines, strings.Repeat("x", 20))
	}
	all := strings.Join(lines, "\n") + "\n"
	got := persistedOutput(int64(len(all)), "/tmp/o.log", all[:5000], all[len(all)-5000:])
	if !strings.HasPrefix(got, "<persisted-output>\nOutput too large (41KB). Full output saved to: /tmp/o.log\nPreview (start and end):\n") ||
		!strings.HasSuffix(got, "\n</persisted-output>") || !strings.Contains(got, " omitted …]\n") {
		t.Fatalf("block:\n%s", got)
	}
	body := strings.SplitN(got, "Preview (start and end):\n", 2)[1]
	start := strings.SplitN(body, "\n[… ", 2)[0]
	if len(start) > 500 || len(start) < 250 || strings.HasSuffix(start, "x\nx") {
		t.Fatalf("start is %d chars", len(start))
	}
	if strings.Contains(got, "added by sxh") {
		t.Fatal("escape note without brackets")
	}
	esc := persistedOutput(10000, "/tmp/o.log", "<tag>"+strings.Repeat("a", 3000), strings.Repeat("b", 3000)+"</persisted-output>")
	if strings.Count(esc, "</persisted-output>") != 1 || !strings.Contains(esc, "<\\tag\\>") || !strings.Contains(esc, "added by sxh") {
		t.Fatalf("escaping:\n%s", esc)
	}
}

// The Claude Code call aliases added by the tool audit map their input
// (TOOL-38..40).
func TestScheduleWakeupAliasInput(t *testing.T) {
	got := scheduleWakeupInput(json.RawMessage(`{"delaySeconds":120,"prompt":"p","reason":"r","noop":false}`))
	if string(got) != `{"delay_seconds":120,"prompt":"p"}` {
		t.Fatalf("%s", got)
	}
	for _, name := range []string{"Bash", "TodoWrite", "AskUserQuestion", "EnterPlanMode", "Agent", "Task", "SendMessage", "Skill", "Monitor", "CronCreate", "ScheduleWakeup"} {
		if _, ok := claudeCodeAliases[name]; !ok {
			t.Errorf("no alias %s", name)
		}
	}
}

// background texts (TOOL-31).
func TestBackgroundTexts(t *testing.T) {
	bg := &BackgroundProcess{ID: "prc_1", LogPath: "/d/prc_1.log"}
	if got := backgroundStartText(bg); got != "Command running in background with ID: prc_1. Output is being written to: /d/prc_1.log. You will be notified when it completes. To check interim output, use read_file on that file path." {
		t.Fatal(got)
	}
	if got := backgroundedText(bg, ""); got != "Command was manually backgrounded by user with ID: prc_1. Output is being written to: /d/prc_1.log." {
		t.Fatal(got)
	}
	auto := &BackgroundProcess{ID: "prc_2", LogPath: "/d/l", Auto: true, After: 1500 * 1e6, Timeout: 120 * 1e9}
	if got := backgroundedText(auto, "so far"); !strings.HasPrefix(got, "so far\nCommand was moved to the background (ID: prc_2) after running for 2s. Output is being written to: /d/l. You will be notified") ||
		strings.Contains(got, "No output had been read") || !strings.Contains(got, "stop it with process_stop") {
		t.Fatal(got)
	}
}
