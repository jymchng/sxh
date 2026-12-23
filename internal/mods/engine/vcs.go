package engine

import (
	"context"
	"path/filepath"
	"strings"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/jsrt"
	"github.com/sxh-io/sxh/internal/mods/host"
	"github.com/sxh-io/sxh/internal/mods/nouns"
	"github.com/sxh-io/sxh/internal/workspace"
)

func registerVcs() {
	application.ModsGitDiff = modsGitDiff
	application.ModsGitStatus = modsGitStatus
	application.ModsWorktreeHook = func(ctx context.Context, sessionID, _ string, inner workspace.WorktreeHook) workspace.WorktreeHook {
		h, agentID := hostFor(ctx, sessionID)
		if h == nil || !h.Hooked("vcs.isolate") && !h.Hooked("vcs.release") {
			return inner
		}
		return &vcsHook{h: h, agentID: agentID, inner: inner}
	}
}

// vcsHook raises vcs.isolate when the engine makes an agent's worktree
// and vcs.release when it removes one; beneath the hooks, the settings
// hooks (WorktreeCreate, WorktreeRemove), else Git.
type vcsHook struct {
	h       *host.Host
	agentID string
	inner   workspace.WorktreeHook
}

// CreatesWorktrees implements workspace.CreateHook: a mod's vcs.isolate
// or a settings hook beneath it.
func (v *vcsHook) CreatesWorktrees() bool {
	if v.h.Hooked("vcs.isolate") {
		return true
	}
	inner, ok := v.inner.(workspace.CreateHook)
	return ok && inner.CreatesWorktrees()
}

func (v *vcsHook) CreateWorktree(ctx context.Context, cwd, name string) (string, bool, error) {
	if !v.h.Hooked("vcs.isolate") {
		if v.inner == nil {
			return "", false, nil
		}
		return v.inner.CreateWorktree(ctx, cwd, name)
	}
	e := jsrt.NewObject("name", name, "from", cwd, "for", "agent", "base", "head")
	if v.agentID != "" {
		e.Set("agentId", v.agentID)
	}
	var coreErr error
	coreMade := false // the folder is the engine's or a settings hook's, not a mod's
	r, err := v.h.Dispatch(ctx, host.Event{Name: "vcs.isolate", Input: e, AgentID: v.agentID, Core: func(ctx context.Context, e host.Value) (host.Value, error) {
		coreMade = true
		if v.inner != nil {
			path, handled, err := v.inner.CreateWorktree(ctx, jsrt.StringField(e, "from"), jsrt.StringField(e, "name"))
			if err != nil {
				coreErr = err
				return nil, err
			}
			if handled {
				return jsrt.NewObject("path", path, "vcs", "git"), nil
			}
		}
		return nouns.GitCore(ctx, "isolate", e, "")
	}})
	if coreErr != nil {
		return "", true, coreErr
	}
	if err != nil {
		return "", true, err
	}
	if d := jsrt.StringField(r, "deny"); d != "" {
		return "", true, &host.Refusal{Reason: d}
	}
	path := jsrt.StringField(r, "path")
	if path != "" && !filepath.IsAbs(path) {
		path = filepath.Join(cwd, path)
	}
	// Claude Code 2.1.353: an agent in a folder that a mod made is told
	// the answer's `branch` at its start; one isolated in place is not.
	if !coreMade && path != "" && filepath.Clean(path) != filepath.Clean(cwd) {
		application.ModsNoteIsolation(path, jsrt.StringField(r, "vcs"), jsrt.StringField(r, "branch"))
	}
	return path, true, nil
}

func (v *vcsHook) RemoveWorktree(ctx context.Context, cwd, path string) (bool, error) {
	if !v.h.Hooked("vcs.release") {
		application.ModsForgetIsolation(path)
		if v.inner == nil {
			return false, nil
		}
		return v.inner.RemoveWorktree(ctx, cwd, path)
	}
	e := jsrt.NewObject("path", path, "name", filepath.Base(path), "vcs", "git", "isDiscard", true, "reason", "agent-finished")
	if v.agentID != "" {
		e.Set("agentId", v.agentID)
	}
	gitDoes := false
	r, err := v.h.Dispatch(ctx, host.Event{Name: "vcs.release", Input: e, AgentID: v.agentID, Core: func(ctx context.Context, _ host.Value) (host.Value, error) {
		if v.inner != nil {
			handled, err := v.inner.RemoveWorktree(ctx, cwd, path)
			if err != nil {
				return nil, err
			}
			if handled {
				return jsrt.NewObject("isReleased", true), nil
			}
		}
		gitDoes = true
		return jsrt.NewObject("isReleased", true), nil
	}})
	if err != nil {
		return true, err
	}
	if released, _ := field(r, "isReleased").(bool); released {
		application.ModsForgetIsolation(path)
	}
	if released, _ := field(r, "isReleased").(bool); released && gitDoes {
		return false, nil // Git removes it, as unhooked
	}
	return true, nil // a hook released it, or kept it
}

// sessionsOwnRepo reports whether dir is in the Git repository that holds
// the session's start folder.
func sessionsOwnRepo(ctx context.Context, start, dir string) bool {
	if start == "" || dir == "" {
		return false
	}
	a, err := workspace.TopLevel(ctx, start)
	if err != nil {
		return false
	}
	b, err := workspace.TopLevel(ctx, dir)
	return err == nil && a == b
}

// --- sxh's own git views (workspace.git_diff, workspace.git_status) ----------

// modsGitDiff raises vcs.detect, then vcs.diff, for a diff sxh shows.
// Core is sxh's own diff; a hook's answer replaces it.
func modsGitDiff(ctx context.Context, sessionID, dir string, opts workspace.DiffOptions, core func(context.Context) (workspace.DiffResult, error)) (workspace.DiffResult, error) {
	h, agentID := hostFor(ctx, sessionID)
	if h == nil || !h.Hooked("vcs.detect") && !h.Hooked("vcs.diff") {
		return core(ctx)
	}
	system := "git"
	if h.Hooked("vcs.detect") {
		var writer string
		r, err := h.Dispatch(ctx, host.Event{Name: "vcs.detect", Input: jsrt.NewObject("path", dir), AgentID: agentID, Writer: &writer,
			Core: func(ctx context.Context, e host.Value) (host.Value, error) {
				return nouns.GitCore(ctx, "detect", e, "")
			}})
		if err == nil && writer != "" && r == nil {
			return workspace.DiffResult{Reason: "the workspace is not a git repository"}, nil
		}
		if v := jsrt.StringField(r, "vcs"); err == nil && v != "" {
			system = v
		}
	}
	// Claude Code 2.1.353 (claude-code.d.ts, vcs.diff): /diff raises it "of
	// any but the Git repository the session started in" (2.1.351: only
	// where vcs.detect names a system other than Git).
	if !h.Hooked("vcs.diff") || system == "git" && sessionsOwnRepo(ctx, h.Session().Cwd, dir) {
		return core(ctx)
	}
	base := "head"
	if opts.Branch {
		base = "default"
	}
	e := jsrt.NewObject("path", dir, "vcs", system, "base", base)
	if opts.Path != "" {
		e.Set("paths", []any{opts.Path})
	}
	if opts.StatOnly {
		e.Set("isStatOnly", true)
	}
	var coreRes workspace.DiffResult
	var coreErr error
	var writer string
	r, err := h.Dispatch(ctx, host.Event{Name: "vcs.diff", Input: e, AgentID: agentID, Writer: &writer,
		Core: func(ctx context.Context, _ host.Value) (host.Value, error) {
			coreRes, coreErr = core(ctx)
			if coreErr != nil {
				return nil, coreErr
			}
			return diffValue(coreRes), nil
		}})
	if coreErr != nil {
		return coreRes, coreErr
	}
	if err != nil || writer == "" {
		if err != nil && coreRes.Files == nil {
			return core(ctx)
		}
		return coreRes, nil
	}
	return diffFrom(r, coreRes), nil
}

// diffValue is a diff as VcsDiffResult.
func diffValue(d workspace.DiffResult) host.Value {
	if !d.IsRepo {
		return jsrt.NewObject("unknown", d.Reason)
	}
	files := []any{}
	for _, f := range d.Files {
		var from any
		if f.OrigPath != "" {
			from = f.OrigPath
		}
		files = append(files, jsrt.NewObject("path", f.Path, "renamedFrom", from, "added", float64(f.Added), "removed", float64(f.Removed),
			"isBinary", f.Binary, "isUntracked", f.Untracked))
	}
	o := jsrt.NewObject("base", d.Base, "files", files)
	if d.Diff != "" {
		o.Set("patch", d.Diff)
	}
	return o
}

// diffFrom reads a hook's VcsDiffResult back into a diff.
func diffFrom(r host.Value, core workspace.DiffResult) workspace.DiffResult {
	if u, ok := jsrt.Field(r, "unknown"); ok {
		why, _ := u.(string)
		if why == "" {
			why = "a plugin knows no diff for this working copy"
		}
		return workspace.DiffResult{Reason: why}
	}
	out := workspace.DiffResult{IsRepo: true, Base: core.Base}
	if b := jsrt.StringField(r, "base"); b != "" && b != core.Base && !isRevision(b) {
		out.Base = b
	}
	list, _ := field(r, "files").([]any)
	var patches []string
	for _, f := range list {
		df := workspace.DiffFile{Path: jsrt.StringField(f, "path"), OrigPath: jsrt.StringField(f, "renamedFrom")}
		if n, ok := field(f, "added").(float64); ok {
			df.Added = int(n)
		}
		if n, ok := field(f, "removed").(float64); ok {
			df.Removed = int(n)
		}
		df.Binary, _ = field(f, "isBinary").(bool)
		df.Untracked, _ = field(f, "isUntracked").(bool)
		if p := jsrt.StringField(f, "patch"); p != "" {
			patches = append(patches, strings.TrimRight(p, "\n")+"\n")
		}
		out.Files = append(out.Files, df)
	}
	if p := jsrt.StringField(r, "patch"); p != "" && len(patches) == 0 {
		out.Diff = p
	} else {
		out.Diff = strings.Join(patches, "")
	}
	if out.Files == nil {
		out.Files = []workspace.DiffFile{}
	}
	return out
}

func isRevision(s string) bool {
	if len(s) < 7 {
		return false
	}
	for _, r := range s {
		if !strings.ContainsRune("0123456789abcdef", r) {
			return false
		}
	}
	return true
}

// modsGitStatus raises vcs.status for the status sxh shows.
func modsGitStatus(ctx context.Context, sessionID, dir string, core func(context.Context) (workspace.StatusResult, error)) (workspace.StatusResult, error) {
	h, agentID := hooked(ctx, sessionID, "vcs.status")
	if h == nil {
		return core(ctx)
	}
	var coreRes workspace.StatusResult
	var coreErr error
	var writer string
	r, err := h.Dispatch(ctx, host.Event{Name: "vcs.status", Input: jsrt.NewObject("path", dir, "vcs", "git"), AgentID: agentID, Writer: &writer,
		Core: func(ctx context.Context, _ host.Value) (host.Value, error) {
			coreRes, coreErr = core(ctx)
			if coreErr != nil {
				return nil, coreErr
			}
			if !coreRes.IsRepo {
				return jsrt.NewObject("changes", []any{}, "unpublished", 0.0, "unknown", coreRes.Reason), nil
			}
			changes := []any{}
			for _, en := range coreRes.Entries {
				changes = append(changes, jsrt.NewObject("path", en.Path, "state", entryState(en)))
			}
			unpublished := 0.0
			if coreRes.HasUpstream {
				unpublished = float64(coreRes.Ahead)
			}
			return jsrt.NewObject("changes", changes, "unpublished", unpublished, "revision", coreRes.Head), nil
		}})
	if coreErr != nil {
		return coreRes, coreErr
	}
	if err != nil || writer == "" {
		if err != nil && coreRes.Entries == nil {
			return core(ctx)
		}
		return coreRes, nil
	}
	if coreRes.Entries == nil {
		// The hook answered in Git's place: the branch and upstream
		// beside the changes are still the working copy's.
		coreRes, _ = core(ctx)
	}
	out := coreRes
	if u := jsrt.StringField(r, "unknown"); u != "" {
		return workspace.StatusResult{Reason: u, Entries: []workspace.StatusEntry{}}, nil
	}
	out.IsRepo = true
	out.Entries = []workspace.StatusEntry{}
	list, _ := field(r, "changes").([]any)
	for _, c := range list {
		out.Entries = append(out.Entries, entryOf(jsrt.StringField(c, "path"), jsrt.StringField(c, "state")))
	}
	if n, ok := field(r, "unpublished").(float64); ok && out.HasUpstream {
		out.Ahead = int(n)
	}
	return out, nil
}

// entryState is a status entry as VcsChange's state.
func entryState(en workspace.StatusEntry) string {
	switch {
	case en.Untracked:
		return "untracked"
	case en.Unmerged:
		return "conflict"
	case en.Index == "A" || en.Worktree == "A" || en.Index == "R" || en.Index == "C":
		return "added"
	case en.Index == "D" || en.Worktree == "D":
		return "deleted"
	}
	return "modified"
}

// entryOf is a VcsChange as a status entry.
func entryOf(path, state string) workspace.StatusEntry {
	e := workspace.StatusEntry{Path: path, Index: ".", Worktree: "M"}
	switch state {
	case "untracked":
		e.Index, e.Worktree, e.Untracked = "?", "?", true
	case "conflict":
		e.Index, e.Worktree, e.Unmerged = "U", "U", true
	case "added":
		e.Index, e.Worktree = "A", "."
	case "deleted":
		e.Index, e.Worktree = ".", "D"
	}
	return e
}
