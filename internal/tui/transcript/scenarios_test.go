package transcript

import (
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/tui/state"
)

// scenario builds a session through events and adjusts the options.
type scenario struct {
	name  string
	build func(f *fx, o *Options)
}

const markdownAnswer = "# Markdown Showcase\n\n" +
	"## Text Styles\n\n" +
	"This sentence uses **bold**, *italic*, ***bold-italic***, ~~strikethrough~~, and `inline code`.\n\n" +
	"### Lists\n\n" +
	"- First-level item\n  - Second-level item\n    - Third-level item\n\n" +
	"1. First numbered item\n2. Second numbered item\n\n" +
	"> This is a blockquote.\n\n" +
	"Visit [Example](https://example.com) or <https://sxh.dev/docs>.\n\n" +
	"| Name | Type | Status |\n|------|:----:|--------|\n| Cedar | Tree | Active |\n| Salmon | Fish | Migrating |\n\n" +
	"---\n\n" +
	"```go\nfunc mod(a, b int) int {\n\t// remainder of a / b\n\treturn a % b\n}\n```\n\n" +
	"![diagram](https://example.com/d.png) and <b>raw html</b> stay literal."

var scenarios = []scenario{
	{"header_only", func(f *fx, o *Options) {
		o.Header = testHeader
	}},
	{"streaming", func(f *fx, o *Options) {
		o.Header = testHeader
		f.at = t0.Add(-20 * time.Second)
		f.startTurn("T1", "explain the calc module and list its public functions")
		f.delta("T1", "The **calc** module is a small arithmetic helper. It exposes four functions:\n\n")
		f.delta("T1", "- `add(a, b)` returns the sum\n- `sub(a, b)` returns the diff")
	}},
	{"thinking", func(f *fx, o *Options) {
		f.at = t0.Add(-5 * time.Second)
		f.startTurn("T1", "why does div() raise?")
		f.thinking("T1", "The user asks about div; look at the zero check first.")
	}},
	{"markdown", func(f *fx, o *Options) {
		f.at = t0.Add(-60 * time.Second)
		f.startTurn("T1", "Reply with a markdown showcase.")
		f.tick(13 * time.Second)
		f.assistant("T1", markdownAnswer)
		f.finish("T1", state.TurnCompleted, "")
	}},
	{"tools", toolsScenario},
	{"edit_write", func(f *fx, o *Options) {
		f.at = t0.Add(-28 * time.Second)
		f.startTurn("T1", "add mod() after mul and create scratch.txt")
		f.runTool("T1", "c1", "edit_file", map[string]any{
			"path":       "calc.py",
			"old_string": "    return a * b\n\n\ndef div(a, b):\n    if b == 0:",
			"new_string": "    return a * b\n\n\ndef mod(a, b):\n    return a % b\n\n\ndef div(a, b):\n    if b == 0:",
		}, "edited calc.py", false)
		f.runTool("T1", "c2", "edit_file", map[string]any{
			"path":       "README.md",
			"old_string": "# toybox\n\nA tiny sandbox project.",
			"new_string": "# toybox demo\n\nA tiny sandbox project.",
		}, "edited README.md", false)
		f.runTool("T1", "c3", "write_file", map[string]any{
			"path":    "scratch.txt",
			"content": "Placeholder line one.\nPlaceholder line two.\nPlaceholder line three.\n",
		}, "wrote 66 bytes to scratch.txt", false)
		f.assistant("T1", "I added `mod(a, b)` after `mul` and created scratch.txt.")
		f.at = t0.Add(-5 * time.Second)
		f.finish("T1", state.TurnCompleted, "")
	}},
	{"long_output", func(f *fx, o *Options) {
		f.at = t0.Add(-30 * time.Second)
		f.startTurn("T1", "print the numbers")
		f.runTool("T1", "c1", "execute_shell", map[string]any{"command": "seq 1 40"}, numbers(40), false)
		f.runTool("T1", "c2", "execute_shell", map[string]any{
			"command": "printf '%s\\n' '--- greet search ---'; grep -RInw --exclude-dir=.git 'greet' . || true; " +
				"printf '%s\\n' '--- files (glob) ---'; shopt -s globstar dotglob nullglob; for f in **/*; do echo \"$f\"; done",
		}, "--- greet search ---\n"+strings.Repeat("README.md:6:- `greet.js` — a greeting helper with a rather long description line\n", 6), false)
		f.finish("T1", state.TurnCompleted, "")
	}},
	{"long_output_detailed", func(f *fx, o *Options) {
		o.Detailed = true
		f.at = t0.Add(-30 * time.Second)
		f.startTurn("T1", "print the numbers")
		f.reasoning("T1", "Use seq to print them; the output is long.")
		f.runTool("T1", "c1", "execute_shell", map[string]any{"command": "seq 1 12"}, numbers(12), false)
		f.finish("T1", state.TurnCompleted, "")
	}},
	{"untrusted", func(f *fx, o *Options) {
		f.at = t0.Add(-30 * time.Second)
		f.startTurn("T1", "show \x1b[31mred\x1b[0m text ‮evil‬ and a bell\x07")
		f.runTool("T1", "c1", "execute_shell", map[string]any{"command": "echo \x1b[2J\x1b]0;pwned\x07 ⁦x⁩"},
			"\x1b[1mbold\x1b[0m\r\nprogress 10%\rprogress 100%\n\u009b31mC1 CSI\x07\nzero​width\n", false)
		f.assistant("T1", "A \x1b]8;;http://evil.example\x07fake link\x1b]8;;\x07, an entity &#27;[2J, "+
			"[bad](javascript:alert(1)), [ok](https://ok.example/a) and ‮reversed‬ text.")
		f.finish("T1", state.TurnCompleted, "")
	}},
	{"cjk_emoji", func(f *fx, o *Options) {
		f.at = t0.Add(-30 * time.Second)
		f.startTurn("T1", "日本語のテキストを折り返してください。これはとても長い文で、幅に合わせて折り返されます。")
		f.assistant("T1", "絵文字 👩‍👩‍👧 と 🇯🇵 を含む長い段落です。テキストは幅に合わせて正しく折り返されるべきで、"+
			"文字が途中で切れてはいけません。Mixed English 単語 and ✨ sparkles ✨.\n\n| 都市 | 記号 |\n|---|---|\n| 東京 | 🗼 |\n| 大阪 | 🏯 |")
		f.finish("T1", state.TurnCompleted, "")
	}},
	{"turn_endings", func(f *fx, o *Options) {
		f.at = t0.Add(-120 * time.Second)
		f.startTurn("T1", "run the slow job")
		f.call("T1", "c1", "execute_shell", map[string]any{"command": "sleep 20 && echo finished"})
		f.toolStarted("T1", "c1", "execute_shell")
		f.tick(9 * time.Second)
		f.finish("T1", state.TurnCancelled, "")
		f.tick(5 * time.Second)
		f.startTurn("T2", "try again")
		f.tick(12 * time.Second)
		f.finish("T2", state.TurnFailed, "provider error: 429 Too Many Requests\nretry after 30s")
		f.tick(5 * time.Second)
		f.startTurn("T3", "never mind")
		f.reasoning("T3", "The user changed their mind.")
		f.system("T3", "Session resumed after a daemon restart.")
		f.tick(2 * time.Second)
		f.finish("T3", state.TurnInterrupted, "")
	}},
	// tools_detailed is the tools scenario in the detailed view (ctrl+o):
	// the grouped shell commands and the read get their own rows, with the
	// output, the exit status and the live tail (REND-06, REND-10).
	{"tools_detailed", func(f *fx, o *Options) {
		toolsScenario(f, o)
		o.Detailed = true
	}},
	// tool_groups: a finished group of every kind with a failure, broken
	// by assistant text, then a running group naming its shell command
	// (REND-24).
	{"tool_groups", func(f *fx, o *Options) {
		f.at = t0.Add(-60 * time.Second)
		f.startTurn("T1", "find the failing test and rerun it")
		f.runTool("T1", "c1", "search_text", map[string]any{"query": "func TestDiv"}, "calc_test.go:12: func TestDiv", false)
		f.runTool("T1", "c2", "read_file", map[string]any{"path": "calc_test.go"}, "package calc\n", false)
		f.runTool("T1", "c3", "read_file", map[string]any{"path": "calc.go"}, "package calc\n", false)
		f.runTool("T1", "c4", "read_file", map[string]any{"path": "calc.go"}, "package calc\n", false)
		f.runTool("T1", "c5", "execute_shell", map[string]any{"command": "ls internal"}, "calc\n", false)
		f.runTool("T1", "c6", "execute_shell", map[string]any{"command": "go vet ./..."}, "", false)
		f.runTool("T1", "c7", "execute_shell", map[string]any{"command": "go test ./..."}, "FAIL calc 0.01s\n", true)
		f.assistant("T1", "TestDiv fails on a zero divisor. Rerunning it alone:")
		f.at = t0.Add(-7 * time.Second)
		f.call("T1", "c8", "execute_shell", map[string]any{"command": "go test -run TestDiv ./...\n# verbose\ngo test -v -run TestDiv ./..."})
		f.toolStarted("T1", "c8", "execute_shell")
		f.toolOutput("c8", "=== RUN   TestDiv\n--- FAIL: TestDiv (0.00s)\n")
	}},
}

// toolsScenario has a call per phase: ok and failed shell commands, a
// denied call, a call waiting for approval, a running command with a live
// tail and a pending read.
func toolsScenario(f *fx, o *Options) {
	f.at = t0.Add(-40 * time.Second)
	f.startTurn("T1", "run the checks, then clean up")
	f.runTool("T1", "c1", "execute_shell", map[string]any{"command": "make test"}, "python3 calc.py\n5 4 16 3.0\n", false)
	f.runTool("T1", "c2", "execute_shell", map[string]any{"command": "make fail"},
		"Exit code 2\nabout to fail\nmake: *** [Makefile:8: fail] Error 3\n", true)
	f.call("T1", "c3", "execute_shell", map[string]any{"command": "rm scratch.txt"})
	f.permission("permission.requested", "a1", "T1", "execute_shell", "c3", "")
	f.permission("permission.denied", "a1", "T1", "execute_shell", "c3", "keep the file")
	f.result("T1", "c3", "permission denied", true)
	f.call("T1", "c4", "git_commit", map[string]any{"message": "add mod()"})
	f.permission("permission.requested", "a2", "T1", "git_commit", "c4", "")
	f.at = t0.Add(-12 * time.Second) // running 12s at t0: blink on
	f.call("T1", "c5", "execute_shell", map[string]any{"command": "make slow"})
	f.toolStarted("T1", "c5", "execute_shell")
	f.toolOutput("c5", "for i in 1 2 3 4 5 6 7 8; do echo tick $i; sleep 1; done\n")
	f.toolOutput("c5", "tick 1\ntick 2\ntick 3\ntick 4\n")
	f.at = t0.Add(-1200 * time.Millisecond) // pending 1.2s at t0: blink on
	f.call("T1", "c6", "read_file", map[string]any{"path": "calc.py"})
}

func numbers(n int) string {
	var b strings.Builder
	for i := 1; i <= n; i++ {
		b.WriteString(itoa(i))
		b.WriteByte('\n')
	}
	return b.String()
}

// buildScenario returns a synced model, its session and the options.
func buildScenario(t testing.TB, sc scenario) (*Model, *state.Session, Options) {
	m := New()
	f := newFx(t).withModel(m)
	o := opts()
	sc.build(f, &o)
	return m, f.s, o
}
