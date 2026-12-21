package server_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// gitRepos is what the git methods add to their results for feature
// workspace_git_repos.
type gitRepos struct {
	IsRepo bool   `json:"is_repo"`
	Repo   string `json:"repo"`
	Repos  []struct {
		Path string `json:"path"`
		Root string `json:"root"`
		Name string `json:"name"`
	} `json:"repos"`
	Files []struct {
		Path string `json:"path"`
	} `json:"files"`
	Entries []struct {
		Path string `json:"path"`
	} `json:"entries"`
	Diff string `json:"diff"`
}

// D352-04: workspace.git_diff and workspace.git_status list the
// session's repositories with `repos: true` and read one of them with
// `repo`; a folder that is not one of them is refused; without either
// param the result is what it was.
func TestWorkspaceGitRepos(t *testing.T) {
	main := gitRepo(t, map[string]string{"a.txt": "one\n"})
	other := gitRepo(t, map[string]string{"b.txt": "one\n"})
	stranger := gitRepo(t, map[string]string{"c.txt": "one\n"})
	writeFile(t, main, "a.txt", "one\ntwo\n")
	writeFile(t, other, "b.txt", "one\ntwo\n")
	writeFile(t, other, "new.txt", "n\n")
	d, _ := startWS(t)
	c := d.Client(t)
	ctx := context.Background()
	sid := newSession(t, c, main, "controller")
	if _, err := c.SessionAddDir(ctx, sid, other); err != nil {
		t.Fatal(err)
	}
	caps, err := c.Capabilities(ctx)
	if err != nil || !contains(caps.Features, "workspace_git_repos") {
		t.Fatalf("feature workspace_git_repos not advertised: %v", err)
	}

	var plain map[string]any
	if err := c.Do(ctx, "workspace.git_diff", map[string]any{"session_id": sid}, &plain); err != nil {
		t.Fatal(err)
	}
	if _, has := plain["repos"]; has || plain["repo"] != nil {
		t.Fatalf("repos without being asked: %v", plain)
	}

	var first gitRepos
	if err := c.Do(ctx, "workspace.git_diff", map[string]any{"session_id": sid, "repos": true}, &first); err != nil {
		t.Fatal(err)
	}
	if len(first.Repos) != 2 || first.Repos[0].Path != main || first.Repos[0].Name != filepath.Base(main) || first.Repos[1].Path != other ||
		first.Repo != "" || len(first.Files) != 1 || first.Files[0].Path != "a.txt" {
		t.Fatalf("repos: %+v", first)
	}
	var second gitRepos
	if err := c.Do(ctx, "workspace.git_diff", map[string]any{"session_id": sid, "repo": other, "repos": true}, &second); err != nil {
		t.Fatal(err)
	}
	if !second.IsRepo || second.Repo != other || len(second.Repos) != 2 || len(second.Files) != 2 || !strings.Contains(second.Diff, "b/b.txt") || strings.Contains(second.Diff, "a.txt") {
		t.Fatalf("repo: %+v", second)
	}
	var st gitRepos
	if err := c.Do(ctx, "workspace.git_status", map[string]any{"session_id": sid, "repo": other}, &st); err != nil {
		t.Fatal(err)
	}
	if !st.IsRepo || st.Repo != other || len(st.Entries) != 2 || st.Repos != nil {
		t.Fatalf("status: %+v", st)
	}
	for _, method := range []string{"workspace.git_diff", "workspace.git_status"} {
		err := c.Do(ctx, method, map[string]any{"session_id": sid, "repo": stranger}, &st)
		if err == nil || !strings.Contains(err.Error(), "not a git repository of this session") {
			t.Fatalf("%s outside the session: %v", method, err)
		}
	}

	// A start folder that holds repositories: none by default, each by
	// name with `repo`.
	multi := t.TempDir()
	for _, n := range []string{"r1", "r2"} {
		if err := os.Rename(gitRepo(t, map[string]string{"f.txt": "one\n"}), filepath.Join(multi, n)); err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(multi, n), "f.txt", "one\n"+n+"\n")
	}
	sid2 := newSession(t, c, multi, "")
	var m gitRepos
	if err := c.Do(ctx, "workspace.git_diff", map[string]any{"session_id": sid2, "repos": true}, &m); err != nil {
		t.Fatal(err)
	}
	if m.IsRepo || len(m.Repos) != 2 || m.Repos[0].Name != "r1" || m.Repos[1].Name != "r2" {
		t.Fatalf("folder of repositories: %+v", m)
	}
	if err := c.Do(ctx, "workspace.git_diff", map[string]any{"session_id": sid2, "repo": m.Repos[1].Path}, &m); err != nil {
		t.Fatal(err)
	}
	if !m.IsRepo || !strings.Contains(m.Diff, "+r2") {
		t.Fatalf("second repository: %+v", m)
	}
}
