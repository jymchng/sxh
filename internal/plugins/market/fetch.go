package market

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Fetcher fetches what lives outside the machine.
type Fetcher interface {
	// Clone clones a git repository into dir (which does not exist), at
	// ref ("" = the default branch) and, when sha is set, at that commit.
	// It returns the commit checked out.
	Clone(ctx context.Context, url, ref, sha, dir string, sparse []string) (commit string, err error)
	// Pull brings an existing clone to the tip of ref ("" = its branch)
	// and returns the commit.
	Pull(ctx context.Context, dir, ref string) (commit string, err error)
	// Get downloads a URL.
	Get(ctx context.Context, url string) ([]byte, error)
	// Tags lists the tag names of a git repository.
	Tags(ctx context.Context, url string) ([]string, error)
}

func (m *Market) fetcher() Fetcher {
	if m.Fetch != nil {
		return m.Fetch
	}
	return gitFetcher{}
}

// gitFetcher uses the git binary and net/http. Git never prompts
// (GIT_TERMINAL_PROMPT=0, batch-mode ssh), as in Claude Code: a
// repository that needs credentials the helpers cannot give fails.
type gitFetcher struct{}

const gitTimeout = 2 * time.Minute

func git(ctx context.Context, dir string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()
	// Claude Code 2.1.353: plugin and marketplace git commands switch
	// the Git LFS filters off, so a repository that uses LFS clones
	// without git-lfs (its files come as pointers; hasLFSPointers).
	args = append([]string{"-c", "filter.lfs.smudge=", "-c", "filter.lfs.process=", "-c", "filter.lfs.required=false"}, args...)
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_ASKPASS=", "GIT_SSH_COMMAND=ssh -o BatchMode=yes -o StrictHostKeyChecking=yes")
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if errors.Is(err, exec.ErrNotFound) {
			return "", errors.New("git is not installed")
		}
		if msg == "" {
			msg = err.Error()
		}
		return "", errors.New(msg)
	}
	return strings.TrimSpace(string(out)), nil
}

func (gitFetcher) Clone(ctx context.Context, url, ref, sha, dir string, sparse []string) (string, error) {
	if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
		return "", err
	}
	args := []string{"-c", "core.hooksPath=/dev/null", "clone", "--quiet"}
	if sha == "" {
		args = append(args, "--depth", "1")
	}
	if ref != "" {
		args = append(args, "--branch", ref)
	}
	if len(sparse) > 0 {
		args = append(args, "--filter=blob:none", "--sparse")
	}
	args = append(args, "--", url, dir)
	if _, err := git(ctx, "", args...); err != nil {
		_ = os.RemoveAll(dir)
		return "", fmt.Errorf("Failed to clone %s: %v", url, err)
	}
	if len(sparse) > 0 {
		if _, err := git(ctx, dir, append([]string{"sparse-checkout", "set", "--"}, sparse...)...); err != nil {
			_ = os.RemoveAll(dir)
			return "", fmt.Errorf("Failed to set the sparse checkout of %s: %v", url, err)
		}
	}
	if sha != "" {
		if _, err := git(ctx, dir, "-c", "core.hooksPath=/dev/null", "checkout", "--quiet", sha); err != nil {
			_ = os.RemoveAll(dir)
			return "", fmt.Errorf("Failed to check out %s of %s: %v", sha, url, err)
		}
	}
	return git(ctx, dir, "rev-parse", "HEAD")
}

func (gitFetcher) Pull(ctx context.Context, dir, ref string) (string, error) {
	args := []string{"-c", "core.hooksPath=/dev/null", "fetch", "--quiet", "--depth", "1", "origin"}
	if ref != "" {
		args = append(args, ref)
	}
	if _, err := git(ctx, dir, args...); err != nil {
		return "", err
	}
	if _, err := git(ctx, dir, "-c", "core.hooksPath=/dev/null", "reset", "--quiet", "--hard", "FETCH_HEAD"); err != nil {
		return "", err
	}
	return git(ctx, dir, "rev-parse", "HEAD")
}

func (gitFetcher) Tags(ctx context.Context, url string) ([]string, error) {
	out, err := git(ctx, "", "ls-remote", "--tags", "--refs", "--", url)
	if err != nil {
		return nil, err
	}
	var tags []string
	for _, line := range strings.Split(out, "\n") {
		if _, ref, ok := strings.Cut(line, "\t"); ok {
			if t, ok := strings.CutPrefix(ref, "refs/tags/"); ok {
				tags = append(tags, t)
			}
		}
	}
	return tags, nil
}

// lfsPointerPrefix starts a Git LFS pointer file.
const lfsPointerPrefix = "version https://git-lfs.github.com/spec/v1"

// hasLFSPointers reports whether a fetched plugin folder holds a Git
// LFS pointer in place of a file (pointers are small text files).
func hasLFSPointers(dir string) bool {
	found := false
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || found {
			return filepath.SkipAll
		}
		if d.IsDir() {
			if d.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		info, err := d.Info()
		if err != nil || !info.Mode().IsRegular() || info.Size() < int64(len(lfsPointerPrefix)) || info.Size() > 1024 {
			return nil
		}
		f, err := os.Open(p)
		if err != nil {
			return nil
		}
		defer f.Close()
		buf := make([]byte, len(lfsPointerPrefix))
		if _, err := io.ReadFull(f, buf); err == nil && string(buf) == lfsPointerPrefix {
			found = true
			return filepath.SkipAll
		}
		return nil
	})
	return found
}

// maxDownload bounds a downloaded marketplace.json.
const maxDownload = 16 << 20

func (gitFetcher) Get(ctx context.Context, url string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("Failed to download %s: %v. Check your internet connection and the URL", url, err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Failed to download %s: HTTP %d", url, res.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, maxDownload+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxDownload {
		return nil, fmt.Errorf("%s is larger than %d bytes", url, maxDownload)
	}
	return b, nil
}

// copyTree copies a plugin folder, leaving out its .git directory. A
// symbolic link is copied only when it stays inside the folder.
func copyTree(src, dst string) error {
	root, err := filepath.EvalSymlinks(src)
	if err != nil {
		return err
	}
	return filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		target := filepath.Join(dst, rel)
		switch {
		case d.IsDir():
			if rel != "." && d.Name() == ".git" {
				return filepath.SkipDir
			}
			return os.MkdirAll(target, 0o755)
		case d.Type()&fs.ModeSymlink != 0:
			real, err := filepath.EvalSymlinks(p)
			if err != nil || (real != root && !strings.HasPrefix(real, root+string(filepath.Separator))) {
				return nil // a link that leads outside the plugin is not copied
			}
			link, err := os.Readlink(p)
			if err != nil || filepath.IsAbs(link) {
				return nil
			}
			return os.Symlink(link, target)
		case d.Type().IsRegular():
			info, err := d.Info()
			if err != nil {
				return err
			}
			in, err := os.Open(p)
			if err != nil {
				return err
			}
			defer in.Close()
			out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, info.Mode().Perm()|0o600)
			if err != nil {
				return err
			}
			if _, err := io.Copy(out, in); err != nil {
				out.Close()
				return err
			}
			return out.Close()
		}
		return nil
	})
}
