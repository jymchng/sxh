package application

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/tools/builtin"
	"github.com/sxh-io/sxh/internal/workspace"
)

// Claude Code's --brief and --advisor (features "brief_mode" and
// "advisor"):
//
//   - brief ("true"): the session offers SendUserMessage, the tool the
//     model sends its messages to the user with, and the system prompt
//     says so. The message is the tool call's input (clients show it)
//     and the result's data "message".
//   - advisor_model (a model reference, as session.configure "model"
//     takes): the session offers Advisor, which asks that model for
//     advice on the conversation so far (the advisor reads the whole
//     transcript) and returns its answer.
const (
	ConfigBrief        = "brief"
	ConfigAdvisorModel = "advisor_model"
)

const (
	SendUserMessageTool = "SendUserMessage"
	AdvisorTool         = "Advisor"
	// UsagePurposeAdvisor marks the advisor's usage.recorded.
	UsagePurposeAdvisor = "advisor"

	briefSection = "Brief mode is on: the user reads only the messages you send with the SendUserMessage tool. " +
		"Send a message when you have something the user needs to see (a result, a question, a blocker), " +
		"keep it short, and do not repeat it in plain text."
	advisorSystem = "You are the advisor of an autonomous coding agent. You read the transcript of its session so far. " +
		"Give the agent concise, concrete advice for what to do next: point out mistakes, risks, missed steps and better approaches. " +
		"Do not do the work yourself; answer in a few short paragraphs or a list."
	maxAdvisorTranscript = 400 << 10
)

// BriefAdvisorModuleName is the module's name.
const BriefAdvisorModuleName = "brief_advisor"

func init() {
	RegisterModule(BriefAdvisorModuleName, func() Module { return &briefAdvisorModule{} })
}

type briefAdvisorModule struct{ s *Services }

func (*briefAdvisorModule) Name() string                  { return BriefAdvisorModuleName }
func (*briefAdvisorModule) Recover(context.Context) error { return nil }
func (*briefAdvisorModule) Close(context.Context) error   { return nil }

func (m *briefAdvisorModule) Init(s *Services) error {
	m.s = s
	s.RegisterConfigValidator(ConfigBrief, func(_ context.Context, c ConfigCheck) error {
		switch c.Value {
		case "", "true", "false":
			return nil
		}
		return fmt.Errorf(`brief must be "true" or "false"`)
	})
	s.RegisterConfigValidator(ConfigAdvisorModel, func(_ context.Context, c ConfigCheck) error {
		if len(c.Value) > 256 || strings.ContainsAny(c.Value, " \n\t") {
			return fmt.Errorf("advisor_model must be a model name")
		}
		return nil
	})
	s.initProactivity()
	s.RegisterToolProvider(m.provider)
	s.AddHooks(&agent.Hooks{AfterToolCall: []func(context.Context, *agent.ToolCallInfo, *tools.Result){s.prLinkHook}})
	s.AddHooks(&agent.Hooks{ContextBuilders: []agent.ContextBuilder{s.briefContext}})
	return nil
}

// briefContext adds briefSection while the session is in brief mode.
func (s *Services) briefContext(ctx context.Context, info agent.TurnInfo) (string, error) {
	sess, err := s.SessionGet(ctx, info.SessionID)
	if err != nil || s.inheritedConfig(ctx, sess, ConfigBrief) != "true" {
		return "", nil
	}
	return briefSection, nil
}

func (m *briefAdvisorModule) provider(_ *workspace.Workspace, info builtin.SessionInfo) ([]tools.Tool, error) {
	if info.SessionID == "" {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	sess, err := m.s.SessionGet(ctx, info.SessionID)
	if err != nil {
		return nil, nil
	}
	var out []tools.Tool
	if m.s.inheritedConfig(ctx, sess, ConfigBrief) == "true" {
		out = append(out, sendUserMessageTool{})
	}
	model := m.s.inheritedConfig(ctx, sess, ConfigAdvisorModel)
	if model == "" {
		// The advisorModel setting, below --advisor (Claude Code).
		if snap := m.s.sessionSettings(ctx, sess.ID, sess.WorkspacePath); snap != nil {
			model, _ = snap.String("advisorModel")
		}
	}
	if model != "" {
		out = append(out, &advisorTool{m: m, sessionID: info.SessionID, turnID: info.TurnID, model: model})
	}
	return out, nil
}

// ---- SendUserMessage ----

type sendUserMessageTool struct{}

func (sendUserMessageTool) Definition() tools.Definition {
	return tools.Definition{
		Name:        SendUserMessageTool,
		Description: "Send a message to the user. In brief mode this is the only way the user sees what you write: use it for results, questions and blockers, in short Markdown.",
		InputSchema: json.RawMessage(`{"type":"object","properties":{"message":{"type":"string","description":"The message, in Markdown."},"status":{"type":"string","enum":["normal","proactive"],"description":"proactive: you send it on your own, not as an answer."}},"required":["message"]}`),
		Effects:     []tools.Effect{tools.EffectRead},
	}
}

// Summary implements tools.Summarizer: the message itself.
func (sendUserMessageTool) Summary(input json.RawMessage) string {
	var in struct {
		Message string `json:"message"`
	}
	_ = json.Unmarshal(input, &in)
	return in.Message
}

func (sendUserMessageTool) Execute(_ context.Context, input json.RawMessage) (tools.Result, error) {
	var in struct {
		Message string `json:"message"`
		Status  string `json:"status"`
	}
	if err := json.Unmarshal(input, &in); err != nil || strings.TrimSpace(in.Message) == "" {
		return tools.Result{Output: "message is required", IsError: true}, nil
	}
	return tools.Result{Output: "Message delivered to the user.", Data: map[string]any{"message": in.Message, "status": in.Status}}, nil
}

// ---- Advisor ----

type advisorTool struct {
	m         *briefAdvisorModule
	sessionID string
	turnID    string
	model     string
}

func (t *advisorTool) Definition() tools.Definition {
	return tools.Definition{
		Name: AdvisorTool,
		Description: "Ask a stronger advisor model for advice. The advisor reads this whole conversation, including your tool calls and their results. " +
			"Call it before a hard decision, when you are stuck, or to check a plan; you may add a question.",
		InputSchema: json.RawMessage(`{"type":"object","properties":{"question":{"type":"string","description":"What you want advice on (optional)."}}}`),
		Effects:     []tools.Effect{tools.EffectRead},
	}
}

func (t *advisorTool) Execute(ctx context.Context, input json.RawMessage) (tools.Result, error) {
	var in struct {
		Question string `json:"question"`
	}
	_ = json.Unmarshal(input, &in)
	s := t.m.s
	sess, err := s.SessionGet(ctx, t.sessionID)
	if err != nil {
		return tools.Result{Output: "advisor: " + err.Error(), IsError: true}, nil
	}
	own, err := s.modelSettings(sess)
	if err != nil {
		return tools.Result{Output: "advisor: " + err.Error(), IsError: true}, nil
	}
	provName, model := s.resolveModelRef(ctx, own.ProviderName, t.model)
	if id := s.canonicalModel(ctx, provName, model); s.helperModel(sess, id, own.Model) != id {
		provName, model = own.ProviderName, own.Model // deniedModels blocks it
	}
	prov, err := s.provReg.Get(provName)
	if err != nil {
		return tools.Result{Output: fmt.Sprintf("advisor: model %s: %v", t.model, err), IsError: true}, nil
	}
	preview, err := s.PreviewRequest(ctx, t.sessionID)
	if err != nil {
		return tools.Result{Output: "advisor: " + err.Error(), IsError: true}, nil
	}
	user := "Transcript of the agent's session:\n\n" + transcriptText(preview.Messages)
	if q := strings.TrimSpace(in.Question); q != "" {
		user += "\n\nThe agent asks: " + q
	}
	ctx = s.WithSessionEnv(ctx, sess)
	start := time.Now()
	text, usage, err := completeTextUsage(ctx, prov, providers.Request{
		Model: model, System: advisorSystem, // max_tokens: the model's default output limit
		Messages: []providers.Message{{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.TextBlock{Text: user}}}},
	})
	if usage != nil && !usage.IsZero() {
		_ = s.Events().Durable(context.WithoutCancel(ctx), sess.ID, event.UsageRecorded, map[string]any{
			"turn_id": t.turnID, "iteration": 0, "provider": provName, "model": model,
			"input_tokens": usage.InputTokens, "output_tokens": usage.OutputTokens,
			"cache_read_tokens": usage.CacheReadTokens, "cache_write_tokens": usage.CacheWriteTokens,
			"duration_ms": time.Since(start).Milliseconds(), "stop_reason": "", "purpose": UsagePurposeAdvisor,
		})
	}
	if err != nil {
		return tools.Result{Output: "advisor: " + err.Error(), IsError: true}, nil
	}
	return tools.Result{Output: strings.TrimSpace(text), Data: map[string]any{"model": model}}, nil
}

// transcriptText renders messages as plain text (the last part when it
// is too long).
func transcriptText(msgs []providers.Message) string {
	var b strings.Builder
	for _, m := range msgs {
		for _, blk := range m.Blocks {
			switch x := blk.(type) {
			case providers.TextBlock:
				fmt.Fprintf(&b, "[%s] %s\n\n", m.Role, x.Text)
			case providers.ToolUseBlock:
				fmt.Fprintf(&b, "[tool call %s] %s\n\n", x.Name, string(x.Input))
			case providers.ToolResultBlock:
				fmt.Fprintf(&b, "[tool result] %s\n\n", x.Content)
			}
		}
	}
	out := b.String()
	if len(out) > maxAdvisorTranscript {
		out = "[…]\n" + out[len(out)-maxAdvisorTranscript:]
	}
	return out
}
