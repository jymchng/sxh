package codereview

import (
	"os"
	"path/filepath"
	"testing"
)

const cc353Dir = "../../docs/cc-parity/captures/cc-2.1.353/code-review"

func capture353(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(cc353Dir, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// The stacks of the captures' repositories (NOTES.md): two and three
// branches on the default branch, and the middle one of three checked
// out.
var (
	stk2 = &Stack{Trunk: "886ea41531b4a9b846aa5898695a74413980a894", Tips: []string{
		"d6fd1965dc8ac0d8eee8e15ef265942e999f9500", "64643e98a2594e695598a1f05976ae176c451444"}}
	stk3 = &Stack{Trunk: "e82112403e9fe1cb87dad907b9960d56ae0ee886", Tips: []string{
		"4f2318de13dad6ebbeb12a7f338ebae647e11047", "742eb71064ba994be0e7623b2d38035bd19056b2", "1b681468993031998e05691a8966924f1ab33bc4"}}
	stk3b = &Stack{Trunk: stk3.Trunk, Tips: stk3.Tips[:2], More: true}
	stk1  = &Stack{Trunk: stk3.Trunk, Tips: stk3.Tips[:1], More: true}
	// town: git-town records on local branches, no remote.
	town = &Stack{Parent: "fec7fad72efd1b03aedb2be592a68f52289bfa90", Base: "main",
		Trunk: "39ab1b4509d0d87a2e52843561f82671eb358515", Tips: []string{"fec7fad72efd1b03aedb2be592a68f52289bfa90", "dcb782270218c557b3a43e43053ef8d8b97f9ca1"}}
)

// env353 is the environment of the captures: claude-opus-5-5 unless
// model is given, the session's effort high, nothing remembered.
func env353(terminal bool, st *Stack, model, remote string) Env {
	if model == "" {
		model = "claude-opus-5-5"
	}
	return Env{Model: model, SessionEffort: "high", Agent: true, Terminal: terminal, Stack: st, RemoteHost: remote}
}

// D352-01, D352-54, S352-04 (live 2.1.353, captures cc-2.1.353/
// code-review): every prompt of `claude -p "/code-review <args>"` and
// of a terminal session's /code-review, word for word.
func TestPromptsCC353(t *testing.T) {
	type c struct {
		file, args string
		env        Env
	}
	p := func(name, args string, st *Stack) c {
		return c{"print-" + name + ".prompt.txt", args, env353(false, st, "", "")}
	}
	tm := func(name, args string, st *Stack) c {
		return c{"terminal-" + name + ".prompt.txt", args, env353(true, st, "", "")}
	}
	cases := []c{
		p("none", "", nil), p("low", "low", nil), p("xhigh", "xhigh", nil), p("max", "max", nil),
		p("fixx", "--fixx", nil), p("nits", "--include-nits", nil), p("pre", "medium --include-pre-existing", nil),
		p("path", "src/a.txt", nil), p("pr", "123", nil), p("pr-comment", "123 --comment", nil),
		p("fix", "--fix", nil), p("comment", "medium --comment", nil), p("low-all", "low --max-findings all", nil),
		p("none", "--stack", nil), p("none", "--stack", stk1), p("none", "", stk2),
		p("stack", "--stack", stk2), p("stack", "--stack --include-nits", stk2),
		p("stack-comment", "--stack --comment", stk2), p("stack-fix", "--stack --fix", stk2),
		p("stack-comment-fix", "--stack --comment --fix", stk2),
		p("stack-low", "low --stack", stk2), p("stack-max", "max --stack", stk2), p("stack-xhigh", "xhigh --stack", stk2),
		p("stack-target", "--stack layer-a", stk2),
		p("stack-all", "--stack --max-findings all", stk2), p("stack-n5", "--stack --max-findings 5", stk2),
		p("stk3", "--stack", stk3), p("stk3b", "--stack", stk3b),
		p("town-none", "", town), p("stack", "--stack", func() *Stack { s := *town; s.Trunk, s.Tips = stk2.Trunk, stk2.Tips; return &s }()),
		{"print-stack-sonnet.prompt.txt", "--stack", env353(false, stk2, "claude-sonnet-5", "")},
		{"print-none-sonnet.prompt.txt", "", env353(false, nil, "claude-sonnet-5", "")},
		{"print-none-opus5.prompt.txt", "", env353(false, nil, "claude-opus-5", "")},
		{"print-stack-opus5.prompt.txt", "--stack", env353(false, stk2, "claude-opus-5", "")},
		{"print-gl-comment.prompt.txt", "--stack --comment", env353(false, stk2, "", "gitlab.com")},
		{"print-stack-comment.prompt.txt", "--stack --comment", env353(false, stk2, "", "github.com")},

		p("both", "--include-nits --include-pre-existing", nil), p("both-path", "src/a.txt --include-nits --include-pre-existing", nil),
		p("both-fix", "--fix --include-nits --include-pre-existing", nil), p("nits-fix", "--fix --include-nits", nil),
		p("both-stack-comment", "--stack --comment --include-nits --include-pre-existing", stk2),
		{"print-reuse.prompt.txt", "", func() Env { e := env353(false, nil, "", ""); e.LastLevel = "high"; return e }()},
		{"terminal-reuse-nits.prompt.txt", "--include-nits", func() Env { e := env353(true, nil, "", ""); e.LastLevel = "high"; return e }()},
		{"terminal-reuse-stack.prompt.txt", "--stack", func() Env { e := env353(true, stk2, "", ""); e.LastLevel = "high"; return e }()},
		{"terminal-low-all.prompt.txt", "low", func() Env { e := env353(true, nil, "", ""); e.LastMaxFindings = "all"; return e }()},
		tm("both", "--include-nits --include-pre-existing", nil),

		tm("none", "", nil), tm("low", "low", nil), tm("fixx", "--fixx", nil), tm("path", "src/a.txt", nil),
		tm("pr", "123", nil), tm("fix", "--fix", nil), tm("comment", "medium --comment", nil),
		tm("stk-none", "", stk2), tm("town-none", "", town),
		tm("stack", "--stack", stk2), tm("stack-comment", "--stack --comment", stk2), tm("stack-fix", "--stack --fix", stk2),
		tm("stack-low", "low --stack", stk2), tm("stack-max", "max --stack", stk2),
		tm("stack-target", "--stack layer-a", stk2), tm("stack-fixx", "--stack --fixx", stk2),
		tm("nostack", "--stack", nil), tm("stk3a", "--stack", stk1), tm("onmain", "--stack", &Stack{}),
		tm("stk3b", "--stack", stk3b),
		{"terminal-gl-comment.prompt.txt", "--stack --comment", env353(true, stk2, "", "gitlab.com")},
	}
	// A terminal session with the ReportFindings call in the
	// conversation (CLAUDE_CODE_REPORT_FINDINGS=1).
	rf := func(name, args string, st *Stack, remote string) c {
		e := env353(true, st, "", remote)
		e.Mode, e.SessionEffort = ModeSpawn, "medium" // the session's effort in a terminal
		return c{"reportfindings-" + name + ".prompt.txt", args, e}
	}
	cases = append(cases,
		rf("none", "", nil, ""), rf("fixx", "--fixx", nil, ""), rf("nostack", "--stack", nil, ""),
		rf("stack", "--stack", stk2, ""), rf("stack-target", "--stack layer-a", stk2, ""),
		rf("stack-comment", "--stack --comment", stk2, ""), rf("stack-fix", "--stack --fix", stk2, ""),
		rf("stack-low", "low --stack", stk2, ""), rf("stack-max", "max --stack", stk2, ""),
		rf("stack-all", "--stack --max-findings all", stk2, ""), rf("stk3b", "--stack", stk3b, ""),
		rf("gl-comment", "--stack --comment", stk2, "gitlab.com"))
	dump := os.Getenv("CODEREVIEW_DUMP")
	for _, c := range cases {
		got, want := Prompt(c.args, c.env), capture353(t, c.file)
		if got != want {
			t.Errorf("%s (%q): the prompt differs from Claude Code 2.1.353's (%d bytes, want %d)", c.file, c.args, len(got), len(want))
			if dump != "" {
				_ = os.WriteFile(filepath.Join(dump, c.file), []byte(got), 0o644)
			}
		}
	}
}
