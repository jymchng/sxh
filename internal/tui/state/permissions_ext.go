package state

import (
	"encoding/json"
	"sort"
	"time"
)

// Permission-adjacent daemon events the approvals surfaces mirror:
//   - permission.grant_added / grant_removed: the /permissions dialog
//     refetches its rule list when the revision changes;
//   - subagent.attention: a child session's approval or question,
//     mirrored into its ancestors (docs/protocol/agents.md);
//   - subagent.started: the child's agent type, for "from the <agent>
//     agent" attribution;
//   - mcp.server_approval_required / mcp.status_changed: project MCP
//     servers waiting for a human (docs/extensions.md, mcp.approve).

const (
	extRulesRev   = "permission_rules_rev"
	extBlockedRev = "permission_blocked_rev"
	extAttention  = "attention"
	extMCP        = "mcp_approvals"
)

// BlockedRev changes whenever a call is blocked (permission.blocked).
func BlockedRev(s *Session) int64 {
	r, _ := s.Ext(extBlockedRev).(int64)
	return r
}

// RulesRev changes whenever a grant is added or removed.
func RulesRev(s *Session) int64 {
	r, _ := s.Ext(extRulesRev).(int64)
	return r
}

// Attention is one child request mirrored into this session.
type Attention struct {
	ChildSessionID string    `json:"child_session_id"`
	Kind           string    `json:"kind"`  // approval | interaction
	State          string    `json:"state"` // requested | resolved
	ApprovalID     string    `json:"approval_id,omitempty"`
	InteractionID  string    `json:"interaction_id,omitempty"`
	Tool           string    `json:"tool,omitempty"`
	Summary        string    `json:"summary,omitempty"`
	ViaSessionID   string    `json:"via_session_id,omitempty"`
	Agent          string    `json:"-"` // child agent type, when known
	At             time.Time `json:"-"`
}

// Key identifies the mirrored request.
func (a Attention) Key() string {
	if a.ApprovalID != "" {
		return "approval:" + a.ApprovalID
	}
	return "interaction:" + a.InteractionID
}

type attentionSet struct {
	pending map[string]Attention
	agents  map[string]string // child session id -> agent type
}

func attention(s *Session) *attentionSet {
	a, _ := s.Ext(extAttention).(*attentionSet)
	if a == nil {
		a = &attentionSet{pending: map[string]Attention{}, agents: map[string]string{}}
		s.SetExt(extAttention, a)
	}
	return a
}

// PendingAttention lists child requests still waiting, oldest first.
func PendingAttention(s *Session) []Attention {
	set := attention(s)
	out := make([]Attention, 0, len(set.pending))
	for _, a := range set.pending {
		a.Agent = set.agents[a.ChildSessionID]
		out = append(out, a)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].At.Equal(out[j].At) {
			return out[i].At.Before(out[j].At)
		}
		return out[i].Key() < out[j].Key()
	})
	return out
}

// ChildAgent returns the agent type of a child session ("" when unknown).
func ChildAgent(s *Session, childID string) string { return attention(s).agents[childID] }

// MCPRequest is a project MCP server waiting for approval
// (mcp.server_approval_required, docs/protocol/extensions.md).
type MCPRequest struct {
	Name      string `json:"server"`
	Workspace string `json:"workspace,omitempty"`
	Transport string `json:"transport,omitempty"`
	Summary   string `json:"summary,omitempty"` // command line or URL
	Source    string `json:"source,omitempty"`  // the declaring file
	Rev       int64  `json:"-"`
}

// PendingMCP lists project MCP servers waiting for approval, by name.
func PendingMCP(s *Session) []MCPRequest {
	m, _ := s.Ext(extMCP).(map[string]MCPRequest)
	out := make([]MCPRequest, 0, len(m))
	for _, r := range m {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func init() {
	Register("permission.grant_added", reduceGrant)
	Register("permission.grant_removed", reduceGrant)
	Register("permission.blocked", func(s *Session, e Event) Change {
		s.SetExt(extBlockedRev, s.nextRev())
		return Change{Session: true}
	})
	// A child's call the auto mode classifier blocked: the app shows a
	// notification; the record is the child's permission.blocked.
	Register("subagent.blocked", reduceNoop)
	Register("subagent.attention", reduceAttention)
	Register("subagent.started", reduceChildStarted)
	Register("mcp.server_approval_required", reduceMCPApproval)
	Register("mcp.server_approval_decided", reduceMCPDecided)
	Register("mcp.status_changed", reduceMCPDecided)
}

func reduceGrant(s *Session, e Event) Change {
	s.SetExt(extRulesRev, s.nextRev())
	return Change{Session: true}
}

func reduceAttention(s *Session, e Event) Change {
	var a Attention
	if e.Decode(&a) != nil || (a.ApprovalID == "" && a.InteractionID == "") {
		return Change{}
	}
	set := attention(s)
	if a.State == "resolved" {
		delete(set.pending, a.Key())
		// A child's question mirrored here is resolved too (its own
		// events go to the child session's stream).
		if in := InteractionByID(s, a.InteractionID); in.Pending() && in.SessionID == a.ChildSessionID {
			in.State = InteractionAnswered
			in.ResolvedAt = e.At()
			in.Rev = s.nextRev()
		}
	} else {
		if old, ok := set.pending[a.Key()]; ok {
			a.At = old.At
		} else {
			a.At = e.At()
		}
		set.pending[a.Key()] = a
	}
	return Change{Approvals: true}
}

func reduceChildStarted(s *Session, e Event) Change {
	var p struct {
		ChildSessionID string `json:"child_session_id"`
		SubagentType   string `json:"subagent_type"`
	}
	if e.Decode(&p) != nil || p.ChildSessionID == "" || p.SubagentType == "" {
		return Change{}
	}
	attention(s).agents[p.ChildSessionID] = p.SubagentType
	return Change{}
}

func reduceMCPApproval(s *Session, e Event) Change {
	var r MCPRequest
	if e.Decode(&r) != nil {
		return Change{}
	}
	if r.Name == "" {
		var alt struct {
			Name string `json:"name"`
		}
		_ = json.Unmarshal(e.Payload, &alt)
		r.Name = alt.Name
	}
	if r.Name == "" {
		return Change{}
	}
	m, _ := s.Ext(extMCP).(map[string]MCPRequest)
	if m == nil {
		m = map[string]MCPRequest{}
	}
	r.Rev = s.nextRev()
	m[r.Name] = r
	s.SetExt(extMCP, m)
	return Change{Approvals: true}
}

// reduceMCPDecided drops a pending server once any client decided it
// (mcp.server_approval_decided), or once its status says it is no
// longer waiting (mcp.status_changed).
func reduceMCPDecided(s *Session, e Event) Change {
	var p struct {
		Server string `json:"server"`
		Name   string `json:"name"`
		Status string `json:"status"`
	}
	if e.Decode(&p) != nil {
		return Change{}
	}
	name := p.Server
	if name == "" {
		name = p.Name
	}
	m, _ := s.Ext(extMCP).(map[string]MCPRequest)
	if _, ok := m[name]; !ok {
		return Change{}
	}
	switch p.Status {
	case "approval_required", "pending_approval", "needs_approval", "pending":
		return Change{}
	}
	delete(m, name)
	return Change{Approvals: true}
}

// DropMCP forgets a pending project MCP server (decided by this client;
// the daemon's decided event may come later).
func DropMCP(s *Session, name string) {
	if m, _ := s.Ext(extMCP).(map[string]MCPRequest); m != nil {
		delete(m, name)
	}
}
