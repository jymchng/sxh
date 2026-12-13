package application

import (
	"context"
	"encoding/json"
	"os/exec"
	"testing"
)

// The git_state member of the classifier context (OWN-030): the root,
// the branch and the remotes of a repository, no status.
func TestClassifierContextGitState(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	dir := t.TempDir()
	for _, args := range [][]string{
		{"init", "-q", "-b", "work"},
		{"-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "--allow-empty", "-m", "first"},
		{"remote", "add", "origin", "git@github.com:Acme/widgets.git"},
		{"remote", "add", "mirror", "https://user:secret@git.example.com:8443/team/widgets"},
		{"remote", "add", "disk", "/srv/git/widgets.git"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	var g struct {
		Cwd, Root  string
		Branch     *string
		Status     any
		Error      string
		Visibility struct {
			Origin     *gitRemote
			PushRemote *string `json:"push_remote"`
			Remotes    []gitRemote
		}
	}
	raw := gitState(context.Background(), dir)
	if err := json.Unmarshal(raw, &g); err != nil {
		t.Fatal(err)
	}
	if g.Error != "" || g.Branch == nil || *g.Branch != "work" || g.Status != nil || g.Root == "" {
		t.Fatalf("git_state = %s", raw)
	}
	if o := g.Visibility.Origin; o == nil || o.Host != "github.com" || o.Remote != "Acme/widgets" || o.Visibility != "unknown" {
		t.Fatalf("origin = %s", raw)
	}
	if g.Visibility.PushRemote == nil || *g.Visibility.PushRemote != "origin" {
		t.Fatalf("push_remote = %s", raw)
	}
	if len(g.Visibility.Remotes) != 2 {
		t.Fatalf("remotes = %s", raw)
	}
	for _, r := range g.Visibility.Remotes {
		if r.Name == "mirror" && (r.Host != "git.example.com" || r.Remote != "team/widgets") {
			t.Fatalf("mirror = %+v", r)
		}
	}
	for url, want := range map[string][2]string{
		"https://github.com/a/b.git":  {"github.com", "a/b"},
		"ssh://git@Host.example/a/b/": {"host.example", "a/b"},
		"git@gitlab.com:group/sub/p":  {"gitlab.com", "group/sub/p"},
		"../other":                    {"", ""},
		"/abs/path.git":               {"", ""},
		"file:///srv/x.git":           {"", "srv/x"},
	} {
		h, s := remoteHostSlug(url)
		if url == "file:///srv/x.git" {
			if h != "" {
				t.Errorf("%s: host %q", url, h)
			}
			continue
		}
		if h != want[0] || s != want[1] {
			t.Errorf("%s: %q %q", url, h, s)
		}
	}
}
