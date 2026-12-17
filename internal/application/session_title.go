package application

// Session titles, as Claude Code 2.1.337 titles a session
// (generate_session_title): at the first user prompt with enough text (10
// characters), one tool-less request on the small, fast model
// (smallFastModel) with Claude Code's system prompt, the prompt inside
// <session> tags and a JSON schema for the answer {"title": "..."}. The
// title becomes the session's name (name_source "auto") unless the user
// has named it. A failed request is tried again at the next prompt, with
// that prompt's text or the earlier one; a text whose answer is not a
// title is given up after two tries. A slash command gives no text.
// Only interactive sessions are titled (Claude Code 2.1.339 makes no
// title request in -p). A teammate's message to the lead counts as a
// prompt. agents.auto_name false turns it off.

import (
	"context"
	"encoding/json"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"strings"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/ccprompt"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/providers"
)

// titleTimeout bounds one title request (Claude Code's 15 s for the
// bridge's; the request is made in the background).
const titleTimeout = 60 * time.Second

// titleState is the bookkeeping of the session titles, guarded by mu.
type titleState struct {
	mu sync.Mutex
	// done: the session was titled (or need not be).
	done map[string]bool
	// inFlight: a request is running.
	inFlight map[string]bool
	// fallback is the text a failed request was for, with the unusable
	// answers it may still get (Claude Code's fallback, two).
	fallback map[string]titleText
}

type titleText struct {
	text string
	left int
}

// titleProse is the text of a prompt a title is asked for (Claude Code's
// f4s): "" for a slash command.
func titleProse(input string) string {
	s := strings.TrimSpace(input)
	if strings.HasPrefix(s, "/") {
		return ""
	}
	return s
}

// onTurnStartedTitle titles the session at a user prompt.
func (m *AgentsModule) onTurnStartedTitle(ctx context.Context, env events.Envelope) {
	if !m.s.cfg.Agents.AutoNameOn() {
		return
	}
	var p struct {
		TurnID string `json:"turn_id"`
	}
	if json.Unmarshal(env.Payload, &p) != nil || p.TurnID == "" {
		return
	}
	t := &m.titles
	t.mu.Lock()
	if t.done == nil {
		t.done, t.inFlight, t.fallback = map[string]bool{}, map[string]bool{}, map[string]titleText{}
	}
	skip := t.done[env.SessionID] || t.inFlight[env.SessionID]
	t.mu.Unlock()
	if skip {
		return
	}
	sess, err := m.s.SessionGet(ctx, env.SessionID)
	if err != nil {
		return
	}
	kind := sess.Kind
	if kind == "" {
		kind = session.KindPrimary
	}
	// Claude Code 2.1.339 titles interactive sessions only: -p (the
	// sdk-cli entrypoint) makes no title request.
	headless := sess.Config[ConfigEntrypoint] == EntrypointHeadless
	if kind != session.KindPrimary || headless || session.Named(sess.Metadata) || sess.Metadata[session.MetaHubHolder] != "" || sess.Metadata[session.MetaShellJob] != "" {
		t.mu.Lock()
		t.done[env.SessionID] = true
		t.mu.Unlock()
		return
	}
	tr, err := m.s.repos.Turns.GetTx(ctx, m.s.db.SQL(), p.TurnID)
	if err != nil {
		return
	}
	// A user prompt, or a teammate's message to the lead: Claude Code
	// 2.1.339 queues those as prompts and titles the session from them
	// too (its second title request, "<session>\nAnother Claude session
	// sent a message: <teammate-message …>", after an unusable first
	// answer; parity teams.tui).
	if src := tr.Metadata["source"]; src != "" && src != SourceUser &&
		(src != SourceMessage || tr.Metadata[MetaTrigger] != TriggerTeammateMessage) {
		return
	}
	prose := titleProse(tr.Input)
	if name := tr.Metadata[turn.MetaCommandName]; prose == "" && name != "" {
		// A skill the user ran: Claude Code asks for a title from the
		// command line and the skill's description
		// ("<session>\n/name\n<description>\n</session>").
		if d := m.s.commandDescription(ctx, tr.SessionID, name); d != "" {
			prose = "/" + name + "\n" + d
		}
	}
	if prose == "" {
		return
	}
	// CLAUDE_CODE_DISABLE_TERMINAL_TITLE stops the title requests
	// (Claude Code: "each takes a model request, and
	// CLAUDE_CODE_DISABLE_TERMINAL_TITLE stops them").
	if EnvTruthy(m.s.SessionEnvLookup(ctx, sess.ID), "CLAUDE_CODE_DISABLE_TERMINAL_TITLE") {
		return
	}
	t.mu.Lock()
	text := titleText{text: prose, left: 2}
	if len([]rune(prose)) < ccprompt.SessionTitleMinChars {
		// Too short: the text of an earlier failed request, if any.
		fb, ok := t.fallback[env.SessionID]
		if !ok {
			t.mu.Unlock()
			return
		}
		text = fb
	}
	t.inFlight[env.SessionID] = true
	t.mu.Unlock()
	go m.titleSession(sess, text)
}

// titleSession makes the title request and stores the title.
func (m *AgentsModule) titleSession(sess *session.Session, text titleText) {
	t := &m.titles
	ctx, cancel := context.WithTimeout(m.ctx, titleTimeout)
	defer cancel()
	title, err := m.requestTitle(ctx, sess, text.text)
	t.mu.Lock()
	delete(t.inFlight, sess.ID)
	switch {
	case err != nil:
		t.fallback[sess.ID] = text
	case title == "":
		if text.left > 1 {
			t.fallback[sess.ID] = titleText{text: text.text, left: text.left - 1}
		} else {
			delete(t.fallback, sess.ID)
		}
	default:
		t.done[sess.ID] = true
		delete(t.fallback, sess.ID)
	}
	t.mu.Unlock()
	if err != nil {
		if ctx.Err() == nil {
			m.s.log.Debug("agents: session title", "session", sess.ID, "error", err.Error())
		}
		return
	}
	if title != "" {
		if _, err := m.s.askActor(ctx, sess.ID, msgUpdateSession{Name: title, AutoName: true}); err != nil {
			m.s.log.Debug("agents: session title not stored", "session", sess.ID, "error", err.Error())
		}
	}
}

// requestTitle is Claude Code's title request; "" when the answer is not
// a title.
func (m *AgentsModule) requestTitle(ctx context.Context, sess *session.Session, content string) (string, error) {
	lang := ""
	if snap := m.s.sessionSettings(ctx, sess.ID, sess.WorkspacePath); snap != nil {
		lang = snap.Language()
	}
	// Claude Code 2.1.351 opens the title request's system with its
	// identity line, a block of its own (parity harness plain.tui).
	// Other providers get the two as one text, a line apart.
	blocks := []providers.SystemBlock{{Text: ccprompt.IdentityInteractive, Kind: providers.SystemIdentity}, {Text: "\n", Kind: providers.SystemGap}, {Text: ccprompt.SessionTitleSystem}}
	req := providers.Request{
		System:       providers.JoinSystem(blocks),
		SystemBlocks: blocks,
		Messages:     []providers.Message{{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.TextBlock{Text: ccprompt.SessionTitleUser(content, lang)}}}},
		OutputSchema: json.RawMessage(ccprompt.SessionTitleSchema),
		Thinking:     providers.ThinkingDisabled,
	}
	answer, err := m.s.helperComplete(ctx, sess, req)
	if err != nil {
		return "", err
	}
	return ccprompt.ParseSessionTitle(answer), nil
}

// helperComplete makes one of Claude Code's helper requests (title,
// name) for a session: its provider, the small, fast model.
func (s *Services) helperComplete(ctx context.Context, sess *session.Session, req providers.Request) (string, error) {
	ms, err := s.modelSettingsNoCache(sess)
	if err != nil {
		return "", err
	}
	ctx = s.WithSessionEnv(ctx, sess)
	req.Model = s.smallFastModel(ctx, ms.Provider, ms.ProviderName, ms.Model)
	// A helper of a terminal session is an interactive request: the
	// adapter adds Claude Code's redact-thinking beta (fact 01:14).
	req.Interactive = !ms.Headless
	req.Metadata = s.RequestMetadata(sess)
	// Claude Code's side query (2.1.351, parity harness plain.tui): no
	// claude-code beta, the model's default effort.
	req.Helper = true
	if req.Effort == "" && strings.HasPrefix(providers.CanonicalClaude(req.Model), "claude-") {
		req.Effort = providers.DefaultEffortFor(req.Model)
	}
	return completeText(ctx, ms.Provider, req)
}

// planNameMax is how much of the plan the name request reads (Claude
// Code's 1000 characters).
const planNameMax = 1000

// NameSessionFromPlan names a session when the user approves its plan,
// as Claude Code does (rename_generate_name over the plan's first 1000
// characters): in the background, the kebab-case name stored with
// name_source "auto", unless the session already has a name of its own
// (a user's, or one from an earlier plan). agents.auto_name false turns
// it off.
func (s *Services) NameSessionFromPlan(ctx context.Context, sessionID, plan string) {
	if !s.cfg.Agents.AutoNameOn() || strings.TrimSpace(plan) == "" {
		return
	}
	sess, err := s.SessionGet(ctx, sessionID)
	if err != nil || sess.Metadata[session.MetaNameSource] == session.NameSourceUser || sess.Metadata[MetaPlanNamed] != "" {
		return
	}
	if r := []rune(plan); len(r) > planNameMax {
		plan = string(r[:planNameMax])
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), titleTimeout)
		defer cancel()
		answer, err := s.helperComplete(ctx, sess, providers.Request{
			System:       ccprompt.SessionNameSystem,
			Messages:     []providers.Message{{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.TextBlock{Text: ccprompt.SessionNameUser(plan)}}}},
			OutputSchema: json.RawMessage(ccprompt.SessionNameSchema),
			Thinking:     providers.ThinkingDisabled,
		})
		if err != nil {
			s.log.Debug("plan name", "session", sessionID, "error", err.Error())
			return
		}
		name := ccprompt.ParseSessionName(answer)
		if name == "" {
			return
		}
		if _, err := s.askActor(ctx, sessionID, msgUpdateSession{Name: name, AutoName: true, Replace: true, Merge: map[string]string{MetaPlanNamed: "1"}}); err != nil {
			s.log.Debug("plan name not stored", "session", sessionID, "error", err.Error())
		}
	}()
}

// MetaPlanNamed marks ("1") a session named from its approved plan.
const MetaPlanNamed = "plan_named"
