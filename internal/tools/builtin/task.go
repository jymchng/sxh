package builtin

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/sxh-io/sxh/internal/tools"
)

// TaskToolName is the name of the subagent delegation tool.
const TaskToolName = "Agent"

// TaskRequest is one validated `task` tool call.
type TaskRequest struct {
	Description  string
	Prompt       string
	SubagentType string
	Model        string
	// Background: the call returns at once and the parent is notified
	// when the child finishes. True unless the call passes
	// run_in_background: false (Claude Code parity: background by
	// default; AGENT-02).
	Background bool
	// RunInBackground is the call's run_in_background as given (nil when
	// left out): the runner decides where it applies (Claude Code
	// 2.1.337 ignores it where it does not offer the parameter).
	RunInBackground *bool
	// AgentTool: the request is the model's Agent call, whose mode
	// follows Claude Code's rules (interactive sessions always in the
	// background); other callers (a forked skill, SkillsRun) set
	// Background themselves.
	AgentTool bool
	// Effort is the child's effort level ("" = the agent definition's,
	// else agents.subagent_effort, else the parent's; AGENT-19).
	Effort string
	// Isolation is "worktree" (the child runs in a new git worktree,
	// removed when it ends unchanged; Claude Code's isolation), "remote"
	// (the child runs on a configured remote sxh daemon, always in the
	// background) or "".
	Isolation string
	// Name, when set, is the child session's title, so that SendMessage
	// can address it by name (Claude Code's name parameter).
	Name string
	// UserStarted: a person started the subagent (/subtask): it takes a
	// slot but the concurrency limit never refuses it, and it forks
	// whether or not fork mode is on (Claude Code).
	UserStarted bool
	// Skill is the forked skill the subagent runs: it cannot start it
	// again with the Skill tool.
	Skill string
	// TypedLine is the line with which a person started the subagent
	// ("/name args" of a "context: fork" skill), not yet recorded.
	TypedLine string
}

// TaskRunner runs a task call for the calling session (the session, turn
// and call ids are in tools.CallFrom(ctx)). The agents module of the
// application implements it: it spawns the child session, and for a
// foreground call waits for the child's turn to end. A refusal (unknown
// type, depth or parallelism limit) is an IsError result, not an error.
type TaskRunner func(ctx context.Context, req TaskRequest) (tools.Result, error)

// NewTaskTool builds the Agent tool. description is the model-facing
// description (AgentDescription).
func NewTaskTool(description string, run TaskRunner) tools.Tool {
	return &taskTool{description: description, run: run}
}

// agentEdits adapt Claude Code 2.1.337's Agent text to sxh (none: the
// session's agents of --agents are Claude Code's SDK agents).
var agentEdits = []string{}

// Claude Code 2.1.337's Agent text and run_in_background parameter for
// its sdk-cli entrypoint (-p): subagents in the background by default,
// the model may run one in the foreground.
const (
	agentInteractiveFork = "A fork runs in the background and keeps its tool output out of your context. If you are the fork, execute directly — don't re-delegate. Subagents run in the background; you'll be notified when one completes. Never fabricate or predict a pending agent's results — the notification is never something you write yourself; if the user asks before it arrives, say it's still running."
	agentHeadlessFork    = "A fork keeps its tool output out of your context. If you are the fork, execute directly — don't re-delegate."
	agentHeadlessBullet  = "- Subagents run in the background by default; you'll be notified when one completes. Pass `run_in_background: false` only when your very next action depends on the result and nothing else could usefully happen while it runs \u2014 otherwise background it so the user can interject. Never fabricate or predict a pending agent's results \u2014 the notification is never something you write yourself; if the user asks before it arrives, say it's still running."
	agentRunInBackground = `{"description":"Agents run in the background by default; you will be notified when one completes. Set to false only when your very next action depends on this agent's result and nothing else could usefully happen while it runs \u2014 otherwise leave it in the background so the user can hand you other work.","type":"boolean"}`
)

// HeadlessAgentDefinition is the Agent tool as Claude Code offers it to
// a -p session: def (the interactive one) with the sdk-cli text and the
// run_in_background parameter.
func HeadlessAgentDefinition(def tools.Definition) tools.Definition {
	if !strings.Contains(def.Description, agentInteractiveFork) {
		return def
	}
	desc := strings.Replace(def.Description, agentInteractiveFork, agentHeadlessFork, 1)
	if i := strings.Index(desc, "- `isolation: \"worktree\"`"); i >= 0 {
		if j := strings.Index(desc[i:], "\n"); j >= 0 {
			desc = desc[:i+j+1] + agentHeadlessBullet + "\n" + desc[i+j+1:]
		} else {
			desc += "\n" + agentHeadlessBullet
		}
	}
	def.InputSchema = withRunInBackground(def.InputSchema)
	def.Description = desc
	return def
}

// agentForegroundEdits replace the background sentences where the daemon
// runs every subagent in the foreground (agents.disable_background_tasks).
var agentForegroundEdits = []string{
	"A fork runs in the background and keeps its tool output out of your context. If you are the fork, execute directly — don't re-delegate. Subagents run in the background; you'll be notified when one completes. Never fabricate or predict a pending agent's results — the notification is never something you write yourself; if the user asks before it arrives, say it's still running.",
	"A fork keeps its tool output out of your context. If you are the fork, execute directly — don't re-delegate. Subagents run in the foreground here: the call waits and returns the agent's final report.",
}

// AgentDescription is the Agent tool's description: Claude Code
// 2.1.337's. The agent types are listed in a system message
// (Available agent types for the Agent tool), not here.
func AgentDescription(background bool) string {
	edits := agentEdits
	if !background {
		edits = append(append([]string(nil), edits...), agentForegroundEdits...)
	}
	return ClaudeCodeDescription(TaskToolName, edits...)
}

// Claude Code 2.1.337's Agent text with the fork gate off
// (CLAUDE_CODE_FORK_SUBAGENT=0; the bundle's description builder with
// `_e` false): no "fork" type, no fork paragraph.
const (
	agentForkSentence   = "When using the Agent tool, specify a subagent_type to select an agent: `\"fork\"` forks yourself (the fork inherits your full conversation context and always runs on your model \u2014 a `model` override is ignored); any other type \u2014 or omitting it \u2014 starts a fresh agent (general-purpose by default)."
	agentNoForkSentence = "When using the Agent tool, specify a subagent_type parameter to select which agent type to use. If omitted, the general-purpose agent is used."
	agentForkException  = ` (except subagent_type: "fork", which inherits your context)`
)

// NoForkAgentDefinition is the Agent tool with the fork gate off: def
// without the fork texts. Without the fork an interactive session offers
// run_in_background as a -p session does (Claude Code's forceAsync is
// the fork's), so the sdk-cli bullet and parameter join unless
// background is off.
func NoForkAgentDefinition(def tools.Definition, background bool) tools.Definition {
	desc := strings.Replace(def.Description, agentForkSentence, agentNoForkSentence, 1)
	desc = strings.Replace(desc, agentForkException, "", 1)
	for _, para := range []string{agentInteractiveFork, agentHeadlessFork, agentForegroundEdits[1]} {
		desc = strings.Replace(desc, "\n\n"+para, "", 1)
	}
	def.Description = desc
	if !background || strings.Contains(desc, agentHeadlessBullet) {
		return def
	}
	if i := strings.Index(desc, "- `isolation: \"worktree\"`"); i >= 0 {
		if j := strings.Index(desc[i:], "\n"); j >= 0 {
			desc = desc[:i+j+1] + agentHeadlessBullet + "\n" + desc[i+j+1:]
		} else {
			desc += "\n" + agentHeadlessBullet
		}
	}
	def.InputSchema = withRunInBackground(def.InputSchema)
	def.Description = desc
	return def
}

// NewTaskToolWithoutFork is NewTaskTool with the fork gate off.
func NewTaskToolWithoutFork(description string, background bool, run TaskRunner) tools.Tool {
	return &taskTool{description: description, run: run, noFork: true, background: background}
}

// agentSchemaEdits: none. The model enum (sonnet, opus, haiku, fable)
// and both isolation modes are Claude Code's (owner decision
// 2026-12-08): an alias maps onto the session's provider
// (application/agents_model.go), and "remote" runs the agent on a
// configured remote sxh daemon (application/agents_remote.go).
var agentSchemaEdits = []string{}

// agentModelEnum is the schema's model enum.
var agentModelEnum = []string{"sonnet", "opus", "haiku", "fable"}

// EmptyPrompt is what a child is sent when the call's prompt is empty
// (Claude Code 2.1.358, live).
const EmptyPrompt = "(no content)"

// agentNameRE is the pattern of the Agent tool's name parameter in Claude
// Code 2.1.358, and agentNameError what a name outside it answers (live,
// told/auto-agent-inputs).
var agentNameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)

const agentNameError = "InputValidationError: [\n  {\n    \"origin\": \"string\",\n    \"code\": \"invalid_format\",\n    \"format\": \"regex\",\n    \"pattern\": \"/^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$/\",\n    \"path\": [\n      \"name\"\n    ],\n    \"message\": \"name must start with a letter or digit and contain only letters, digits, underscores, or hyphens (max 64 chars)\"\n  }\n]"

// enumError is the input validation error of a value outside an enum.
func enumError(param, got string, values []string) string {
	q := make([]string, len(values))
	for i, v := range values {
		q[i] = fmt.Sprintf("%q", v)
	}
	return fmt.Sprintf("InputValidationError: %s failed: the parameter `%s` is %q: Invalid option: expected one of %s", TaskToolName, param, got, strings.Join(q, "|"))
}

type taskTool struct {
	description string
	run         TaskRunner
	// noFork: the fork gate is off (NoForkAgentDefinition); background
	// is whether subagents may run in the background then.
	noFork, background bool
}

func (t *taskTool) Definition() tools.Definition {
	def := tools.Definition{
		Name:        TaskToolName,
		Description: t.description,
		InputSchema: ClaudeCodeSchema(TaskToolName, agentSchemaEdits...),
		Effects:     []tools.Effect{tools.EffectAgent},
		ResourceKey: "subagent_type",
	}
	if t.noFork {
		def = NoForkAgentDefinition(def, t.background)
	}
	return def
}

// WaitsForUser opts out of the executor timeout (tools.UserWaiter): a
// foreground task lasts as long as the child's turn, which itself waits
// for humans (approvals, questions) and is bounded by its own limits.
// The call still ends when the parent turn is cancelled.
func (t *taskTool) WaitsForUser() bool { return true }

// Summary implements the approval summary.
func (t *taskTool) Summary(input json.RawMessage) string {
	var in struct {
		Description  string `json:"description"`
		SubagentType string `json:"subagent_type"`
	}
	_ = json.Unmarshal(input, &in)
	typ := in.SubagentType
	if typ == "" {
		typ = "general-purpose"
	}
	return fmt.Sprintf("delegate to %s: %s", typ, in.Description)
}

func (t *taskTool) Execute(ctx context.Context, input json.RawMessage) (tools.Result, error) {
	var in struct {
		Description     string          `json:"description"`
		Prompt          string          `json:"prompt"`
		SubagentType    string          `json:"subagent_type"`
		Model           string          `json:"model"`
		RunInBackground *bool           `json:"run_in_background"`
		Effort          json.RawMessage `json:"effort"`
		Name            string          `json:"name"`
		Isolation       string          `json:"isolation"`
	}
	if err := arg(input, &in); err != nil {
		return tools.Result{Output: "invalid input: " + err.Error(), IsError: true}, nil
	}
	// Claude Code 2.1.358 takes an empty description and an empty prompt
	// (live, told/auto-agent-inputs): the schema only asks that both are
	// there, the notice then reads `Agent "" finished` and the child is
	// sent "(no content)".
	in.Description = strings.Join(strings.Fields(in.Description), " ")
	if strings.TrimSpace(in.Prompt) == "" {
		in.Prompt = EmptyPrompt
	}
	if len(in.Description) > 200 {
		in.Description = in.Description[:200]
	}
	switch in.Isolation = strings.TrimSpace(in.Isolation); in.Isolation {
	case "", "worktree", "remote":
	default:
		return tools.Result{Output: enumError("isolation", in.Isolation, []string{"worktree", "remote"}), IsError: true}, nil
	}
	if in.Model = strings.TrimSpace(in.Model); in.Model != "" && !slices.Contains(agentModelEnum, in.Model) {
		return tools.Result{Output: enumError("model", in.Model, agentModelEnum), IsError: true}, nil
	}
	if in.Name != "" && !agentNameRE.MatchString(in.Name) {
		return tools.Result{Output: agentNameError, IsError: true}, nil
	}
	if t.run == nil {
		return tools.Result{Output: "subagents are not available in this daemon", IsError: true}, nil
	}
	return t.run(ctx, TaskRequest{
		Description: in.Description, Prompt: in.Prompt,
		SubagentType: strings.TrimSpace(in.SubagentType), Model: in.Model,
		Background: in.RunInBackground == nil || *in.RunInBackground, RunInBackground: in.RunInBackground, AgentTool: true,
		Effort:    effortArg(in.Effort),
		Isolation: in.Isolation, Name: in.Name,
	})
}

// effortArg reads the effort parameter: a named level or an integer.
func effortArg(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return strings.ToLower(strings.TrimSpace(s))
	}
	var n json.Number
	if json.Unmarshal(raw, &n) == nil {
		return n.String()
	}
	return ""
}

// withRunInBackground adds run_in_background to the Agent tool's schema
// where Claude Code has it: after effort, which is before isolation, and
// before name, team_name and mode when agent teams added those (2.1.358
// print run with CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS=1: effort,
// run_in_background, name, team_name, mode, isolation).
func withRunInBackground(schema json.RawMessage) json.RawMessage {
	sch := string(schema)
	if strings.Contains(sch, `"run_in_background"`) {
		return schema
	}
	k := strings.Index(sch, `"isolation":`)
	if strings.Contains(sch, `"team_name":`) {
		if n := strings.Index(sch, `"name":`); n >= 0 && (k < 0 || n < k) {
			k = n
		}
	}
	if k < 0 {
		return schema
	}
	return json.RawMessage(sch[:k] + `"run_in_background":` + agentRunInBackground + "," + sch[k:])
}
