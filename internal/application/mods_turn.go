package application

// The turn events of mods (turn.start, turn.step, turn.complete) and the
// system prompt's (prompt.compose, prompt.section), raised from the
// agent loop's hooks. Every raise first asks the host whether any hook
// listens (Hooked), so a session without mods runs as before.

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/jsrt"
	"github.com/sxh-io/sxh/internal/mods/events"
	"github.com/sxh-io/sxh/internal/mods/host"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/runtime/agent"
)

// modTurn is one running turn as the mods hear it.
type modTurn struct {
	id      string
	agentID string
	started time.Time
	usage   events.Usage
	steps   int
	// lastStop is the last response's stop reason.
	lastStop string
	// heard: turn.start was raised for it (turn.complete follows).
	heard bool
}

// MetaModsContext is the turn metadata key of the context blocks the
// prompt.submit hooks attached (a JSON list of strings).
const MetaModsContext = "mods_context"

// loopHooks are the agent loop hooks of the mods wiring.
func (m *modsModule) loopHooks() *agent.Hooks {
	return &agent.Hooks{
		BeforeModelCall: []func(ctx context.Context, cs *agent.CallState) error{m.beforeModelCall},
		AfterModelCall:  []func(ctx context.Context, cs *agent.CallState, res *agent.ModelResult){m.afterModelCall},
		OnTurnEnd:       []func(ctx context.Context, end agent.TurnEnd){m.turnEnd},
	}
}

// beforeModelCall raises turn.start before a turn's first model call,
// then composes the system prompt through prompt.compose and
// prompt.section, and routes the request through turn.step.
func (m *modsModule) beforeModelCall(ctx context.Context, cs *agent.CallState) error {
	r, agentID := m.s.modRoot(ctx, cs.SessionID, cs.Iteration == 1)
	if r == nil || r.h == nil {
		return nil
	}
	t := r.turn(cs.TurnID, agentID)
	if cs.Iteration == 1 && !t.heard {
		t.heard = true
		r.turnBegan()
		if r.h.Hooked("turn.start") {
			text := ""
			if tr, err := m.s.repos.Turns.GetTx(ctx, m.s.db.SQL(), cs.TurnID); err == nil {
				text = tr.Input
			}
			_, _ = r.h.Dispatch(ctx, host.Event{Name: "turn.start", Input: events.TurnStart(text, cs.TurnID, agentID), AgentID: agentID,
				Core: func(context.Context, host.Value) (host.Value, error) { return events.TurnStartResult(cs.TurnID), nil }})
		}
	}
	if err := m.composeSystem(ctx, r, cs, agentID); err != nil {
		return err
	}
	if r.h.Hooked("turn.step") {
		index := t.steps
		t.steps++
		cs.Provider = &modsStepProvider{Provider: cs.Provider, h: r.h, turnID: cs.TurnID, index: index, agentID: agentID,
			resolveModel: func(ctx context.Context, model string) string {
				_, mm := m.s.resolveModelRef(ctx, cs.Request.Model, model)
				if mm == "" {
					return model
				}
				return mm
			}}
	}
	return nil
}

// afterModelCall sums a turn's usage for turn.complete.
func (m *modsModule) afterModelCall(ctx context.Context, cs *agent.CallState, res *agent.ModelResult) {
	r, _ := m.s.modRoot(ctx, cs.SessionID, false)
	if r == nil || res == nil {
		return
	}
	t := r.turnIf(cs.TurnID)
	if t == nil {
		return
	}
	r.mu.Lock()
	t.lastStop = res.StopReason
	if res.Usage != nil {
		t.usage = t.usage.Add(modsUsageOf(res.Usage, cs.Request.Model))
	}
	r.mu.Unlock()
}

func modsUsageOf(u *providers.Usage, model string) events.Usage {
	out := events.Usage{Input: u.InputTokens, Output: u.OutputTokens, CacheRead: u.CacheReadTokens, CacheWrite: u.CacheWriteTokens, Model: model}
	if u.CacheWrite1hTokens > 0 {
		out.Write1h = u.CacheWrite1hTokens
		out.Write5m = u.CacheWriteTokens - u.CacheWrite1hTokens
	}
	return out
}

// turnEnd raises turn.complete where the turn's duration is reported,
// and lets the watchers reload what changed during the turn.
func (m *modsModule) turnEnd(ctx context.Context, end agent.TurnEnd) {
	r, _ := m.s.modRoot(ctx, end.SessionID, false)
	if r == nil {
		return
	}
	r.mu.Lock()
	t := r.turns[end.TurnID]
	delete(r.turns, end.TurnID)
	r.mu.Unlock()
	if t == nil {
		return
	}
	defer func() {
		if t.heard {
			r.turnEnded()
		}
	}()
	if r.h == nil || !r.h.Hooked("turn.complete") {
		return
	}
	reason := "answer"
	switch {
	case end.Err == nil:
	case errors.Is(end.Err, context.Canceled), errors.Is(end.Err, context.DeadlineExceeded), errors.Is(end.Err, agent.ErrInterrupted):
		reason = "aborted"
	default:
		reason = "error"
	}
	if t.lastStop == providers.StopRefusal {
		reason = "refusal"
	}
	var usage *events.Usage
	if !t.usage.IsZero() {
		u := t.usage
		usage = &u
	}
	e := events.TurnComplete(end.FinalText, time.Since(t.started).Milliseconds(), reason, end.TurnID, t.agentID, usage)
	res, err := r.h.Dispatch(ctx, host.Event{Name: "turn.complete", Input: e, AgentID: t.agentID,
		Core: func(_ context.Context, e host.Value) (host.Value, error) { return events.TurnCompleteCore(e), nil }})
	if err != nil {
		return
	}
	text := jsrt.StringField(res, "text")
	if strings.TrimSpace(text) == "" || text == end.FinalText {
		return
	}
	// A text other than the answer is shown beneath it.
	content := map[string]any{"text": text, "subtype": "mod_turn_note"}
	if by, ok := jsrt.Field(res, "by"); ok {
		content["by"] = jsrt.Plain(by)
	}
	_ = m.s.AppendHookRow(ctx, end.SessionID, end.TurnID, content)
}

// turn returns (making it) the running turn's record.
func (r *modRoot) turn(id, agentID string) *modTurn {
	r.mu.Lock()
	defer r.mu.Unlock()
	t := r.turns[id]
	if t == nil {
		t = &modTurn{id: id, agentID: agentID, started: time.Now()}
		r.turns[id] = t
	}
	return t
}

func (r *modRoot) turnIf(id string) *modTurn {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.turns[id]
}

// turnStartContext attaches the context blocks a prompt.submit hook
// added (MetaModsContext) after the prompt, for the model only.
func (m *modsModule) turnStartContext(_ context.Context, t TurnStart) (TurnStartDecision, error) {
	raw := t.Meta[MetaModsContext]
	if raw == "" {
		return TurnStartDecision{}, nil
	}
	var list []string
	if json.Unmarshal([]byte(raw), &list) != nil {
		return TurnStartDecision{}, nil
	}
	return TurnStartDecision{AdditionalContext: strings.Join(list, "\n\n")}, nil
}

// composeSystem raises prompt.compose and prompt.section over the
// request's system prompt: the sections are the prompt's "# " headed
// parts, in order; the identity line and what precedes the first
// heading are "intro". Hooks rewrite, drop, add or reorder sections.
func (m *modsModule) composeSystem(ctx context.Context, r *modRoot, cs *agent.CallState, agentID string) error {
	compose, section := r.h.Hooked("prompt.compose"), r.h.Hooked("prompt.section")
	if !compose && !section || cs.Request == nil || cs.Request.System == "" {
		return nil
	}
	secs := splitSections(cs.Request.System)
	if compose {
		var toolNames []string
		for _, t := range cs.Request.Tools {
			toolNames = append(toolNames, t.Name)
		}
		surfaces := []string{}
		if !r.headless {
			surfaces = []string{"terminal"}
		}
		var traits []string
		if r.headless {
			traits = append(traits, "print")
		}
		if agentID != "" {
			traits = append(traits, "lean")
		}
		e := events.PromptCompose(events.Compose{Model: cs.Request.Model, PromptModel: cs.Request.Model, Surfaces: surfaces, Tools: toolNames, Traits: traits})
		res, err := r.h.Dispatch(ctx, host.Event{Name: "prompt.compose", Input: e, AgentID: agentID,
			Core: func(context.Context, host.Value) (host.Value, error) { return events.ComposeResult(secs), nil }})
		if err != nil {
			return err
		}
		secs = events.ReadSections(res)
	}
	if section {
		var kept []events.ComposeSection
		for _, sc := range secs {
			text := sc.Text
			res, err := r.h.Dispatch(ctx, host.Event{Name: "prompt.section", Input: events.PromptSection(sc.ID, &text), AgentID: agentID,
				Core: func(_ context.Context, e host.Value) (host.Value, error) {
					v, _ := jsrt.Field(e, "text")
					return jsrt.NewObject("text", v), nil
				}})
			if err != nil {
				return err
			}
			if t, _ := events.SectionText(res); t != nil {
				sc.Text = *t
				kept = append(kept, sc)
			}
		}
		secs = kept
	}
	var b strings.Builder
	for _, sc := range secs {
		b.WriteString(sc.Text)
	}
	if sys := b.String(); sys != cs.Request.System {
		cs.Request.System = sys
		cs.Request.SystemBlocks = providers.IdentityBlocks(sys)
	}
	return nil
}

// splitSections cuts a system prompt at its "# " headings; the texts
// add up to the prompt.
func splitSections(system string) []events.ComposeSection {
	var out []events.ComposeSection
	start, id := 0, "intro"
	lines := strings.SplitAfter(system, "\n")
	pos := 0
	for i, l := range lines {
		if i > 0 && strings.HasPrefix(l, "# ") {
			out = append(out, events.ComposeSection{ID: id, Text: system[start:pos], Scope: scopeOf(id)})
			start, id = pos, events.SectionID(strings.TrimSpace(l))
		}
		pos += len(l)
	}
	out = append(out, events.ComposeSection{ID: id, Text: system[start:], Scope: scopeOf(id)})
	// Ids stay unique: a repeated heading gets a suffix.
	seen := map[string]int{}
	for i := range out {
		if n := seen[out[i].ID]; n > 0 {
			seen[out[i].ID] = n + 1
			out[i].ID = out[i].ID + "_" + string(rune('0'+n+1))
		} else {
			seen[out[i].ID] = 1
		}
	}
	return out
}

// scopeOf says whether a section is the same in every session (shared,
// cached for everyone) or this session's.
func scopeOf(id string) string {
	switch id {
	case "env_info_simple", "memory", "session_specific_guidance", "language", "output_style", "mcp_instructions":
		return "session"
	}
	return "shared"
}
