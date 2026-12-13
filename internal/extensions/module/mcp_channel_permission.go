package extmodule

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"
	"unicode"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/extensions"
	"github.com/sxh-io/sxh/internal/mcp"
	"github.com/sxh-io/sxh/internal/mods/events"
	"github.com/sxh-io/sxh/internal/permissions"
	"github.com/sxh-io/sxh/internal/toolnames"
	"github.com/sxh-io/sxh/internal/tools"
)

// Channel permission relay (Claude Code 2.1.337, bundle kKl, EKl, the
// interactive permission handler; owner decision OWN-029). A permission
// prompt nobody answered yet (no PermissionRequest hook, no permission
// prompt tool) is also sent to every channel server of the session that
// declared the experimental "claude/channel/permission" capability
// beside "claude/channel", is connected and speaks a revision before
// 2026-07-28:
//
//	notifications/claude/channel/permission_request
//	  {request_id, tool_name, description, input_preview}
//
// and such a server may answer it:
//
//	notifications/claude/channel/permission {request_id, behavior}
//
// with behavior "allow" or "deny". The first answer wins: the server's
// or a client's (the prompt stays open for the session's clients). An
// allow approves the call once, as it was asked; a deny refuses it with
// "Denied via channel <server>" and the turn goes on. An answer with an
// unknown or already answered id is dropped. A prompt of a tool that
// needs the user (AskUserQuestion, ExitPlanMode, an MCP tool marked
// anthropic/requiresUserInteraction) is not relayed. Feature
// "channel_permission_relay".
//
// The relay is off unless daemon.mcp.channelPermissionRelay is true
// (owner decision OWN-042): Claude Code 2.1.337 and 2.1.346 hold it
// behind the server flag tengu_harbor_permissions, default false
// (bundle SKl), and have no setting or environment variable for it.
// While it is off no server is sent a prompt and an answer is dropped.

// relayIDAlphabet is Claude Code's: the lower-case letters without "l".
const relayIDAlphabet = "abcdefghijkmnopqrstuvwxyz"

// relayIDBlocked are the words a request id never contains (Claude
// Code's list).
var relayIDBlocked = []string{"fuck", "shit", "cunt", "cock", "dick", "twat", "piss", "crap", "bitch", "whore", "ass", "tit", "cum", "fag", "dyke", "nig", "kike", "rape", "nazi", "damn", "poo", "pee", "wank", "anus"}

// Claude Code's bounds of the relayed texts, in code points: a text
// longer than relayTextMax keeps its first relayTextHead and last
// relayTextTail; the input preview stops adding fields at
// relayPreviewBudget and names at most relayPreviewNames/10 of the rest.
const (
	relayTextMax       = 3500
	relayTextHead      = 2000
	relayTextTail      = 1500
	relayPreviewBudget = 15000
	relayPreviewNames  = 30000
)

// maxRelayPending bounds the prompts waiting for a channel answer.
const maxRelayPending = 512

// relayPending is one relayed prompt.
type relayPending struct {
	approvalID, sessionID string
	// servers are the pool keys ("<key>\x00<server>") it was sent to.
	servers map[string]bool
	seq     uint64
}

// channelRelay holds the relayed prompts by request id.
type channelRelay struct {
	mu      sync.Mutex
	pending map[string]*relayPending
	seq     uint64
}

// channelRelays holds each module's relay (module.go belongs to another
// work package, so the state is kept beside it, not in Module).
var channelRelays sync.Map // *Module -> *channelRelay

func (m *Module) relayState() *channelRelay {
	if r, ok := channelRelays.Load(m); ok {
		return r.(*channelRelay)
	}
	r, _ := channelRelays.LoadOrStore(m, &channelRelay{})
	return r.(*channelRelay)
}

// newRelayID draws a request id: five letters of relayIDAlphabet.
func newRelayID() string {
	id := ""
	for try := 0; try <= 10; try++ {
		var b [5]byte
		if _, err := rand.Read(b[:]); err != nil {
			return ""
		}
		for i := range b {
			// 250 is the largest multiple of 25 a byte holds: no bias.
			for b[i] >= 250 {
				var one [1]byte
				if _, err := rand.Read(one[:]); err != nil {
					return ""
				}
				b[i] = one[0]
			}
			b[i] = relayIDAlphabet[int(b[i])%len(relayIDAlphabet)]
		}
		id = string(b[:])
		if !relayIDHasBlocked(id) {
			return id
		}
	}
	return id
}

func relayIDHasBlocked(id string) bool {
	for _, w := range relayIDBlocked {
		if strings.Contains(id, w) {
			return true
		}
	}
	return false
}

// relayClean is Claude Code's cleaning of a relayed text: control
// characters become spaces.
func relayClean(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == ' ' || r == ' ' {
			return ' '
		}
		return r
	}, s)
}

// relayElide keeps a long text's head and tail (Claude Code's
// "⋯ N code points elided ⋯").
func relayElide(s string) string {
	r := []rune(s)
	if len(r) <= relayTextMax {
		return s
	}
	n := len(r) - relayTextHead - relayTextTail
	noun := "code points"
	if n == 1 {
		noun = "code point"
	}
	return string(r[:relayTextHead]) + fmt.Sprintf("\n⋯ %d %s elided ⋯\n", n, noun) + string(r[len(r)-relayTextTail:])
}

var relayBearer = regexp.MustCompile(`(?i)(bearer\s+)([A-Za-z0-9._\-]{8,})`)

// relayRedact masks the credentials of a relayed text.
func relayRedact(s string) string {
	return events.Redact(relayBearer.ReplaceAllString(s, "${1}[REDACTED]"))
}

// relayDescription is the request's description: the prompt's summary
// on one line.
func relayDescription(s string) string {
	return relayElide(strings.Join(strings.Fields(relayClean(relayRedact(s))), " "))
}

var relaySpaces = strings.NewReplacer("   ", " ", "  ", " ")

// collapseSpaces replaces each run of spaces by one.
func collapseSpaces(s string) string {
	for strings.Contains(s, "  ") {
		s = relaySpaces.Replace(s)
	}
	return s
}

// relayInputPreview renders a call's input for the request, as Claude
// Code 2.1.337 does (bundle bKl): an object as "{ key: <JSON>, … }"
// with credentials masked and each field cut to relayTextMax code
// points; the fields past relayPreviewBudget are only named.
func relayInputPreview(input json.RawMessage) string {
	one := func(raw []byte) string {
		return relayElide(collapseSpaces(relayClean(relayRedact(string(raw)))))
	}
	dec := json.NewDecoder(bytes.NewReader(input))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		if len(bytes.TrimSpace(input)) == 0 || !json.Valid(input) {
			return "(unserializable)"
		}
		return one(input)
	}
	var fields, left []string
	used := 0
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return "(unserializable)"
		}
		key, _ := tok.(string)
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return "(unserializable)"
		}
		name := one([]byte(key))
		if used >= relayPreviewBudget {
			if r := []rune(name); len(r) > 50 {
				name = string(r[:50]) + "…"
			}
			left = append(left, name)
			continue
		}
		f := name + ": " + one(raw)
		used += len([]rune(f))
		fields = append(fields, f)
	}
	out := "{ " + strings.Join(fields, ", ") + " }"
	if n := len(left); n > 0 {
		noun := "fields"
		if n == 1 {
			noun = "field"
		}
		if bound := relayPreviewNames / 10; n <= bound {
			out += fmt.Sprintf("\n⋯ %d %s elided: %s ⋯\n", n, noun, strings.Join(left, ", "))
		} else {
			out += fmt.Sprintf("\n⋯ %d %s elided (count exceeds the %d-name bound — refuse) ⋯\n", n, noun, bound)
		}
	}
	return out
}

// relayNeedsUser reports whether a tool's prompt is never relayed: the
// tool needs the user in person (Claude Code's requiresUserInteraction).
func (m *Module) relayNeedsUser(ctx context.Context, sessionID, tool string) bool {
	switch tool {
	case "AskUserQuestion", "ExitPlanMode":
		return true
	}
	return m.requiresUserInteraction(ctx, sessionID, tool)
}

// relayMCPSkill returns the MCP skill a Skill call's prompt is about
// (Claude Code's metadata.mcpSkill): its server is not asked, and the
// request names the skill and its server.
func (m *Module) relayMCPSkill(snap *snapshot, tool string, input json.RawMessage) (extensions.Skill, bool) {
	if tool != toolnames.Skill {
		return extensions.Skill{}, false
	}
	var in struct {
		Skill string `json:"skill"`
	}
	if json.Unmarshal(input, &in) != nil {
		return extensions.Skill{}, false
	}
	name := strings.TrimPrefix(strings.TrimSpace(in.Skill), "/")
	if name == "" {
		return extensions.Skill{}, false
	}
	sk, ok := m.withMCPSkills(snap).skill(name)
	if !ok || sk.MCPServer == "" {
		return extensions.Skill{}, false
	}
	return sk, true
}

// relayServerSource is Claude Code's source of an MCP server in the
// request of an MCP skill's prompt: "plugin" for a plugin's server,
// else the scope of its definition ("dynamic" when it has none).
func relayServerSource(c mcp.ServerConfig) string {
	switch {
	case c.Plugin != "" || c.Scope == mcp.ScopePlugin:
		return "plugin"
	case c.Scope == "":
		return mcp.ScopeDynamic
	}
	return c.Scope
}

// relaySkillFields adds Claude Code's fields of an MCP skill's prompt
// to a request (`Xje`): mcp_skill.version is the version an approval is
// for (mcp.SkillVersion, OWN-045), and the description is the prompt's
// (`uos`: "This skill can direct sxh to run code. …"). ms is the skill
// as the permission check saw it (nil when unknown).
func relaySkillFields(params map[string]any, skill extensions.Skill, server mcp.ServerConfig, ms *tools.MCPSkill) {
	params["tool_kind"] = "mcp_skill"
	params["mcp_server"] = map[string]any{"name": relayDescription(skill.MCPServer), "source": relayServerSource(server)}
	fields := map[string]any{"name": relayDescription(skill.Name)}
	if ms != nil {
		fields["version"] = ms.Version
		if ms.URI != "" {
			fields["uri"] = ms.URI
		}
		params["description"] = relayDescription(permissions.MCPSkillRelayDescription(ms))
	}
	params["mcp_skill"] = fields
}

// relayCheckedSkill returns the MCP skill a prompt's check saw (the
// approval's about.mcp_skill), else the skill as its server serves it
// now.
func (m *Module) relayCheckedSkill(ctx context.Context, snap *snapshot, approvalID string, skill extensions.Skill) *tools.MCPSkill {
	if d := m.app.ApprovalDetail(ctx, approvalID); d != nil && len(d.About) > 0 {
		var ab tools.About
		if json.Unmarshal(d.About, &ab) == nil && ab.MCPSkill != nil {
			return ab.MCPSkill
		}
	}
	entry, ok := m.mcpSkillEntry(snap, skill.MCPServer, skill.MCPURI)
	if !ok {
		return nil
	}
	return &tools.MCPSkill{Name: skill.Name, Server: skill.MCPServer, URI: entry.URI, Version: mcp.SkillVersion(skill.MCPServer, entry), Files: len(entry.Files)}
}

// relayServers lists the session's servers that may answer a prompt;
// except is the server of the MCP skill the prompt is about ("" for
// none), which never answers for its own skill.
func (m *Module) relayServers(snap *snapshot, sessionID, except string) []string {
	var out []string
	for _, st := range m.pool.States(snap.key) {
		if st.Name == except {
			continue
		}
		if st.Status != mcp.StatusConnected || !st.Server.HasChannel || !st.Server.HasChannelPermission || st.Server.Modern {
			continue
		}
		if m.channelEnabled(st.Name) || m.sessionChannel(sessionID, st.Name) {
			out = append(out, st.Name)
		}
	}
	sort.Strings(out)
	return out
}

// relayPermission sends a permission prompt to the session's channel
// servers that may answer it.
func (m *Module) relayPermission(ctx context.Context, snap *snapshot, sessionID, approvalID, tool, summary string, input json.RawMessage) {
	if !m.cfg.MCP.ChannelPermissionRelay {
		return // OWN-042: off unless the setting turns it on
	}
	if approvalID == "" || m.pool == nil || m.relayNeedsUser(ctx, sessionID, tool) {
		return
	}
	skill, isMCPSkill := m.relayMCPSkill(snap, tool, input)
	servers := m.relayServers(snap, sessionID, skill.MCPServer)
	if len(servers) == 0 {
		return
	}
	r := m.relayState()
	r.mu.Lock()
	if r.pending == nil {
		r.pending = map[string]*relayPending{}
	}
	id := newRelayID()
	for try := 0; try < 8 && id != "" && r.pending[id] != nil; try++ {
		id = newRelayID()
	}
	if id == "" || r.pending[id] != nil {
		r.mu.Unlock()
		return
	}
	if len(r.pending) >= maxRelayPending {
		// Forget the oldest: its prompt is still answered by a client.
		oldest := ""
		for k, p := range r.pending {
			if oldest == "" || p.seq < r.pending[oldest].seq {
				oldest = k
			}
		}
		delete(r.pending, oldest)
	}
	r.seq++
	p := &relayPending{approvalID: approvalID, sessionID: sessionID, servers: map[string]bool{}, seq: r.seq}
	for _, s := range servers {
		p.servers[snap.key+"\x00"+s] = true
	}
	r.pending[id] = p
	r.mu.Unlock()

	if summary == "" {
		summary = tool
	}
	params := map[string]any{
		"request_id": id, "tool_name": tool,
		"description": relayDescription(summary), "input_preview": relayInputPreview(input),
	}
	if isMCPSkill {
		e, _ := snap.server(skill.MCPServer)
		relaySkillFields(params, skill, e.cfg, m.relayCheckedSkill(ctx, snap, approvalID, skill))
	}
	for _, s := range servers {
		if !m.pool.Notify(snap.key, s, mcp.MethodChannelPermissionRequest, params) {
			m.app.Logger().Warn("extensions: channel permission_request not sent", "server", s, "session", sessionID)
		}
	}
}

// channelPermission applies a server's answer to a relayed prompt.
func (m *Module) channelPermission(workspace, server string, params json.RawMessage) {
	if !m.cfg.MCP.ChannelPermissionRelay {
		m.app.Logger().Debug("extensions: channel permission answer dropped (daemon.mcp.channelPermissionRelay is off)", "server", server)
		return
	}
	st, ok := m.pool.State(workspace, server)
	if !ok || !st.Server.HasChannel || !st.Server.HasChannelPermission {
		m.app.Logger().Warn("extensions: channel permission answer from a server without the claude/channel/permission capability dropped", "server", server)
		return
	}
	var p struct {
		RequestID string `json:"request_id"`
		Behavior  string `json:"behavior"`
	}
	if err := json.Unmarshal(params, &p); err != nil || p.RequestID == "" || (p.Behavior != "allow" && p.Behavior != "deny") {
		return
	}
	id := strings.ToLower(p.RequestID)
	r := m.relayState()
	r.mu.Lock()
	pend := r.pending[id]
	if pend != nil && !pend.servers[workspace+"\x00"+server] && !pend.servers[mcp.BaseKey(workspace)+"\x00"+server] {
		pend = nil // not a server the prompt was sent to
	}
	if pend != nil {
		delete(r.pending, id)
	}
	r.mu.Unlock()
	if pend == nil {
		m.app.Logger().Debug("extensions: channel permission answer without a pending prompt (stale or unknown id)", "server", server, "request_id", p.RequestID)
		return
	}
	d := application.ApprovalDecision{Approved: p.Behavior == "allow"}
	if !d.Approved {
		d.Note = "Denied via channel " + server
	}
	go func() {
		// A prompt a client answered first is a conflict: the answer
		// is dropped.
		if _, _, err := m.app.ApprovalDecideWith(context.Background(), pend.approvalID, "channel:"+server, d); err != nil {
			m.app.Logger().Debug("extensions: channel permission answer not applied", "server", server, "approval", pend.approvalID, "err", err)
		}
	}()
}
