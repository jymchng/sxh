package history

import (
	"context"
	"math"
	"strings"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/settings"
)

// The auto-compact window raised for load (OWN-051; Claude Code 2.1.337
// `zXs`, `Nio`, `IAt`, `AUs`, `fgd`; the conditions are 2.1.358's, live).
// A conversation whose window nobody configured (the window Claude Code
// tunes for a 1M model, 400000 tokens: at least 300000 and under the
// model's window) compacts at twice what is still in each request
// after a summary (the "load": system prompt, tools, instruction files,
// the notices, the summary) when that load is over half of its
// threshold: the window becomes twice the load plus the compaction
// buffer and the answer's room, capped at the model's window. /context
// then shows "raised from N to M tokens".
//
// Up to 2.1.354 the raise needed the launch setting
// autoCompactRaisedForLoad, a window configured in the user settings
// and a session nobody watches (OWN-056). 2.1.358 (live, 2026-12-29,
// claude-opus-5-6 with the stub reporting each response's usage): with
// no configured window a print run and a terminal session alike go on
// past 367000 tokens when the smallest prompt was over half of that
// (usage 200000 then 380000: no compaction; 180000 then 380000: one),
// up to the model's window (940000: none; 990000: one); a window set
// with CLAUDE_CODE_AUTO_COMPACT_WINDOW or autoCompactWindow is never
// raised, with autoCompactRaisedForLoad true in the user settings or
// in --settings too, and autoCompactRaisedForLoad false changes
// nothing.
//
// Claude Code measures the load on the transcript (`Nio`): the smallest
// prompt the model reported since the last compaction minus the
// conversation's part of it. sxh measures it on each model call
// (trackLoad): the reported prompt minus the estimate of the request's
// conversation messages; the smallest prompt since the last compaction
// and its load are kept in memory, per session and model.

const (
	// loadRaiseMin is the smallest window that can be raised (`pro`).
	loadRaiseMin = 300000
	// loadRaiseCap caps the window that can be raised and the raise
	// (`Rme`, the model's window being lower).
	loadRaiseCap = 1000000
)

// raiseGate is what of the session decides whether its window may be
// raised: a remote session (CLAUDE_CODE_REMOTE) never is.
type raiseGate struct {
	remote bool
}

// headless reports whether a session's tree is driven by nobody
// (application.Services.SessionEntrypoint "sdk-cli").
func (m *Module) headless(ctx context.Context, sessionID string) bool {
	return m.svc != nil && m.svc.SessionEntrypoint(ctx, sessionID) == application.EntrypointHeadless
}

// loadTrack is the smallest prompt of a session's model since its last
// compaction and the load measured on it.
type loadTrack struct {
	model     string
	minPrompt int64
	load      int64
}

// trackLoad measures the load of a model call (AfterModelCall, through
// recordCalibration): prompt is the reported prompt size.
func (m *Module) trackLoad(cs *agent.CallState, prompt int64) {
	if cs == nil || cs.Request == nil || prompt <= 0 {
		return
	}
	load := prompt - conversationTokens(cs.Request.Messages, cs.Dynamic)
	if load < 0 {
		load = 0
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.loads == nil {
		m.loads = map[string]loadTrack{}
	}
	t, ok := m.loads[cs.SessionID]
	if !ok || t.model != cs.Request.Model || prompt < t.minPrompt {
		m.loads[cs.SessionID] = loadTrack{model: cs.Request.Model, minPrompt: prompt, load: load}
		if m.svc != nil {
			m.svc.BumpPromptState() // session.context reads it (PERF-DMN-10)
		}
	}
}

// tellRaise tells a session, once for each new value, that its
// auto-compact window was raised for load: Claude Code 2.1.358 writes
// "Raised this conversation's auto-compact window from 400k to 631.9k
// tokens · /context to see why" before the first request that would
// have been compacted without the raise: not after a response of 300000
// tokens, after the one of 400000 (live, parity run autocompact/raised).
func (m *Module) tellRaise(ctx context.Context, cs *agent.CallState, pol compactPolicy, current int64) {
	if m.svc == nil || !m.raiseToTell(cs.SessionID, pol, current) {
		return
	}
	m.svc.Events().Ephemeral(ctx, cs.SessionID, event.SessionWindowRaised, map[string]any{
		"session_id": cs.SessionID, "turn_id": cs.TurnID, "from_window": pol.RaisedFrom, "to_window": pol.Configured,
		"after_call_id": lastResult(cs),
	})
}

// raiseToTell reports whether the raise of pol is to be told now, and
// notes it as told.
func (m *Module) raiseToTell(sessionID string, pol compactPolicy, current int64) bool {
	if pol.RaisedFrom <= 0 || pol.Configured <= pol.RaisedFrom || current < pol.RaisedOver {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.raiseTold[sessionID] == pol.Configured {
		return false
	}
	if m.raiseTold == nil {
		m.raiseTold = map[string]int64{}
	}
	m.raiseTold[sessionID] = pol.Configured
	return true
}

// conversationTokens estimates the conversation's part of a request's
// messages: the mid-conversation system messages (the notices), the
// compaction summary and the user-context blocks are load.
func conversationTokens(msgs []providers.Message, dynamic []string) int64 {
	dyn := map[string]bool{}
	for _, d := range dynamic {
		dyn[d] = true
	}
	var n int64
	for _, msg := range msgs {
		if msg.Role == providers.RoleSystem {
			continue
		}
		kept := providers.Message{Role: msg.Role}
		for _, b := range msg.Blocks {
			if tb, ok := b.(providers.TextBlock); ok && (dyn[tb.Text] || strings.HasPrefix(tb.Text, summaryPreamble)) {
				continue
			}
			kept.Blocks = append(kept.Blocks, b)
		}
		if len(kept.Blocks) > 0 {
			n += EstimateMessage(kept)
		}
	}
	return n
}

// raiseForLoad returns the raised window of a policy (0: none). window
// is the window in force, threshold its compaction threshold and
// reserve the answer's room.
func (m *Module) raiseForLoad(p *compactPolicy, snap *settings.Snapshot, sessionID, model string, window, threshold, reserve int64, gate raiseGate) int64 {
	if gate.remote || !p.Enabled || p.Configured > 0 || p.Ratio > 0 {
		return 0
	}
	ceiling := min(p.Window, int64(loadRaiseCap))
	if window < loadRaiseMin || window >= ceiling {
		return 0
	}
	m.mu.Lock()
	t, ok := m.loads[sessionID]
	m.mu.Unlock()
	half := threshold / 2
	if !ok || t.model != model || t.minPrompt <= half || t.load <= half {
		return 0
	}
	// AUs: tro(2·load) plus the answer's room; tro adds the compaction
	// buffer, or divides by CLAUDE_AUTOCOMPACT_PCT_OVERRIDE when that
	// asks for more.
	target := 2 * t.load
	raised := target + autoCompactBuffer
	if p.PctOverride > 0 {
		raised = max(int64(math.Ceil(float64(target)/(p.PctOverride/100))), raised)
	}
	raised = min(raised+reserve, ceiling)
	if raised <= window {
		return 0
	}
	return raised
}
