package codereview

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// reviewMDCase is one REVIEW.md scenario: a repository built by steps,
// the session's facts, the review's range (nil: a target that is no
// range) and how it reports.
type reviewMDCase struct {
	Name      string   `json:"name"`
	Range     *string  `json:"range"`
	Fork      bool     `json:"fork"`
	Text      bool     `json:"text"`
	Untrusted bool     `json:"untrusted,omitempty"`
	NoProject bool     `json:"no_project,omitempty"`
	Deny      []string `json:"deny,omitempty"`      // names denied by user rules
	DenyProj  []string `json:"deny_proj,omitempty"` // names denied by project rules
	Want      string   `json:"want"`
}

// file contents the fixtures use.
func big(n int) string { return strings.Repeat("x", n-1) + "\n" }

// reviewMDRepos are the fixture repositories: name -> steps. A step
// "w path content" writes a file, "l path target" makes a symbolic link,
// "c" commits everything, "origin" points origin/HEAD at HEAD.
var reviewMDRepos = map[string][]string{
	"plain":     {"w REVIEW.md # Review\n\nCheck errors.\n", "w main.go package main\n", "c", "origin"},
	"noorigin":  {"w REVIEW.md # Review\n", "c"},
	"headonly":  {"w main.go package main\n", "c", "origin", "w REVIEW.md # Review\n", "c"},
	"norm":      {"w main.go package main\n", "c", "origin"},
	"symlink":   {"w real.md # Review\n", "l REVIEW.md real.md", "c", "origin"},
	"lowercase": {"w review.md # lower\n", "w Review.md # mixed\n", "c", "origin"},
	"at": {
		"w REVIEW.md # Review\n@rules.md\n  @style.md#top  \n@missing.md\n@sub/x.md\n@/abs.md\n@bad name.md\n@link.md\n@REVIEW.md\n@deny.md\n@weird$.md\n",
		"w rules.md Rule one.\n", "w style.md Style.\n", "w sub/x.md x\n", "w abs.md abs\n", "w deny.md secret\n", "w weird$.md w\n",
		"l link.md rules.md", "c", "origin",
	},
	"many": {
		"w REVIEW.md @a1.md\n@a2.md\n@a3.md\n@a4.md\n@a5.md\n@a6.md\n@a7.md\n@a8.md\n@a9.md\n@a10.md\n",
		"w a1.md 1\n", "w a2.md 2\n", "w a3.md 3\n", "w a4.md 4\n", "w a5.md 5\n", "w a6.md 6\n", "w a7.md 7\n", "w a8.md 8\n", "w a9.md 9\n", "w a10.md 10\n",
		"c", "origin",
	},
	"over":    {"w REVIEW.md " + big(160000), "c", "origin"},
	"cut":     {"w REVIEW.md " + big(320000), "c", "origin"},
	"chunked": {"w REVIEW.md " + big(60000), "c", "origin"},
	"addonly": {"w REVIEW.md @huge.md\n@small.md\n" + big(1000), "w huge.md " + big(149500), "w small.md tiny\n", "c", "origin"},
	"folders": {
		"w REVIEW.md # root\n", "w pkg/a/REVIEW.md # a\n", "w pkg/b/REVIEW.md # b\n", "w vendor/x/REVIEW.md # v\n",
		"w pkg/a/a.go package a\n", "w pkg/b/b.go package b\n", "w we ird/REVIEW.md # w\n", "c", "origin",
		"w pkg/a/a.go package a // 2\n", "w pkg/a/a2.go package a\n", "w pkg/b/b.go package b // 2\n", "w we ird/f.go x\n", "c",
	},
	"onlyfolders": {
		"w pkg/a/REVIEW.md # a\n", "w pkg/a/a.go package a\n", "c", "origin",
		"w pkg/a/a.go package a // 2\n", "c",
	},
	"onlyfolders-nochange": {"w pkg/a/REVIEW.md # a\n", "w pkg/a/a.go package a\n", "c", "origin"},
}

var reviewMDCases = []struct {
	repo string
	c    reviewMDCase
}{
	{"plain", reviewMDCase{Name: "plain-fork", Range: strp(""), Fork: true}},
	{"plain", reviewMDCase{Name: "plain-tool", Range: strp("")}},
	{"plain", reviewMDCase{Name: "plain-text", Range: strp(""), Fork: true, Text: true}},
	{"plain", reviewMDCase{Name: "plain-target", Fork: true}},
	{"plain", reviewMDCase{Name: "plain-untrusted", Range: strp(""), Fork: true, Untrusted: true}},
	{"plain", reviewMDCase{Name: "plain-untrusted-text", Range: strp(""), Fork: true, Untrusted: true, Text: true}},
	{"plain", reviewMDCase{Name: "plain-noproject", Range: strp(""), NoProject: true}},
	{"plain", reviewMDCase{Name: "plain-denied", Range: strp(""), Fork: true, Deny: []string{"REVIEW.md"}}},
	{"plain", reviewMDCase{Name: "plain-denied-project", Range: strp(""), Fork: true, DenyProj: []string{"REVIEW.md"}}},
	{"noorigin", reviewMDCase{Name: "noorigin", Range: strp(""), Fork: true}},
	{"headonly", reviewMDCase{Name: "headonly", Range: strp(""), Fork: true}},
	{"norm", reviewMDCase{Name: "none", Range: strp(""), Fork: true}},
	{"symlink", reviewMDCase{Name: "symlink", Range: strp(""), Fork: true}},
	{"lowercase", reviewMDCase{Name: "lowercase", Range: strp(""), Fork: true}},
	{"at", reviewMDCase{Name: "at-fork", Range: strp(""), Fork: true, Deny: []string{"deny.md"}}},
	{"at", reviewMDCase{Name: "at-text", Range: strp(""), Fork: true, Text: true, DenyProj: []string{"deny.md"}}},
	{"many", reviewMDCase{Name: "many", Range: strp(""), Fork: true}},
	{"over", reviewMDCase{Name: "over", Range: strp(""), Fork: true}},
	{"cut", reviewMDCase{Name: "cut", Range: strp("")}},
	{"chunked", reviewMDCase{Name: "chunked", Range: strp(""), Fork: true}},
	{"addonly", reviewMDCase{Name: "addonly", Range: strp(""), Fork: true}},
	{"folders", reviewMDCase{Name: "folders-default", Range: strp(""), Fork: true}},
	{"folders", reviewMDCase{Name: "folders-range", Range: strp("HEAD~1..HEAD"), Fork: true}},
	{"folders", reviewMDCase{Name: "folders-target", Fork: true}},
	{"folders", reviewMDCase{Name: "folders-denied", Range: strp(""), Deny: []string{"pkg/b/REVIEW.md"}}},
	{"onlyfolders", reviewMDCase{Name: "onlyfolders", Range: strp(""), Fork: true}},
	{"onlyfolders", reviewMDCase{Name: "onlyfolders-target"}},
	{"onlyfolders-nochange", reviewMDCase{Name: "onlyfolders-nochange", Range: strp(""), Fork: true}},
}

// buildReviewMDRepo makes a fixture repository with fixed dates, so its
// commit ids are those of the goldens.
func buildReviewMDRepo(t testing.TB, dir string, steps []string) {
	t.Helper()
	run := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(cleanGitEnv(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t",
			"GIT_COMMITTER_EMAIL=t@example.com", "GIT_AUTHOR_DATE=2026-01-01T00:00:00Z", "GIT_COMMITTER_DATE=2026-01-01T00:00:00Z",
			"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	run("init", "-q", "-b", "main")
	n := 0
	for _, s := range steps {
		op, rest, _ := strings.Cut(s, " ")
		switch op {
		case "w":
			name, content, _ := strings.Cut(rest, " ")
			if strings.HasPrefix(rest, "we ird/") {
				name, content = "we ird/"+strings.SplitN(rest[len("we ird/"):], " ", 2)[0], strings.SplitN(rest[len("we ird/"):], " ", 2)[1]
			}
			p := filepath.Join(dir, name)
			_ = os.MkdirAll(filepath.Dir(p), 0o755)
			if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
		case "l":
			name, target, _ := strings.Cut(rest, " ")
			_ = os.Remove(filepath.Join(dir, name))
			if err := os.Symlink(target, filepath.Join(dir, name)); err != nil {
				t.Fatal(err)
			}
		case "c":
			n++
			run("add", "-A")
			run("commit", "-q", "-m", "c"+string(rune('0'+n)))
		case "origin":
			run("update-ref", "refs/remotes/origin/main", "HEAD")
			run("symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
		}
	}
}

func reviewMDEnvFor(dir string, c reviewMDCase) ReviewMDEnv {
	return ReviewMDEnv{
		Cwd: dir, StartDir: dir, Untrusted: c.Untrusted, NoProjectSettings: c.NoProject, OutputMax: 30000,
		ReadDeny: func(abs string, userOnly bool) (string, bool) {
			rel, _ := filepath.Rel(dir, abs)
			for _, d := range c.Deny {
				if d == filepath.ToSlash(rel) {
					return "user settings", true
				}
			}
			if !userOnly {
				for _, d := range c.DenyProj {
					if d == filepath.ToSlash(rel) {
						return "shared project settings", true
					}
				}
			}
			return "", false
		},
	}
}

// TestReviewMDFixtures writes the fixture repositories and cases for the
// golden generator (scratchpad harness running Claude Code's findReviewMd
// and reviewMdSection) when REVIEWMD_FIXTURES names a directory.
func TestReviewMDFixtures(t *testing.T) {
	out := os.Getenv("REVIEWMD_FIXTURES")
	if out == "" {
		t.Skip("REVIEWMD_FIXTURES not set")
	}
	for name, steps := range reviewMDRepos {
		buildReviewMDRepo(t, filepath.Join(out, name), steps)
	}
	type fx struct {
		Repo string `json:"repo"`
		reviewMDCase
	}
	var all []fx
	for _, c := range reviewMDCases {
		all = append(all, fx{c.repo, c.c})
	}
	b, _ := json.MarshalIndent(all, "", " ")
	if err := os.WriteFile(filepath.Join(out, "cases.json"), b, 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestReviewMDMatchesClaudeCode compares the REVIEW.md section with what
// Claude Code prints for the same repositories
// (testdata/reviewmd_golden.json: 2.1.337's own code, then 2.1.341's
// prompts captured live over these fixtures, which match sxh's sections
// for every repository; REVIEWMD_UPDATE=1 rewrites the file).
func TestReviewMDMatchesClaudeCode(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	raw, err := os.ReadFile("testdata/reviewmd_golden.json")
	if err != nil {
		t.Fatal(err)
	}
	var golden map[string]string
	if err := json.Unmarshal(raw, &golden); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	built := map[string]string{}
	for _, c := range reviewMDCases {
		dir, ok := built[c.repo]
		if !ok {
			dir = filepath.Join(root, c.repo)
			buildReviewMDRepo(t, dir, reviewMDRepos[c.repo])
			built[c.repo] = dir
		}
		want, ok := golden[c.c.Name]
		if !ok {
			t.Errorf("%s: no golden", c.c.Name)
			continue
		}
		env := reviewMDEnvFor(dir, c.c)
		md := findReviewMD(context.Background(), env, c.c.Range)
		got := ""
		if md != nil {
			got = md.section(env)
		}
		if os.Getenv("REVIEWMD_UPDATE") != "" {
			golden[c.c.Name] = got
			continue
		}
		if got != want {
			t.Errorf("%s:\n got %q\nwant %q", c.c.Name, got, want)
		}
	}
	if os.Getenv("REVIEWMD_UPDATE") != "" {
		b, _ := json.MarshalIndent(golden, "", " ")
		if err := os.WriteFile("testdata/reviewmd_golden.json", append(b, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAtLines(t *testing.T) {
	got := atLines("@a.md\n  @b.md#x \n@/c/\n@./d/../e.md\n@a.md\n@ f\nx @g\n@h?q")
	if strings.Join(got, ",") != "a.md,b.md,c,e.md,h" {
		t.Fatalf("atLines = %v", got)
	}
}
