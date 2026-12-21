package codereview

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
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
	bad, checked := 0, 0
	for _, c := range g.Prompts {
		if recipeChanged(c.Model, c.Args, envOf(c.Model, c.Mode, c.Agent, c.Last, c.LastMax, c.Remote, c.Effort, c.DiffLines)) {
			continue
		}
		checked++
		got := as337(Prompt(c.Args, envOf(c.Model, c.Mode, c.Agent, c.Last, c.LastMax, c.Remote, c.Effort, c.DiffLines)))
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
	if checked < len(g.Prompts)/4 {
		t.Errorf("only %d of %d prompts of 2.1.337 were compared", checked, len(g.Prompts))
	}
}

// cells337 is the recipe table of Claude Code 2.1.337 for the families
// 2.1.346 changed: the goldens of those recipes no longer apply (the
// captures of 2.1.346 cover them, TestPromptsOfClaudeCode346).
var cells337 = map[string]map[string]string{
	FamilySonnet5: {"low": "low-sonnet5", "medium": "medium", "high": "high", "xhigh": "xhigh", "max": "max"},
	FamilyOpus48:  {"low": "o48-low-v1", "medium": "o48-med-v1", "high": "o48-high-v1", "xhigh": "o48-xhigh-v1", "max": "max"},
	FamilyOpus5:   {"low": "low", "medium": "o5-bmin", "high": "o5-bmin", "xhigh": "o48-xhigh-v1", "max": "max"},
}

// family337 is Family with 2.1.337's families.
func family337(model string) string {
	saved := map[string]map[string]Cell{}
	for f := range cells337 {
		if _, ok := cells[f]; !ok {
			saved[f] = nil
			cells[f] = map[string]Cell{}
		}
	}
	defer func() {
		for f := range saved {
			delete(cells, f)
		}
	}()
	return Family(model)
}

// recipeChanged reports whether 2.1.346 runs another recipe than
// 2.1.337 did for a model and arguments.
func recipeChanged(model, args string, env Env) bool {
	old, ok := cells337[family337(model)]
	if !ok {
		return false
	}
	level := ParseArgs(args).Level(env)
	return old[level] != CellOf(Family(model), level).ID
}

// as337 takes 2.1.346's read-in-place section out of a prompt, which
// 2.1.337 and 2.1.339 did not have.
func as337(prompt string) string {
	return strings.Replace(before352(prompt), targetInPlace, "", 1)
}

// before352 undoes what later versions changed in a -p prompt, so that
// the goldens of 2.1.337 to 2.1.346 still check the rest: the filter's
// paragraphs under -p (2.1.352, D352-54), and two texts that 2.1.351
// already had when 2.1.353 was captured (the gh sentence of a pull
// request target, and the minimal recipe's one-line findings in a
// reply). The captures of 2.1.353 cover all of them (TestPromptsCC353).
func before352(prompt string) string {
	a := Args{}
	for _, x := range []string{
		"\n" + categoryBoth + "\n" + besideTheList, noDiffGrade, couldNotGetDiff,
		a.hiddenNote(), Args{IncludeNits: true}.hiddenNote(), Args{IncludePreExisting: true}.hiddenNote(),
	} {
		prompt = strings.Replace(prompt, x, "", 1)
	}
	return strings.NewReplacer(
		"fix each one\ndirectly.\n", "fix each one\ndirectly, whatever its kind or severity.\n",
		"command, or refuse the GraphQL request that it makes. Only if the command fails with an error that says so, run", "command. Only if gh itself says so, run",
		"in your final reply, one line each, `file:line — severity — comment` — for each: the file path and start line, a severity, and a comment that states the issue and the concrete scenario in which the code misbehaves. Quality over quantity: include everything you genuinely believe is a real issue, and nothing you don't.\n",
		"via the ReportFindings tool, filling its fields as defined — for each: the file path and start line, a severity, and a comment that states the issue and the concrete scenario in which the code misbehaves. Quality over quantity: include everything you genuinely believe is a real issue, and nothing you don't.\n\nAfter the tool call, also restate the findings in your final reply — one line each, `file:line — summary` — so they stay visible in sessions that do not render tool output.\n",
	).Replace(prompt)
}

// The /code-review prompts of Claude Code 2.1.346, captured on
// 2026-12-13 from `claude -p "/code-review <args>" --model <model>`
// against a local stand-in for the Messages API (isolated home, no level
// remembered; readDeny: the project's settings deny Read of those paths,
// and Bash(curl:*), which the note leaves out).
func TestPromptsOfClaudeCode346(t *testing.T) {
	b, err := os.ReadFile("testdata/captures-2.1.346.json")
	if err != nil {
		t.Fatal(err)
	}
	var caps []struct {
		Model, Args string
		SHA256      string `json:"sha256"`
		Len         int
		ReadDeny    []string `json:"readDeny"`
	}
	if err := json.Unmarshal(b, &caps); err != nil {
		t.Fatal(err)
	}
	if len(caps) != 66 {
		t.Fatalf("%d captures", len(caps))
	}
	for _, c := range caps {
		got := before352(Prompt(c.Args, Env{Model: c.Model, Agent: true, ReadDenyPaths: c.ReadDeny}))
		sum := sha256.Sum256([]byte(got))
		if hex.EncodeToString(sum[:]) != c.SHA256 || len(got) != c.Len {
			t.Errorf("%s %q: prompt differs from the capture (%d bytes, want %d)", c.Model, c.Args, len(got), c.Len)
		}
	}
}

func TestNoticeMatchesClaudeCode(t *testing.T) {
	g := loadGolden(t)
	for _, c := range g.Notices {
		env := envOf(c.Model, c.Mode, true, c.Last, c.LastMax, "", "high", 420)
		if recipeChanged(c.Model, c.Args, env) {
			continue
		}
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
		if as337(got) != string(want) {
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
		env := Env{Model: c.Model, Agent: true, LastLevel: "medium"}
		if recipeChanged(c.Model, c.Args, env) {
			continue
		}
		got := as337(Prompt(c.Args, env))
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

// TestTargetReadInPlace: Claude Code 2.1.346 (D345-19) sends its
// read-in-place section for every target that is not a pull or merge
// request: a branch, a tag, a commit, a range or a path, with or
// without --comment; not with --fix, not for a pull or merge request,
// and not without a target. The Read deny note follows it only when
// Read deny rules are in effect.
func TestTargetReadInPlace(t *testing.T) {
	for _, c := range []struct {
		args, remote string
		want         bool
	}{
		{"medium feature-x", "", true},
		{"medium v1.2.0", "", true},
		{"medium abc1234", "", true},
		{"medium master..feature-x", "", true},
		{"medium main...HEAD~3", "", true},
		{"medium origin/release", "", true},
		{"medium src/calc.go", "", true},
		{"medium --comment feature-x", "", true},
		{"medium v1.2.0", "gitlab.com", true},
		{"high --fix feature-x", "", false},
		{"medium 12", "", false},
		{"medium https://github.com/acme/widgets/pull/7", "", false},
		{"medium !7", "gitlab.com", false},
		{"medium 7", "gitlab.com", false},
		{"medium", "", false},
	} {
		got := Prompt(c.args, Env{Model: "claude-opus-5-5", Agent: true, RemoteHost: c.remote})
		if strings.Contains(got, targetInPlace) != c.want {
			t.Errorf("%q (remote %q): read-in-place section sent = %v, want %v", c.args, c.remote, !c.want, c.want)
		}
		if strings.Contains(got, "Read deny rules cover these paths") {
			t.Errorf("%q: Read deny note without Read deny rules", c.args)
		}
		if c.want && !strings.Contains(got, "Review target: `"+strings.TrimPrefix(strings.TrimPrefix(c.args, "medium "), "--comment ")+"`\n\n"+targetInPlace) {
			t.Errorf("%q: the section does not follow the Review target line", c.args)
		}
	}
	got := Prompt("medium v1.2.0", Env{Model: "claude-opus-5-5", Agent: true, ReadDenyPaths: []string{"./secrets/**", `C:\keys`}})
	if want := targetInPlace + "Read deny rules cover these paths, so do not read them through git either, and tell any subagent the same: \"./secrets/**\", \"C:\\\\keys\"\n\n"; !strings.Contains(got, want) {
		t.Errorf("Read deny note missing or different:\n%s", got)
	}
	if got := Prompt("high --fix v1.2.0", Env{Model: "claude-opus-5-5", Agent: true, ReadDenyPaths: []string{"./secrets/**"}}); strings.Contains(got, "Read deny rules") {
		t.Errorf("--fix: Read deny note without the section")
	}
}
