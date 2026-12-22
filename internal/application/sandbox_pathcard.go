package application

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"

	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/permissions"
	"github.com/sxh-io/sxh/internal/settings"
)

// The question about a path of sandbox.filesystem.ask (sandbox_closed.go),
// as the one about a blocked site (sandbox_card.go): the command fails,
// the client is told (sandbox.path_blocked), asks after the turn, and
// answers with sandbox.path.allow. Nothing but that answer, or the rule
// "always" saves in the user settings, opens the path: a session where
// nobody can be asked keeps it closed.

// EventSandboxPathBlocked is the ephemeral event of a path the user may
// allow after the turn: {path, turn_id, call_id, always, write, reason?}.
const EventSandboxPathBlocked = event.SandboxPathBlocked

// TriggerSandboxPathAllow is the MetaTrigger of the turn that tells
// Claude of the answer.
const TriggerSandboxPathAllow = "sandbox_path_allow"

// SandboxPathAllowText is what the model reads after a yes (Claude Code
// 2.1.354, live).
func SandboxPathAllowText(path string) string {
	return `The sandbox no longer keeps "` + path + `" closed. You may retry what it blocked. Part of a command may have run already.`
}

func (ss *sandboxSession) allowedPaths() []string {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	return slices.Clone(ss.paths)
}

func (ss *sandboxSession) allowPath(p string) {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	if !slices.Contains(ss.paths, p) {
		ss.paths = append(ss.paths, p)
	}
}

// askSession is the session the user answers for sessionID in: the main
// session of a subagent.
func (m *shellModule) askSession(ctx context.Context, sessionID string) string {
	if am, _ := m.s.Module(AgentsModuleName).(*AgentsModule); am != nil {
		return am.rootOf(ctx, sessionID)
	}
	return sessionID
}

// canAskPath reports whether somebody can be asked about a path. Unlike a
// site's, the question is asked in bypassPermissions and auto mode too:
// no mode opens the path by itself. Anything not known counts as no.
func (m *shellModule) canAskPath(ctx context.Context, sessionID string) bool {
	root, err := m.s.SessionGet(ctx, m.askSession(ctx, sessionID))
	if err != nil || root.Config[ConfigEntrypoint] == EntrypointHeadless || root.Config[ConfigNonInteractive] == "true" {
		return false
	}
	for _, id := range []string{sessionID, root.ID} {
		mode, _, err := m.s.PermissionMode(ctx, id)
		if err != nil || mode == permissions.ModeDontAsk || m.s.DenyInsteadOfPrompting(ctx, id) {
			return false
		}
	}
	return true
}

// closedPathNote is the note for a finished command that one of the closed
// paths was in the way of ("" for none); where somebody can be asked, the
// client is told to ask.
func (m *shellModule) closedPathNote(sessionID string, run *sandboxRun, closed []closedPath, output, cwd string) string {
	if len(closed) == 0 {
		return ""
	}
	home, _ := os.UserHomeDir()
	c := closedPathOf(closed, run.command, output, cwd, home)
	if c == nil || c.silent {
		return ""
	}
	ctx := context.Background()
	asked := m.canAskPath(ctx, sessionID)
	if asked {
		payload := map[string]any{"path": c.path, "turn_id": run.turnID, "call_id": run.callID, "always": c.always(), "write": c.writes}
		if c.reason != "" {
			payload["reason"] = c.reason
		}
		to := m.askSession(ctx, sessionID)
		if to != sessionID {
			// The call is not in the main session's conversation.
			payload["turn_id"], payload["call_id"] = "", ""
		}
		m.s.events.Ephemeral(ctx, to, EventSandboxPathBlocked, payload)
	}
	return SandboxClosedPathText(c.path, c.reason, c.writeOnly, asked)
}

// closedPathLogTail bounds what is read of a background command's log.
const closedPathLogTail = 64 << 10

// logTail is the end of a process's log.
func logTail(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	if st, err := f.Stat(); err == nil && st.Size() > closedPathLogTail {
		_, _ = f.Seek(-closedPathLogTail, io.SeekEnd)
	}
	b, _ := io.ReadAll(io.LimitReader(f, closedPathLogTail))
	return string(b)
}

// SandboxPathAllowResult is the outcome of SandboxPathAllow.
type SandboxPathAllowResult struct {
	Path  string `json:"path"`
	Scope string `json:"scope"`
	// TurnID is the turn that tells Claude ("" without retry).
	TurnID string `json:"turn_id,omitempty"`
}

// SandboxPathAllow opens a path of filesystem.ask to the sandboxed
// commands of a session (scope "session"), or of every session with the
// allow rule SandboxNetworkAccess(file:<path>) in the user settings
// (scope "user"). path must be one the sandbox keeps closed and the user
// can be asked about, as sandbox.path_blocked named it.
func (s *Services) SandboxPathAllow(ctx context.Context, sessionID, path, scope string, retry bool, by string) (*SandboxPathAllowResult, error) {
	if scope != "session" && scope != "user" {
		return nil, invalidParams(`scope must be "session" or "user"`)
	}
	m := s.shellMod()
	if m == nil || m.sb == nil {
		return nil, NewCodedError(codeUnavailable, "unavailable", "the shell area is not loaded in this daemon")
	}
	sess, err := s.SessionGet(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	if !m.canAskPath(ctx, sess.ID) {
		return nil, invalidParams("the session does not ask about the sandbox's closed paths")
	}
	root := m.askSession(ctx, sess.ID)
	cfg := m.confFor(ctx, sess.ID)
	tmp, _ := m.sb.sessionTmp(sess.ID)
	_, closed := m.sandboxSpec(cfg, append([]string{sess.WorkspacePath}, ExtraRoots(sess)...), tmp)
	i := slices.IndexFunc(closed, func(c closedPath) bool { return c.path == path })
	switch {
	case i >= 0 && closed[i].silent, i < 0 && !slices.Contains(cfg.Filesystem.AskSession, path) && !slices.Contains(cfg.Filesystem.AskAllowed, path):
		return nil, invalidParams("path is not one the sandbox asks about")
	case i >= 0 && scope == "user" && !closed[i].always():
		return nil, invalidParams("this path can be allowed for the session only")
	case i < 0:
		// Allowed before.
	case scope == "user":
		raw, _ := json.Marshal([]string{SandboxPathRule(path)})
		if _, _, err := s.SettingsUpdate(ctx, SettingsUpdateRequest{SessionID: sess.ID, Scope: string(settings.ScopeUser),
			Key: settings.KeyAllow, Op: string(settings.OpAdd), Value: raw, By: by}); err != nil {
			return nil, err
		}
	default:
		m.sb.session(root).allowPath(path)
	}
	res := &SandboxPathAllowResult{Path: path, Scope: scope}
	if retry {
		id, err := s.deliverNotice(ctx, root, SandboxPathAllowText(path), SourceSystem, map[string]string{MetaTrigger: TriggerSandboxPathAllow})
		if err != nil {
			return res, fmt.Errorf("the path is allowed, but Claude was not told: %w", err)
		}
		res.TurnID = id
	}
	return res, nil
}
