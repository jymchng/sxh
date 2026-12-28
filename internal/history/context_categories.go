package history

import (
	"context"
	"encoding/json"
	"math"
	"slices"
	"sort"
	"strings"

	"github.com/sxh-io/sxh/internal/agents"
	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/tools"
)

// Claude Code's /context categories beyond System prompt, System tools,
// Memory files and Messages (2.1.337, analyzeContext): MCP tools, MCP
// server instructions, MCP tools (deferred), System tools (deferred),
// Custom agents and Skills.
//
// sxh sends the skills listing, the agent types and the MCP server
// instructions as notices in the conversation (api_system items), where
// Claude Code sends attachments: their estimates are taken out of
// Messages. Custom agents counts the lines of the agent types listing
// that name a definition which is not built in, as Claude Code counts
// only those.

// The notice kinds read here (their owners: internal/extensions/module
// and internal/application).
const (
	noticeKindSkills          = "skills"
	noticeKindAgentTypes      = "agent_types"
	noticeKindMCPInstructions = "mcp_instructions"
	mcpToolPrefix             = "mcp__"
)

func mcpServerOfTool(name string) string {
	rest, ok := strings.CutPrefix(name, mcpToolPrefix)
	if !ok {
		return ""
	}
	server, _, _ := strings.Cut(rest, "__")
	return server
}

// categorize splits b's Tools and Messages into Claude Code's
// categories and fills the detail lists.
func (m *Module) categorize(ctx context.Context, sess *session.Session, p *agent.Preview, deferred []tools.Definition,
	b *Breakdown, mcpTools *[]ContextTool, ctxAgents *[]ContextAgent, ctxSkills *[]ContextSkill) {
	custom := map[string]agents.Definition{}
	if am := m.svc.Agents(); am != nil && sess != nil {
		for _, d := range am.SessionDefinitions(ctx, sess.ID, sess.WorkspacePath).Definitions {
			if d.Source != agents.SourceBuiltin {
				custom[d.Name] = d
			}
		}
	}
	categorize(p, deferred, custom, b, mcpTools, ctxAgents, ctxSkills)
	if len(*ctxSkills) == 0 && sess != nil {
		// No listing in the conversation yet: Claude Code's /context
		// counts the skills the next request lists (2.1.351, captured:
		// Skills in a session's first /context).
		pendingSkills(m.svc.SkillListing(ctx, sess.ID, p.ProviderName, p.Model), b, ctxSkills)
	}
}

// pendingSkills fills the Skills category from a listing not sent yet.
func pendingSkills(listing string, b *Breakdown, ctxSkills *[]ContextSkill) {
	if listing == "" {
		return
	}
	tokens := skillLines(listing)
	for _, name := range listingNames(listing) {
		b.Skills += tokens[name]
		*ctxSkills = append(*ctxSkills, ContextSkill{Name: name, Tokens: tokens[name]})
	}
}

// skillLines estimates each skill of a skills listing as Claude Code
// 2.1.351's /context does (measured on its listing: its "- name:
// description" line and the lines that continue it, such as
// claude-api's TRIGGER and SKIP, at three UTF-16 units per token,
// rounded).
func skillLines(text string) map[string]int64 {
	out := map[string]int64{}
	var name string
	var cur []string
	flush := func() {
		if name != "" {
			out[name] = int64(math.Round(float64(utf16Len(strings.Join(cur, "\n"))) / 3))
		}
	}
	for _, line := range strings.Split(text, "\n") {
		if rest, ok := strings.CutPrefix(line, "- "); ok {
			flush()
			n, _, _ := strings.Cut(rest, ": ")
			name, cur = strings.TrimSpace(n), []string{line}
			continue
		}
		if name == "" {
			continue
		}
		if strings.TrimSpace(line) == "" {
			flush()
			name, cur = "", nil
			continue
		}
		cur = append(cur, line)
	}
	flush()
	return out
}

// utf16Len is a text's length in UTF-16 units (JavaScript's length).
func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		if r >= 0x10000 {
			n += 2
		} else {
			n++
		}
	}
	return n
}

// listingNames are the names of a listing's "- name: description"
// lines, in its order, each once.
func listingNames(text string) []string {
	var out []string
	for _, line := range strings.Split(text, "\n") {
		rest, ok := strings.CutPrefix(line, "- ")
		if !ok {
			continue
		}
		name, _, _ := strings.Cut(rest, ": ")
		if name = strings.TrimSpace(name); name != "" && !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return out
}

// calledTools are the names of the tools the conversation called.
func calledTools(msgs []providers.Message) map[string]bool {
	out := map[string]bool{}
	for _, m := range msgs {
		for _, blk := range m.Blocks {
			if u, ok := blk.(providers.ToolUseBlock); ok {
				out[u.Name] = true
			}
		}
	}
	return out
}

// mcpInstructionBlocks are the "## <server>\n<instructions>" blocks of
// the conversation's MCP instruction notices, joined as the notice joins
// them ("" when there are none).
func mcpInstructionBlocks(items []conversation.Item) string {
	var blocks []string
	for _, it := range items {
		if it.Type != conversation.APISystem {
			continue
		}
		var c struct {
			Kind string `json:"kind"`
			Text string `json:"text"`
		}
		if json.Unmarshal(it.Content, &c) != nil || c.Kind != noticeKindMCPInstructions {
			continue
		}
		i := strings.Index(c.Text, "\n\n## ")
		if i < 0 {
			continue
		}
		text := c.Text[i+2:]
		if j := strings.Index(text, "\n\nThe following MCP servers have disconnected"); j >= 0 {
			text = text[:j]
		}
		blocks = append(blocks, text)
	}
	return strings.Join(blocks, "\n\n")
}

// categorize is the split itself; custom are the agent definitions that
// are not built in, by name.
func categorize(p *agent.Preview, deferred []tools.Definition, custom map[string]agents.Definition,
	b *Breakdown, mcpTools *[]ContextTool, ctxAgents *[]ContextAgent, ctxSkills *[]ContextSkill) {
	// Tools: the MCP ones apart.
	for _, d := range p.Tools {
		if !strings.HasPrefix(d.Name, mcpToolPrefix) {
			continue
		}
		n := EstimateTools([]providers.ToolDef{d})
		b.MCPTools += n
		*mcpTools = append(*mcpTools, ContextTool{Name: d.Name, Server: mcpServerOfTool(d.Name), Tokens: n, Loaded: true})
	}
	b.Tools = max(b.Tools-b.MCPTools, 0)
	loaded := map[string]bool{}
	for _, d := range p.Tools {
		loaded[d.Name] = true
	}
	called := calledTools(p.Messages)
	for _, d := range deferred {
		if loaded[d.Name] {
			continue
		}
		n := EstimateTools([]providers.ToolDef{{Name: d.Name, Description: d.Description, InputSchema: d.InputSchema}})
		if strings.HasPrefix(d.Name, mcpToolPrefix) {
			if called[d.Name] {
				// Claude Code 2.1.358 (live): an MCP tool the
				// conversation called is listed under "Loaded" with its
				// tokens and counted in "MCP tools", the others stay
				// "Available".
				b.MCPTools += n
				*mcpTools = append(*mcpTools, ContextTool{Name: d.Name, Server: mcpServerOfTool(d.Name), Tokens: n, Loaded: true})
				continue
			}
			b.MCPToolsDeferred += n
			*mcpTools = append(*mcpTools, ContextTool{Name: d.Name, Server: mcpServerOfTool(d.Name), Tokens: n})
		} else {
			b.SystemToolsDeferred += n
		}
	}
	sort.SliceStable(*mcpTools, func(i, j int) bool {
		a, c := (*mcpTools)[i], (*mcpTools)[j]
		if a.Loaded != c.Loaded {
			return a.Loaded
		}
		return a.Tokens > c.Tokens
	})

	// Notices in the view, by kind.
	var skills, agentTypes, mcpInstr int64
	skillTokens := map[string]int64{}
	var skillOrder []string // the listing's order (Claude Code 2.1.351's Skills table)
	agentTokens := map[string]int64{}
	for _, it := range p.Items {
		if it.Type != conversation.APISystem {
			continue
		}
		var c struct {
			Kind string `json:"kind"`
			Text string `json:"text"`
		}
		if json.Unmarshal(it.Content, &c) != nil || c.Text == "" {
			continue
		}
		switch c.Kind {
		case noticeKindSkills:
			for name, n := range skillLines(c.Text) {
				skillTokens[name] = n // a later listing replaces an earlier one
			}
			for _, name := range listingNames(c.Text) {
				if !slices.Contains(skillOrder, name) {
					skillOrder = append(skillOrder, name)
				}
			}
		case noticeKindMCPInstructions:
			mcpInstr += EstimateText(c.Text)
		case noticeKindAgentTypes:
			for name, n := range listingLines(c.Text) {
				if _, ok := custom[name]; ok {
					agentTokens[name] = n
				}
			}
		}
	}
	for _, n := range agentTokens {
		agentTypes += n
	}
	for _, n := range skillTokens {
		skills += n
	}
	take := func(n int64) int64 {
		n = min(n, b.Messages)
		b.Messages -= n
		return n
	}
	b.Skills = take(skills)
	b.MCPInstructions = take(mcpInstr)
	b.CustomAgents = take(agentTypes)
	for _, name := range skillOrder {
		*ctxSkills = append(*ctxSkills, ContextSkill{Name: name, Tokens: skillTokens[name]})
	}
	for name, n := range agentTokens {
		*ctxAgents = append(*ctxAgents, ContextAgent{Name: name, Source: custom[name].Source, Tokens: n})
	}
	sort.Slice(*ctxAgents, func(i, j int) bool {
		a, c := (*ctxAgents)[i], (*ctxAgents)[j]
		if a.Tokens != c.Tokens {
			return a.Tokens > c.Tokens
		}
		return a.Name < c.Name
	})
}

// listingLines reads the "- name: description" lines of a listing notice
// (the skills listing, the agent types): the estimate of each line by
// name. A name ends at the first ": " (or is the whole line).
func listingLines(text string) map[string]int64 {
	out := map[string]int64{}
	for _, line := range strings.Split(text, "\n") {
		rest, ok := strings.CutPrefix(line, "- ")
		if !ok {
			continue
		}
		name, _, _ := strings.Cut(rest, ": ")
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		out[name] += EstimateText(line)
	}
	return out
}
