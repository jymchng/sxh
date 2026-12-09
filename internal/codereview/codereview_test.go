package codereview

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// The goldens come from Claude Code 2.1.337 itself: testdata/captures
// are prompts captured live from claude (TOOL-102), and
// testdata/cc_golden.json is the bundle's own code (Ri, Ho, io, _a, xa)
// run over a matrix of models, arguments, modes and remembered state.

type goldenPrompt struct {
	Model, Args, Mode string
	Agent             bool
	Last, LastMax     string
	Remote, Effort    string
	DiffLines         int
	SHA256            string `json:"sha256"`
	Len               int
}

type goldenNotice struct {
	Model, Args, Mode, Last, LastMax, Notice, Value string
}

type golden struct {
	Prompts     []goldenPrompt
	Notices     []goldenNotice
	ForkResults []struct{ In, Out string }
	Simplify    []struct {
		Args  string
		Agent bool
		Out   string
	}
}

func loadGolden(t *testing.T) golden {
	t.Helper()
	b, err := os.ReadFile("testdata/cc_golden.json")
	if err != nil {
		t.Fatal(err)
	}
	var g golden
	if err := json.Unmarshal(b, &g); err != nil {
		t.Fatal(err)
	}
	return g
}

func envOf(model, mode string, agent bool, last, lastMax, remote, effort string, diff int) Env {
	return Env{Model: model, SessionEffort: effort, Mode: mode, Agent: agent,
		LastLevel: last, LastMaxFindings: lastMax, RemoteHost: remote,
		DiffLines: func(string) (int, bool) { return diff, true }}
}

func TestPromptMatchesClaudeCode(t *testing.T) {
	g := loadGolden(t)
	bad := 0
	for _, c := range g.Prompts {
		got := Prompt(c.Args, envOf(c.Model, c.Mode, c.Agent, c.Last, c.LastMax, c.Remote, c.Effort, c.DiffLines))
		sum := sha256.Sum256([]byte(got))
		if hex.EncodeToString(sum[:]) != c.SHA256 {
			bad++
			if bad <= 10 {
				t.Errorf("prompt differs: %+v (len got %d want %d)", c, len([]rune(got)), c.Len)
			}
		}
	}
	if bad > 0 {
		t.Errorf("%d of %d prompts differ", bad, len(g.Prompts))
	}
}

func TestNoticeMatchesClaudeCode(t *testing.T) {
	g := loadGolden(t)
	for _, c := range g.Notices {
		env := envOf(c.Model, c.Mode, true, c.Last, c.LastMax, "", "high", 420)
		if got := Notice(c.Args, env); got != c.Notice {
			t.Errorf("notice %+v:\n got %q\nwant %q", c, got, c.Notice)
		}
		// getDefaultEffort's value: the effort of a run without a typed
		// level.
		if ParseArgs(c.Args).Explicit == "" {
			if got := Effort(c.Args, env); got != c.Value {
				t.Errorf("effort %+v: got %q want %q", c, got, c.Value)
			}
		}
	}
}

func TestForkResultMatchesClaudeCode(t *testing.T) {
	g := loadGolden(t)
	for _, c := range g.ForkResults {
		if got := FormatForkResult(c.In, ""); got != c.Out {
			t.Errorf("fork result %q:\n got %q\nwant %q", c.In, got, c.Out)
		}
	}
}

func TestSimplifyMatchesClaudeCode(t *testing.T) {
	g := loadGolden(t)
	for _, c := range g.Simplify {
		if got := SimplifyPrompt(c.Args, c.Agent); got != c.Out {
			t.Errorf("simplify %q agent=%v differs", c.Args, c.Agent)
		}
	}
}

func TestCapturedPrompts(t *testing.T) {
	b, err := os.ReadFile("testdata/captures/index.json")
	if err != nil {
		t.Fatal(err)
	}
	var idx []struct {
		File string
		Args *string
		Mode string
	}
	if err := json.Unmarshal(b, &idx); err != nil {
		t.Fatal(err)
	}
	for _, c := range idx {
		want, err := os.ReadFile(filepath.Join("testdata/captures", c.File))
		if err != nil {
			t.Fatal(err)
		}
		var got string
		if c.Args == nil {
			got = SimplifyPrompt("", true)
		} else {
			got = Prompt(*c.Args, Env{Model: "gpt-6-luna", SessionEffort: "high", Mode: c.Mode, Agent: true})
		}
		if got != string(want) {
			t.Errorf("%s: prompt differs from the capture", c.File)
		}
	}
}

func TestRemember(t *testing.T) {
	for _, c := range []struct {
		args, level, max string
		setLevel, setMax bool
	}{
		{"low", "low", "", true, false},
		{"--max-findings 2", "", "2", false, true},
		{"high --max-findings default", "high", "", true, true},
		{"high --max-findings x", "high", "", true, false},
		{"feature-x", "", "", false, false},
	} {
		l, sl, m, sm := Remember(c.args)
		if l != c.level || sl != c.setLevel || m != c.max || sm != c.setMax {
			t.Errorf("Remember(%q) = %q %v %q %v", c.args, l, sl, m, sm)
		}
	}
}

// The /code-review prompts of Claude Code 2.1.339, captured from
// `claude -p "/code-review <args>" --model <model>` against a local
// stand-in for the Messages API (isolated configuration directory,
// CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1, medium remembered as the
// level typed last). They are the 2.1.337 prompts: what 2.1.339 adds
// (the description's sentence on nits, the second look, the two flags in
// the argument hint) is switched on from Anthropic's server and stays
// off in a Claude Code that asks no server. The flags themselves are
// read and kept out of the target.
func TestPromptsOfClaudeCode339(t *testing.T) {
	b, err := os.ReadFile("testdata/captures-2.1.339.json")
	if err != nil {
		t.Fatal(err)
	}
	var caps []struct {
		Model, Args string
		SHA256      string `json:"sha256"`
		Len         int
	}
	if err := json.Unmarshal(b, &caps); err != nil {
		t.Fatal(err)
	}
	if len(caps) != 40 {
		t.Fatalf("%d captures", len(caps))
	}
	for _, c := range caps {
		got := Prompt(c.Args, Env{Model: c.Model, Agent: true, LastLevel: "medium"})
		sum := sha256.Sum256([]byte(got))
		if hex.EncodeToString(sum[:]) != c.SHA256 || len(got) != c.Len {
			t.Errorf("%s %q: prompt differs from the capture (%d bytes, want %d)", c.Model, c.Args, len(got), c.Len)
		}
	}
}

func TestIncludeFlags(t *testing.T) {
	for _, c := range []struct {
		args, level, target string
		nits, pre           bool
	}{
		{"medium --include-nits", "medium", "", true, false},
		{"--include-pre-existing low foo.go", "low", "foo.go", false, true},
		{"high main --include-nits --include-pre-existing", "high", "main", true, true},
		{"--include-nitsx", "", "--include-nitsx", false, false},
	} {
		a := ParseArgs(c.args)
		if a.Explicit != c.level || a.Target != c.target || a.IncludeNits != c.nits || a.IncludePreExisting != c.pre {
			t.Errorf("ParseArgs(%q) = %+v", c.args, a)
		}
	}
}
