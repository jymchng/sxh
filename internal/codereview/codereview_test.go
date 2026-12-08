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
