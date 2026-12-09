package application

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/procs"
)

// User "!" commands, as Claude Code 2.1.336 runs them
// (docs/cc-parity/midturn-queue.md §6, processBashCommand):
//
//   - the command's stdout and stderr are one stream (2>&1), as Claude
//     Code's Bash tool reads them;
//   - with respond (Claude Code's respondToBashCommands, on by default) a
//     model turn follows the command and answers its output: a turn with
//     no user message of its own (source "shell"), whose model input is
//     the user_shell item already in the history;
//   - a command the user interrupts (session.shell_cancel, Esc) records
//     nothing and starts no turn.

// SourceShell marks the model turn that answers a user "!" command.
const SourceShell = "shell"

// MetaShellReply is the turn metadata naming the shell id a reply turn
// answers.
const MetaShellReply = "shell_reply"

// isShellReply reports whether a turn answers a user "!" command: it
// carries no user message and runs no prompt hooks.
func isShellReply(t *turn.Turn) bool {
	return t.Kind() == turn.KindAgent && t.Metadata[MetaShellReply] != ""
}

// mergedShellCommand runs command with its stderr folded into stdout, in
// write order (Claude Code shows one output stream). The newline keeps a
// trailing comment or here-document of the command intact.
func mergedShellCommand(command string) string {
	return "{ " + command + "\n} 2>&1"
}

// startShellReply submits the turn that answers a recorded "!" command.
// It starts at once on an idle session and queues behind an active turn
// otherwise (the command's item is then flushed before it starts).
func (s *Services) startShellReply(ctx context.Context, sessionID, shellID, itemID, command string) (string, error) {
	tr, err := s.TurnSubmitWith(ctx, SubmitOptions{
		SessionID: sessionID, Input: "! " + strings.TrimSpace(command), Queue: true, Source: SourceShell,
		IdempotencyKey: "shell-reply:" + shellID,
		Meta:           map[string]string{MetaShellReply: shellID, "item_id": itemID},
	})
	if err != nil {
		return "", err
	}
	return tr.ID, nil
}

// shellRun is a running user command that session.shell_cancel can stop.
type shellRun struct {
	sessionID string
	idemKey   string
	cancel    context.CancelFunc
	cancelled bool
}

// earlyCancelTTL is how long a cancel that arrived before its command
// was tracked waits for it.
const earlyCancelTTL = 30 * time.Second

func earlyKey(sessionID, idemKey string) string { return sessionID + "\x00" + idemKey }

func (m *workspaceModule) trackShell(shellID string, r *shellRun) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.running == nil {
		m.running = map[string]*shellRun{}
	}
	m.running[shellID] = r
	// Esc can reach the daemon before session.shell has started the
	// command (the client draws "Running…" at once): that cancel applies
	// now.
	if r.idemKey != "" {
		k := earlyKey(r.sessionID, r.idemKey)
		if at, ok := m.early[k]; ok {
			delete(m.early, k)
			if time.Since(at) < earlyCancelTTL {
				r.cancelled = true
				r.cancel()
			}
		}
	}
}

// untrackShell forgets a command and reports whether it was cancelled.
func (m *workspaceModule) untrackShell(shellID string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.running[shellID]
	delete(m.running, shellID)
	return r != nil && r.cancelled
}

// SessionShellCancel stops a running user "!" command of the session,
// named by its shell id or by the idempotency key of its session.shell
// call. It reports whether a running command was found.
func (s *Services) SessionShellCancel(ctx context.Context, sessionID, shellID, idemKey string) (bool, error) {
	m, err := s.wsModule()
	if err != nil {
		return false, err
	}
	if shellID == "" && idemKey == "" {
		return false, invalidParams("shell_id or idempotency_key is required")
	}
	if _, err := s.SessionGet(ctx, sessionID); err != nil {
		return false, err
	}
	return m.cancelShell(sessionID, shellID, idemKey), nil
}

// cancelShell stops the session's command named by shell id or
// idempotency key; a key not tracked yet is kept for trackShell.
func (m *workspaceModule) cancelShell(sessionID, shellID, idemKey string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, r := range m.running {
		if r.sessionID != sessionID || (shellID != "" && id != shellID) || (shellID == "" && r.idemKey != idemKey) {
			continue
		}
		r.cancelled = true
		r.cancel()
		return true
	}
	if shellID == "" {
		// Not started yet: kept for trackShell, which stops it at once.
		now := time.Now()
		for k, at := range m.early {
			if now.Sub(at) >= earlyCancelTTL {
				delete(m.early, k)
			}
		}
		if m.early == nil {
			m.early = map[string]time.Time{}
		}
		m.early[earlyKey(sessionID, idemKey)] = now
	}
	return false
}

// flushShellItems appends the session's deferred user_shell items (a
// reply turn starts: its command's item must be in the history first).
func (s *Services) flushShellItems(ctx context.Context, sessionID string) {
	m, err := s.wsModule()
	if err != nil || m == nil {
		return
	}
	if err := m.flushPendingShell(ctx, sessionID); err != nil {
		s.log.Warn("workspace: flush deferred shell items", "session", sessionID, "error", err.Error())
	}
}

// userShellStreams maps a command's output onto Claude Code's
// <bash-stdout>/<bash-stderr> pair: a command that succeeded reports its
// output (trailing newlines trimmed) as stdout, "(Bash completed with no
// output)" when there is none; one that failed reports it as stderr,
// untrimmed and cut to bashOutputMaxChars, with stdout empty. Items recorded before the streams were
// merged keep their order: stdout, then stderr.
func userShellStreams(stdout, stderr string, exitCode, maxChars int) (string, string) {
	out := stdout + stderr
	if exitCode != 0 {
		// Claude Code sends the first bashOutputMaxChars characters of a
		// failed command's output, with no note.
		return "", utf16Prefix(out, outputChars(maxChars))
	}
	out = strings.TrimRight(out, "\n")
	if strings.TrimSpace(out) == "" {
		out = "(Bash completed with no output)"
	}
	return out, ""
}

// SessionShellBackground moves a running user "!" command of the session
// to the background (Claude Code: Ctrl+B while a `!` command runs),
// named by its shell id or by the idempotency key of its session.shell
// call. The command keeps running as a managed process of the session;
// the pending session.shell call returns with background "user", the
// model is told so and no turn answers it; the process manager's exit
// notice reaches the model when it ends. It returns the process, or nil
// when no running command was found.
func (s *Services) SessionShellBackground(ctx context.Context, sessionID, shellID, idemKey string) (*procs.Process, error) {
	m, err := s.wsModule()
	if err != nil {
		return nil, err
	}
	if shellID == "" && idemKey == "" {
		return nil, invalidParams("shell_id or idempotency_key is required")
	}
	if _, err := s.SessionGet(ctx, sessionID); err != nil {
		return nil, err
	}
	mgr := ProcsOf(s)
	if mgr == nil {
		return nil, NewCodedError(codeUnavailable, "unavailable", "the process manager is not loaded in this daemon")
	}
	id := ""
	m.mu.Lock()
	for sid, r := range m.running {
		if r.sessionID == sessionID && !r.cancelled && ((shellID != "" && sid == shellID) || (shellID == "" && r.idemKey == idemKey)) {
			id = sid
			break
		}
	}
	m.mu.Unlock()
	if id == "" {
		return nil, nil
	}
	p, err := mgr.Background(ctx, sessionID, id)
	if err != nil {
		if errors.Is(err, procs.ErrNotFound) || errors.Is(err, procs.ErrConflict) {
			return nil, nil // it has just ended
		}
		return nil, err // procs.ErrLimit and the like: the transport maps them
	}
	return p, nil
}
