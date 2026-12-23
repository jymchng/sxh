package extmodule

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/history"
	"github.com/sxh-io/sxh/internal/insights"
	"github.com/sxh-io/sxh/internal/permissions"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/settings"
	"github.com/sxh-io/sxh/internal/sxhhome"
	"github.com/sxh-io/sxh/internal/usage"
)

func init() { insights.ReadOnlyCommand = permissions.ReadOnlyShellCommand }

// insightsPrompt is /insights (Claude Code 2.1.337): it analyzes every
// stored session (subagents aside) with the session's model, writes the
// HTML report under <sxh home>/usage-data and returns the prompt that
// has the model hand the report over.
func (m *Module) insightsPrompt(ctx context.Context, sess *session.Session, arguments string) (BuiltinPrompt, error) {
	p, err := m.app.PreviewRequest(ctx, sess.ID)
	if err != nil {
		return BuiltinPrompt{}, err
	}
	model := func(ctx context.Context, prompt string, maxTokens int) (string, error) {
		req, err := m.app.ToollessRequest(ctx, sess.ID, providers.Request{
			Model: p.Model,
			Messages: []providers.Message{{Role: providers.RoleUser, Blocks: []providers.ContentBlock{
				providers.TextBlock{Text: prompt},
			}}},
			MaxTokens: maxTokens,
		})
		if err != nil {
			return "", err
		}
		text, _, err := history.Complete(ctx, p.Provider, req, nil)
		return text, err
	}
	dir := sxhhome.For(m.cfg.DataDir).Join("usage-data")
	res, err := insights.Run(ctx, insights.Options{
		Dir: dir, Model: model, Source: insightsSource{m}, Gates: m.insightsGates(ctx, sess),
	})
	if err != nil {
		return BuiltinPrompt{}, err
	}
	return BuiltinPrompt{Name: "insights", Prompt: insights.Prompt(res, dir)}, nil
}

// insightsGates are the permission facts of the auto-mode
// recommendation.
func (m *Module) insightsGates(ctx context.Context, sess *session.Session) insights.Gates {
	var g insights.Gates
	g.AutoModeAvailable, _ = m.app.AutoModeAvailable(ctx, sess)
	mode, _, _ := m.app.PermissionMode(ctx, sess.ID)
	view := m.app.AutoModeState(ctx, sess)
	g.CurrentSessionIsAuto = mode == permissions.ModeAuto
	g.CurrentSessionSeesNoDialogs = mode == permissions.ModeBypass || mode == permissions.ModeDontAsk
	g.LiveArbiterIsAutoClassifier = mode == permissions.ModeAuto || (mode == permissions.ModePlan && view.PlanUsesAuto)
	if st, err := m.app.SandboxStatus(ctx, sess.ID); err == nil {
		g.SandboxAutoAllowActive = st.Enabled && st.AutoAllow
	}
	if snap, err := m.app.SettingsForSession(ctx, sess.ID); err == nil && snap != nil {
		g.HasAutoModeEnvironment = len(snap.Strings(settings.KeyAutoEnvironment)) > 0
	}
	// /auto-mode-setup runs wherever auto mode may (Claude Code also
	// asks its server flag, which sxh treats as on).
	g.SetupSkillAvailable = g.AutoModeAvailable
	return g
}

// insightsSource reads the daemon's sessions for /insights.
type insightsSource struct{ m *Module }

func (s insightsSource) List(ctx context.Context) ([]insights.SessionInfo, error) {
	list, err := s.m.app.SessionList(ctx, nil, 0)
	if err != nil {
		return nil, err
	}
	out := make([]insights.SessionInfo, 0, len(list))
	for _, x := range list {
		if x.Kind == session.KindSubagent {
			continue
		}
		if turns, err := s.m.app.TurnList(ctx, x.ID, 1); err == nil && len(turns) == 0 {
			continue // Claude Code has no transcript of it yet (2.1.354, live, zst)
		}
		out = append(out, insights.SessionInfo{ID: x.ID, Mtime: x.UpdatedAt.UnixMilli()})
	}
	return out, nil
}

func (s insightsSource) Load(ctx context.Context, id string) (*insights.Log, error) {
	sess, err := s.m.app.SessionGet(ctx, id)
	if err != nil {
		return nil, err
	}
	items, err := s.m.app.ConversationList(ctx, id, 0, 0)
	if err != nil {
		return nil, err
	}
	turns, _ := s.m.app.TurnList(ctx, id, 0)
	l := &insights.Log{
		SessionID: sess.ID, ProjectPath: sess.WorkspacePath, Summary: sess.Name,
		PermissionMode: sess.Config[application.ConfigPermissionMode], Mtime: sess.UpdatedAt.UnixMilli(),
	}
	if mode, _, err := s.m.app.PermissionMode(ctx, id); err == nil && l.PermissionMode == "" {
		l.PermissionMode = string(mode)
	}
	l.Messages = insightsMessages(items, turns)
	for _, msg := range l.Messages {
		if msg.Time.IsZero() {
			continue
		}
		if l.Created.IsZero() || msg.Time.Before(l.Created) {
			l.Created = msg.Time
		}
		if msg.Time.After(l.Modified) {
			l.Modified = msg.Time
		}
	}
	for _, msg := range l.Messages {
		if msg.Role == "user" && !msg.CompactSummary && len(msg.Texts) > 0 && !strings.HasPrefix(msg.Texts[0], "[Request interrupted") {
			l.FirstPrompt = msg.Texts[0]
			break
		}
	}
	if u := usage.FromServices(s.m.app); u != nil && u.Usage() != nil {
		if t, err := u.Usage().SessionTotals(ctx, id); err == nil {
			l.InputTokens, l.OutputTokens = t.Input, t.Output
		}
	}
	return l, nil
}

// insightsMessages maps conversation items onto the transcript entries
// Claude Code's /insights reads: each text, tool call and tool result is
// one entry, and a turn the user cancelled leaves
// "[Request interrupted by user]".
func insightsMessages(items []*conversation.Item, turns []*turn.Turn) []insights.Message {
	var out []insights.Message
	cancelled := map[string]time.Time{}
	for _, t := range turns {
		if t.Status == turn.Cancelled {
			at := t.UpdatedAt
			if t.CompletedAt != nil {
				at = *t.CompletedAt
			}
			cancelled[t.ID] = at
		}
	}
	lastTurn := ""
	flush := func(next string) {
		if lastTurn != "" && lastTurn != next {
			if at, ok := cancelled[lastTurn]; ok {
				out = append(out, insights.Message{Role: "user", Time: at, Texts: []string{"[Request interrupted by user]"}})
				delete(cancelled, lastTurn)
			}
		}
		lastTurn = next
	}
	for _, it := range items {
		var c map[string]any
		_ = json.Unmarshal(it.Content, &c)
		text, _ := c["text"].(string)
		flush(it.TurnID)
		switch it.Type {
		case conversation.UserMessage, conversation.Steer:
			if text != "" {
				out = append(out, insights.Message{Role: "user", Time: it.CreatedAt, Texts: []string{text}})
			}
		case conversation.Context:
			// The refusal that ended a turn (Claude Code's "[Request
			// interrupted by user for tool use]").
			if src, _ := c["source"].(string); src == "interrupt" && text != "" {
				out = append(out, insights.Message{Role: "user", Time: it.CreatedAt, Texts: []string{text}})
			}
		case conversation.Compaction:
			if sum, _ := c["summary"].(string); sum != "" {
				out = append(out, insights.Message{Role: "user", Time: it.CreatedAt, Texts: []string{sum}, CompactSummary: true})
			}
		case conversation.AssistantMessage:
			if text != "" {
				out = append(out, insights.Message{Role: "assistant", Time: it.CreatedAt, Texts: []string{text}})
			}
		case conversation.ToolCall:
			name, _ := c["name"].(string)
			input, _ := c["arguments"].(map[string]any)
			out = append(out, insights.Message{Role: "assistant", Time: it.CreatedAt,
				ToolUses: []insights.ToolUse{{Name: name, Input: input}}})
		case conversation.ToolResult:
			isErr, _ := c["is_error"].(bool)
			out = append(out, insights.Message{Role: "user", Time: it.CreatedAt,
				ToolResults: []insights.ToolResult{{IsError: isErr, Content: resultText(c["output"])}}})
		}
	}
	flush("")
	return out
}

// resultText is a tool result's output as text.
func resultText(v any) string {
	switch o := v.(type) {
	case string:
		return o
	case nil:
		return ""
	}
	b, _ := json.Marshal(v)
	return string(b)
}
