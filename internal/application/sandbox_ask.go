package application

import (
	"context"
	"encoding/json"
	"github.com/sxh-io/sxh/internal/domain/event"
	"strings"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/permissions"
	"github.com/sxh-io/sxh/internal/sandbox"
	"github.com/sxh-io/sxh/internal/tools"
)

// Sandbox violations and the question about a host off the allow list,
// as Claude Code 2.1.337 has them (owner decision 2026-12-09):
//
//   - the network proxy of a sandboxed command asks about a host that no
//     allowed and no denied entry matches (its `LA`: deny list, allow
//     list, strictAllowlist, then the ask callback), and the session's
//     permission mode answers as its `Ako` does;
//   - every refused connection and every file write the sandbox refused
//     is a violation: kept per session (the last 100, with the total, as
//     its SandboxViolationStore), added to the result of the command it
//     belongs to (<sandbox_violations>), and announced to the clients
//     (sandbox.violation) for the "Sandbox blocked N operations" notice.

// EventSandboxViolation is the ephemeral event of one violation:
// {line, command?, at, total}.
const EventSandboxViolation = event.SandboxViolation

// maxSandboxViolations is the size of a session's violation list
// (Claude Code: maxSize 100).
const maxSandboxViolations = 100

// managedDomainsOnlyReason answers a host off the managed allow list
// under network.allowManagedDomainsOnly (Claude Code's text).
const managedDomainsOnlyReason = "the organization's managed allowlist does not include this host, and only managed settings can add it"

// SandboxViolation is one operation the sandbox refused.
type SandboxViolation struct {
	// Line is the violation as Claude Code writes it: "deny
	// network-outbound example.com:443 (user denied)", "deny openat
	// /etc/passwd".
	Line string `json:"line"`
	// Command is the command it belongs to ("" when unknown).
	Command string    `json:"command,omitempty"`
	At      time.Time `json:"at"`
	// tag identifies the command's run.
	tag string
}

// sandboxSession is what the sandbox remembers about one session.
type sandboxSession struct {
	mu sync.Mutex
	// hosts are the hosts the user allowed for the session (Claude
	// Code's addSessionAllowedHost).
	hosts []string
	// turnID and callID name the sandboxed command started last: a
	// question about a host belongs to it.
	turnID, callID string
	violations     []SandboxViolation
	total          int
}

// session returns the state of a session, made on first use.
func (sb *sandboxState) session(sessionID string) *sandboxSession {
	sb.mu.Lock()
	defer sb.mu.Unlock()
	if sb.sessions == nil {
		sb.sessions = map[string]*sandboxSession{}
	}
	ss := sb.sessions[sessionID]
	if ss == nil {
		ss = &sandboxSession{}
		sb.sessions[sessionID] = ss
	}
	return ss
}

func (ss *sandboxSession) allowedHosts() []string {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	return append([]string(nil), ss.hosts...)
}

func (ss *sandboxSession) allowHost(host string) {
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	ss.mu.Lock()
	defer ss.mu.Unlock()
	if !containsString(ss.hosts, host) {
		ss.hosts = append(ss.hosts, host)
	}
}

func (ss *sandboxSession) setCall(turnID, callID string) {
	ss.mu.Lock()
	ss.turnID, ss.callID = turnID, callID
	ss.mu.Unlock()
}

func (ss *sandboxSession) call() (turnID, callID string) {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	return ss.turnID, ss.callID
}

// add records a violation and returns the new total.
func (ss *sandboxSession) add(v SandboxViolation) int {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	ss.violations = append(ss.violations, v)
	if len(ss.violations) > maxSandboxViolations {
		ss.violations = ss.violations[len(ss.violations)-maxSandboxViolations:]
	}
	ss.total++
	return ss.total
}

// forTag lists the lines of one command's run, without repeats.
func (ss *sandboxSession) forTag(tag string) []string {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	var out []string
	for _, v := range ss.violations {
		if v.tag == tag && !containsString(out, v.Line) {
			out = append(out, v.Line)
		}
	}
	return out
}

// list returns the last n violations and the total.
func (ss *sandboxSession) list(n int) ([]SandboxViolation, int) {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	vs := ss.violations
	if n > 0 && len(vs) > n {
		vs = vs[len(vs)-n:]
	}
	return append([]SandboxViolation(nil), vs...), ss.total
}

// recordViolation keeps a violation of a session and announces it,
// unless sandbox.ignoreViolations leaves it out.
func (m *shellModule) recordViolation(sessionID, line, command, tag string, ignore map[string][]string) {
	if sandboxViolationIgnored(line, command, ignore) {
		return
	}
	v := SandboxViolation{Line: line, Command: command, At: time.Now().UTC(), tag: tag}
	total := m.sb.session(sessionID).add(v)
	payload := map[string]any{"line": v.Line, "at": v.At, "total": total}
	if command != "" {
		payload["command"] = command
	}
	m.s.events.Ephemeral(context.Background(), sessionID, EventSandboxViolation, payload)
}

// askSandboxHost is the proxy's question about a host off the lists of a
// session. The permission service decides it as any request: the mode
// answers where it does, auto mode's classifier reviews it, a session
// that cannot ask refuses, and otherwise the user sees "Network request
// outside of sandbox". An approval allows the host for the rest of the
// session.
func (m *shellModule) askSandboxHost(sessionID string) sandbox.AskFunc {
	return func(ctx context.Context, host string, port int) (bool, string) {
		if m.confFor(ctx, sessionID).Network.AllowManagedDomainsOnly {
			return false, managedDomainsOnlyReason
		}
		if m.s.perms == nil {
			return false, sandbox.WhyNotAllowed
		}
		ss := m.sb.session(sessionID)
		turnID, callID := ss.call()
		input, _ := json.Marshal(map[string]any{"host": host, "port": port})
		ok, _, err := m.s.perms.Check(ctx, tools.CheckRequest{
			SessionID: sessionID, TurnID: turnID, CallID: callID,
			Tool: permissions.SandboxNetworkTool, Operation: "connect", Resource: host,
			RequestedBy: "sandbox", Input: input, Summary: host,
			Effects: []tools.Effect{tools.EffectNetwork},
		})
		switch {
		case err != nil:
			return false, sandbox.WhyPromptFailed
		case !ok:
			return false, sandbox.WhyUserDenied
		}
		ss.allowHost(host)
		return true, ""
	}
}
