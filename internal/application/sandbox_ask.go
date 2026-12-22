package application

import (
	"context"
	"encoding/json"
	"net"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/domain/event"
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
//     (sandbox.violation) for the list of transcript mode. The notice
//     that a background command ended counts its sites (Claude Code
//     2.1.354, which no longer shows a line about them above the input).

// EventSandboxViolation is the ephemeral event of one violation:
// {line, command?, at, total}.
const EventSandboxViolation = event.SandboxViolation

// EventSandboxNetworkBlocked is the ephemeral event of a host refused at
// once that a client may offer to allow after the turn.
const EventSandboxNetworkBlocked = event.SandboxNetworkBlocked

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
	// paths are the paths of filesystem.ask the user allowed for it.
	paths []string
	// runs are the sandboxed commands that run, by tag; last is the one
	// started last, which counts where the run is not known.
	runs       map[string]*sandboxRun
	last       *sandboxRun
	violations []SandboxViolation
	total      int
}

// sandboxRun is one sandboxed command.
type sandboxRun struct {
	// tag names it among the session's violations; turnID and callID are
	// the call a question about it belongs to.
	tag, turnID, callID, command string
	// hosts are the entries it may reach beyond the allow list (the Bash
	// call's allowed_domains, auto mode).
	hosts []string

	mu sync.Mutex
	// refused are the sites it was refused, in order ("host:port").
	refused []refusedSite
}

// refusedSite is a site a command was refused. asked: the user is asked
// about it, so it is not refused for good.
type refusedSite struct {
	host  string // with its port
	asked bool
}

const deniedSite = "deny network-outbound "

// refuse counts the violation line of a refused connection.
func (r *sandboxRun) refuse(line string) {
	rest, ok := strings.CutPrefix(line, deniedSite)
	if !ok {
		return
	}
	host, why, _ := strings.Cut(rest, " ")
	r.mu.Lock()
	defer r.mu.Unlock()
	site := refusedSite{host: host, asked: why == "("+sandbox.WhyAskedAfterTurn+")"}
	if !slices.Contains(r.refused, site) {
		r.refused = append(r.refused, site)
	}
}

// refusals lists the sites the command was refused, with their ports.
func (r *sandboxRun) refusals() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for _, s := range r.refused {
		if !containsString(out, s.host) {
			out = append(out, s.host)
		}
	}
	return out
}

// blockedSites counts the sites the sandbox blocked for good, each once
// whatever its ports. One the user is asked about is not among them
// (Claude Code 2.1.354, live: captures cc-2.1.354/sandbox-ask).
func (r *sandboxRun) blockedSites() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	hosts := map[string]bool{}
	for _, s := range r.refused {
		if h, _, err := net.SplitHostPort(s.host); err == nil && !s.asked {
			hosts[h] = true
		}
	}
	return len(hosts)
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

// begin registers a command before it starts; end forgets it.
func (ss *sandboxSession) begin(run *sandboxRun) {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	if ss.runs == nil {
		ss.runs = map[string]*sandboxRun{}
	}
	ss.runs[run.tag], ss.last = run, run
}

func (ss *sandboxSession) end(tag string) {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	delete(ss.runs, tag)
}

// run is the command named by tag, else the one started last.
func (ss *sandboxSession) run(tag string) *sandboxRun {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	switch {
	case ss.runs[tag] != nil:
		return ss.runs[tag]
	case ss.last != nil:
		return ss.last
	}
	return &sandboxRun{}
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
	m.recordViolationAs(sessionID, line, command, tag, ignore, true)
}

// recordViolationAs is recordViolation; announce false keeps the
// violation for sandbox.status without the sandbox.violation event.
func (m *shellModule) recordViolationAs(sessionID, line, command, tag string, ignore map[string][]string, announce bool) {
	if sandboxViolationIgnored(line, command, ignore) {
		return
	}
	v := SandboxViolation{Line: line, Command: command, At: time.Now().UTC(), tag: tag}
	ss := m.sb.session(sessionID)
	ss.run(tag).refuse(line)
	total := ss.add(v)
	if !announce {
		return
	}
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
		run := ss.run(sandbox.RunOf(ctx))
		turnID, callID := run.turnID, run.callID
		input, _ := json.Marshal(map[string]any{"host": host, "port": port})
		req := tools.CheckRequest{
			SessionID: sessionID, TurnID: turnID, CallID: callID,
			Tool: permissions.SandboxNetworkTool, Operation: "connect", Resource: host,
			RequestedBy: "sandbox", Input: input, Summary: host,
			Effects: []tools.Effect{tools.EffectNetwork},
		}
		if m.asksAfterTurn(ctx, sessionID, req) {
			// Claude Code 2.1.349: the command fails at once and a card
			// asks after the turn (sandbox.network_blocked, answered with
			// sandbox.network.allow).
			// A subagent's site is asked about in the main session, where
			// the call is not in the conversation (live, 2.1.354).
			to := m.askSession(ctx, sessionID)
			if to != sessionID {
				turnID, callID = "", ""
			}
			m.s.events.Ephemeral(context.Background(), to, EventSandboxNetworkBlocked,
				map[string]any{"host": host, "port": port, "turn_id": turnID, "call_id": callID})
			return false, sandbox.WhyAskedAfterTurn
		}
		ok, _, err := m.s.perms.Check(ctx, req)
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

// asksAfterTurn reports whether a host off the lists is refused at once
// and offered after the turn instead of asked about mid-command: where
// a person would be asked (not the mode, not auto mode's classifier,
// not a session that refuses instead of prompting). Claude Code 2.1.349:
// "a command to an unallowed site fails at once; a card asks after the
// turn".
func (m *shellModule) asksAfterTurn(ctx context.Context, sessionID string, req tools.CheckRequest) bool {
	if m.s.DenyInsteadOfPrompting(ctx, sessionID) {
		return false
	}
	mode, _, err := m.s.PermissionMode(ctx, sessionID)
	if err != nil || mode == permissions.ModeAuto {
		return false
	}
	eff, err := m.s.perms.Peek(ctx, req)
	return err == nil && eff == permissions.Ask
}
