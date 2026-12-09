package sandbox

import (
	"strings"
	"testing"
)

func TestParseLogEntry(t *testing.T) {
	msg := logMessage("abc123", "sfx9")
	for _, c := range []struct{ entry, line, tag string }{
		{"2026-12-09 10:00:00.000 E  kernel[0:1a2b] (Sandbox) Sandbox: sh(4242) deny(1) file-write-create /Users/u/out.txt\n" + msg,
			"sh(4242) deny(1) file-write-create /Users/u/out.txt", "abc123"},
		{"2026-12-09 10:00:00.000 E  kernel[0:1a2b] (Sandbox) Sandbox: curl(7) deny(1) network-outbound*:443 " + msg,
			"curl(7) deny(1) network-outbound*:443", "abc123"},
		{"kernel (Sandbox) Sandbox: mDNSResponder(1) deny(1) mach-lookup x\n" + msg, "", ""},
		{"kernel (Sandbox) Sandbox: sh(1) deny(1) mach-lookup com.apple.diagnosticd\n" + msg, "", ""},
		{"Filtering the log data using ...", "", ""},
	} {
		if line, tag := ParseLogEntry(c.entry); line != c.line || tag != c.tag {
			t.Errorf("ParseLogEntry(%q) = %q, %q; want %q, %q", c.entry, line, tag, c.line, c.tag)
		}
	}
	var got []string
	readLogEntries(strings.NewReader("Filtering the log data\nk (Sandbox) Sandbox: sh(1) deny(1) file-write-unlink /a\n"+msg+
		"\nk (Sandbox) Sandbox: sh(2) deny(1) file-write-create /b\n"+msg+"\n"), func(line, tag string) { got = append(got, tag+" "+line) })
	if strings.Join(got, "|") != "abc123 sh(1) deny(1) file-write-unlink /a|abc123 sh(2) deny(1) file-write-create /b" {
		t.Fatalf("entries = %q", got)
	}
}

// Every deny rule of an observed run's profile carries the run's message.
func TestProfileDenyMessages(t *testing.T) {
	p := profile(Spec{WriteDirs: []string{"/w"}, HideDirs: []string{"/h"}, ObserveTag: "run1", ObserveLog: "sfx"})
	n := 0
	for _, l := range strings.Split(p, "\n") {
		if strings.HasPrefix(l, "(deny ") {
			n++
			if !strings.HasSuffix(l, ` (with message "SXHRUN_run1_END_sfx"))`) {
				t.Errorf("deny rule without the message: %s", l)
			}
		}
	}
	if n < 3 {
		t.Fatalf("profile:\n%s", p)
	}
	if strings.Contains(profile(Spec{WriteDirs: []string{"/w"}}), "with message") {
		t.Fatal("an unobserved profile carries a message")
	}
}
