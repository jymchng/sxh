package hub

import (
	"strings"
	"testing"
)

// HUB-10: new sessions default to a git worktree, as in Claude
// Code 2.1.341: the empty Working section
// carries Claude Code's sentence, a dispatch asks for isolation and a
// shell job runs in the hub's workspace. /isolate shared, and a daemon
// that cannot isolate, keep the shared workspace; the sentence is Claude
// Code's fixed text and stays.
func TestHubDefaultIsolationWorktree(t *testing.T) {
	const sentence = "Sessions at work, even after you exit. New ones default to a git worktree"
	h, e := newHub(Options{Workspace: "/src/web", CanWorktree: true, CanShell: true})
	h.SetOverview(nil, "", t0, false)
	out := plain(h.View(e, 120, 30))
	// The header names the model and workspace, not the isolation
	// (Claude Code 2.1.341: `New sessions: Opus 5.5 · medium effort ·
	// <cwd>`).
	if !strings.Contains(out, sentence) || !strings.Contains(out, "New sessions: default model · /src/web") || strings.Contains(out, "new worktree") {
		t.Fatalf("default view:\n%s", out)
	}
	typeIn(h, e, "run the build")
	if m, ok := kx(h, e, "enter").(DispatchIntent); !ok || !m.Worktree {
		t.Fatalf("default dispatch %#v", m)
	}
	typeIn(h, e, "!")
	typeIn(h, e, "make test")
	if m, ok := kx(h, e, "enter").(DispatchIntent); !ok || !m.Shell || m.Worktree {
		t.Fatalf("shell job %#v", m)
	}
	typeIn(h, e, "/isolate shared")
	kx(h, e, "enter")
	out = plain(h.View(e, 120, 30))
	if !strings.Contains(out, sentence) || !strings.Contains(out, "shared workspace") {
		t.Fatalf("/isolate shared:\n%s", out)
	}
	typeIn(h, e, "run the build")
	if m, ok := kx(h, e, "enter").(DispatchIntent); !ok || m.Worktree {
		t.Fatalf("shared dispatch %#v", m)
	}

	h, e = newHub(Options{Workspace: "/src/web"})
	h.SetOverview(nil, "", t0, false)
	out = plain(h.View(e, 120, 30))
	if !strings.Contains(out, sentence) || !strings.Contains(out, "New sessions: default model · /src/web") {
		t.Fatalf("no daemon support:\n%s", out)
	}
	typeIn(h, e, "run the build")
	if m, ok := kx(h, e, "enter").(DispatchIntent); !ok || m.Worktree {
		t.Fatalf("dispatch without support %#v", m)
	}
}
