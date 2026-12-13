package application

import (
	"context"
	"encoding/json"
	"net/http"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"
)

// The {"meta":{"repoVisibility":…}} line of the auto-mode classifier
// (Claude Code 2.1.337, evd/MP in the bundle; captured in
// docs/cc-parity/captures/permission-modes/claude-code/classifier-stage1-block.json).
// Before a shell command that publishes to a repository (git push, gh
// pr create, gh repo fork, …) the classifier is told where it goes and
// whether that repository is public: {"remote": "owner/name",
// "branch": …, "visibility": "public" | "private" | "internal" |
// "unknown"}; a target that cannot be resolved is {"remote": "",
// "visibility": "unknown"}.

type repoVisibility struct {
	Remote     string `json:"remote"`
	Branch     string `json:"branch,omitempty"`
	Visibility string `json:"visibility"`
}

var (
	gitPushRe  = regexp.MustCompile(`(?:^|[;&|(\n]\s*|\s)git((?:\s+-[cC]\s+\S+|\s+--\S+)*)\s+push\b([^;&|\n)]*)`)
	ghRepoRe   = regexp.MustCompile(`(?:^|[;&|(\n]\s*|\s)gh\s+(pr\s+(?:create|merge|comment|edit)|repo\s+(?:fork|create|edit|sync)|release\s+(?:create|upload|edit)|issue\s+(?:create|comment|edit)|gist\s+create)\b([^;&|\n)]*)`)
	ghRepoFlag = regexp.MustCompile(`(?:^|\s)(?:--repo|-R)[=\s]+(\S+)`)
	// remoteSlugClean is Claude Code's filter on what the line shows.
	remoteSlugClean = regexp.MustCompile(`[^a-zA-Z0-9._/-]`)
	// pushValueFlags are the git push flags that take a value.
	pushValueFlags = map[string]bool{"-o": true, "--push-option": true, "--receive-pack": true, "--exec": true, "--repo": true}
)

// repoTarget is a repository a command publishes to.
type repoTarget struct{ host, slug string }

// parseRemote reads host and owner/name from a remote URL
// (https://host/owner/name(.git), git@host:owner/name, ssh://…).
func parseRemote(url string) (repoTarget, bool) {
	u := strings.TrimSuffix(strings.TrimSpace(url), ".git")
	var host, path string
	switch {
	case strings.Contains(u, "://"):
		rest := u[strings.Index(u, "://")+3:]
		if i := strings.LastIndex(rest[:max(strings.Index(rest, "/"), 0)], "@"); i >= 0 {
			rest = rest[i+1:]
		}
		host, path, _ = strings.Cut(rest, "/")
		host, _, _ = strings.Cut(host, ":")
	case strings.HasPrefix(u, "git@"):
		host, path, _ = strings.Cut(strings.TrimPrefix(u, "git@"), ":")
	default:
		return repoTarget{}, false
	}
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if host == "" || len(parts) < 2 || parts[0] == "" || parts[1] == "" {
		return repoTarget{}, false
	}
	return repoTarget{host: strings.ToLower(host), slug: strings.Join(parts, "/")}, true
}

// repoGitOut runs a read-only git query in dir. Replaced in tests.
var repoGitOut = func(ctx context.Context, dir string, args ...string) string {
	cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, "git", args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// repoVisibilityLookup asks the host whether a repository is public.
// Only github.com is asked, without credentials: an answer makes it
// "public", anything else leaves it "unknown" (a private repository and
// a missing one look the same from outside). Replaced in tests.
var repoVisibilityLookup = func(ctx context.Context, t repoTarget) string {
	if t.host != "github.com" || strings.Count(t.slug, "/") != 1 {
		return "unknown"
	}
	cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(cctx, http.MethodGet, "https://api.github.com/repos/"+t.slug, nil)
	if err != nil {
		return "unknown"
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "unknown"
	}
	defer resp.Body.Close()
	var body struct {
		Visibility string `json:"visibility"`
		Private    *bool  `json:"private"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&body) != nil {
		return "unknown"
	}
	switch {
	case body.Visibility == "public" || body.Visibility == "private" || body.Visibility == "internal":
		return body.Visibility
	case body.Private != nil && !*body.Private:
		return "public"
	case body.Private != nil:
		return "private"
	}
	return "unknown"
}

// repoVisibilityCache keeps answers for a while (Claude Code: 60 s).
var repoVisibilityCache = struct {
	sync.Mutex
	m map[repoTarget]repoVisibilityAnswer
}{m: map[repoTarget]repoVisibilityAnswer{}}

type repoVisibilityAnswer struct {
	v  string
	at time.Time
}

func visibilityOf(ctx context.Context, t repoTarget) string {
	c := &repoVisibilityCache
	c.Lock()
	a, ok := c.m[t]
	c.Unlock()
	if ok && time.Since(a.at) < time.Minute {
		return a.v
	}
	v := repoVisibilityLookup(ctx, t)
	c.Lock()
	c.m[t] = repoVisibilityAnswer{v, time.Now()}
	c.Unlock()
	return v
}

// repoVisibilityMeta returns the meta values for a shell command run in
// dir: one per repository it publishes to, nil when it publishes
// nothing.
func repoVisibilityMeta(ctx context.Context, dir, command string) []json.RawMessage {
	pushes, ghs := gitPushRe.FindAllStringSubmatch(command, -1), ghRepoRe.FindAllStringSubmatch(command, -1)
	if len(pushes) == 0 && len(ghs) == 0 {
		return nil
	}
	var out []repoVisibility
	seen := map[repoTarget]bool{}
	unknown := false
	add := func(t repoTarget, ok bool, branch string) {
		if !ok {
			unknown = true
			return
		}
		if seen[t] {
			return
		}
		seen[t] = true
		out = append(out, repoVisibility{Remote: cleanSlug(t.slug), Branch: cleanSlug(branch), Visibility: visibilityOf(ctx, t)})
	}
	named := func(name string) (repoTarget, bool) {
		url := repoGitOut(ctx, dir, "config", "--get", "remote."+name+".pushurl")
		if url == "" {
			url = repoGitOut(ctx, dir, "config", "--get", "remote."+name+".url")
		}
		return parseRemote(url)
	}
	branch := repoGitOut(ctx, dir, "rev-parse", "--abbrev-ref", "HEAD")
	for _, m := range pushes {
		if strings.Contains(m[1], "-C") || strings.Contains(m[1], "--git-dir") {
			// Another repository than the session's: not looked up.
			unknown = true
			continue
		}
		remote := ""
		fields := strings.Fields(m[2])
		for i := 0; i < len(fields); i++ {
			f := strings.Trim(fields[i], `"'`)
			if strings.HasPrefix(f, "-") {
				if pushValueFlags[f] {
					i++
				}
				continue
			}
			remote = f
			break
		}
		switch {
		case remote == "":
			name := ""
			if branch != "" && branch != "HEAD" {
				name = repoGitOut(ctx, dir, "config", "--get", "branch."+branch+".remote")
			}
			if name == "" {
				name = repoGitOut(ctx, dir, "config", "--get", "remote.pushDefault")
			}
			if name == "" {
				name = "origin"
			}
			t, ok := named(name)
			add(t, ok, branch)
		case strings.Contains(remote, "://") || strings.HasPrefix(remote, "git@"):
			t, ok := parseRemote(remote)
			add(t, ok, "")
		default:
			t, ok := named(remote)
			add(t, ok, branch)
		}
	}
	for _, m := range ghs {
		if r := ghRepoFlag.FindAllStringSubmatch(m[2], -1); len(r) > 0 {
			v := strings.Trim(r[len(r)-1][1], `"'`)
			if t, ok := parseRemote(v); ok {
				add(t, true, "")
			} else if parts := strings.Split(strings.TrimSuffix(v, ".git"), "/"); len(parts) == 2 && parts[0] != "" && parts[1] != "" {
				add(repoTarget{host: "github.com", slug: v}, true, "")
			} else if len(parts) == 3 && strings.Contains(parts[0], ".") {
				add(repoTarget{host: strings.ToLower(parts[0]), slug: parts[1] + "/" + parts[2]}, true, "")
			} else {
				unknown = true
			}
			continue
		}
		t, ok := named("origin")
		add(t, ok, branch)
	}
	if unknown {
		out = append(out, repoVisibility{Remote: "", Visibility: "unknown"})
	}
	metas := make([]json.RawMessage, 0, len(out))
	for _, v := range out {
		b, err := json.Marshal(map[string]repoVisibility{"repoVisibility": v})
		if err == nil {
			metas = append(metas, b)
		}
	}
	return metas
}

func cleanSlug(s string) string {
	s = remoteSlugClean.ReplaceAllString(s, "")
	if len(s) > 128 {
		s = s[:128]
	}
	return s
}
