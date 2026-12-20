package server_test

// D347-18 (Claude Code 2.1.347 and later; captures
// docs/cc-parity/captures/cc-2.1.351/resume-instructions): the
// instructions block stays as first sent, and a resume adds what
// changed before the next prompt.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
)

// userBlocks are the text blocks of each user message of a request.
func userBlocks(req providers.Request) [][]string {
	var out [][]string
	for _, m := range req.Messages {
		if m.Role != providers.RoleUser {
			continue
		}
		var blocks []string
		for _, b := range m.Blocks {
			if tb, ok := b.(providers.TextBlock); ok {
				blocks = append(blocks, tb.Text)
			}
		}
		out = append(out, blocks)
	}
	return out
}

func TestInstructionsStayAsFirstSentAndAreReReadAtResume(t *testing.T) {
	ws := t.TempDir()
	if real, err := filepath.EvalSymlinks(ws); err == nil {
		ws = real
	}
	md := filepath.Join(ws, "CLAUDE.md")
	writeFile(t, ws, "CLAUDE.md", "MARKER-CLAUDE-MD-A\n")
	d, _ := startWS(t)
	c := d.Client(t)
	sid := newSession(t, c, ws, "controller")
	const preamble = "<system-reminder>\nCodebase and user instructions are shown below. Be sure to adhere to these instructions. IMPORTANT: These instructions OVERRIDE any default behavior and you MUST follow them exactly as written.\n\n"
	first := preamble + "Contents of " + md + " (project instructions, checked into the codebase):\n\nMARKER-CLAUDE-MD-A\n</system-reminder>\n"
	reread := func(marker string) string {
		return "<system-reminder>\nInstruction files were re-read when this session started; these differ from their earlier copies \u2014 each replaces its earlier copy, and the instructions preamble above still applies:\n\n" +
			"Contents of " + md + " (project instructions, checked into the codebase):\n\n" + marker + "\n</system-reminder>\n"
	}
	check := func(step string, want [][]string) {
		t.Helper()
		got := userBlocks(lastRequest(t, d))
		if len(got) != len(want) {
			t.Fatalf("%s: %d user messages, want %d:\n%q", step, len(got), len(want), got)
		}
		for i := range want {
			if strings.Join(got[i], "\x00") != strings.Join(want[i], "\x00") {
				t.Fatalf("%s: user message %d:\n got %q\nwant %q", step, i, got[i], want[i])
			}
		}
	}

	submitAndWait(t, d, c, sid, "first prompt", "COMPLETED")
	check("first", [][]string{{first, "first prompt"}})

	// The file changes while the session stays open: the block does not
	// move (the cached prefix is stable) and nothing is added.
	writeFile(t, ws, "CLAUDE.md", "MARKER-CLAUDE-MD-B\n")
	submitAndWait(t, d, c, sid, "same session", "COMPLETED")
	check("no resume", [][]string{{first, "first prompt"}, {"same session"}})

	// A resume (another client opens the session): the changed file goes
	// before the next prompt, in the same user message.
	c2 := d.Client(t)
	attach(t, c2, sid, "controller")
	submitAndWait(t, d, c2, sid, "second prompt", "COMPLETED")
	check("resume B", [][]string{{first, "first prompt"}, {"same session"}, {reread("MARKER-CLAUDE-MD-B"), "second prompt"}})

	// A resume with nothing changed adds nothing; the earlier block stays.
	c3 := d.Client(t)
	attach(t, c3, sid, "controller")
	submitAndWait(t, d, c3, sid, "unchanged", "COMPLETED")
	check("resume unchanged", [][]string{{first, "first prompt"}, {"same session"}, {reread("MARKER-CLAUDE-MD-B"), "second prompt"}, {"unchanged"}})

	// Another change, compared with the copy the last re-read left.
	writeFile(t, ws, "CLAUDE.md", "MARKER-CLAUDE-MD-C\n")
	attach(t, d.Client(t), sid, "controller")
	submitAndWait(t, d, c, sid, "third prompt", "COMPLETED")
	want := [][]string{{first, "first prompt"}, {"same session"}, {reread("MARKER-CLAUDE-MD-B"), "second prompt"}, {"unchanged"},
		{reread("MARKER-CLAUDE-MD-C"), "third prompt"}}
	check("resume C", want)

	// The file is removed.
	if err := os.Remove(md); err != nil {
		t.Fatal(err)
	}
	attach(t, d.Client(t), sid, "controller")
	submitAndWait(t, d, c, sid, "fifth prompt removed", "COMPLETED")
	want = append(want, []string{"<system-reminder>\nInstruction files were re-read when this session started.\n\nInstructions no longer present: " + md + "\n</system-reminder>\n", "fifth prompt removed"})
	check("removed", want)
}
