package ccprompt

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// sandboxCapture reads a section Claude Code 2.1.351 sent (testdata
// copies of docs/cc-parity/captures/cc-2.1.351/sandbox/section-*.txt)
// and the Sandbox that describes the same session.
func sandboxCapture(t *testing.T, name string) (string, Sandbox) {
	t.Helper()
	b, err := os.ReadFile("testdata/sandbox/section-" + name + ".txt")
	if err != nil {
		t.Fatal(err)
	}
	text := string(b)
	s := Sandbox{
		Credentials: []string{"SSH", "AWS", "Google Cloud", "Azure", "Okta", "Vault", "Terraform", "GnuPG", "sxh sign-in tokens"},
		AllowEscape: true, PerCommandHosts: true,
	}
	// A list the capture cut ("... and 137 more (truncated for prompt
	// size)") gets that many more entries, which the section cuts again.
	more := regexp.MustCompile(`^\.\.\. and (\d+) more \(truncated for prompt size\)$`)
	full := func(l []string) []string {
		if n := len(l); n > 0 {
			if m := more.FindStringSubmatch(l[n-1]); m != nil {
				k, _ := strconv.Atoi(m[1])
				l = l[:n-1]
				for i := 0; i < k; i++ {
					l = append(l, fmt.Sprintf("/more/%d", i))
				}
			}
		}
		return l
	}
	if m := regexp.MustCompile(`(?m)^Filesystem: (\{.*\})$`).FindStringSubmatch(text); m != nil {
		var fs struct {
			Read struct {
				DenyOnly        []string `json:"denyOnly"`
				AllowWithinDeny []string `json:"allowWithinDeny"`
			} `json:"read"`
			Write struct {
				AllowOnly       []string `json:"allowOnly"`
				DenyWithinAllow []string `json:"denyWithinAllow"`
			} `json:"write"`
		}
		if err := json.Unmarshal([]byte(m[1]), &fs); err != nil {
			t.Fatal(err)
		}
		s.ReadDeny, s.ReadAllow = full(fs.Read.DenyOnly), fs.Read.AllowWithinDeny
		s.WriteAllow, s.WriteDeny = full(fs.Write.AllowOnly), full(fs.Write.DenyWithinAllow)
	} else if m := regexp.MustCompile(`not enforced here: (\[.*?\])\. Leave`).FindStringSubmatch(text); m != nil {
		s.FSDisabled = true
		if err := json.Unmarshal([]byte(m[1]), &s.ReadDeny); err != nil {
			t.Fatal(err)
		}
	} else {
		t.Fatal("no Filesystem line in the capture")
	}
	// sxh names itself and its own settings folder.
	text = strings.Replace(Brand(text), "`.claude/settings.json`", "`.sxh/settings.json`", 1)
	return strings.TrimRight(text, "\n"), s
}

// TestSandboxSection: the section is Claude Code 2.1.351's, variant by
// variant (PERM-17, TOOL-87).
func TestSandboxSection(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*Sandbox)
	}{
		{"base", func(*Sandbox) {}},
		{"noescape", func(s *Sandbox) { s.AllowEscape = false }},
		{"strictnet", func(s *Sandbox) { s.PerCommandHosts = false }},
		{"credsnone", func(s *Sandbox) { s.Credentials = nil }},
		{"fsdisabled", func(*Sandbox) {}},
		{"denied", func(s *Sandbox) { s.DeniedHosts = []string{"bad.example"} }},
		{"ignore", func(s *Sandbox) { s.IgnoredViolations = map[string][]string{"*": {"/x/y"}, "git *": {"/y/z"}} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			want, s := sandboxCapture(t, tc.name)
			tc.edit(&s)
			got := SandboxSection(s)
			if got != want {
				g, w := strings.Split(got, "\n"), strings.Split(want, "\n")
				for i := 0; i < len(g) || i < len(w); i++ {
					var a, b string
					if i < len(g) {
						a = g[i]
					}
					if i < len(w) {
						b = w[i]
					}
					if a != b {
						t.Fatalf("line %d differs:\n got: %q\nwant: %q", i+1, a, b)
					}
				}
				t.Fatal("the section differs from the capture")
			}
		})
	}
}

// TestSandboxSectionBackend: macOS names its own sandbox.
func TestSandboxSectionBackend(t *testing.T) {
	got := SandboxSection(Sandbox{Backend: "macOS Seatbelt", AllowEscape: true})
	if !strings.Contains(got, "OS-level sandbox (macOS Seatbelt) applied to each command separately") {
		t.Fatalf("backend not named:\n%s", got[:200])
	}
	if strings.Contains(got, "Credentials:") {
		t.Fatal("a session that hides no credential store has no Credentials line")
	}
}
