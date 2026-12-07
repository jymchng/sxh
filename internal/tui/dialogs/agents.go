package dialogs

import (
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// The /agents pane (AGENT-*; BE-E2 agents.md §3.1, §3.4): the running
// subagent tree of the session (session.tree) and the agent definitions
// sxh-daemon loaded (agent.definitions.list). Enter on a running agent opens its
// transcript, x stops it. The app loads both lists and feeds them back
// with SetTree and SetDefinitions.

// AgentsID is the pane id.
const AgentsID = "agents"

// AgentDefinition is one agent.definitions.list entry.
type AgentDefinition struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Tools       []string `json:"tools,omitempty"`
	Model       string   `json:"model,omitempty"`
	Source      string   `json:"source"`
	Path        string   `json:"path,omitempty"`
}

// AgentDiagnostic is a definition load problem.
type AgentDiagnostic struct {
	Path    string `json:"path"`
	Message string `json:"message"`
}

// AgentDefinitions is the agent.definitions.list result.
type AgentDefinitions struct {
	Definitions      []AgentDefinition `json:"definitions"`
	Shadowed         []AgentDefinition `json:"shadowed"`
	Diagnostics      []AgentDiagnostic `json:"diagnostics"`
	WorkspaceTrusted bool              `json:"workspace_trusted"`
	ProjectSkipped   bool              `json:"project_skipped"`
}

type agentRow struct {
	node  *state.TreeNode
	depth int
}

// Agents is the /agents pane.
type Agents struct {
	tree     *state.TreeNode
	treeErr  string
	defs     *AgentDefinitions
	defsErr  string
	defsGate bool
	treeGate bool
	sel      int
}

// NewAgents builds the pane; the gates say which lists sxh-daemon serves.
func NewAgents(treeGate, defsGate bool) *Agents {
	return &Agents{treeGate: treeGate, defsGate: defsGate}
}

// SetTree stores session.tree (err != "" shows the error).
func (d *Agents) SetTree(root *state.TreeNode, err string) { d.tree, d.treeErr = root, err }

// SetDefinitions stores agent.definitions.list.
func (d *Agents) SetDefinitions(defs *AgentDefinitions, err string) { d.defs, d.defsErr = defs, err }

func (d *Agents) ID() string                 { return AgentsID }
func (d *Agents) Placement() Placement       { return Pane }
func (d *Agents) Modal() bool                { return true }
func (d *Agents) Contexts() []keymap.Context { return []keymap.Context{keymap.Agents, keymap.Select} }
func (d *Agents) HandleKey(env Env, msg tea.KeyPressMsg) (bool, tea.Cmd) {
	switch msg.Keystroke() {
	case "x":
		if r, ok := d.current(); ok && r.node.Status == state.AgentRunning {
			return true, emitMsg(TaskStopIntent{Kind: TaskAgent, ID: r.node.SessionID, Label: orBlank(r.node.Description, r.node.Name)})
		}
	}
	return true, nil
}
func (d *Agents) Sync(env Env, ch state.Change) tea.Cmd { return nil }
func (d *Agents) Height(env Env, w int) int             { return len(d.View(env, w, 1<<20)) }

func (d *Agents) rows() []agentRow {
	if d.tree == nil {
		return nil
	}
	var out []agentRow
	var walk func(n *state.TreeNode, depth int)
	walk = func(n *state.TreeNode, depth int) {
		for i := range n.Children {
			c := &n.Children[i]
			out = append(out, agentRow{node: c, depth: depth})
			walk(c, depth+1)
		}
	}
	walk(d.tree, 0)
	return out
}

func (d *Agents) current() (agentRow, bool) {
	rows := d.rows()
	if d.sel >= 0 && d.sel < len(rows) {
		return rows[d.sel], true
	}
	return agentRow{}, false
}

// HandleAction implements Dialog.
func (d *Agents) HandleAction(env Env, a keymap.Action, key string) (bool, tea.Cmd) {
	rows := d.rows()
	switch a {
	case keymap.SelectPrev:
		d.sel = max(d.sel-1, 0)
	case keymap.SelectNext:
		d.sel = min(d.sel+1, max(len(rows)-1, 0))
	case keymap.SelectAccept:
		if r, ok := d.current(); ok {
			return true, emitMsg(TaskViewAgentIntent{ChildID: r.node.SessionID})
		}
	case keymap.SelectCancel, keymap.AppEscape:
		return true, Close(AgentsID, "")
	case keymap.AgentsStopAll:
		return true, emitMsg(TaskStopAllIntent{})
	case TaskStop:
		return d.HandleKey(env, tea.KeyPressMsg{Code: 'x', Text: "x"})
	}
	return true, nil
}

// View implements Dialog.
func (d *Agents) View(env Env, w, h int) []string {
	th, g := env.Theme, env.Glyphs
	body := []string{"  " + th.Render(theme.TextStrong, "Agents")}
	body = append(body, "", "  "+th.Render(theme.TextStrong, "In this session"))
	rows := d.rows()
	switch {
	case !d.treeGate:
		body = append(body, "  "+th.Render(theme.Subtle, "needs daemon subagent support (session_tree)"))
	case d.treeErr != "":
		body = append(body, "  "+th.Render(theme.Error, "could not load: "+term.Sanitize(d.treeErr, term.Inline)))
	case d.tree == nil:
		body = append(body, "  "+th.Render(theme.Subtle, "loading"+g.Ellipsis))
	case len(rows) == 0:
		body = append(body, "  "+th.Render(theme.Subtle, "No subagents yet · the model starts them with the Agent tool"))
	}
	for i, r := range rows {
		n := r.node
		marker := "  "
		if i == d.sel {
			marker = th.Render(theme.Suggestion, g.Prompt) + " "
		}
		glyph := th.Render(theme.Subtle, g.RadioOff)
		switch n.Status {
		case state.AgentRunning:
			glyph = th.Render(theme.Accent, g.Bullet)
		case state.AgentFailed:
			glyph = th.Render(theme.Error, g.Cross)
		case state.AgentCompleted:
			glyph = th.Render(theme.Success, g.Check)
		}
		typ := orBlank(n.SubagentType, "general-purpose")
		meta := []string{orBlank(n.Status, "idle")}
		if n.Status == state.AgentRunning && !n.CreatedAt.IsZero() {
			meta = append(meta, anim.FormatElapsed(env.Now.Sub(n.CreatedAt).Truncate(time.Second)))
		}
		if n.Usage != nil && n.Usage.Total() > 0 {
			meta = append(meta, anim.FormatTokens(n.Usage.Total())+" tokens")
		}
		if n.PendingApprovals > 0 {
			meta = append(meta, th.Render(theme.Warning, "needs approval"))
		}
		if n.QueuedMessages > 0 {
			meta = append(meta, itoa(n.QueuedMessages)+" queued")
		}
		left := "  " + marker + strings.Repeat("  ", r.depth) + glyph + " " + th.RenderMerged(term.Sanitize(typ, term.Inline), theme.TextStrong) + "  "
		desc := term.Sanitize(orBlank(n.Description, n.Name), term.Inline)
		right := strings.Join(meta, " · ")
		avail := max(w-term.Width(left)-term.Width(right)-3, 4)
		body = append(body, left+term.PadRight(term.TruncateWith(desc, avail, g.Ellipsis), avail)+" "+th.Render(theme.Subtle, right))
	}
	body = append(body, "", "  "+th.Render(theme.TextStrong, "Definitions"))
	switch {
	case !d.defsGate:
		body = append(body, "  "+th.Render(theme.Subtle, "needs daemon agent definitions (agent_definitions)"))
	case d.defsErr != "":
		body = append(body, "  "+th.Render(theme.Error, "could not load: "+term.Sanitize(d.defsErr, term.Inline)))
	case d.defs == nil:
		body = append(body, "  "+th.Render(theme.Subtle, "loading"+g.Ellipsis))
	default:
		if len(d.defs.Definitions) == 0 {
			body = append(body, "  "+th.Render(theme.Subtle, "No agent definitions · add .sxh/agents/<name>.md"))
		}
		for _, def := range d.defs.Definitions {
			line := "    " + th.RenderMerged(term.Sanitize(def.Name, term.Inline), theme.TextStrong) + th.Render(theme.Subtle, " · "+def.Source)
			if def.Model != "" {
				line += th.Render(theme.Subtle, " · "+term.Sanitize(def.Model, term.Inline))
			}
			body = append(body, term.TruncateWith(line, w, g.Ellipsis))
			if def.Description != "" {
				body = append(body, "      "+th.Render(theme.Subtle, term.TruncateWith(term.Sanitize(def.Description, term.Inline), w-6, g.Ellipsis)))
			}
		}
		if d.defs.ProjectSkipped {
			body = append(body, "  "+th.Render(theme.Warning, "project agents skipped: the workspace is not trusted"))
		}
		for _, dg := range d.defs.Diagnostics {
			body = append(body, "  "+th.Render(theme.Warning, term.TruncateWith(term.Sanitize(dg.Path+": "+dg.Message, term.Inline), w-2, g.Ellipsis)))
		}
	}
	hint := "Esc to close"
	if len(rows) > 0 {
		hint = "↑/↓ to navigate · Enter to view · x to stop · Esc to close"
	}
	f := Frame{RuleTok: theme.RuleDashed, Margin: 2, Hint: term.TruncateWith(hint, w-2, g.Ellipsis)}
	return f.Render(env, body, w, h)
}
