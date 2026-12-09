package workspace

import (
	"context"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// LAUNCH-19: `--worktree "#7"` (or the pull request's URL) names the
// worktree pr-7 and starts it from the pull request's head.
func TestPullRequestWorktree(t *testing.T) {
	for in, want := range map[string]int{"#7": 7, " #123 ": 123, "https://github.com/o/r/pull/45": 45, "https://github.com/o/r/pull/45/files": 45,
		"7": 0, "#x": 0, "feature": 0, "https://github.com/o/r/issues/45": 0} {
		if n, ok := PullRequestNumber(in); n != want || ok != (want > 0) {
			t.Errorf("%q: %d %v", in, n, ok)
		}
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	dir := t.TempDir()
	origin, clone := filepath.Join(dir, "origin"), filepath.Join(dir, "clone")
	git := func(d string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", d, "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	if err := os.MkdirAll(origin, 0o755); err != nil {
		t.Fatal(err)
	}
	git(origin, "init", "-q")
	git(origin, "commit", "-q", "--allow-empty", "-m", "base")
	git(dir, "clone", "-q", origin, clone)
	git(origin, "commit", "-q", "--allow-empty", "-m", "the pull request")
	head := git(origin, "rev-parse", "HEAD")
	git(origin, "update-ref", "refs/pull/7/head", head)
	git(origin, "reset", "-q", "--hard", "HEAD~1")

	sha, err := FetchPullRequest(context.Background(), clone, 7)
	if err != nil || sha != head {
		t.Fatalf("fetch: %q %v, want %s", sha, err, head)
	}
	wt, err := CreateSessionWorktree(context.Background(), WorktreeSpec{Repo: clone, Name: PullRequestWorktreeName(7), Base: sha, BaseDir: filepath.Join(dir, "wts")})
	if err != nil {
		t.Fatal(err)
	}
	if got := git(wt.Path, "rev-parse", "HEAD"); got != head || wt.Name != "pr-7" {
		t.Fatalf("worktree %s at %s, want pr-7 at %s", wt.Name, got, head)
	}
	if _, err := FetchPullRequest(context.Background(), clone, 99); err == nil || !strings.Contains(err.Error(), "could not fetch pull request #99 from origin") {
		t.Fatalf("missing pull request: %v", err)
	}
}

// LAUNCH-19: the pull request fetch runs with the user's git environment,
// so a private repository is fetched through the user's credential
// helper; the daemon's other git commands do not see the user's config.
func TestPullRequestFetchUsesCredentialHelper(t *testing.T) {
	gitPath, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git is not installed")
	}
	execPath, err := exec.Command("git", "--exec-path").Output()
	if err != nil {
		t.Skip("git --exec-path failed")
	}
	backend := filepath.Join(strings.TrimSpace(string(execPath)), "git-http-backend")
	if _, err := os.Stat(backend); err != nil {
		t.Skip("git-http-backend is not installed")
	}
	dir := t.TempDir()
	git := func(d string, args ...string) string {
		t.Helper()
		cmd := exec.Command(gitPath, append([]string{"-C", d, "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	origin := filepath.Join(dir, "srv", "origin.git")
	work := filepath.Join(dir, "work")
	for _, d := range []string{origin, work} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	git(origin, "init", "-q", "--bare")
	git(work, "init", "-q")
	git(work, "commit", "-q", "--allow-empty", "-m", "the pull request")
	head := git(work, "rev-parse", "HEAD")
	git(work, "push", "-q", origin, "HEAD:refs/pull/7/head")

	// A private remote: smart HTTP behind basic authentication.
	cgiHandler := &cgi.Handler{Path: backend, Env: []string{"GIT_PROJECT_ROOT=" + filepath.Join(dir, "srv"), "GIT_HTTP_EXPORT_ALL=1"}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u, p, ok := r.BasicAuth(); !ok || u != "alice" || p != "s3cret" {
			w.Header().Set("WWW-Authenticate", `Basic realm="private"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		cgiHandler.ServeHTTP(w, r)
	}))
	defer srv.Close()

	clone := filepath.Join(dir, "clone")
	if err := os.MkdirAll(clone, 0o755); err != nil {
		t.Fatal(err)
	}
	git(clone, "init", "-q")
	git(clone, "remote", "add", "origin", srv.URL+"/origin.git")

	// The user's global git config names a credential helper that
	// records its use.
	home := filepath.Join(dir, "home")
	marker := filepath.Join(dir, "helper-used")
	helper := filepath.Join(dir, "helper.sh")
	script := "#!/bin/sh\necho \"$1\" >> '" + marker + "'\nif [ \"$1\" = get ]; then echo username=alice; echo password=s3cret; fi\n"
	if err := os.WriteFile(helper, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".gitconfig"), []byte("[credential]\n\thelper = "+helper+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("GIT_CONFIG_GLOBAL", "")
	os.Unsetenv("GIT_CONFIG_GLOBAL")
	t.Setenv("GIT_DIR", filepath.Join(dir, "elsewhere")) // must not redirect the fetch

	sha, err := FetchPullRequest(context.Background(), clone, 7)
	if err != nil || sha != head {
		t.Fatalf("fetch: %q %v, want %s", sha, err, head)
	}
	used, _ := os.ReadFile(marker)
	if !strings.Contains(string(used), "get") {
		t.Fatalf("the credential helper was not asked: %q", used)
	}
	// The daemon's other git commands keep the clean environment.
	if out, _ := NewGit(clone).run(context.Background(), "config", "--get", "credential.helper"); out != "" {
		t.Fatalf("a clean git command saw the user's config: %q", out)
	}
	// Without the helper the fetch fails without prompting.
	if err := os.WriteFile(filepath.Join(home, ".gitconfig"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := FetchPullRequest(context.Background(), clone, 7); err == nil || !strings.Contains(err.Error(), "could not fetch pull request #7 from origin") {
		t.Fatalf("fetch without credentials: %v", err)
	}
}

func TestUserGitEnv(t *testing.T) {
	env := UserGitEnv([]string{"HOME=/h", "GIT_DIR=/x", "GIT_WORK_TREE=/y", "SSH_AUTH_SOCK=/s", "GIT_TERMINAL_PROMPT=1"})
	want := []string{"HOME=/h", "SSH_AUTH_SOCK=/s", "GIT_TERMINAL_PROMPT=0"}
	if strings.Join(env, ",") != strings.Join(want, ",") {
		t.Fatalf("env %v, want %v", env, want)
	}
}
