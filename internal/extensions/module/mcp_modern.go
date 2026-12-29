package extmodule

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/extensions"
	"github.com/sxh-io/sxh/internal/mcp"
	"github.com/sxh-io/sxh/internal/tools"
)

// Connections that do not block (Claude Code's MCP_CONNECTION_NONBLOCKING,
// on by default): a turn starts the session's servers in the background
// and waits for them at most MCP_CONNECT_TIMEOUT_MS (5 s); the servers
// still connecting then are offered through WaitForMcpServers. With the
// switch off a turn waits for every server, as sxh always did. At most
// MCP_SERVER_CONNECTION_BATCH_SIZE stdio servers (3) and
// MCP_REMOTE_SERVER_CONNECTION_BATCH_SIZE remote ones (20) connect at
// once. Built from a best guess: the bundle gives the names, defaults
// and where they are read, not the whole start-up order.

// Defaults of the connection switches (Claude Code 2.1.337).
const (
	defaultConnectWait = 5 * time.Second
	defaultLocalBatch  = 3
	defaultRemoteBatch = 20
)

// batch is the connection slot pool of a kind of server.
func (m *Module) batch(remote bool) chan struct{} {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.mcpLocalSlots == nil {
		local, remoteN := defaultLocalBatch, defaultRemoteBatch
		if m.cfg != nil && m.cfg.MCP.LocalBatch > 0 {
			local = m.cfg.MCP.LocalBatch
		}
		if m.cfg != nil && m.cfg.MCP.RemoteBatch > 0 {
			remoteN = m.cfg.MCP.RemoteBatch
		}
		m.mcpLocalSlots, m.mcpRemoteSlots = make(chan struct{}, local), make(chan struct{}, remoteN)
	}
	if remote {
		return m.mcpRemoteSlots
	}
	return m.mcpLocalSlots
}

// startServers starts, in the background, every runnable server of a
// snapshot that is not connected, within the batch limits. It returns
// the done channels of the connections in flight.
func (m *Module) startServers(snap *snapshot) []<-chan struct{} {
	var out []<-chan struct{}
	for _, e := range snap.servers {
		if e.gate != "" {
			continue
		}
		if st, ok := m.pool.State(snap.key, e.cfg.Name); ok && st.Status == mcp.StatusConnected {
			continue
		}
		key := snap.key + "\x00" + e.cfg.Name
		m.mu.Lock()
		ch, busy := m.mcpInflight[key]
		if !busy {
			ch = make(chan struct{})
			if m.mcpInflight == nil {
				m.mcpInflight = map[string]chan struct{}{}
			}
			m.mcpInflight[key] = ch
		}
		m.mu.Unlock()
		out = append(out, ch)
		if busy {
			continue
		}
		slots := m.batch(e.cfg.IsHTTP() || e.cfg.Transport() != "stdio")
		go func(name string) {
			slots <- struct{}{}
			defer func() {
				<-slots
				m.mu.Lock()
				delete(m.mcpInflight, key)
				m.mu.Unlock()
				close(ch)
			}()
			// The pool bounds the connection by its start-up timeout.
			_, _ = m.pool.Ensure(context.Background(), snap.key, name)
		}(e.cfg.Name)
	}
	return out
}

// connectAll starts every runnable server of a snapshot that is not
// connected yet and waits for them (each bounded by the pool's start-up
// timeout, all by ctx). Failures are reflected in the pool state.
func (m *Module) connectAll(ctx context.Context, snap *snapshot) {
	for _, ch := range m.startServers(snap) {
		select {
		case <-ch:
		case <-ctx.Done():
			return
		}
	}
}

// hadItsWait reports whether a --mcp-config server has had a print
// run's wait for its start: an attempt of its ended in a failure, and
// the pool is trying it again or will.
func hadItsWait(st mcp.State) bool {
	return st.Status == mcp.StatusFailed || st.RetryOf != "" || st.Restarts > 0 && st.Status != mcp.StatusConnected
}

// onlyHadTheirWait reports whether every server of snap is a
// --mcp-config server that has had its wait: nothing is waited for.
func onlyHadTheirWait(m *Module, snap *snapshot) bool {
	for _, e := range snap.servers {
		if e.cfg.Scope != mcp.ScopeDynamic {
			return false
		}
		if st, ok := m.pool.State(snap.key, e.cfg.Name); !ok || !hadItsWait(st) {
			return false
		}
	}
	return true
}

// connectForTurn starts the servers and waits for them as long as the
// connection switches say: every one when connections block, else up to
// MCP_CONNECT_TIMEOUT_MS; a print-mode session also waits for each of
// its --mcp-config servers.
func (m *Module) connectForTurn(ctx context.Context, snap *snapshot, printMode bool) {
	if m.cfg != nil && m.cfg.MCP.Blocking {
		m.connectAll(ctx, snap)
		return
	}
	wait := defaultConnectWait
	if m.cfg != nil && m.cfg.MCP.ConnectWait > 0 {
		wait = m.cfg.MCP.ConnectWait.D()
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	if printMode {
		// Print mode holds the turn until each --mcp-config server has
		// connected or failed, each within MCP_TIMEOUT (Claude Code
		// 2.1.346, probed; docs: v2.1.221+). The servers of the
		// configuration files are not waited for like that: one that
		// has not answered is "pending" in `init` and the turn runs
		// without it (2.1.358, live, capture
		// cc-2.1.358/extensions-runtime, cases in1, in3, in4). They all
		// start now; the others get the bounded wait below.
		rest, dynamic := *snap, *snap
		rest.servers, dynamic.servers = nil, nil
		held := false
		for _, e := range snap.servers {
			if e.cfg.Scope == mcp.ScopeDynamic {
				if st, ok := m.pool.State(snap.key, e.cfg.Name); ok && hadItsWait(st) {
					// Its first attempt ended (it ran into the start
					// limit, say) and the pool tries it again: it is
					// started and not waited for a second time. Else
					// every list a print run asks for while that attempt
					// runs (tools.list for its init line) and every later
					// turn waited the start limit again (parity run
					// mcphang/t60 on a loaded machine: an init line with
					// empty lists a minute late).
					rest.servers = append(rest.servers, e)
					held = true
					continue
				}
				dynamic.servers = append(dynamic.servers, e)
			} else {
				rest.servers = append(rest.servers, e)
			}
		}
		m.startServers(&rest)
		m.connectAll(ctx, &dynamic)
		if held && len(rest.servers) > 0 && onlyHadTheirWait(m, &rest) {
			return
		}
		snap = &rest
	}
	for _, ch := range m.startServers(snap) {
		select {
		case <-ch:
		case <-timer.C:
			return
		case <-ctx.Done():
			return
		}
	}
}

// pendingServers names the runnable servers of a snapshot still
// connecting (or waiting for a connection slot).
func (m *Module) pendingServers(snap *snapshot) []string {
	var out []string
	for _, e := range snap.servers {
		if e.gate != "" {
			continue
		}
		m.mu.Lock()
		_, inflight := m.mcpInflight[snap.key+"\x00"+e.cfg.Name]
		m.mu.Unlock()
		st, _ := m.pool.State(snap.key, e.cfg.Name)
		if inflight && st.Status != mcp.StatusConnected || st.Status == mcp.StatusConnecting {
			out = append(out, e.cfg.Name)
		}
	}
	sort.Strings(out)
	return out
}

// ---- WaitForMcpServers ----

// WaitForMcpServersName is Claude Code's tool that waits for servers
// still connecting.
const WaitForMcpServersName = "WaitForMcpServers"

// waitForMcpServersDescription is Claude Code 2.1.337's description and
// prompt of the tool (the variant without the REPL environment).
const waitForMcpServersDescription = "Wait for MCP servers that are still connecting and whose tools are not\n" +
	"yet in your tool list. Pass `servers` to wait for specific ones, or omit\n" +
	"it to wait for all pending servers (once none is pending, a call without\n" +
	"`servers` reports any server that failed to connect or is not configured).\n" +
	"\n" +
	"If the user's request needs tools from a still-connecting server, call this\n" +
	"tool to wait for it. Once it connects, its tools will be added to your tool\n" +
	"list and you can use them directly. Returns ready=true when servers are\n" +
	"ready, ready=false if they failed to connect, need authentication, or are\n" +
	"disabled.\n" +
	"\n" +
	"You do not need to ask the user for confirmation to use this tool."

// waitForMcpServersSchema is the tool's input schema.
const waitForMcpServersSchema = `{"type":"object","properties":{"servers":{"description":"Server names to wait for (default: all pending)","type":"array","items":{"type":"string"}}},"additionalProperties":false}`

// waitForMcpServersLimit is how long one call waits (Claude Code: 5 s,
// checking every 50 ms).
var waitForMcpServersLimit = 5 * time.Second

type waitMCPTool struct {
	m    *Module
	snap *snapshot
}

func (t *waitMCPTool) Definition() tools.Definition {
	return tools.Definition{
		Name:            WaitForMcpServersName,
		Description:     waitForMcpServersDescription,
		InputSchema:     json.RawMessage(waitForMcpServersSchema),
		Effects:         []tools.Effect{tools.EffectRead},
		ConcurrencySafe: false,
	}
}

// Summary implements tools.Summarizer (Claude Code's
// renderToolUseMessage).
func (t *waitMCPTool) Summary(input json.RawMessage) string {
	var a struct {
		Servers []string `json:"servers"`
	}
	_ = json.Unmarshal(input, &a)
	if len(a.Servers) > 0 {
		return "Wait for MCP servers to connect: " + strings.Join(a.Servers, ", ")
	}
	return "Wait for pending MCP servers to connect"
}

// mcpWaitResult is the tool's structured result (Claude Code's output
// schema).
type mcpWaitResult struct {
	Ready        bool     `json:"ready"`
	Connected    []string `json:"connected"`
	Failed       []string `json:"failed"`
	StillPending []string `json:"stillPending"`
	NeedsAuth    []string `json:"needsAuth"`
	Disabled     []string `json:"disabled"`
	Unknown      []string `json:"unknown"`
}

func (t *waitMCPTool) Execute(ctx context.Context, input json.RawMessage) (tools.Result, error) {
	var a struct {
		Servers []string `json:"servers"`
	}
	if len(input) > 0 {
		if err := json.Unmarshal(input, &a); err != nil {
			return tools.Result{Output: "invalid input: " + err.Error(), IsError: true}, nil
		}
	}
	snap := t.snap
	want := a.Servers
	if len(want) == 0 {
		want = t.m.pendingServers(snap)
		if len(want) == 0 {
			// Nothing pending: report the servers that failed.
			for _, st := range t.m.pool.States(snap.key) {
				if st.Status == mcp.StatusFailed {
					want = append(want, st.Name)
				}
			}
		}
	}
	// A named server that has not started yet starts now.
	t.m.startServers(snap)
	deadline := time.Now().Add(waitForMcpServersLimit)
	for time.Now().Before(deadline) && ctx.Err() == nil {
		pending := false
		for _, n := range t.m.pendingServers(snap) {
			if containsName(want, n) {
				pending = true
			}
		}
		if !pending {
			break
		}
		select {
		case <-ctx.Done():
		case <-time.After(50 * time.Millisecond):
		}
	}
	res := mcpWaitResult{Connected: []string{}, Failed: []string{}, StillPending: []string{}, NeedsAuth: []string{}, Disabled: []string{}, Unknown: []string{}}
	pending := t.m.pendingServers(snap)
	for _, n := range want {
		e, ok := snap.server(n)
		if !ok {
			res.Unknown = append(res.Unknown, n)
			continue
		}
		if e.gate != "" {
			res.Disabled = append(res.Disabled, n)
			continue
		}
		st, _ := t.m.pool.State(snap.key, n)
		switch {
		case st.Status == mcp.StatusConnected:
			res.Connected = append(res.Connected, n)
		case st.Status == mcp.StatusNeedsAuth:
			res.NeedsAuth = append(res.NeedsAuth, n)
		case containsName(pending, n) || st.Status == mcp.StatusIdle:
			res.StillPending = append(res.StillPending, n)
		default:
			res.Failed = append(res.Failed, n)
		}
	}
	res.Ready = len(res.StillPending) == 0 && len(res.Failed) == 0 && len(res.NeedsAuth) == 0 && len(res.Disabled) == 0 && len(res.Unknown) == 0
	lines := []string{fmt.Sprintf("ready: %t", res.Ready)}
	add := func(list []string, label string) {
		if len(list) > 0 {
			lines = append(lines, label+strings.Join(list, ", "))
		}
	}
	add(res.Connected, "Connected (their tools are now available — call them directly): ")
	add(res.Failed, "Failed to connect: ")
	add(res.StillPending, "Still connecting (try again or proceed without): ")
	add(res.NeedsAuth, "Needs authentication (ask the user to run /mcp): ")
	add(res.Disabled, "Disabled (ask the user to enable via /mcp): ")
	add(res.Unknown, "Unknown (no MCP server with this name is configured): ")
	data := map[string]any{}
	b, _ := json.Marshal(res)
	_ = json.Unmarshal(b, &data)
	return tools.Result{Output: strings.Join(lines, "\n"), IsError: !res.Ready, Data: data}, nil
}

func containsName(list []string, n string) bool {
	for _, s := range list {
		if s == n {
			return true
		}
	}
	return false
}

// ---- skills served by MCP servers ----

// mcpSkillPrefix is the command prefix of a server's skills: its name
// with the characters a command name cannot hold replaced by "_".
func mcpSkillPrefix(server string) string { return toolNameRE.ReplaceAllString(server, "_") }

// withMCPSkills adds the skills the session's connected MCP servers
// serve, as "<server>:<skill>" (Claude Code's names). A name already
// taken keeps its skill. Only the listing's name, description,
// when_to_use and argument-hint are used: a server cannot grant tools,
// pick a model or run shell commands through a skill.
func (m *Module) withMCPSkills(snap *snapshot) *snapshot {
	if snap == nil || snap.off || m.pool == nil {
		return snap
	}
	var extra []extensions.Skill
	for _, st := range m.pool.States(snap.key) {
		if st.Status != mcp.StatusConnected || len(st.Skills) == 0 {
			continue
		}
		if e, ok := snap.server(st.Name); !ok || e.gate != "" {
			continue
		}
		for _, e := range st.Skills {
			name := mcpSkillPrefix(st.Name) + ":" + e.Name
			if _, taken := snap.skill(name); taken {
				continue
			}
			extra = append(extra, extensions.Skill{
				Name: name, Description: e.Description, WhenToUse: e.Text("when_to_use"),
				ArgumentHint: e.Text("argument-hint"), UserInvocable: true,
				Scope: extensions.ScopeMCP, Source: "mcp:" + st.Name, Path: e.URI,
				MCPServer: st.Name, MCPURI: e.URI,
			})
		}
	}
	if len(extra) == 0 {
		return snap
	}
	cp := *snap
	cp.skills = append(append([]extensions.Skill(nil), snap.skills...), extra...)
	sort.SliceStable(cp.skills, func(i, j int) bool { return cp.skills[i].Name < cp.skills[j].Name })
	return &cp
}

// mcpSkillUnavailable is Claude Code's advice when a server's skills
// must be listed again.
const mcpSkillUnavailable = "Reconnect the server from /mcp to refresh its skills."

// resolveMCPSkill reads an MCP skill's SKILL.md from its server and
// returns the skill with its body (the text after the header). Its
// shell expansions never run: the caller renders it with NoShell.
func (m *Module) resolveMCPSkill(ctx context.Context, snap *snapshot, sk extensions.Skill) (extensions.Skill, error) {
	st, ok := m.pool.State(snap.key, sk.MCPServer)
	var entry *mcp.SkillEntry
	for i := range st.Skills {
		if ok && st.Skills[i].URI == sk.MCPURI {
			entry = &st.Skills[i]
		}
	}
	if entry == nil {
		return sk, fmt.Errorf("This skill is no longer available from MCP server %q in this session. %s", sk.MCPServer, mcpSkillUnavailable)
	}
	// OWN-045: in a Skill call, the version served now must be the one
	// the call's permission check saw (and the person approved).
	if err := m.checkMCPSkillVersion(ctx, sk.Name, sk.MCPServer, *entry); err != nil {
		return sk, err
	}
	notLoaded := fmt.Sprintf("The skill %q from MCP server %q was not loaded", entry.Name, sk.MCPServer)
	text, err := m.pool.ReadSkill(ctx, snap.key, sk.MCPServer, *entry)
	var le *mcp.SkillLoadError
	switch {
	case errors.As(err, &le):
		return sk, fmt.Errorf("%s, %s. This is a problem with the server; retrying will not help until the server's owner fixes it.", notLoaded, le.Error())
	case err != nil:
		return sk, fmt.Errorf("%s, because reading its SKILL.md file failed (%v). Try invoking it again, or reconnect the server from /mcp.", notLoaded, err)
	}
	norm := strings.TrimPrefix(strings.ReplaceAll(text, "\r\n", "\n"), "\xef\xbb\xbf")
	if !strings.HasPrefix(norm, "---\n") {
		return sk, fmt.Errorf("%s, %s. This is a problem with the server; retrying will not help until the server's owner fixes it.", notLoaded, mcp.SkillLoadReasons["no_frontmatter"])
	}
	fm, body := extensions.ParseFrontmatter(text)
	if fm.Get("name") != entry.Name || fm.Get("description") != entry.Description {
		return sk, fmt.Errorf("%s, %s. This is a problem with the server; retrying will not help until the server's owner fixes it.", notLoaded, mcp.SkillLoadReasons["frontmatter_mismatch"])
	}
	sk.Body = strings.TrimLeft(body, " \t\r\n")
	sk.AllowedTools, sk.Model, sk.Hooks = nil, "", nil
	return sk, nil
}
