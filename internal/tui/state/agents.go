package state

import (
	"encoding/json"
	"sort"
	"time"
)

// Subagents and messaging mirrored from the daemon (BE-E2,
// docs/protocol/agents.md and messaging.md): the children of the viewed
// session from session.tree (SeedTree) and the durable subagent.* events,
// live activity from ephemeral subagent.progress, child approvals and
// questions from subagent.attention, and message counts from message.*.
// The data lives in the session's extension map under AgentsKey.

// AgentsKey is the Session.Ext key of the agents mirror.
const AgentsKey = "tui5.agents"

// Subagent run statuses (daemon strings).
const (
	AgentRunning     = "running"
	AgentCompleted   = "completed"
	AgentFailed      = "failed"
	AgentCancelled   = "cancelled"
	AgentInterrupted = "interrupted"
	AgentIdle        = "idle"
)

// TotalTokens is the token count of a subagent, as Claude Code counts
// it: its last request with the answer (else the sum of the run, or what
// its progress said).
func (a *Subagent) TotalTokens() int64 {
	if u := a.LastUsage; u != nil {
		return u.InputTokens + u.OutputTokens + u.CacheReadTokens + u.CacheWriteTokens
	}
	if n := a.Usage.Total(); n > 0 {
		return n
	}
	return a.Tokens
}

// TokenUsage is the daemon's usage object (absent when unknown).
type TokenUsage struct {
	InputTokens      int64 `json:"input_tokens"`
	OutputTokens     int64 `json:"output_tokens"`
	CacheReadTokens  int64 `json:"cache_read_tokens"`
	CacheWriteTokens int64 `json:"cache_write_tokens"`
	ModelCalls       int   `json:"model_calls"`
	ToolCalls        int   `json:"tool_calls"`
	// CostMicroUSD sums the calls sxhd priced; UnpricedCalls counts the
	// calls without a price (their cost is unknown, not 0).
	CostMicroUSD  int64 `json:"cost_micro_usd,omitempty"`
	UnpricedCalls int64 `json:"unpriced_calls,omitempty"`
}

// Total is input plus output tokens.
func (u *TokenUsage) Total() int64 {
	if u == nil {
		return 0
	}
	return u.InputTokens + u.OutputTokens
}

// ChildRequest is a child's approval or question mirrored into this session
// (subagent.attention).
type ChildRequest struct {
	ChildID       string    `json:"child_session_id"`
	Kind          string    `json:"kind"`  // approval | interaction
	State         string    `json:"state"` // requested | resolved
	ApprovalID    string    `json:"approval_id,omitempty"`
	InteractionID string    `json:"interaction_id,omitempty"`
	Tool          string    `json:"tool,omitempty"`
	Summary       string    `json:"summary,omitempty"`
	ViaSessionID  string    `json:"via_session_id,omitempty"`
	At            time.Time `json:"-"`
}

// AgentFailure is the API error that ended a subagent, in Claude Code's
// words: Text is the whole, Message the error and Details its facts.
type AgentFailure struct {
	Text    string `json:"text"`
	Message string `json:"message"`
	Details string `json:"details"`
}

// Subagent is one child session of the viewed session.
type Subagent struct {
	// Failure: the API error the run ended on (feature agent_failure).
	Failure     *AgentFailure
	ChildID     string `json:"child_session_id"`
	CallID      string `json:"call_id,omitempty"`
	TurnID      string `json:"turn_id,omitempty"` // parent turn
	Name        string `json:"name,omitempty"`
	Description string `json:"description,omitempty"`
	Type        string `json:"subagent_type,omitempty"`
	Model       string `json:"model,omitempty"`
	// Color is the agent colour of its type (subagent.started "color":
	// red … cyan, "" = none), painted as Claude Code does.
	Color      string `json:"color,omitempty"`
	Background bool   `json:"background,omitempty"`
	// Teammate marks an agent-teams member (subagent.started teammate):
	// it reports by mail, not as a background agent.
	Teammate bool `json:"teammate,omitempty"`
	// AwaitingPlan: the teammate submitted a plan and waits for its
	// lead's answer (subagent.plan_approval, feature team_plan_wait):
	// Claude Code's `awaiting approval`.
	AwaitingPlan bool `json:"-"`
	// LeftTeam: the teammate was stopped or shut down and is off its
	// team (subagent.completed left_team, feature teammate_left); its
	// next run (subagent.started) puts it back.
	LeftTeam   bool        `json:"-"`
	Depth      int         `json:"depth,omitempty"`
	Run        int         `json:"run,omitempty"`
	Status     string      `json:"status"`
	Prompt     string      `json:"-"`
	ResultPrev string      `json:"result_preview,omitempty"`
	Error      string      `json:"error,omitempty"`
	Usage      *TokenUsage `json:"usage,omitempty"`
	// LastUsage is the usage of the finished run's last request, whose
	// total is Claude Code's token count of a subagent (nil from an
	// older daemon).
	LastUsage  *TokenUsage `json:"last_usage,omitempty"`
	DurationMs int64       `json:"duration_ms,omitempty"`
	StartedAt  time.Time   `json:"-"`
	EndedAt    time.Time   `json:"-"`
	Activity   string      `json:"activity,omitempty"`
	// LastToolInfo is Claude Code's lastToolInfo (subagent.progress
	// last_tool_info): "Searching for 2 patterns, reading 3 files…" or
	// "<tool>: <summary>" of its last ended call.
	LastToolInfo string `json:"-"`
	// Summary is the progress label of a running background child
	// (subagent.summary, Claude Code's agent summary).
	Summary string `json:"summary,omitempty"`
	Tool    string `json:"-"`
	Tokens  int64  `json:"-"` // from subagent.progress (0 = unknown)
	// OutputTokens is the output of the child's run so far
	// (subagent.progress output_tokens, then the run's usage): a
	// foreground child's counts in the parent's spinner (REND-14).
	OutputTokens int64          `json:"-"`
	Progress     time.Time      `json:"-"` // last progress (local receive time)
	Descendants  int            `json:"-"` // live descendants (session.tree)
	Queued       int            `json:"-"` // undelivered messages to the child
	Unread       bool           `json:"-"` // a message from the child arrived since it was viewed
	StoppedBy    string         `json:"-"`
	Attention    []ChildRequest `json:"-"` // open requests (state requested)
	ToolCalls    []string       `json:"-"` // recent tool calls from progress (newest last)
	lastUseCall  string         // the call of the newest ToolCalls entry
	// ToolUseCount counts the tool calls of the run seen in progress
	// (the detail's `N tools` before the run's usage is known).
	ToolUseCount int `json:"-"`
	// WorktreeBranch is the branch of an agent isolated in a worktree
	// (subagent.started worktree_branch).
	WorktreeBranch string `json:"-"`
	// OutputFile is the agent's transcript file (subagent.started
	// output_file), "" when the daemon keeps none.
	OutputFile string `json:"-"`
	// WaitingSince is set while the child's turn has ended but its run
	// waits on background work it started (subagent.waiting, AGENT-11).
	WaitingSince time.Time `json:"-"`
	// Phase is the child's progress phase (subagent.progress: tool_call,
	// tool_output, thinking, responding); ShellCommand and ShellCall are
	// the Bash call it runs (ShellBackground: started with
	// run_in_background); Shells counts the background shells the child
	// runs and ShellProcs lists them (subagent.shells, subagent.waiting).
	Phase           string       `json:"-"`
	ShellCommand    string       `json:"-"`
	ShellCall       string       `json:"-"`
	ShellBackground bool         `json:"-"`
	Shells          int          `json:"-"`
	ShellProcs      []ChildShell `json:"-"`
	Rev             int64        `json:"-"`
	seenStartSeq    int64
}

// Live reports a running child.
func (a *Subagent) Live() bool { return a != nil && (a.Status == AgentRunning || a.Status == "") }

// ShellTool is the shell tool's name.
const ShellTool = "Bash"

// ChildShell is a background shell a child runs (subagent.shells).
type ChildShell struct {
	ID        string    `json:"id"`
	Command   string    `json:"command"`
	Name      string    `json:"name,omitempty"`
	StartedAt time.Time `json:"started_at"`
}

// ForegroundShell reports that the child runs a shell command in the
// foreground now (its current Bash call).
func (a *Subagent) ForegroundShell() bool {
	return a.Live() && a.WaitingSince.IsZero() && a.Tool == ShellTool && !a.ShellBackground &&
		(a.Phase == "tool_call" || a.Phase == "tool_output")
}

// RunningShells counts the shells a running child runs: its background
// shells and the shell command it runs in the foreground. Claude Code
// lists them under Shells (`running · general-purpose subagent`) and
// counts them in the footer's background-tasks pill.
func (a *Subagent) RunningShells() int {
	if !a.Live() {
		return 0
	}
	n := max(a.Shells, len(a.ShellProcs))
	if a.ForegroundShell() {
		n++
	}
	return n
}

// Label is the row title: the description, else the name or id.
func (a *Subagent) Label() string {
	switch {
	case a.Description != "":
		return a.Description
	case a.Name != "":
		return a.Name
	}
	return a.ChildID
}

// RowLabel is the title of a task row: a running child's progress
// label, else Label (Claude Code's progress.summary || description).
func (a *Subagent) RowLabel() string {
	if a.Live() && a.Summary != "" {
		return a.Summary
	}
	return a.Label()
}

// TypeName is the agent type shown in rows ("general-purpose" default).
func (a *Subagent) TypeName() string {
	if a.Type != "" {
		return a.Type
	}
	return "general-purpose"
}

// Agents is the per-session mirror of children and messages.
type Agents struct {
	byID     map[string]*Subagent
	order    []string
	byCall   map[string]string
	queuedIn int // undelivered messages to the viewed session
	// counted are sent messages already in a child's Queued (a send
	// answer's absolute count came first): their message.sent event
	// does not add them again.
	counted   map[string]bool
	lastMsgAt time.Time
	// nested are the agents below the children (their children and so
	// on), from session.tree; under lists each agent's children in
	// start order and parent the parent of each nested agent.
	nested map[string]*Subagent
	under  map[string][]string
	parent map[string]string
	Seeded bool
	Rev    int64
}

// Agents returns the session's agents mirror (never nil).
func (s *Session) Agents() *Agents {
	if a, ok := s.Ext(AgentsKey).(*Agents); ok {
		return a
	}
	a := &Agents{byID: map[string]*Subagent{}, byCall: map[string]string{}}
	s.SetExt(AgentsKey, a)
	return a
}

// All returns the children in start order (stable: rows never reorder).
func (a *Agents) All() []*Subagent {
	out := make([]*Subagent, 0, len(a.order))
	for _, id := range a.order {
		out = append(out, a.byID[id])
	}
	return out
}

// Get returns one child.
func (a *Agents) Get(childID string) *Subagent { return a.byID[childID] }

// ColorOf is the agent colour known for a subagent type ("" = none).
func (a *Agents) ColorOf(typ string) string {
	for _, id := range a.order {
		if c := a.byID[id]; c.Type == typ && c.Color != "" {
			return c.Color
		}
	}
	return ""
}

// ForCall returns the child spawned by a task tool call.
func (a *Agents) ForCall(callID string) *Subagent {
	if id, ok := a.byCall[callID]; ok {
		return a.byID[id]
	}
	return nil
}

// Running counts live children.
func (a *Agents) Running() int {
	n := 0
	for _, c := range a.byID {
		if c.Live() {
			n++
		}
	}
	return n
}

// RunningBackground counts live background children.
func (a *Agents) RunningBackground() int {
	n := 0
	for _, c := range a.byID {
		if c.Live() && c.Background && !c.Teammate {
			n++
		}
	}
	return n
}

// TeamActive reports a teammate still on the team (not stopped or
// failed): Claude Code 2.1.339 draws no turn summary row then.
func (a *Agents) TeamActive() bool {
	for _, c := range a.byID {
		if c.Teammate && !c.LeftTeam && c.StoppedBy == "" && c.Status != AgentFailed && c.Status != AgentCancelled {
			return true
		}
	}
	return false
}

// OpenAttention returns every open child request, oldest first.
func (a *Agents) OpenAttention() []ChildRequest {
	var out []ChildRequest
	for _, c := range a.All() {
		out = append(out, c.Attention...)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].At.Before(out[j].At) })
	return out
}

// QueuedIn is the number of messages waiting for the viewed session.
func (a *Agents) QueuedIn() int { return a.queuedIn }

func (a *Agents) put(s *Session, c *Subagent) *Subagent {
	if old := a.byID[c.ChildID]; old != nil {
		return old
	}
	a.byID[c.ChildID] = c
	a.order = append(a.order, c.ChildID)
	sort.SliceStable(a.order, func(i, j int) bool {
		x, y := a.byID[a.order[i]], a.byID[a.order[j]]
		if x.StartedAt.IsZero() || y.StartedAt.IsZero() {
			return false
		}
		return x.StartedAt.Before(y.StartedAt)
	})
	if c.CallID != "" {
		a.byCall[c.CallID] = c.ChildID
	}
	a.Rev = s.nextRev()
	return c
}

// TreeNode is a session.tree node.
type TreeNode struct {
	SessionID        string      `json:"session_id"`
	Name             string      `json:"name"`
	Kind             string      `json:"kind"`
	ParentSessionID  string      `json:"parent_session_id"`
	ParentTurnID     string      `json:"parent_turn_id"`
	ParentCallID     string      `json:"parent_call_id"`
	Depth            int         `json:"depth"`
	SessionStatus    string      `json:"session_status"`
	Status           string      `json:"status"`
	TurnStatus       string      `json:"turn_status"`
	Description      string      `json:"description"`
	SubagentType     string      `json:"subagent_type"`
	Background       bool        `json:"background"`
	Model            string      `json:"model"`
	Activity         string      `json:"activity"`
	Usage            *TokenUsage `json:"usage,omitempty"`
	SubtreeUsage     *TokenUsage `json:"subtree_usage,omitempty"`
	PendingApprovals int         `json:"pending_approvals"`
	// Waiting is set while the agent's turn ended and its run waits on
	// background work it started (AGENT-11).
	Waiting *struct {
		Since time.Time `json:"since"`
	} `json:"waiting,omitempty"`
	QueuedMessages int        `json:"queued_messages"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
	Children       []TreeNode `json:"children"`
}

// LiveDescendants counts running sessions below n.
func (n *TreeNode) LiveDescendants() int {
	c := 0
	for i := range n.Children {
		ch := &n.Children[i]
		if ch.Status == AgentRunning {
			c++
		}
		c += ch.LiveDescendants()
	}
	return c
}

// SeedTree loads the children of the viewed session from session.tree
// (the root is the viewed session). Records already known from events
// keep their live fields.
func (s *Session) SeedTree(root TreeNode) {
	a := s.Agents()
	for i := range root.Children {
		n := &root.Children[i]
		if n.Kind != "" && n.Kind != "subagent" {
			continue
		}
		c := a.byID[n.SessionID]
		if c == nil {
			c = a.put(s, &Subagent{ChildID: n.SessionID, StartedAt: n.CreatedAt})
		}
		seedNode(s, c, n, false)
		if c.CallID != "" {
			a.byCall[c.CallID] = c.ChildID
		}
	}
	// The agents below the children (the panel's tree while one of them
	// is viewed, AGENT-37).
	old := a.nested
	a.nested, a.under, a.parent = map[string]*Subagent{}, map[string][]string{}, map[string]string{}
	var walk func(n *TreeNode)
	walk = func(n *TreeNode) {
		for i := range n.Children {
			k := &n.Children[i]
			if k.Kind != "" && k.Kind != "subagent" {
				continue
			}
			c := old[k.SessionID]
			if c == nil {
				c = &Subagent{ChildID: k.SessionID, StartedAt: k.CreatedAt}
			}
			seedNode(s, c, k, true)
			a.nested[k.SessionID] = c
			a.parent[k.SessionID] = n.SessionID
			a.under[n.SessionID] = append(a.under[n.SessionID], k.SessionID)
			walk(k)
		}
	}
	for i := range root.Children {
		walk(&root.Children[i])
	}
	for _, ids := range a.under {
		sort.SliceStable(ids, func(i, j int) bool {
			return a.nested[ids[i]].StartedAt.Before(a.nested[ids[j]].StartedAt)
		})
	}
	a.Seeded = true
	a.Rev = s.nextRev()
}

// Below returns the agents started by id (a child or an agent below
// one), in start order, as the last session.tree read listed them.
func (a *Agents) Below(id string) []*Subagent {
	var out []*Subagent
	for _, k := range a.under[id] {
		out = append(out, a.nested[k])
	}
	return out
}

// Lookup returns a child or an agent below one (nil when unknown).
func (a *Agents) Lookup(id string) *Subagent {
	if c := a.byID[id]; c != nil {
		return c
	}
	return a.nested[id]
}

// PathTo is the chain of agents from a child of the session down to id
// (just id for a child; nil when id is not known in the tree).
func (a *Agents) PathTo(id string) []string {
	if a.byID[id] != nil {
		return []string{id}
	}
	var path []string
	seen := map[string]bool{}
	for cur := id; !seen[cur]; {
		seen[cur] = true
		if a.byID[cur] != nil {
			path = append(path, cur)
			break
		}
		p, ok := a.parent[cur]
		if !ok {
			return nil
		}
		path = append(path, cur)
		cur = p
	}
	for i, j := 0, len(path)-1; i < j; i, j = i+1, j-1 {
		path[i], path[j] = path[j], path[i]
	}
	return path
}

// Subtree finds the node of id in a session.tree answer (nil if absent).
func (n *TreeNode) Subtree(id string) *TreeNode {
	if n.SessionID == id {
		return n
	}
	for i := range n.Children {
		if f := n.Children[i].Subtree(id); f != nil {
			return f
		}
	}
	return nil
}

// seedNode loads one session.tree node into its agent record. The tree
// is the only source of a nested agent (below a child): its waiting
// state follows the node; a child's also comes from subagent.waiting.
func seedNode(s *Session, c *Subagent, n *TreeNode, nested bool) {
	// A record the tree creates or changes re-renders its Agent call (a
	// viewed agent's transcript learns from the tree that its agents run
	// in the background).
	type shown struct {
		status, call string
		bg           bool
	}
	before := shown{c.Status, c.CallID, c.Background}
	defer func() {
		if before != (shown{c.Status, c.CallID, c.Background}) {
			s.touchCall(c.CallID)
		}
	}()
	switch {
	case n.Waiting != nil && !n.Waiting.Since.IsZero():
		c.WaitingSince = n.Waiting.Since
	case nested:
		c.WaitingSince = time.Time{}
	}
	c.Name, c.CallID, c.TurnID = n.Name, firstNonEmpty(c.CallID, n.ParentCallID), firstNonEmpty(c.TurnID, n.ParentTurnID)
	c.Description = firstNonEmpty(n.Description, c.Description)
	c.Type = firstNonEmpty(n.SubagentType, c.Type)
	c.Model = firstNonEmpty(n.Model, c.Model)
	c.Background = n.Background || c.Background
	c.Depth = n.Depth
	if n.Status != "" && n.Status != AgentIdle {
		c.Status = n.Status
	} else if c.Status == "" {
		c.Status = AgentCompleted
	}
	if n.Activity != "" {
		c.Activity = n.Activity
	}
	if n.Usage != nil {
		c.Usage = n.Usage
	}
	c.Queued = n.QueuedMessages
	c.Descendants = n.LiveDescendants()
	if c.Live() && !n.UpdatedAt.IsZero() && c.StartedAt.IsZero() {
		c.StartedAt = n.CreatedAt
	}
	if !c.Live() && c.EndedAt.IsZero() && !n.UpdatedAt.IsZero() {
		c.EndedAt = n.UpdatedAt
	}
	c.Rev = s.nextRev()
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func init() {
	Register("subagent.started", reduceSubagentStarted)
	Register("subagent.progress", reduceSubagentProgress)
	Register("subagent.summary", reduceSubagentSummary)
	Register("subagent.completed", reduceSubagentCompleted)
	Register("subagent.attention", reduceSubagentAttention)
	Register("subagent.waiting", reduceSubagentWaiting)
	Register("subagent.shells", reduceSubagentShells)
	Register("subagent.backgrounded", reduceSubagentBackgrounded)
	Register("subagent.plan_approval", reduceSubagentPlanApproval)
	for _, t := range []string{"message.sent", "message.received", "message.delivered", "message.failed",
		"message.expired", "message.cancelled"} {
		Register(t, reduceMessage)
	}
}

func reduceSubagentStarted(s *Session, e Event) Change {
	var p struct {
		ChildID     string `json:"child_session_id"`
		CallID      string `json:"call_id"`
		TurnID      string `json:"turn_id"`
		Description string `json:"description"`
		Type        string `json:"subagent_type"`
		Background  bool   `json:"background"`
		Model       string `json:"model"`
		Depth       int    `json:"depth"`
		Run         int    `json:"run"`
		Prompt      string `json:"prompt"`
		Color       string `json:"color"`
		Branch      string `json:"worktree_branch"`
		OutputFile  string `json:"output_file"`
		Teammate    bool   `json:"teammate"`
		Name        string `json:"name"`
		// WorkflowRunID marks an agent() of a dynamic workflow: the
		// /workflows dialog shows it, not the agents panel (as Claude
		// Code's workflow agents).
		WorkflowRunID string `json:"workflow_run_id"`
	}
	if e.Decode(&p) != nil || p.ChildID == "" || p.WorkflowRunID != "" {
		return Change{}
	}
	a := s.Agents()
	c := a.put(s, &Subagent{ChildID: p.ChildID, StartedAt: e.At()})
	if c.seenStartSeq >= e.Sequence && e.Sequence > 0 {
		return Change{}
	}
	c.seenStartSeq = e.Sequence
	if p.CallID != "" {
		c.CallID = p.CallID
		a.byCall[p.CallID] = c.ChildID
	}
	c.TurnID = firstNonEmpty(p.TurnID, c.TurnID)
	c.Description = firstNonEmpty(p.Description, c.Description)
	c.Type = firstNonEmpty(p.Type, c.Type)
	c.Model = firstNonEmpty(p.Model, c.Model)
	c.Prompt = firstNonEmpty(p.Prompt, c.Prompt)
	c.Color = firstNonEmpty(p.Color, c.Color)
	c.WorktreeBranch = firstNonEmpty(p.Branch, c.WorktreeBranch)
	c.OutputFile = firstNonEmpty(p.OutputFile, c.OutputFile)
	if p.Run <= 1 {
		c.ToolCalls, c.lastUseCall, c.ToolUseCount = nil, "", 0
	}
	c.Background = p.Background
	c.Teammate = p.Teammate || c.Teammate
	c.Name = firstNonEmpty(p.Name, c.Name)
	c.Depth, c.Run = p.Depth, max(p.Run, 1)
	c.Status = AgentRunning
	c.StartedAt = e.At()
	c.EndedAt, c.WaitingSince = time.Time{}, time.Time{}
	c.ResultPrev, c.Error, c.StoppedBy, c.LeftTeam = "", "", "", false
	c.Rev = s.nextRev()
	a.Rev = s.nextRev()
	return Change{Workers: true, Items: s.touchCall(c.CallID)}
}

// reduceSubagentPlanApproval: a teammate started or stopped waiting for
// its lead's answer to a plan.
func reduceSubagentPlanApproval(s *Session, e Event) Change {
	var p struct {
		ChildID  string `json:"child_session_id"`
		Awaiting bool   `json:"awaiting"`
	}
	if e.Decode(&p) != nil || p.ChildID == "" {
		return Change{}
	}
	a := s.Agents()
	c := a.byID[p.ChildID]
	if c == nil || c.AwaitingPlan == p.Awaiting {
		return Change{}
	}
	c.AwaitingPlan = p.Awaiting
	c.Rev = s.nextRev()
	a.Rev = s.nextRev()
	return Change{Workers: true}
}

// reduceSubagentBackgrounded: a client moved a foreground child to the
// background (agent.background, Ctrl+B).
func reduceSubagentBackgrounded(s *Session, e Event) Change {
	var p struct {
		ChildID string `json:"child_session_id"`
	}
	if e.Decode(&p) != nil || p.ChildID == "" {
		return Change{}
	}
	a := s.Agents()
	c := a.byID[p.ChildID]
	if c == nil {
		return Change{}
	}
	c.Background = true
	c.Rev = s.nextRev()
	a.Rev = s.nextRev()
	return Change{Workers: true, Items: s.touchCall(c.CallID)}
}

// reduceSubagentWaiting: the child ended its turn but waits on its own
// background work (`waiting on 1 shell · <description>`).
func reduceSubagentWaiting(s *Session, e Event) Change {
	var p struct {
		ChildID  string    `json:"child_session_id"`
		Activity string    `json:"activity"`
		Since    time.Time `json:"since"`
		Shells   int       `json:"shells"`
	}
	if e.Decode(&p) != nil || p.ChildID == "" {
		return Change{}
	}
	a := s.Agents()
	c := a.byID[p.ChildID]
	if c == nil || !c.Live() {
		return Change{}
	}
	c.Activity = p.Activity
	c.WaitingSince = p.Since
	c.Shells = p.Shells
	if c.WaitingSince.IsZero() {
		c.WaitingSince = e.At()
	}
	c.Rev = s.nextRev()
	a.Rev = s.nextRev()
	return Change{Workers: true, Items: s.touchCall(c.CallID)}
}

// reduceSubagentShells: the number of background shells a child runs
// changed (subagent.shells).
func reduceSubagentShells(s *Session, e Event) Change {
	var p struct {
		ChildID   string       `json:"child_session_id"`
		Shells    int          `json:"shells"`
		Processes []ChildShell `json:"processes"`
	}
	if e.Decode(&p) != nil || p.ChildID == "" {
		return Change{}
	}
	a := s.Agents()
	c := a.byID[p.ChildID]
	if c == nil {
		return Change{}
	}
	c.Shells, c.ShellProcs = max(p.Shells, 0), p.Processes
	c.Rev = s.nextRev()
	a.Rev = s.nextRev()
	return Change{Workers: true}
}

func reduceSubagentSummary(s *Session, e Event) Change {
	var p struct {
		ChildID string `json:"child_session_id"`
		Summary string `json:"summary"`
	}
	if e.Decode(&p) != nil || p.ChildID == "" {
		return Change{}
	}
	a := s.Agents()
	c := a.byID[p.ChildID]
	if c == nil || c.Summary == p.Summary {
		return Change{}
	}
	c.Summary = p.Summary
	c.Rev = s.nextRev()
	a.Rev = s.nextRev()
	return Change{Workers: true}
}

func reduceSubagentProgress(s *Session, e Event) Change {
	var p struct {
		ChildID  string `json:"child_session_id"`
		Activity string `json:"activity"`
		Tool     string `json:"tool"`
		Phase    string `json:"phase"`
		Tokens   *int64 `json:"tokens"`
		Output   int64  `json:"output_tokens"`
		Command  string `json:"command"`
		CallID   string `json:"call_id"`
		Bg       bool   `json:"background"`
		LastTool string `json:"last_tool_info"`
		ToolUse  string `json:"tool_use"`
	}
	if e.Decode(&p) != nil || p.ChildID == "" {
		return Change{}
	}
	a := s.Agents()
	c := a.byID[p.ChildID]
	if c == nil {
		return Change{}
	}
	c.Activity = p.Activity
	if p.LastTool != "" {
		c.LastToolInfo = p.LastTool
	}
	c.WaitingSince = time.Time{}
	// The agent detail's Progress: the last five tool calls, as
	// `Bash(<command>)` (tool_use, one per call; the bare tool name from
	// a daemon without it).
	switch {
	case p.ToolUse != "":
		if p.CallID == "" || p.CallID != c.lastUseCall {
			c.ToolCalls, c.lastUseCall = append(c.ToolCalls, p.ToolUse), p.CallID
			c.ToolUseCount++
		}
	case p.Tool != "" && p.Tool != c.Tool && c.lastUseCall == "":
		c.ToolCalls = append(c.ToolCalls, p.Tool)
	}
	if len(c.ToolCalls) > 5 {
		c.ToolCalls = c.ToolCalls[len(c.ToolCalls)-5:]
	}
	if p.Tool != c.Tool || p.Phase == "tool_call" {
		c.ShellCommand, c.ShellCall, c.ShellBackground = p.Command, p.CallID, p.Bg
	}
	c.Tool, c.Phase = p.Tool, p.Phase
	if p.Tokens != nil && *p.Tokens > 0 {
		c.Tokens = *p.Tokens
	}
	if p.Output > 0 {
		c.OutputTokens = p.Output
	}
	c.Progress = e.At()
	c.Rev = s.nextRev()
	a.Rev = s.nextRev()
	return Change{Workers: true, Items: s.touchCall(c.CallID)}
}

func reduceSubagentCompleted(s *Session, e Event) Change {
	var p struct {
		ChildID    string        `json:"child_session_id"`
		CallID     string        `json:"call_id"`
		Status     string        `json:"status"`
		Preview    string        `json:"result_preview"`
		Error      string        `json:"error"`
		Usage      *TokenUsage   `json:"usage"`
		LastUsage  *TokenUsage   `json:"last_usage"`
		Background bool          `json:"background"`
		DurationMs int64         `json:"duration_ms"`
		Run        int           `json:"run"`
		StoppedBy  string        `json:"stopped_by"`
		LeftTeam   bool          `json:"left_team"`
		Failure    *AgentFailure `json:"failure"`
	}
	if e.Decode(&p) != nil || p.ChildID == "" {
		return Change{}
	}
	a := s.Agents()
	c := a.byID[p.ChildID]
	if c == nil {
		start := e.At()
		if p.DurationMs > 0 {
			start = start.Add(-time.Duration(p.DurationMs) * time.Millisecond)
		}
		c = a.put(s, &Subagent{ChildID: p.ChildID, CallID: p.CallID, StartedAt: start, Background: p.Background})
	}
	if p.CallID != "" && c.CallID == "" {
		c.CallID = p.CallID
		a.byCall[p.CallID] = c.ChildID
	}
	c.Status = p.Status
	if c.Status == "" {
		c.Status = AgentCompleted
	}
	c.ResultPrev, c.Error, c.StoppedBy, c.Failure = p.Preview, p.Error, p.StoppedBy, p.Failure
	if c.LeftTeam = p.LeftTeam; c.LeftTeam {
		c.AwaitingPlan = false
	}
	c.LastUsage = p.LastUsage
	if p.Usage != nil {
		c.Usage = p.Usage
		if p.Usage.OutputTokens > 0 {
			c.OutputTokens = p.Usage.OutputTokens
		}
	}
	c.DurationMs = p.DurationMs
	c.EndedAt = e.At()
	c.Attention = nil
	c.Rev = s.nextRev()
	a.Rev = s.nextRev()
	return Change{Workers: true, Items: s.touchCall(c.CallID)}
}

func reduceSubagentAttention(s *Session, e Event) Change {
	var p ChildRequest
	if e.Decode(&p) != nil || p.ChildID == "" {
		return Change{}
	}
	p.At = e.At()
	a := s.Agents()
	owner := p.ViaSessionID
	if owner == "" {
		owner = p.ChildID
	}
	c := a.byID[owner]
	if c == nil {
		c = a.put(s, &Subagent{ChildID: owner, Status: AgentRunning, StartedAt: e.At()})
	}
	key := p.ApprovalID + "|" + p.InteractionID
	kept := c.Attention[:0]
	for _, x := range c.Attention {
		if x.ApprovalID+"|"+x.InteractionID != key {
			kept = append(kept, x)
		}
	}
	c.Attention = kept
	if p.State != "resolved" {
		c.Attention = append(c.Attention, p)
	}
	c.Rev = s.nextRev()
	a.Rev = s.nextRev()
	return Change{Workers: true, Approvals: true, Items: s.touchCall(c.CallID)}
}

func reduceMessage(s *Session, e Event) Change {
	var p struct {
		MessageID string `json:"message_id"`
		From      string `json:"from_session_id"`
		To        string `json:"to_session_id"`
		Queued    *int   `json:"queued_messages"`
		Outcome   string `json:"outcome"`
	}
	if e.Decode(&p) != nil {
		return Change{}
	}
	a := s.Agents()
	switch e.Type {
	case "message.received", "message.delivered", "message.failed", "message.expired", "message.cancelled":
		// Events of the viewed session's own inbox.
		if p.Queued != nil {
			a.queuedIn = *p.Queued
		}
		if e.Type == "message.received" {
			a.lastMsgAt = e.At()
			if c := a.byID[p.From]; c != nil {
				c.Unread = true
				c.Rev = s.nextRev()
			}
		}
	case "message.sent":
		if a.counted[p.MessageID] {
			delete(a.counted, p.MessageID)
			break
		}
		if c := a.byID[p.To]; c != nil && p.Outcome == "queued" {
			c.Queued++
			c.Rev = s.nextRev()
		}
	}
	a.Rev = s.nextRev()
	return Change{Workers: true}
}

// SetChildQueued records a child's undelivered message count (from
// session.tree or a send result).
func (s *Session) SetChildQueued(childID string, n int) {
	if c := s.Agents().byID[childID]; c != nil {
		c.Queued = n
		c.Rev = s.nextRev()
	}
}

// SentQueued applies a session.send_message answer: messageID was queued
// for childID, which then held n undelivered messages. The answer races
// the events of the same tree (message.sent, deliveries); live is
// LiveGen(LiveTree) when the request started. With no such event since,
// n is the count and the message's own message.sent, still to come, is
// not added again; otherwise the events already moved the count (or the
// message.sent adds it), and n, possibly older, is not applied.
func (s *Session) SentQueued(childID, messageID string, n int, live int64) {
	a := s.Agents()
	c := a.byID[childID]
	if c == nil || s.LiveGen(LiveTree) != live {
		return
	}
	c.Queued = n
	c.Rev = s.nextRev()
	if messageID != "" {
		if a.counted == nil {
			a.counted = map[string]bool{}
		}
		a.counted[messageID] = true
	}
}

// MarkChildRead clears a child's unread marker (its view was opened).
func (s *Session) MarkChildRead(childID string) {
	if c := s.Agents().byID[childID]; c != nil {
		c.Unread = false
	}
}

// InboundMessage decodes an inbound_message item.
type InboundMessage struct {
	MessageID   string    `json:"message_id"`
	FromSession string    `json:"from_session_id"`
	FromLabel   string    `json:"from_label"`
	Relation    string    `json:"relation"`
	Text        string    `json:"text"`
	SentAt      time.Time `json:"sent_at"`
}

// ItemInbound is the item type of a delivered agent message.
const ItemInbound = "inbound_message"

// Inbound decodes an inbound_message item.
func (it *Item) Inbound() InboundMessage {
	var m InboundMessage
	_ = json.Unmarshal(it.Content, &m)
	return m
}

// ForegroundOutput sums the output tokens of the foreground children the
// turn started: Claude Code's `↓ N tokens` counts what a foreground
// agent streams (REND-14). A child moved to the background leaves the
// count.
func (a *Agents) ForegroundOutput(turnID string) int64 {
	if a == nil || turnID == "" {
		return 0
	}
	var n int64
	for _, c := range a.byID {
		if c.TurnID == turnID && !c.Background {
			n += c.OutputTokens
		}
	}
	return n
}
