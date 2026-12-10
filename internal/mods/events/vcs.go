package events

import (
	"context"
	"path/filepath"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/jsrt"
	"github.com/sxh-io/sxh/internal/mods/host"
	"github.com/sxh-io/sxh/internal/mods/nouns"
	"github.com/sxh-io/sxh/internal/workspace"
)

func registerVcs(*application.Services) {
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
	r, err := v.h.Dispatch(ctx, host.Event{Name: "vcs.isolate", Input: e, AgentID: v.agentID, Core: func(ctx context.Context, e host.Value) (host.Value, error) {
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
	return path, true, nil
}

func (v *vcsHook) RemoveWorktree(ctx context.Context, cwd, path string) (bool, error) {
	if !v.h.Hooked("vcs.release") {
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
	if released, _ := field(r, "isReleased").(bool); released && gitDoes {
		return false, nil // Git removes it, as unhooked
	}
	return true, nil // a hook released it, or kept it
}
