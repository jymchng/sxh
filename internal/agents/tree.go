package agents

import (
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// Child statuses reported by subagent.completed, session.tree and the
// task tool. "running" covers a child whose turn is pending, queued,
// running or waiting on an approval/interaction.
const (
	StatusRunning     = "running"
	StatusCompleted   = "completed"
	StatusFailed      = "failed"
	StatusCancelled   = "cancelled"
	StatusInterrupted = "interrupted"
	StatusIdle        = "idle" // no turn yet
)

// Usage is a token total. It is only ever built from usage.recorded
// events; Known is false when no such event exists (never show zeros as
// data).
type Usage struct {
	InputTokens      int64 `json:"input_tokens"`
	OutputTokens     int64 `json:"output_tokens"`
	CacheReadTokens  int64 `json:"cache_read_tokens"`
	CacheWriteTokens int64 `json:"cache_write_tokens"`
	ModelCalls       int64 `json:"model_calls"`
	// CostMicroUSD sums the calls the usage module priced; UnpricedCalls
	// counts the calls without a price (their cost is unknown, not 0).
	CostMicroUSD  int64 `json:"cost_micro_usd"`
	UnpricedCalls int64 `json:"unpriced_calls"`
	// ToolCalls counts the tool calls the model made.
	ToolCalls int64 `json:"tool_calls"`
}

// Add accumulates o into u.
func (u *Usage) Add(o Usage) {
	u.InputTokens += o.InputTokens
	u.OutputTokens += o.OutputTokens
	u.CacheReadTokens += o.CacheReadTokens
	u.CacheWriteTokens += o.CacheWriteTokens
	u.ModelCalls += o.ModelCalls
	u.CostMicroUSD += o.CostMicroUSD
	u.UnpricedCalls += o.UnpricedCalls
	u.ToolCalls += o.ToolCalls
}

// Total returns input + output tokens.
func (u Usage) Total() int64 { return u.InputTokens + u.OutputTokens }

// Summary renders a one-line usage text for the model.
func (u Usage) Summary() string {
	return fmt.Sprintf("Usage: %d input tokens, %d output tokens, %d model calls, %d tool calls.", u.InputTokens, u.OutputTokens, u.ModelCalls, u.ToolCalls)
}

// Node is one session of a session tree.
type Node struct {
	SessionID       string `json:"session_id"`
	Name            string `json:"name"`
	Kind            string `json:"kind"`
	ParentSessionID string `json:"parent_session_id,omitempty"`
	ParentTurnID    string `json:"parent_turn_id,omitempty"`
	ParentCallID    string `json:"parent_call_id,omitempty"`
	Depth           int    `json:"depth"`
	// SessionStatus is the session lifecycle status (ACTIVE, IDLE, ...).
	SessionStatus string `json:"session_status"`
	// Status is the agent status derived from the latest turn.
	Status string `json:"status"`
	// TurnStatus is the latest turn's raw status ("" when none).
	TurnStatus   string `json:"turn_status,omitempty"`
	Description  string `json:"description,omitempty"`
	SubagentType string `json:"subagent_type,omitempty"`
	Background   bool   `json:"background,omitempty"`
	// Foreground: a running background child a client brought to the
	// foreground (agent.foreground).
	Foreground bool   `json:"foreground,omitempty"`
	Model      string `json:"model,omitempty"`
	// Activity is the current activity text ("" when idle/unknown).
	Activity string `json:"activity,omitempty"`
	// Usage is present only when the daemon recorded usage for the session.
	Usage *Usage `json:"usage,omitempty"`
	// SubtreeUsage adds the descendants' usage (present when any is known).
	SubtreeUsage     *Usage `json:"subtree_usage,omitempty"`
	PendingApprovals int    `json:"pending_approvals"`
	// ApprovalTool and ApprovalSince describe the oldest pending
	// approval (`approval: <tool> · waiting 40s`).
	ApprovalTool  string     `json:"approval_tool,omitempty"`
	ApprovalSince *time.Time `json:"approval_since,omitempty"`
	// Waiting is set while the child's turn has ended but its run stays
	// open on background work it started (`waiting on 1 shell`, AGENT-11).
	Waiting *Waiting `json:"waiting,omitempty"`
	// EndedAt is when the child's last run ended (absent while it runs),
	// so a client can keep failed rows for 30 s by server time.
	EndedAt             *time.Time `json:"ended_at,omitempty"`
	PendingInteractions int        `json:"pending_interactions"`
	QueuedMessages      int        `json:"queued_messages"`
	CreatedAt           time.Time  `json:"created_at"`
	UpdatedAt           time.Time  `json:"updated_at"`
	Children            []*Node    `json:"children"`
}

// BuildTree nests flat nodes under root by ParentSessionID, sets Depth
// relative to the root, orders children by creation time and rolls usage
// up into SubtreeUsage. Nodes that are not descendants of root are
// ignored. It returns nil when root is not in nodes.
func BuildTree(rootID string, nodes []*Node) *Node {
	byID := make(map[string]*Node, len(nodes))
	for _, n := range nodes {
		n.Children = []*Node{}
		byID[n.SessionID] = n
	}
	root := byID[rootID]
	if root == nil {
		return nil
	}
	for _, n := range nodes {
		if n.SessionID == rootID {
			continue
		}
		if p := byID[n.ParentSessionID]; p != nil {
			p.Children = append(p.Children, n)
		}
	}
	visited := map[string]bool{}
	var walk func(n *Node, depth int) *Usage
	walk = func(n *Node, depth int) *Usage {
		visited[n.SessionID] = true
		n.Depth = depth
		sort.SliceStable(n.Children, func(i, j int) bool { return n.Children[i].CreatedAt.Before(n.Children[j].CreatedAt) })
		var sum *Usage
		if n.Usage != nil {
			u := *n.Usage
			sum = &u
		}
		kept := n.Children[:0]
		for _, c := range n.Children {
			if visited[c.SessionID] {
				continue // defensive: lineage cycles cannot be created, but never loop
			}
			kept = append(kept, c)
			if cu := walk(c, depth+1); cu != nil {
				if sum == nil {
					sum = &Usage{}
				}
				sum.Add(*cu)
			}
		}
		n.Children = kept
		n.SubtreeUsage = sum
		return sum
	}
	walk(root, 0)
	return root
}

// CountDescendants returns the number of nodes below n and how many of
// them are running.
func CountDescendants(n *Node) (total, running int) {
	for _, c := range n.Children {
		total++
		if c.Status == StatusRunning {
			running++
		}
		t, r := CountDescendants(c)
		total += t
		running += r
	}
	return total, running
}

// MaxResultBytes bounds the child's final text returned to the parent
// model by the task tool and the completion notice; 0 is no bound.
// Claude Code 2.1.358 hands a report of 216,000 bytes whole, in the
// tool's result and in the completion notice alike (live,
// told/auto-agent-runs), so sxh no longer cuts at 16 KiB: what bounds a
// report is the child's own output limit.
const MaxResultBytes = 0

// PreviewBytes bounds result_preview in subagent.completed.
const PreviewBytes = 400

// TruncateResult bounds text to max bytes on a rune boundary. When it
// cuts, it appends a pointer to the child session, where the full text
// lives.
func TruncateResult(text string, max int, childSessionID string) (string, bool) {
	if max <= 0 || len(text) <= max {
		return text, false
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	note := fmt.Sprintf("\n\n[sxh: result truncated at %d of %d bytes", cut, len(text))
	if childSessionID != "" {
		note += "; the full text is the last assistant message of session " + childSessionID
	}
	note += "]"
	return text[:cut] + note, true
}

// PreviewOf returns a short single-paragraph preview of a result.
func PreviewOf(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	if len(text) <= PreviewBytes {
		return text
	}
	cut := PreviewBytes
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut] + "…"
}
