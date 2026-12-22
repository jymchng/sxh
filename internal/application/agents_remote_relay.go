package application

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/permissions"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/tools/builtin"
	"github.com/sxh-io/sxh/pkg/client"
)

// Relay of a remote agent's permission prompts (REMOTE-15..18), as
// Claude Code 2.1.337 relays a cloud session's (bundle A4n, dn, Qhs):
// a prompt of the remote session is asked again in this daemon, on the
// local child session that stands for the agent, so the parent's clients
// show it as a subagent's prompt; the local answer goes back to the
// remote daemon (permission.approve / permission.deny). The local policy
// decides with the parent's mode (acceptEdits and bypassPermissions ask
// as default does), without the working-directory blocks (the files are
// the remote machine's), offering "once" only, and without
// PermissionRequest hooks. A prompt that is not relayed (Claude Code's
// fallback reasons below) is answered on the remote daemon; the task is
// reported blocked when nobody answers it.

// RemoteAgentRequester is the requested_by of a relayed prompt (the
// extensions module runs no PermissionRequest hook for it).
const RemoteAgentRequester = "remote_agent"

const (
	// remoteRelayMax bounds the prompts relayed at once per agent
	// (Claude Code: 8).
	remoteRelayMax = 8
	// remoteRelayDelay separates a withdrawn prompt from the next one
	// (Claude Code: 1200 ms), so answered-elsewhere prompts do not flash.
	remoteRelayDelay = 1200 * time.Millisecond
	// remoteRelayPatience is how long a relayed prompt keeps the task
	// from being reported blocked (Claude Code: 10 minutes).
	remoteRelayPatience = 10 * time.Minute
)

// remoteRelay is one relayed prompt.
type remoteRelay struct {
	cancel  context.CancelFunc
	started time.Time
	// failed is when the relay ended without delivering an answer (zero
	// while it runs or once delivered).
	failed time.Time
}

// remoteRelays holds an agent's relayed prompts by remote approval id.
type remoteRelays struct {
	mu        sync.Mutex
	m         map[string]*remoteRelay
	withdrawn time.Time
}

// withdraw cancels the local prompt of a remote approval that was
// answered (or cancelled) on the remote daemon.
func (r *remoteRelays) withdraw(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if x := r.m[id]; x != nil {
		x.cancel()
		delete(r.m, id)
		r.withdrawn = time.Now()
	}
}

// stopAll cancels every relayed prompt (the agent ended).
func (r *remoteRelays) stopAll() {
	r.mu.Lock()
	defer r.mu.Unlock()
	for id, x := range r.m {
		x.cancel()
		delete(r.m, id)
	}
}

// waitingSince is when a remote prompt open since `since` became one
// nobody here can answer: at once when it is not relayed, when its relay
// failed, or after remoteRelayPatience of a relay.
func (r *remoteRelays) waitingSince(id string, since time.Time) time.Time {
	r.mu.Lock()
	defer r.mu.Unlock()
	x := r.m[id]
	switch {
	case x == nil:
		return since
	case !x.failed.IsZero():
		return x.failed
	}
	return x.started.Add(remoteRelayPatience)
}

// remotePrompt is the part of a remote permission.requested payload the
// relay reads.
type remotePrompt struct {
	ID        string          `json:"approval_id"`
	Tool      string          `json:"tool"`
	CallID    string          `json:"call_id"`
	Input     json.RawMessage `json:"input"`
	Escalated bool            `json:"escalated"`
}

// remoteRelayCallID is the local call id of a relayed prompt (Claude
// Code's Jhs: remote_ + 32 hex digits of sha256(session \0 tool use)).
func remoteRelayCallID(remoteSession, callID string) string {
	h := sha256.Sum256([]byte(remoteSession + "\x00" + callID))
	return "remote_" + hex.EncodeToString(h[:])[:32]
}

// relayRefusal is why a remote prompt is not relayed (Claude Code's
// fallback reasons), "" when it is.
func relayRefusal(p remotePrompt, tool tools.Tool, name string) string {
	switch {
	case p.ID == "":
		return "no_request_id"
	case p.Escalated:
		return "escalated_ask"
	case tool == nil:
		return "unknown_tool"
	case strings.HasPrefix(name, "mcp__"):
		return "mcp_tool"
	case name == builtin.SkillToolName:
		return "skill_tool"
	case name == permissions.EnterPlanModeTool || name == "ExitPlanMode":
		return "plan_mode_tool"
	case !tools.IsJSONObject(p.Input):
		return "invalid_input"
	}
	if w, ok := tool.(tools.UserWaiter); ok && w.WaitsForUser() {
		return "requires_user_interaction"
	}
	return ""
}

// relayRemotePrompt asks a remote agent's permission prompt again here
// and sends the answer back. It reports whether the prompt is relayed.
func (m *AgentsModule) relayRemotePrompt(ctx context.Context, sess *session.Session, w *remoteWatch, env events.Envelope) bool {
	if m.s.perms == nil {
		return false
	}
	var p remotePrompt
	if json.Unmarshal(env.Payload, &p) != nil {
		return false
	}
	reg, _, err := m.s.sessionExecutor(sess, "")
	if err != nil {
		return false
	}
	name, input := reg.Resolve(p.Tool, p.Input)
	tool, _ := reg.Get(name)
	if why := relayRefusal(remotePrompt{ID: p.ID, Escalated: p.Escalated, Input: input}, tool, name); why != "" {
		m.s.log.Debug("agents: remote prompt not relayed", "child", sess.ID, "tool", p.Tool, "reason", why)
		return false
	}
	r := &w.relays
	r.mu.Lock()
	if r.m == nil {
		r.m = map[string]*remoteRelay{}
	}
	if r.m[p.ID] != nil {
		r.mu.Unlock()
		return true
	}
	if len(r.m) >= remoteRelayMax {
		r.mu.Unlock()
		m.s.log.Debug("agents: remote prompt not relayed", "child", sess.ID, "tool", p.Tool, "reason", "too_many_pending")
		return false
	}
	rctx, cancel := context.WithCancel(ctx)
	x := &remoteRelay{cancel: cancel, started: time.Now()}
	r.m[p.ID] = x
	delay := remoteRelayDelay - time.Since(r.withdrawn)
	r.mu.Unlock()

	rsid := sess.Metadata[MetaRemoteSession]
	fail := func() {
		r.mu.Lock()
		if r.m[p.ID] == x {
			x.failed = time.Now()
		}
		r.mu.Unlock()
	}
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		defer cancel()
		if delay > 0 {
			select {
			case <-rctx.Done():
				return
			case <-time.After(delay):
			}
		}
		def := tool.Definition()
		hctx, updated := tools.WithUpdatedInputHolder(rctx)
		ok, reason, err := m.s.perms.Check(hctx, tools.CheckRequest{
			SessionID: sess.ID, Tool: name, Operation: "execute", Resource: tools.ResourceOf(def, input),
			RequestedBy: RemoteAgentRequester, CallID: remoteRelayCallID(rsid, p.CallID), Input: input,
			Summary: tools.Summarize(tool, input), Effects: def.Effects, ForRemote: true,
		})
		if rctx.Err() != nil {
			return // answered on the remote daemon, or the agent ended
		}
		if err != nil {
			m.s.log.Warn("agents: relay a remote prompt", "child", sess.ID, "err", err)
			fail()
			return
		}
		w.mu.Lock()
		c := w.c
		w.mu.Unlock()
		if c == nil {
			fail()
			return
		}
		actx, acancel := context.WithTimeout(rctx, 30*time.Second)
		defer acancel()
		if ok {
			_, err = c.PermissionApprove(actx, p.ID, client.ApproveOptions{UpdatedInput: updated()})
		} else {
			_, err = c.PermissionDenyWith(actx, p.ID, client.DenyOptions{Note: relayNote(strings.TrimPrefix(reason, tools.BarePrefix))})
		}
		if err != nil && rctx.Err() == nil {
			m.s.log.Warn("agents: remote permission answer not delivered", "child", sess.ID, "approval", p.ID, "err", err)
			fail()
		}
	}()
	return true
}

// relayNote is what a local refusal tells the remote daemon: the user's
// own words, else the refusal's text (a deny rule, the mode).
func relayNote(reason string) string {
	switch {
	case reason == permissions.SubagentDenied || reason == permissions.SubagentDeclined || reason == permissions.UserRejected:
		return ""
	case strings.HasPrefix(reason, permissions.SubagentDeniedSaid):
		return strings.TrimPrefix(reason, permissions.SubagentDeniedSaid)
	case strings.HasPrefix(reason, permissions.UserRejectedSaid):
		return strings.TrimPrefix(reason, permissions.UserRejectedSaid)
	}
	return reason
}

// attachRemote attaches to the remote agent's session as approver, so
// relayed answers can be given (permission.approve needs it), else as
// controller (a token without the approver role: prompts are then
// answered on the remote daemon).
func attachRemote(ctx context.Context, c *client.Client, sessionID string) error {
	if _, err := c.SessionAttach(ctx, sessionID, "approver"); err == nil {
		return nil
	}
	_, err := c.SessionAttach(ctx, sessionID, "controller")
	return err
}
