package workspace

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// mentionWorkspace is the workspace Claude Code 2.1.339 was captured on
// (2026-12-10): a git repository without commits, so every file is
// untracked; ignored.log is ignored.
func mentionWorkspace(t *testing.T) *Workspace {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is missing")
	}
	dir := t.TempDir()
	files := []string{"README.md", "doc.pdf", "docs/guide.md", "huge.txt", "ignored.log", "long.txt", "mid.txt",
		"my notes.txt", "pic.png", "small.txt", "src/helper.go", "src/main.go", "src/sub/deep.txt", ".gitignore", ".hidden"}
	for _, f := range files {
		p := filepath.Join(dir, filepath.FromSlash(f))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		body := "x\n"
		if f == ".gitignore" {
			body = "*.log\n"
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command("git", "init", "-q", dir)
	cmd.Env = cleanGitEnv()
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	w, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	return w
}

func mentionPaths(t *testing.T, w *Workspace, mode, q string) []string {
	t.Helper()
	res, err := w.ListFiles(context.Background(), ListOptions{Mode: mode, Query: q})
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, f := range res.Files {
		p := f.Path
		if f.Kind == KindDir {
			p += "/"
		}
		out = append(out, p)
	}
	return out
}

// The file rows of Claude Code's "@" list, in its order (captured live:
// the agent and MCP rows it mixes in are left out here).
func TestMentionSearchMatchesClaudeCode(t *testing.T) {
	w := mentionWorkspace(t)
	for q, want := range map[string][]string{
		"s":    {"src/", "small.txt", "src/main.go", "src/sub/", "src/helper.go", "src/sub/deep.txt", "docs/", "docs/guide.md", "my notes.txt"},
		"ig":   {"src/main.go", ".gitignore", "pic.png"},
		"txt":  {"mid.txt", "huge.txt", "long.txt", "small.txt", "src/sub/deep.txt", "my notes.txt"},
		"e":    {".hidden", ".gitignore", "README.md", "huge.txt", "docs/guide.md", "my notes.txt", "src/helper.go", "src/sub/deep.txt"},
		"sr":   {"src/", "src/main.go", "src/sub/", "src/helper.go", "src/sub/deep.txt"},
		"sub/": {"src/sub/", "src/sub/deep.txt"},
		"gd":   {"docs/guide.md"},
		"READ": {"README.md"},
	} {
		if got := mentionPaths(t, w, ModeMention, q); !reflect.DeepEqual(got, want) {
			t.Errorf("@%s: got %q, want %q", q, got, want)
		}
	}
}

// An empty query lists the top level in directory order: every entry,
// hidden and ignored ones included, at most 15.
func TestMentionTopLevel(t *testing.T) {
	w := mentionWorkspace(t)
	got := mentionPaths(t, w, ModeMention, "")
	f, _ := os.Open(w.Root())
	names, _ := f.Readdirnames(-1)
	f.Close()
	if len(got) != min(len(names), 15) {
		t.Fatalf("got %d rows, want %d: %q", len(got), min(len(names), 15), got)
	}
	for i, n := range names[:len(got)] {
		if strings.TrimSuffix(got[i], "/") != n {
			t.Fatalf("row %d is %q, want %q (directory order)", i, got[i], n)
		}
	}
}

// Path completion: no hidden entries, directories first, then by name
// without regard to case, at most 10; a leading "./" stays (Claude Code
// 2.1.351, D347-40).
func TestMentionPathCompletion(t *testing.T) {
	w := mentionWorkspace(t)
	if got, want := mentionPaths(t, w, ModePath, "./"), []string{"./docs/", "./src/", "./doc.pdf", "./huge.txt", "./ignored.log", "./long.txt", "./mid.txt", "./my notes.txt", "./pic.png", "./README.md"}; !reflect.DeepEqual(got, want) {
		t.Errorf("@./: got %q, want %q", got, want)
	}
	if got, want := mentionPaths(t, w, ModePath, "./s"), []string{"./src/", "./small.txt"}; !reflect.DeepEqual(got, want) {
		t.Errorf("@./s: got %q, want %q", got, want)
	}
	if got, want := mentionPaths(t, w, ModePath, "src/s"), []string{"src/sub/"}; !reflect.DeepEqual(got, want) {
		t.Errorf("@src/s: got %q, want %q", got, want)
	}
	if !IsPathQuery("./") || !IsPathQuery("~") || IsPathQuery("src/") || IsPathQuery(".git") {
		t.Error("IsPathQuery does not follow Claude Code's test")
	}
}

// Claude Code's "@" index also holds the markdown files of the
// configuration folders (and the folders that hold them), with absolute
// paths; another file outside the working directory is not offered
// (captures cc-2.1.346/mention-outside-cwd q1, q2).
func TestMentionConfigFilesOutsideCwd(t *testing.T) {
	w := mentionWorkspace(t)
	home := t.TempDir()
	for _, f := range []string{"skills/zzprobe/SKILL.md", "skills/zzprobe/notes.txt", "commands/zzcmd.md", "other/zzoutside.md"} {
		p := filepath.Join(home, f)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	list := func(q string) []string {
		res, err := w.ListFiles(context.Background(), ListOptions{Mode: ModeMention, Query: q, ConfigRoots: []string{home, "relative", ""}})
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, f := range res.Files {
			p := f.Path
			if f.Kind == KindDir {
				p += "/"
			}
			out = append(out, p)
		}
		return out
	}
	h := filepath.ToSlash(home)
	got := list("zzprobe")
	want := []string{h + "/skills/zzprobe/", h + "/skills/zzprobe/SKILL.md"}
	if len(got) != 2 || !((got[0] == want[0] && got[1] == want[1]) || (got[0] == want[1] && got[1] == want[0])) {
		t.Fatalf("@zzprobe = %v, want %v", got, want)
	}
	if got := list("zzoutside"); len(got) != 0 {
		t.Fatalf("@zzoutside = %v, want nothing", got)
	}
	if got := list("zzcmd"); len(got) != 1 || got[0] != h+"/commands/zzcmd.md" {
		t.Fatalf("@zzcmd = %v", got)
	}
	if got := mentionPaths(t, w, ModeMention, "zzprobe"); len(got) != 0 {
		t.Fatalf("without config roots: %v", got)
	}
}
