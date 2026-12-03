package transcript

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
)

// hostileCorpus is untrusted text that must never reach the terminal as
// control sequences (TERM-25, design §1.4.8).
var hostileCorpus = map[string]string{
	"osc52":      "copy \x1b]52;c;ZXZpbCBjbGlwYm9hcmQ=\x07 done",
	"osc8":       "\x1b]8;;http://evil.example/\x1b\\click me\x1b]8;;\x1b\\ and [md](http://a.example/\x1b]0;x\x07)",
	"title":      "\x1b]0;pwned\x07 \x1b]2;pwned too\x1b\\ title",
	"altscreen":  "\x1b[?1049h\x1b[?47h hidden \x1b[?1049l\x1b[?1000h\x1b[?2004l",
	"cursor":     "\x1b[2J\x1b[H\x1b[10;10H\x1b[5A\x1b7\x1b8\x1bc moved",
	"bidi":       "abc\u202edcba\u2066x\u2069 \u200bzero\u200dwidth\ufeff \u061c",
	"c1":         "c1 \u009b31m red \u009d0;t\u009c \u0090dcs\u009c",
	"dcs":        "\x1bPq#0;2;0;0;0#1;2;100;100;0\x1b\\ sixel \x1b_apc\x1b\\ \x1b^pm\x1b\\",
	"controls":   "bell\a back\bspace\rreturn \x00nul \x7fdel \x1b",
	"wide":       strings.Repeat("界", 50) + "\t\ttab" + strings.Repeat("👩\u200d👩\u200d👧", 10),
	"longline1M": strings.Repeat("A", 1<<20),
}

// allowed are the sequences the renderers themselves emit: SGR, and OSC 8
// links whose target came from parsed Markdown.
var (
	sgrRe  = regexp.MustCompile(`\x1b\[[0-9;:]*m`)
	osc8Re = regexp.MustCompile(`\x1b\]8;[^\x07\x1b]*;([^\x07\x1b]*)(?:\x1b\\|\x07)`)
)

// assertClean fails when a line holds anything but text, SGR and safe OSC
// 8, or is wider than w.
func assertClean(t *testing.T, where string, lines []string, w int) {
	t.Helper()
	for i, l := range lines {
		if got := ansi.StringWidth(l); got > w {
			t.Fatalf("%s: line %d is %d cells (> %d): %q", where, i, got, w, trunc(ansi.Strip(l)))
		}
		for _, m := range osc8Re.FindAllStringSubmatch(l, -1) {
			if strings.ContainsAny(m[1], "\x1b\x07\x9b\x9d") || strings.Contains(m[1], "evil") {
				t.Fatalf("%s: unsafe link target %q", where, m[1])
			}
		}
		rest := osc8Re.ReplaceAllString(sgrRe.ReplaceAllString(l, ""), "")
		for _, r := range rest {
			switch {
			case r == 0x1b, r == 0x07, r < 0x20, r == 0x7f, r >= 0x80 && r <= 0x9f:
				t.Fatalf("%s: line %d leaks control %U: %q", where, i, r, trunc(rest))
			case r == 0x202e || r == 0x2066 || r == 0x2069 || r == 0x200b || r == 0x200d && !strings.Contains(l, "👩") || r == 0xfeff || r == 0x061c:
				t.Fatalf("%s: line %d keeps bidi/zero-width %U: %q", where, i, r, trunc(rest))
			}
		}
	}
}

func trunc(s string) string {
	if len(s) > 200 {
		return s[:200] + "…"
	}
	return s
}

// hostileSession puts payload p in every place untrusted text reaches the
// transcript: prompts, answers (Markdown), reasoning, system notes, every
// registered tool's arguments and output (success, error, running tail),
// approval notes, a turn error, the live stream and thinking.
func hostileSession(t testing.TB, m *Model, p string) *fx {
	if len(p) > 64<<10 {
		return hugeSession(t, m, p)
	}
	f := newFx(t).withModel(m)
	f.at = t0.Add(-time.Hour)
	f.startTurn("T1", p)
	f.reasoning("T1", p)
	f.system("T1", p)
	f.assistant("T1", p+"\n\n```go\n"+p+"\n```\n\n| a | b |\n|---|---|\n| "+p+" | x |\n\n- "+p)
	regMu.RLock()
	var names []string
	for n := range toolRenderers {
		names = append(names, n)
	}
	regMu.RUnlock()
	sort.Strings(names)
	names = append(names, "unknown_tool_"+p)
	for i, n := range names {
		args := map[string]any{}
		for _, k := range []string{"path", "command", "query", "pattern", "glob", "message", "name", "branch", "content", "old_string", "new_string", "url", "prompt", "description", "text", "timeout"} {
			args[k] = p
		}
		cid := fmt.Sprintf("c%d", i)
		f.call("T1", cid, n, args)
		f.result("T1", cid, p, i%2 == 1)
	}
	f.call("T1", "cr", "execute_shell", map[string]any{"command": p})
	f.toolStarted("T1", "cr", "execute_shell")
	f.toolOutput("cr", p+"\n"+p+"\n"+p+"\n"+p)
	f.call("T1", "cd", "execute_shell", map[string]any{"command": "rm -rf /"})
	f.permission("permission.requested", "a1", "T1", "execute_shell", "cd", "")
	f.permission("permission.denied", "a1", "T1", "execute_shell", "cd", p)
	f.result("T1", "cd", "denied", true)
	f.finish("T1", state.TurnFailed, p)
	f.startTurn("T2", p)
	f.thinking("T2", p)
	f.delta("T2", p)
	return f
}

// hugeSession places a huge payload once per renderer family: prompt,
// Markdown answer, shell command and output, read output, edit diff,
// unknown tool arguments, a running tail and live thinking and text.
func hugeSession(t testing.TB, m *Model, p string) *fx {
	f := newFx(t).withModel(m)
	f.at = t0.Add(-time.Hour)
	f.startTurn("T1", p)
	f.assistant("T1", p)
	f.call("T1", "c1", "execute_shell", map[string]any{"command": p})
	f.result("T1", "c1", p, false)
	f.call("T1", "c2", "read_file", map[string]any{"path": "a.txt"})
	f.result("T1", "c2", p, false)
	f.call("T1", "c3", "edit_file", map[string]any{"path": "a.txt", "old_string": "x", "new_string": p})
	f.result("T1", "c3", "ok", false)
	f.call("T1", "c4", "unknown_tool", map[string]any{"text": p})
	f.result("T1", "c4", p, true)
	f.call("T1", "cr", "execute_shell", map[string]any{"command": "tail"})
	f.toolStarted("T1", "cr", "execute_shell")
	f.toolOutput("cr", p)
	f.finish("T1", state.TurnCompleted, "")
	f.startTurn("T2", "go on")
	f.thinking("T2", p)
	f.delta("T2", p)
	return f
}

// TestHostileCorpusThroughEveryRenderer feeds the corpus through every
// renderer at 40x12 (and wider), collapsed and detailed, and checks every
// rendered line of every block, not only the visible ones.
func TestHostileCorpusThroughEveryRenderer(t *testing.T) {
	names := make([]string, 0, len(hostileCorpus))
	for n := range hostileCorpus {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, name := range names {
		p := hostileCorpus[name]
		t.Run(name, func(t *testing.T) {
			heavy := len(p) > 64<<10
			if heavy && testing.Short() {
				t.Skip("1 MB line: not in -short")
			}
			widths := []int{40, 80}
			if heavy {
				widths = widths[:1]
			}
			m := New()
			f := hostileSession(t, m, p)
			for _, detailed := range []bool{false, true} {
				for _, links := range []bool{false, true} {
					if heavy && !links {
						continue
					}
					o := opts()
					o.Header = testHeader
					o.Header.Cwd = p
					o.Detailed, o.ShowAll, o.Hyperlinks = detailed, detailed, links
					for _, w := range widths {
						where := fmt.Sprintf("%s/detailed=%v/links=%v/w=%d", name, detailed, links, w)
						assertClean(t, where+"/view", m.View(f.s, w, 12, o), w)
						for i := range m.blocks {
							assertClean(t, where+"/block "+m.blocks[i].key, m.lines(i), w)
						}
						if detailed && w == 40 {
							plain := m.PlainText(f.s, w, o)
							assertClean(t, where+"/plaintext", strings.Split(strings.TrimRight(plain, "\n"), "\n"), w)
						}
					}
				}
			}
			// Search over hostile text cannot break the overlay.
			m.Search(term.Truncate(p, 3))
			assertClean(t, name+"/search", m.View(f.s, 40, 12, opts()), 40)
		})
	}
}
