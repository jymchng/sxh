package application

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Claude Code 2.1.336's handling of large "!" output
// (docs/cc-parity/midturn-queue.md §7).

func TestFormatFileSizeAsClaudeCode(t *testing.T) {
	for n, want := range map[int64]string{
		0: "0 bytes", 1023: "1023 bytes", 1024: "1KB", 2000: "2KB", 46893: "45.8KB", 108894: "106.3KB",
		1048524: "1023.9KB", 1048550: "1MB", 1 << 20: "1MB", 1 << 30: "1GB",
	} {
		if got := formatFileSize(n); got != want {
			t.Errorf("formatFileSize(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestPersistPreviewCutsAtLineEnd(t *testing.T) {
	var b strings.Builder
	for i := 1; i <= 20000; i++ {
		b.WriteString(strconv.Itoa(i) + "\n")
	}
	p, more := persistPreview(strings.TrimRight(b.String(), "\n"))
	// Live Claude Code 2.1.336 (`! seq 1 20000`): the preview ends at 527.
	if !more || !strings.HasPrefix(p, "1\n2\n") || !strings.HasSuffix(p, "\n526\n527") {
		t.Fatalf("preview (%v) ends %q", more, p[max(len(p)-20, 0):])
	}
	// No line end in the second half: cut at 2000 characters.
	long := strings.Repeat("x", 5000)
	if p, more := persistPreview(long); !more || len(p) != 2000 {
		t.Fatalf("long line preview: %d %v", len(p), more)
	}
	if p, more := persistPreview("short"); more || p != "short" {
		t.Fatalf("short: %q %v", p, more)
	}
	// UTF-16 units: an astral character counts two.
	if got := utf16Len("a😀b"); got != 4 {
		t.Fatalf("utf16Len = %d", got)
	}
	if got := utf16Prefix("😀😀😀", 3); got != "😀" {
		t.Fatalf("utf16Prefix = %q", got)
	}
}

func TestPersistedOutputTextMatchesClaudeCode(t *testing.T) {
	c := shellContent{Stdout: "1\n2", PreviewMore: true, OutputFile: "/p/shl_1.txt", OutputSize: 108893}
	want := "<persisted-output>\nOutput too large (106.3KB). Full output saved to: /p/shl_1.txt\n\nPreview (first 2KB):\n1\n2\n...\n</persisted-output>"
	if got := persistedOutputText(c); got != want {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
	// Angle brackets are escaped and the note follows (live capture).
	c.Stdout = "<a>1</a> x>y"
	want = "<persisted-output>\nOutput too large (106.3KB). Full output saved to: /p/shl_1.txt\n\nPreview (first 2KB):\n<\\a\\>1<\\/a\\> x\\>y\n...\n" +
		"The backslash after each opening angle bracket and before each closing one in this preview was added by Claude Code; it is not in the output or the saved file.\n</persisted-output>"
	if got := persistedOutputText(c); got != want {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
	c.Stdout, c.OutputCut = "x", 1<<30
	if got := persistedOutputText(c); !strings.Contains(got, "Output exceeded the 1GB persist limit; only the first 1GB were saved to: /p/shl_1.txt\n") {
		t.Fatalf("cut: %q", got)
	}
}

func TestBackgroundTextMatchesClaudeCode(t *testing.T) {
	if got, want := backgroundText(shellBgUser, "prc_1", "/l/prc_1.log", 2*time.Minute, "ignored"),
		"Command was manually backgrounded by user with ID: prc_1. Output is being written to: /l/prc_1.log."; got != want {
		t.Fatalf("user: %q", got)
	}
	got := backgroundText(shellBgTimeout, "prc_2", "/l/prc_2.log", 2*time.Minute, "START\n")
	want := "START\nCommand did not complete within its 120s timeout and was moved to the background (ID: prc_2). Output is being written to: /l/prc_2.log. You will be notified when it completes. It is running now: do not start a second copy while it runs. If it is no longer needed, stop it with process_stop. To check interim output, use read_file on that file path."
	if got != want {
		t.Fatalf("timeout:\n got %q\nwant %q", got, want)
	}
	if got := backgroundText(shellBgTimeout, "prc_3", "/l", 2*time.Minute, ""); !strings.Contains(got, "process_stop. No output had been read from it when it was moved. A program that buffers its output, or a pipe into one such as tail, can keep the output file empty until the command finishes. To check interim output") {
		t.Fatalf("quiet timeout: %q", got)
	}
}

func TestOutputSpillSavesWholeOutput(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sub", "shl_x.txt")
	o := newOutputSpill(path)
	o.write([]byte("small\n"))
	if _, _, ok := o.saved(); ok {
		t.Fatal("a small output was saved")
	}
	o = newOutputSpill(path)
	var all strings.Builder
	for i := 0; i < 5000; i++ {
		line := "line " + strconv.Itoa(i) + " é😀\n"
		all.WriteString(line)
		b := []byte(line)
		// Split inside the multi-byte characters.
		o.write(b[:len(b)-3])
		o.write(b[len(b)-3:])
	}
	if got, want := o.size(), int64(utf16Len(strings.TrimRight(all.String(), "\n"))); got != want {
		t.Fatalf("size %d, want %d", got, want)
	}
	p, cut, ok := o.saved()
	if !ok || p != path || cut != 0 {
		t.Fatalf("saved %q %d %v", p, cut, ok)
	}
	if data, _ := os.ReadFile(path); string(data) != all.String() {
		t.Fatalf("file holds %d bytes, want %d", len(data), all.Len())
	}
	o = newOutputSpill(filepath.Join(dir, "gone.txt"))
	o.write([]byte(strings.Repeat("y", 40000)))
	o.discard()
	if _, err := os.Stat(filepath.Join(dir, "gone.txt")); !os.IsNotExist(err) {
		t.Fatalf("discarded file left: %v", err)
	}
}

func TestFailedShellOutputIsCut(t *testing.T) {
	long := strings.Repeat("0123456789", 4000)
	stdout, stderr := userShellStreams(long, "", 1)
	if stdout != "" || stderr != long[:bashOutputMaxChars] {
		t.Fatalf("failed output: %d/%d chars", len(stdout), len(stderr))
	}
	if s := UserShellText(shellContent{Stdout: long, ExitCode: 1}); strings.Contains(s, "bash-note") || strings.Contains(s, "truncated") {
		t.Fatalf("a note was added: %q", s[len(s)-80:])
	}
	if s := UserShellText(shellContent{Stdout: "x", ExitCode: -1, TimedOut: true}); s != "<bash-stdout></bash-stdout><bash-stderr>x</bash-stderr>" {
		t.Fatalf("timed out: %q", s)
	}
}
