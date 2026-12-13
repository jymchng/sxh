package market

import (
	"context"
	"errors"
	"log/slog"
	"os/exec"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/envx"
)

// A GitHub marketplace ("owner/repo") is cloned as Claude Code 2.1.337
// clones it (bundle: the "github" case of the marketplace loader, F$e,
// L1n, EUt, xLo):
//
//   - with CLAUDE_CODE_PLUGIN_PREFER_HTTPS or CLAUDE_CODE_REMOTE set,
//     over HTTPS only ("Cloning via HTTPS: <url>");
//   - otherwise over SSH when `ssh -T git@github.com` authenticates
//     ("Cloning via SSH: <url>"), else over HTTPS ("SSH not configured,
//     cloning via HTTPS: <url>");
//   - when the first transport fails the other is tried ("<A> clone
//     failed, retrying with <B>: <url>"), and when both fail the error
//     names both attempts.
//
// Git never prompts on either transport (fetch.go).

// githubHost is the host of a github source.
const githubHost = "github.com"

func githubSSHURL(repo string) string   { return "git@" + githubHost + ":" + repo + ".git" }
func githubHTTPSURL(repo string) string { return "https://" + githubHost + "/" + repo + ".git" }

// preferHTTPS is Claude Code's eSn: either variable set to anything.
func preferHTTPS() bool {
	for _, name := range []string{"CLAUDE_CODE_REMOTE", "CLAUDE_CODE_PLUGIN_PREFER_HTTPS"} {
		if v, _ := envx.Lookup(name); v != "" {
			return true
		}
	}
	return false
}

// sshConfigured is Claude Code's L1n: `ssh -T` to GitHub in batch mode
// answers exit 1 with "successfully authenticated" when a key is set
// up. Anything else (no ssh, no key, unknown host key, a timeout) is
// "not configured" for the choice of the first transport.
func sshConfigured(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "ssh", "-T", "-o", "BatchMode=yes", "-o", "ConnectTimeout=2", "-o", "StrictHostKeyChecking=yes", "git@"+githubHost)
	out, err := cmd.CombinedOutput()
	var ee *exec.ExitError
	ok := errors.As(err, &ee) && ee.ExitCode() == 1 && strings.Contains(string(out), "successfully authenticated")
	slog.Debug("SSH config check", "configured", ok)
	return ok
}

func (m *Market) progress(text string) {
	if m.Progress != nil {
		m.Progress(text)
	}
}

// cloneGitHub clones a GitHub repository into dir over the transport
// Claude Code would choose, falling back to the other one.
func (m *Market) cloneGitHub(ctx context.Context, repo, ref, sha, dir string, sparse []string) (string, error) {
	ssh, https := githubSSHURL(repo), githubHTTPSURL(repo)
	if preferHTTPS() {
		m.progress("Cloning via HTTPS: " + https)
		return m.fetcher().Clone(ctx, https, ref, sha, dir, sparse)
	}
	probe := m.SSHConfigured
	if probe == nil {
		probe = sshConfigured
	}
	type attempt struct{ transport, url string }
	first, second := attempt{"HTTPS", https}, attempt{"SSH", ssh}
	if probe(ctx) {
		first, second = second, first
		m.progress("Cloning via SSH: " + ssh)
		slog.Info("SSH configured for GitHub, using SSH for " + repo)
	} else {
		m.progress("SSH not configured, cloning via HTTPS: " + https)
		slog.Info("SSH not configured for GitHub, using HTTPS for " + repo)
	}
	commit, err1 := m.fetcher().Clone(ctx, first.url, ref, sha, dir, sparse)
	if err1 == nil {
		return commit, nil
	}
	if ctx.Err() != nil {
		return "", err1
	}
	slog.Error(first.transport + " clone failed for marketplace " + repo + " (" + err1.Error() + "), falling back to " + second.transport)
	m.progress(first.transport + " clone failed, retrying with " + second.transport + ": " + second.url)
	commit, err2 := m.fetcher().Clone(ctx, second.url, ref, sha, dir, sparse)
	if err2 == nil {
		return commit, nil
	}
	slog.Error(second.transport + " clone fallback also failed for marketplace " + repo + ": " + err2.Error())
	if err1.Error() == err2.Error() {
		return "", err2
	}
	return "", errors.New("Fetching the marketplace from GitHub failed on both attempts. " +
		first.transport + " (" + first.url + "): " + err1.Error() + "\n\n" +
		second.transport + " (" + second.url + "): " + err2.Error())
}

// cloneSource clones a github or git marketplace source into dir.
func (m *Market) cloneSource(ctx context.Context, s Source, dir string) (string, error) {
	if s.Source == SourceGitHub {
		return m.cloneGitHub(ctx, s.Repo, s.Ref, "", dir, s.SparsePaths)
	}
	return m.fetcher().Clone(ctx, s.URL, s.Ref, "", dir, s.SparsePaths)
}
