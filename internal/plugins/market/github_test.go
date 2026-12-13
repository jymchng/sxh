package market

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// cloneFake is a Fetcher whose Clone writes a marketplace, or fails for
// the URLs in fail.
type cloneFake struct {
	fail map[string]string
	urls []string
}

func (f *cloneFake) Clone(_ context.Context, url, _, _, dir string, _ []string) (string, error) {
	f.urls = append(f.urls, url)
	if msg, bad := f.fail[url]; bad {
		return "", errors.New(msg)
	}
	p := filepath.Join(dir, ".claude-plugin", "marketplace.json")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return "", err
	}
	return "abc", os.WriteFile(p, []byte(`{"name":"gh-mkt","owner":{"name":"me"},"plugins":[]}`), 0o644)
}
func (f *cloneFake) Pull(context.Context, string, string) (string, error) { return "abc", nil }
func (f *cloneFake) Get(context.Context, string) ([]byte, error)          { return nil, errors.New("no") }
func (f *cloneFake) Tags(context.Context, string) ([]string, error)       { return nil, nil }

// A GitHub marketplace is cloned over SSH when SSH is set up for
// GitHub, over HTTPS otherwise and always under
// CLAUDE_CODE_PLUGIN_PREFER_HTTPS or CLAUDE_CODE_REMOTE; a failed
// transport falls back to the other (Claude Code 2.1.337, knowledge
// 07: marketplace sources).
func TestGitHubMarketplaceTransport(t *testing.T) {
	const ssh, https = "git@github.com:acme/tools.git", "https://github.com/acme/tools.git"
	cases := []struct {
		name     string
		env      map[string]string
		sshOK    bool
		fail     map[string]string
		urls     []string
		progress []string
		err      string
	}{
		{name: "ssh configured", sshOK: true, urls: []string{ssh}, progress: []string{"Cloning via SSH: " + ssh}},
		{name: "ssh not configured", urls: []string{https}, progress: []string{"SSH not configured, cloning via HTTPS: " + https}},
		{name: "prefer https", env: map[string]string{"CLAUDE_CODE_PLUGIN_PREFER_HTTPS": "1"}, sshOK: true, urls: []string{https}, progress: []string{"Cloning via HTTPS: " + https}},
		{name: "sxh name", env: map[string]string{"SXH_PLUGIN_PREFER_HTTPS": "1"}, sshOK: true, urls: []string{https}, progress: []string{"Cloning via HTTPS: " + https}},
		{name: "remote", env: map[string]string{"CLAUDE_CODE_REMOTE": "true"}, sshOK: true, urls: []string{https}, progress: []string{"Cloning via HTTPS: " + https}},
		{name: "ssh fails, https works", sshOK: true, fail: map[string]string{ssh: "denied"}, urls: []string{ssh, https},
			progress: []string{"Cloning via SSH: " + ssh, "SSH clone failed, retrying with HTTPS: " + https}},
		{name: "https fails, ssh works", fail: map[string]string{https: "401"}, urls: []string{https, ssh},
			progress: []string{"SSH not configured, cloning via HTTPS: " + https, "HTTPS clone failed, retrying with SSH: " + ssh}},
		{name: "both fail", fail: map[string]string{https: "no https", ssh: "no ssh"}, urls: []string{https, ssh},
			progress: []string{"SSH not configured, cloning via HTTPS: " + https, "HTTPS clone failed, retrying with SSH: " + ssh},
			err:      "Fetching the marketplace from GitHub failed on both attempts. HTTPS (" + https + "): no https\n\nSSH (" + ssh + "): no ssh"},
		{name: "prefer https fails alone", env: map[string]string{"CLAUDE_CODE_PLUGIN_PREFER_HTTPS": "1"}, fail: map[string]string{https: "no https"},
			urls: []string{https}, progress: []string{"Cloning via HTTPS: " + https}, err: "no https"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			for _, n := range []string{"CLAUDE_CODE_PLUGIN_PREFER_HTTPS", "SXH_PLUGIN_PREFER_HTTPS", "CLAUDE_CODE_REMOTE", "SXH_REMOTE"} {
				t.Setenv(n, c.env[n])
			}
			m, _, _ := fixture(t)
			f := &cloneFake{fail: c.fail}
			var progress []string
			m.Fetch, m.SSHConfigured, m.Progress = f, func(context.Context) bool { return c.sshOK }, func(s string) { progress = append(progress, s) }
			src, err := ParseSource("acme/tools", "")
			if err != nil {
				t.Fatal(err)
			}
			added, err := m.AddMarketplace(context.Background(), src, "")
			if c.err != "" {
				wantErr(t, err, c.err)
			} else if err != nil || added.Name != "gh-mkt" {
				t.Fatalf("add = %+v, %v", added, err)
			}
			if !reflect.DeepEqual(f.urls, c.urls) {
				t.Errorf("cloned %v, want %v", f.urls, c.urls)
			}
			if !reflect.DeepEqual(progress, c.progress) {
				t.Errorf("progress %q, want %q", progress, c.progress)
			}
		})
	}
}
