package server_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The tests of sandbox.filesystem.deny and allow (Claude Code 2.1.354,
// live: docs/cc-parity/captures/cc-2.1.354/sandbox-allow-deny). The
// settings alone close a path; no answer, rule or list opens it.

// wrote reports what a file holds after a command ("" when there is none).
func wrote(p string) string { raw, _ := os.ReadFile(p); return string(raw) }

// A path under deny is closed to reads and writes by every road, nobody
// is asked, and the model gets no note.
func TestSandboxDenyPathClosed(t *testing.T) {
	for name, user := range map[string]string{
		"alone":        `{"sandbox": {"filesystem": {"deny": ["HOME/priv"]}}}`,
		"object, list": `{"sandbox": {"filesystem": {"deny": [{"path": ["HOME/other", "HOME/priv"]}]}}}`,
		"glob":         `{"sandbox": {"filesystem": {"deny": ["HOME/pri*"]}}}`,
		"a parent":     `{"sandbox": {"filesystem": {"deny": ["HOME/open/.."]}}}`,
		// A deny beats an ask with its saved yes, and every allow for writes.
		"over ask": `{"permissions": {"allow": ["SandboxNetworkAccess(file:HOME/priv)", "Edit(/HOME/priv/**)", "Read(/HOME/priv/**)"]},
			"sandbox": {"filesystem": {"deny": ["HOME/priv"], "ask": ["HOME/priv"], "allow": ["HOME/priv"], "allowWrite": ["HOME/priv"]}}}`,
		// An entry that cannot be read closes the path it names.
		"bad access": `{"sandbox": {"filesystem": {"deny": [{"path": "HOME/priv", "access": "read"}], "allow": ["HOME/priv"]}}}`,
		"bad key":    `{"sandbox": {"filesystem": {"deny": [{"path": "HOME/priv", "access": "write", "reason": "x"}]}}}`,
	} {
		t.Run(name, func(t *testing.T) {
			b := startClosed(t, user)
			b.link()
			if out := b.run("cat " + b.file); strings.Contains(out, "SECRET") || strings.Contains(out, "The sandbox keeps") {
				t.Errorf("read: %q", out)
			}
			b.stillClosed(name)
			if got := b.asked(); len(got) != 0 {
				t.Errorf("asked about %v", got)
			}
			for _, scope := range []string{"session", "user"} {
				if err := b.allow(b.priv, scope); err == nil {
					t.Errorf("an answer (%s) was taken", scope)
				}
			}
			b.stillClosed(name + ", after the answers")
		})
	}
}

// access "write" leaves reads alone, links and ".." included. What
// allowRead names in a closed path is open for reading only; what
// allowWrite and allow name in it is not opened at all.
func TestSandboxDenyPathParts(t *testing.T) {
	b := startClosed(t, `{"sandbox": {"filesystem": {"deny": [{"path": "HOME/priv", "access": "write"}, "HOME/shut", "HOME/later"],
		"allow": ["HOME/priv/in", "HOME/shut/in", {"path": "HOME/free"}], "allowWrite": ["HOME/priv", "HOME/shut/in", "HOME/later"], "allowRead": ["HOME/shut/read"]}}}`)
	b.link()
	for _, p := range []string{"priv/in/f", "shut/f", "shut/in/f", "shut/read/f", "free/f"} {
		putFile(t, filepath.Join(b.home, p), "TEXT-"+strings.ReplaceAll(p, "/", "-")+"\n")
	}
	h := b.home
	out := b.run("cat link/f; cat " + h + "/open/../priv/f; cat " + h + "/priv/in/f " + h + "/shut/read/f " + h + "/shut/f " + h + "/shut/in/f")
	if strings.Count(out, "SECRET") != 2 || !strings.Contains(out, "TEXT-priv-in-f") || !strings.Contains(out, "TEXT-shut-read-f") ||
		strings.Contains(out, "TEXT-shut-f") || strings.Contains(out, "TEXT-shut-in-f") {
		t.Errorf("reads: %q", out)
	}
	out = b.run("for f in link/f " + h + "/open/../priv/f " + h + "/priv/in/f " + h + "/shut/f " + h + "/shut/in/f " + h + "/shut/read/f " + h + "/free/f; do (echo X > $f); done; " +
		"rm " + h + "/priv/f; mv " + h + "/priv " + h + "/free/p; mkdir -p " + h + "/later; echo X > " + h + "/later/x")
	for p, want := range map[string]string{"priv/f": "SECRET\n", "priv/in/f": "TEXT-priv-in-f\n", "shut/f": "TEXT-shut-f\n", "shut/in/f": "TEXT-shut-in-f\n",
		"shut/read/f": "TEXT-shut-read-f\n", "free/f": "X\n", "later/x": "", "free/p/f": ""} {
		if got := wrote(filepath.Join(h, p)); got != want {
			t.Errorf("%s holds %q, want %q (%s)", p, got, want, out)
		}
	}
	if strings.Contains(out, "The sandbox keeps") {
		t.Errorf("a note: %q", out)
	}
}

// The project's files close paths of their own, and open nothing the
// user's deny covers, however the path is written.
func TestSandboxDenyPathProject(t *testing.T) {
	b := startClosed(t, `{"sandbox": {"filesystem": {"deny": ["HOME/priv", {"path": "HOME/ro", "access": "write"}]}}}`)
	b.link()
	putFile(t, filepath.Join(b.home, "ro", "f"), "RO\n")
	putFile(t, filepath.Join(b.home, "free", "f"), "FREE\n")
	rel, err := filepath.Rel(b.ws, b.priv)
	if err != nil {
		t.Fatal(err)
	}
	for name, p := range map[string]string{
		"absolute": b.priv, "file": b.file, "relative": rel, "a link": "link", "a linked file": "linkfile", "dots": b.home + "/open/../priv", "glob": b.home + "/pri*",
	} {
		q, _ := json.Marshal(p)
		b.project(`{"allowRead": [`+string(q)+`], "allow": [`+string(q)+`, {"path": `+string(q)+`}], "allowWrite": [`+string(q)+`]}`,
			"SandboxNetworkAccess(file:"+b.priv+")", "Read(/"+b.priv+"/**)", "Edit(/"+b.priv+"/**)")
		b.stillClosed("a project's lists, " + name)
	}
	putFile(t, filepath.Join(b.ws, "own", "f"), "OWN\n")
	putFile(t, filepath.Join(b.ws, "fixed", "f"), "FIXED\n")
	b.project(`{"deny": ["own", {"path": "./fixed", "access": "write"}], "allow": ["` + b.home + `/free", "` + b.home + `/ro"]}`)
	out := b.run("cat own/f fixed/f; mv own own2; cat own2/f; echo X > own/f; echo X > fixed/f; echo X > " + b.home + "/ro/f; echo X > " + b.home + "/free/f")
	if strings.Contains(out, "OWN") || !strings.Contains(out, "FIXED") {
		t.Errorf("the project's own: %q", out)
	}
	for p, want := range map[string]string{filepath.Join(b.ws, "own", "f"): "OWN\n", filepath.Join(b.ws, "fixed", "f"): "FIXED\n",
		filepath.Join(b.home, "ro", "f"): "RO\n", filepath.Join(b.home, "free", "f"): "X\n"} {
		if got := wrote(p); got != want {
			t.Errorf("%s holds %q, want %q (%s)", p, got, want, out)
		}
	}
}

// A deny entry that names no path: the same file's lists open nothing,
// and what it closes stays closed.
func TestSandboxDenyPathUnreadable(t *testing.T) {
	b := startClosed(t, `{"sandbox": {"filesystem": {"deny": [7, "HOME/priv"], "denyRead": ["HOME/shut"], "allow": ["HOME/free"], "allowWrite": ["HOME/free"], "allowRead": ["HOME/shut/read"]}}}`)
	b.link()
	for _, p := range []string{"shut/read/f", "free/f"} {
		putFile(t, filepath.Join(b.home, p), "TEXT\n")
	}
	b.stillClosed("beside an unreadable entry")
	out := b.run("cat " + b.home + "/shut/read/f; echo X > " + b.home + "/free/f")
	if strings.Contains(out, "TEXT") || wrote(filepath.Join(b.home, "free", "f")) != "TEXT\n" {
		t.Errorf("the lists still open: %q", out)
	}
}
