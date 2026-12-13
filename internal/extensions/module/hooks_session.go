package extmodule

import (
	"context"
	"math"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/hooks"
)

// applySessionHookFields applies what SessionStart and UserPromptSubmit
// hooks may ask of the session (Claude Code 2.1.337): sessionTitle
// renames it (the last non-empty title wins), reloadSkills rereads the
// skills, and a SessionStart hook's initialUserMessage (print mode only)
// is returned to be given to the model before the prompt.
func (m *Module) applySessionHookFields(ctx context.Context, t application.TurnStart, res hooks.Result) []string {
	title, reload := "", false
	var initial []string
	for _, o := range res.Outcomes {
		if o.SessionTitle != "" {
			title = o.SessionTitle
		}
		reload = reload || o.ReloadSkills
		if o.InitialUserMessage != "" {
			initial = append(initial, o.InitialUserMessage)
		}
	}
	if title != "" {
		// Off the session actor, which runs the turn start.
		go func(ctx context.Context) {
			if _, err := m.app.SessionUpdate(ctx, t.SessionID, title, map[string]string{session.MetaNameSource: session.NameSourceUser}); err != nil {
				m.app.Logger().Debug("extensions: hook sessionTitle not applied", "session", t.SessionID, "err", err)
			}
		}(context.WithoutCancel(ctx))
	}
	if reload {
		m.invalidate(t.WorkspacePath)
	}
	if len(initial) > 0 {
		if headless, _, _ := m.headlessOf(ctx, t.SessionID); !headless {
			return nil // interactive sessions ignore it, as Claude Code's
		}
	}
	return initial
}

// cacheTTL is the prompt cache's lifetime Claude Code assumes when it
// tells a SessionStart hook on resume whether the cache likely expired
// (an hour when the session writes to the one-hour cache).
const cacheTTL = 5 * time.Minute

// sessionStartSource is SessionStart's source, as Claude Code 2.1.346
// gives it (probed): "resume" when the session ran turns of its own
// before (the daemon restarted), "fork" at the first turn of a forked
// session (its earlier turns are copies), "clear" at the first turn of
// the session that replaced another on /clear, otherwise "startup".
// ("compact" follows a compaction: sessionStartAfterCompact.)
func (m *Module) sessionStartSource(ctx context.Context, t application.TurnStart) string {
	// The current turn may not be stored yet (a fresh submit is
	// inserted after the hooks ran), so look for any other turn.
	copies := false
	if turns, err := m.app.TurnList(ctx, t.SessionID, 2); err == nil {
		for _, tr := range turns {
			if tr.ID == t.TurnID {
				continue
			}
			if tr.Metadata["forked_from_turn"] == "" {
				return "resume"
			}
			copies = true
		}
	}
	sess, err := m.app.SessionGet(ctx, t.SessionID)
	if err != nil {
		return "startup"
	}
	switch {
	case copies || sess.Kind == session.KindFork:
		return "fork"
	case sess.Metadata[session.MetaClearedFrom] != "":
		return "clear"
	}
	return "startup"
}

// sessionStartAfterCompact runs the SessionStart hooks with source
// "compact" once a compaction is stored, before the PostCompact hooks
// (Claude Code 2.1.346, probed). What they say reaches the model with
// its next request.
func (m *Module) sessionStartAfterCompact(ctx context.Context, snap *snapshot, sessionID, turnID string) {
	const source = "compact"
	if len(hooks.Select(snap.hooks, hooks.SessionStart, source)) == 0 {
		return
	}
	if _, _, sub := m.subagentOf(ctx, sessionID); sub {
		return
	}
	t := application.TurnStart{SessionID: sessionID, TurnID: turnID, WorkspacePath: snap.workspace}
	res := m.run(ctx, snap, hookRun{log: sessionID, turnID: turnID, cannotBlock: "SessionStart hooks cannot block"},
		hooks.SessionStart, source, snap.workspace, m.sessionStartPayload(ctx, t, source))
	texts := hookTexts(hooks.SessionStart, source, res)
	m.applySessionHookFields(ctx, t, res)
	if len(texts) > 0 {
		m.mu.Lock()
		if m.asyncNotes == nil {
			m.asyncNotes = map[string][]string{}
		}
		m.asyncNotes[sessionID] = append(m.asyncNotes[sessionID], texts...)
		m.mu.Unlock()
	}
}

// sessionStartPayload is SessionStart's input. On resume and at a
// fork's start it carries, as Claude Code 2.1.337's does (EXT-24), the
// seconds since the last response, the context it holds in tokens,
// whether the prompt cache likely expired and the estimated cost of
// writing it again. session_title is the session's title when it has
// one; model is given at an interactive startup and after a compaction
// (Claude Code 2.1.346, probed).
func (m *Module) sessionStartPayload(ctx context.Context, t application.TurnStart, source string) hooks.Payload {
	p := hooks.Payload{SessionID: t.SessionID, TurnID: t.TurnID, Source: source}
	sess, err := m.app.SessionGet(ctx, t.SessionID)
	if err == nil {
		if session.Named(sess.Metadata) {
			p.SessionTitle = sess.Name
		}
		withModel := source == "compact"
		if source == "startup" {
			headless, _, _ := m.headlessOf(ctx, t.SessionID)
			withModel = !headless
		}
		if withModel {
			_, p.Model = m.app.ModelSelection(sess)
		}
	}
	if source != "resume" && source != "fork" {
		return p
	}
	last, ok := m.app.LastResponseUsage(ctx, t.SessionID)
	if !ok && source == "fork" && err == nil && sess.ParentSessionID != "" {
		// A fork that has not answered yet continues its parent's
		// transcript.
		last, ok = m.app.LastResponseUsage(ctx, sess.ParentSessionID)
	}
	if !ok {
		return p
	}
	secs := int64(time.Since(last.At).Seconds())
	tokens := last.InputTokens + last.CacheReadTokens + last.CacheCreationTokens + last.OutputTokens
	ttl := cacheTTL
	if last.OneHourCache {
		ttl = time.Hour
	}
	expired := time.Duration(secs)*time.Second >= ttl
	p.SecondsSinceLastResponse, p.ContextTokens, p.PromptCacheLikelyExpired = &secs, &tokens, &expired
	if last.CacheWriteUSDPerMTok > 0 {
		usd := math.Round(float64(tokens)*last.CacheWriteUSDPerMTok/1e6*1e4) / 1e4
		p.EstimatedCacheWriteUSD = &usd
	}
	return p
}

// promptBlockedText words a UserPromptSubmit hook's block as Claude Code
// 2.1.346 does (probed):
//
//	UserPromptSubmit operation blocked by hook:
//	<reason>
//
//	Original prompt: <prompt>
//
// The reason of an exit code 2 is "[<command>]: <stderr>" with the
// stderr as written (its line end included), a JSON "block" its reason
// ("Blocked by hook" without one). hookSpecificOutput's
// suppressOriginalPrompt leaves the "Original prompt:" part out, and so
// does a prompt that is not the text the user typed (a command's). A
// hook's continue: false reads "Operation stopped by hook: <stopReason>".
func promptBlockedText(res hooks.Result, t application.TurnStart) string {
	var o *hooks.Outcome
	for i := range res.Outcomes {
		if res.Outcomes[i].Blocked || res.Outcomes[i].Stopped {
			o = &res.Outcomes[i]
			break
		}
	}
	if o == nil {
		return res.Reason
	}
	if o.Stopped {
		return "Operation stopped by hook: " + o.StopReason
	}
	reason := o.Message
	if !o.JSON && o.Hook.TypeOf() == config.HookCommand && o.ExitCode == 2 {
		reason = "[" + o.Hook.Label() + "]: " + nonEmpty(o.Stderr, "No stderr output")
	} else if !o.JSON {
		reason = res.Reason
	}
	text := "UserPromptSubmit operation blocked by hook:\n" + reason
	if !o.SuppressOriginalPrompt && t.Meta[turn.MetaCommandName] == "" && strings.TrimSpace(t.Input) != "" {
		text += "\n\nOriginal prompt: " + t.Input
	}
	return text
}
