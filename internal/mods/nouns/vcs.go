package nouns

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/sxh-io/sxh/internal/jsrt"
	"github.com/sxh-io/sxh/internal/mods/host"
	"github.com/sxh-io/sxh/internal/workspace/wtlock"
)

// $.vcs: version control, whichever system keeps the folder. Each member
// is the engine event of its name; beneath the hooks the engine answers
// for Git (GitCore).
func init() {
	m := func(name string) host.Method {
		return host.Method{Name: name, Call: func(c *host.Call) (host.Value, error) { return vcsCall(c, name) }}
	}
	host.RegisterNoun(host.NounFunc{N: "vcs", M: []host.Method{m("detect"), m("diff"), m("isolate"), m("list"), m("status"), m("release")}})
}

func vcsCall(c *host.Call, name string) (host.Value, error) {
	a, ok := c.Arg(0).(*jsrt.Object)
	if !ok || jsrt.StringField(a, "path") == "" && name != "isolate" {
		return nil, errors.New("takes { path, ... }")
	}
	e := a.Clone()
	for _, k := range []string{"path", "from"} {
		if p := jsrt.StringField(e, k); p != "" {
			e.Set(k, resolve(c, p))
		}
	}
	switch name {
	case "diff":
		if _, ok := e.Get("base"); !ok {
			e.Set("base", "head")
		}
	case "isolate":
		if _, ok := e.Get("base"); !ok {
			e.Set("base", "head")
		}
		if _, ok := e.Get("for"); !ok {
			e.Set("for", "agent")
		}
		if jsrt.StringField(e, "from") == "" {
			e.Set("from", cwdOf(c))
		}
	case "release":
		if _, ok := e.Get("isDiscard"); !ok {
			e.Set("isDiscard", false)
		}
	}
	owner := c.Mod.Name
	return c.Raise(host.Event{Name: "vcs." + name, Input: e, Core: func(ctx context.Context, e host.Value) (host.Value, error) {
		return GitCore(ctx, name, e, owner)
	}})
}

// GitCore is the engine's answer beneath the vcs.* hooks: Git's. owner is
// the mod whose isolate made a worktree ("" for the engine's own).
func GitCore(ctx context.Context, name string, e host.Value, owner string) (host.Value, error) {
	switch name {
	case "detect":
		return gitDetect(ctx, jsrt.StringField(e, "path")), nil
	case "diff":
		return gitDiff(ctx, e), nil
	case "isolate":
		return gitIsolate(ctx, e, owner), nil
	case "list":
		return gitList(ctx, jsrt.StringField(e, "path")), nil
	case "status":
		return gitStatus(ctx, e, owner), nil
	case "release":
		return gitRelease(ctx, e, owner), nil
	}
	return nil, fmt.Errorf("no vcs.%s", name)
}

func git(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-c", "core.hooksPath=" + os.DevNull}, args...)...)
	cmd.Dir = dir
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(errb.String())
		if msg == "" {
			msg = err.Error()
		}
		return out.String(), errors.New(msg)
	}
	return out.String(), nil
}

func line(ctx context.Context, dir string, args ...string) string {
	s, err := git(ctx, dir, args...)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(s)
}

func orNull(s string) host.Value {
	if s == "" {
		return nil
	}
	return s
}

func dirOf(p string) string {
	if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
		return filepath.Dir(p)
	}
	return p
}

func gitDetect(ctx context.Context, path string) host.Value {
	dir := dirOf(path)
	root := line(ctx, dir, "rev-parse", "--show-toplevel")
	if root == "" {
		return nil
	}
	var main string
	common := line(ctx, dir, "rev-parse", "--path-format=absolute", "--git-common-dir")
	gitDir := line(ctx, dir, "rev-parse", "--path-format=absolute", "--git-dir")
	if common != "" && gitDir != "" && filepath.Clean(common) != filepath.Clean(gitDir) {
		main = filepath.Dir(common)
	}
	branch := line(ctx, dir, "symbolic-ref", "--quiet", "--short", "HEAD")
	def := strings.TrimPrefix(line(ctx, dir, "symbolic-ref", "--quiet", "--short", "refs/remotes/origin/HEAD"), "origin/")
	return jsrt.NewObject("vcs", "git", "root", root, "mainRoot", orNull(main), "revision", orNull(line(ctx, dir, "rev-parse", "HEAD")),
		"branch", orNull(branch), "defaultBranch", orNull(def), "remote", orNull(line(ctx, dir, "remote", "get-url", "origin")))
}

func gitDiff(ctx context.Context, e host.Value) host.Value {
	if v := jsrt.StringField(e, "vcs"); v != "" && v != "git" {
		return jsrt.NewObject("unknown", nil)
	}
	dir := dirOf(jsrt.StringField(e, "path"))
	if line(ctx, dir, "rev-parse", "--show-toplevel") == "" {
		return jsrt.NewObject("unknown", "not in a Git working copy")
	}
	base := "HEAD"
	if jsrt.StringField(e, "base") == "default" {
		def := line(ctx, dir, "symbolic-ref", "--quiet", "--short", "refs/remotes/origin/HEAD")
		if def == "" {
			return jsrt.NewObject("unknown", "the repository names no default branch")
		}
		if mb := line(ctx, dir, "merge-base", "HEAD", def); mb != "" {
			base = mb
		} else {
			base = def
		}
	}
	rev := line(ctx, dir, "rev-parse", base)
	if rev == "" {
		return jsrt.NewObject("unknown", "the base has no commit")
	}
	var paths []string
	if pv, ok := jsrt.Field(e, "paths"); ok {
		if list, ok := pv.([]any); ok {
			for _, p := range list {
				if s, ok := p.(string); ok {
					paths = append(paths, s)
				}
			}
		}
	}
	stat, _ := jsrt.Field(e, "isStatOnly")
	args := append([]string{"diff", "--numstat", "-M", "-z", rev, "--"}, paths...)
	out, err := git(ctx, dir, args...)
	if err != nil {
		return jsrt.NewObject("unknown", err.Error())
	}
	files := []any{}
	fields := strings.Split(out, "\x00")
	for i := 0; i < len(fields); i++ {
		f := fields[i]
		if f == "" {
			continue
		}
		parts := strings.SplitN(f, "\t", 3)
		if len(parts) < 3 {
			continue
		}
		path, from := parts[2], any(nil)
		if path == "" && i+2 < len(fields) { // a rename: old\0new
			from, path = fields[i+1], fields[i+2]
			i += 2
		}
		bin := parts[0] == "-"
		add, _ := strconv.Atoi(parts[0])
		rem, _ := strconv.Atoi(parts[1])
		fo := jsrt.NewObject("path", path, "renamedFrom", from, "added", float64(add), "removed", float64(rem), "isBinary", bin, "isUntracked", false)
		if stat != true && !bin {
			fo.Set("patch", line(ctx, dir, "diff", "-M", rev, "--", path))
		}
		files = append(files, fo)
	}
	untracked, _ := git(ctx, dir, append([]string{"ls-files", "--others", "--exclude-standard", "-z", "--"}, paths...)...)
	for _, p := range strings.Split(untracked, "\x00") {
		if p == "" {
			continue
		}
		b, _ := os.ReadFile(filepath.Join(dir, p))
		bin := bytes.IndexByte(b, 0) >= 0
		n := 0
		if !bin && len(b) > 0 {
			n = bytes.Count(b, []byte("\n"))
			if b[len(b)-1] != '\n' {
				n++
			}
		}
		files = append(files, jsrt.NewObject("path", p, "renamedFrom", nil, "added", float64(n), "removed", 0.0, "isBinary", bin, "isUntracked", true))
	}
	return jsrt.NewObject("base", rev, "files", files)
}

// made are the worktrees the engine made on a mod's own isolate in this
// process: path -> { owner, name, branch, since }.
type madeCopy struct{ owner, name, branch, since string }

var (
	madeMu sync.Mutex
	made   = map[string]madeCopy{}
)

var isolateNameRE = regexp.MustCompile(`^[A-Za-z0-9._/-]{1,64}$`)

func gitIsolate(ctx context.Context, e host.Value, owner string) host.Value {
	name := jsrt.StringField(e, "name")
	from := dirOf(jsrt.StringField(e, "from"))
	if !isolateNameRE.MatchString(name) || strings.Contains("/"+name, "/-") || strings.Contains(name, "..") {
		return jsrt.NewObject("deny", fmt.Sprintf("%q is no name for a working copy", name))
	}
	if strings.HasPrefix(name, "agent-") {
		return jsrt.NewObject("deny", fmt.Sprintf("%q has the form of an agent's working copy", name))
	}
	root := line(ctx, from, "rev-parse", "--show-toplevel")
	if root == "" {
		return jsrt.NewObject("deny", "the folder is in no Git working copy")
	}
	if common := line(ctx, from, "rev-parse", "--path-format=absolute", "--git-common-dir"); common != "" {
		root = filepath.Dir(common)
	}
	path := filepath.Join(root, ".claude", "worktrees", name)
	branch := "worktree-" + strings.ReplaceAll(name, "/", "+")
	madeMu.Lock()
	if m, ok := made[path]; ok {
		madeMu.Unlock()
		if m.owner != owner {
			return jsrt.NewObject("deny", fmt.Sprintf("the name %q is taken", name))
		}
		return jsrt.NewObject("path", path, "vcs", "git", "branch", m.branch, "revision", line(ctx, path, "rev-parse", "HEAD"))
	}
	madeMu.Unlock()
	if _, err := os.Stat(path); err == nil {
		return jsrt.NewObject("deny", fmt.Sprintf("the name %q is taken", name))
	}
	start := "HEAD"
	if jsrt.StringField(e, "base") == "fresh" {
		if def := line(ctx, from, "symbolic-ref", "--quiet", "--short", "refs/remotes/origin/HEAD"); def != "" {
			start = def
		}
	}
	since := line(ctx, from, "rev-parse", start)
	if _, err := git(ctx, from, "worktree", "add", "-b", branch, path, start); err != nil {
		return jsrt.NewObject("deny", "git worktree add failed: "+err.Error())
	}
	madeMu.Lock()
	made[path] = madeCopy{owner: owner, name: name, branch: branch, since: since}
	madeMu.Unlock()
	return jsrt.NewObject("path", path, "vcs", "git", "branch", branch, "revision", since)
}

func gitList(ctx context.Context, path string) host.Value {
	out, err := git(ctx, dirOf(path), "worktree", "list", "--porcelain")
	list := []any{}
	if err != nil {
		return list
	}
	var cur *jsrt.Object
	for _, l := range strings.Split(out, "\n") {
		switch {
		case strings.HasPrefix(l, "worktree "):
			cur = jsrt.NewObject("path", strings.TrimPrefix(l, "worktree "), "vcs", "git")
			list = append(list, cur)
		case strings.HasPrefix(l, "branch ") && cur != nil:
			cur.Set("branch", strings.TrimPrefix(strings.TrimPrefix(l, "branch "), "refs/heads/"))
		}
	}
	return list
}

func gitStatus(ctx context.Context, e host.Value, owner string) host.Value {
	if v := jsrt.StringField(e, "vcs"); v != "" && v != "git" {
		return jsrt.NewObject("unknown", "the engine answers for Git alone")
	}
	dir := dirOf(jsrt.StringField(e, "path"))
	if line(ctx, dir, "rev-parse", "--show-toplevel") == "" {
		return jsrt.NewObject("unknown", "not in a Git working copy")
	}
	out, err := git(ctx, dir, "status", "--porcelain=v1", "-z", "--untracked-files=all")
	if err != nil {
		return jsrt.NewObject("unknown", err.Error())
	}
	changes := []any{}
	ents := strings.Split(out, "\x00")
	for i := 0; i < len(ents); i++ {
		en := ents[i]
		if len(en) < 4 {
			continue
		}
		x, y, p := en[0], en[1], en[3:]
		state := "modified"
		switch {
		case x == '?' && y == '?':
			state = "untracked"
		case x == 'U' || y == 'U' || x == 'A' && y == 'A' || x == 'D' && y == 'D':
			state = "conflict"
		case x == 'A':
			state = "added"
		case x == 'D' || y == 'D':
			state = "deleted"
		case x == 'R' || x == 'C':
			state = "added"
			i++ // the source name follows
		}
		changes = append(changes, jsrt.NewObject("path", p, "state", state))
	}
	since := jsrt.StringField(e, "since")
	madeMu.Lock()
	if m, ok := made[filepath.Clean(jsrt.StringField(e, "path"))]; ok && m.owner == owner {
		since = m.since
	}
	madeMu.Unlock()
	var n string
	if since != "" {
		n = line(ctx, dir, "rev-list", "--count", since+"..HEAD")
	} else {
		n = line(ctx, dir, "rev-list", "--count", "HEAD", "--not", "--remotes")
	}
	count, _ := strconv.Atoi(n)
	return jsrt.NewObject("changes", changes, "unpublished", float64(count), "revision", line(ctx, dir, "rev-parse", "HEAD"))
}

func gitRelease(ctx context.Context, e host.Value, owner string) host.Value {
	path := filepath.Clean(jsrt.StringField(e, "path"))
	madeMu.Lock()
	m, ok := made[path]
	madeMu.Unlock()
	if !ok || m.owner != owner {
		return jsrt.NewObject("kept", "the engine removes only a working copy it made on this mod's own isolate")
	}
	if discard, _ := jsrt.Field(e, "isDiscard"); discard != true {
		st := gitStatus(ctx, jsrt.NewObject("path", path), owner)
		ch, _ := jsrt.Field(st, "changes")
		un, _ := jsrt.Field(st, "unpublished")
		if l, _ := ch.([]any); len(l) > 0 {
			return jsrt.NewObject("kept", "it holds changes not committed")
		}
		if f, _ := un.(float64); f > 0 {
			return jsrt.NewObject("kept", "it holds commits not published")
		}
	}
	main := filepath.Dir(filepath.Dir(filepath.Dir(path)))
	if err := wtlock.Release(ctx, main, path); err != nil {
		return jsrt.NewObject("kept", err.Error())
	}
	if _, err := git(ctx, main, "worktree", "remove", "--force", path); err != nil {
		return jsrt.NewObject("kept", "git worktree remove failed: "+err.Error())
	}
	_, _ = git(ctx, main, "branch", "-D", m.branch)
	madeMu.Lock()
	delete(made, path)
	madeMu.Unlock()
	return jsrt.NewObject("isReleased", true)
}
