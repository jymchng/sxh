package application

// Session titles, as Claude Code titles a session
// (generate_session_title): one tool-less request on the small, fast
// model (smallFastModel) with Claude Code's system prompt, the session's
// prompts inside <session> tags and a JSON schema for the answer
// {"title": "..."}. The title becomes the session's name (name_source
// "auto") unless the user has named it. Only interactive sessions are
// titled (Claude Code makes no title request in -p). A teammate's
// message to the lead counts as a prompt. A slash command gives no text,
// a skill the user ran its command line and description. agents.auto_name
// false turns it off.
//
// When (Claude Code 2.1.351, probes of 2026-12-17 against a stub whose
// title answers were unusable, then usable; harness a-title-twice): the
// first request goes out at the first prompt with enough text (10
// characters), before the turn's model call. Until a usable title comes
// back, each turn's end sends it again, with the session's prompts so
// far joined by a blank line: after the first turn that is the same
// request, byte for byte; after the second, the two prompts. Three
// requests in all, then no more. A usable first answer ends it.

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
	"github.com/sxh-io/sxh/internal/permissions"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/runtime/agent"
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
	// prompts are the texts of the session's prompts, in order; tries
	// the requests made.
	prompts map[string][]string
	tries   map[string]int
	// sent: how many prompts the last request held.
	sent map[string]int
	// again: a turn ended while a request was running; when its answer
	// is no title, the request is made again at once.
	again map[string]bool
}

// titleMaxTries is how many title requests Claude Code 2.1.351 makes in
// a session at most.
const titleMaxTries = 3

func (t *titleState) init() {
	if t.done == nil {
		t.done, t.inFlight = map[string]bool{}, map[string]bool{}
		t.prompts, t.tries, t.again = map[string][]string{}, map[string]int{}, map[string]bool{}
		t.sent = map[string]int{}
	}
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

// titleOneLine is a teammate's message as Claude Code 2.1.351 titles from
// it: on one line, "sent a message: <teammate-message …> {…}
// </teammate-message> This came from …" (parity teams.tui).
func titleOneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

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
	sess := m.titleWanted(ctx, env.SessionID)
	if sess == nil {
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
	if tr.Metadata["source"] == SourceMessage {
		prose = titleOneLine(prose)
	}
	if name := tr.Metadata[turn.MetaCommandName]; prose == "" && name != "" {
		// A skill or command the user ran: Claude Code asks for a title
		// from its line and the "/" menu's description of it
		// ("<session>\n/name args description\n</session>"; 2.1.354,
		// live, zpa, zst).
		if d := m.s.commandDescription(ctx, tr.SessionID, name); d != "" {
			prose = titleOneLine("/" + name + " " + tr.Metadata[turn.MetaCommandArgs] + " " + d)
		}
	}
	m.titlePrompt(ctx, sess, prose)
}

// titleTypedLine titles the session from a skill the user started in a
// subagent: a line that starts no turn of the session (2.1.354, live,
// forwarded-words).
func (m *AgentsModule) titleTypedLine(ctx context.Context, sessionID, name, args string) {
	if !m.s.cfg.Agents.AutoNameOn() {
		return
	}
	sess := m.titleWanted(ctx, sessionID)
	if sess == nil {
		return
	}
	if d := m.s.commandDescription(ctx, sessionID, name); d != "" {
		m.titlePrompt(ctx, sess, titleOneLine("/"+name+" "+args+" "+d))
	}
}

// titleWanted is the session when it still wants a title, nil otherwise.
func (m *AgentsModule) titleWanted(ctx context.Context, sessionID string) *session.Session {
	t := &m.titles
	t.mu.Lock()
	t.init()
	skip := t.done[sessionID]
	t.mu.Unlock()
	if skip {
		return nil
	}
	sess, err := m.s.SessionGet(ctx, sessionID)
	if err != nil {
		return nil
	}
	kind := sess.Kind
	if kind == "" {
		kind = session.KindPrimary
	}
	// Claude Code 2.1.339 titles interactive sessions only: -p (the
	// sdk-cli entrypoint) makes no title request.
	headless := sess.Config[ConfigEntrypoint] == EntrypointHeadless
	// A session with a main agent (--agent, the "agent" setting) gets no
	// title request either (2.1.354, live, zsys_agent*).
	_, main := m.s.mainAgent(ctx, sess)
	// A background session gets a label instead (agents_namer.go).
	if kind != session.KindPrimary || headless || main || IsBackgroundSession(sess) || session.Named(sess.Metadata) || sess.Metadata[session.MetaHubHolder] != "" || sess.Metadata[session.MetaShellJob] != "" {
		t.mu.Lock()
		t.done[sessionID] = true
		t.mu.Unlock()
		return nil
	}
	return sess
}

// titlePrompt adds a prompt to what the session is titled from and
// makes the first request.
func (m *AgentsModule) titlePrompt(ctx context.Context, sess *session.Session, prose string) {
	if prose == "" {
		return
	}
	// CLAUDE_CODE_DISABLE_TERMINAL_TITLE stops the title requests
	// (Claude Code: "each takes a model request, and
	// CLAUDE_CODE_DISABLE_TERMINAL_TITLE stops them").
	if EnvTruthy(m.s.SessionEnvLookup(ctx, sess.ID), "CLAUDE_CODE_DISABLE_TERMINAL_TITLE") {
		return
	}
	t := &m.titles
	t.mu.Lock()
	if len([]rune(prose)) < ccprompt.SessionTitleMinChars {
		prose = "" // counted, not told
	}
	t.prompts[sess.ID] = append(t.prompts[sess.ID], prose)
	first := t.tries[sess.ID] == 0 && !t.inFlight[sess.ID]
	text := t.text(sess.ID)
	if !first || text == "" {
		t.mu.Unlock()
		return
	}
	t.tries[sess.ID]++
	t.sent[sess.ID] = len(t.prompts[sess.ID])
	t.inFlight[sess.ID] = true
	t.mu.Unlock()
	go m.titleSession(sess, text, false)
}

// onTurnEndedTitle asks for the title again at the end of a turn while
// the session has none (Claude Code 2.1.351), up to titleMaxTries
// requests in all: the second right after the first turn, a later one
// only once the user sent another prompt (a turn a task notification
// started asks nothing; parity harness bgbashtui, 2026-12-17).
func (m *AgentsModule) onTurnEndedTitle(ctx context.Context, env events.Envelope) {
	t := &m.titles
	t.mu.Lock()
	t.init()
	sid := env.SessionID
	n := t.tries[sid]
	if t.done[sid] || n == 0 || n >= titleMaxTries || len(t.prompts[sid]) == 0 || !t.newPrompts(sid) {
		t.mu.Unlock()
		return
	}
	if t.inFlight[sid] {
		t.again[sid] = true
		t.mu.Unlock()
		return
	}
	t.mu.Unlock()
	m.retryTitle(ctx, sid)
}

// text is what the session is titled from: its prompts so far of at
// least SessionTitleMinChars characters, a blank line between them
// (Claude Code 2.1.358, live, probes tt1 to tt6 of 2026-12-30: "say
// twooo" is left out, "say twoooo" is not). Called with mu held.
func (t *titleState) text(sid string) string {
	var out []string
	for _, p := range t.prompts[sid] {
		if p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, "\n\n")
}

// newPrompts reports whether a further title request is due: the
// second request repeats the first, a later one needs a prompt the last
// request did not hold. Called with mu held.
func (t *titleState) newPrompts(sid string) bool {
	return t.tries[sid] < 2 || len(t.prompts[sid]) > t.sent[sid]
}

// retryTitle makes the title request again with the session's prompts
// so far.
func (m *AgentsModule) retryTitle(ctx context.Context, sid string) {
	t := &m.titles
	t.mu.Lock()
	if t.done[sid] || t.inFlight[sid] || t.tries[sid] >= titleMaxTries || len(t.prompts[sid]) == 0 || !t.newPrompts(sid) {
		t.mu.Unlock()
		return
	}
	text := t.text(sid)
	t.tries[sid]++
	t.sent[sid] = len(t.prompts[sid])
	t.inFlight[sid] = true
	t.mu.Unlock()
	sess, err := m.s.SessionGet(ctx, sid)
	if err != nil || session.Named(sess.Metadata) {
		t.mu.Lock()
		delete(t.inFlight, sid)
		t.done[sid] = true
		t.mu.Unlock()
		return
	}
	go m.titleSession(sess, text, true)
}

// titleSession makes the title request and stores the title. afterTurn:
// the request follows a model call of the session (it then carries the
// session's auto mode, as Claude Code's does).
func (m *AgentsModule) titleSession(sess *session.Session, text string, afterTurn bool) {
	t := &m.titles
	ctx, cancel := context.WithTimeout(m.ctx, titleTimeout)
	defer cancel()
	title, err := m.requestTitle(ctx, sess, text, afterTurn)
	t.mu.Lock()
	delete(t.inFlight, sess.ID)
	again := t.again[sess.ID]
	delete(t.again, sess.ID)
	if err == nil && title != "" {
		t.done[sess.ID] = true
		delete(t.prompts, sess.ID)
		delete(t.tries, sess.ID)
		delete(t.sent, sess.ID)
	} else if t.tries[sess.ID] >= titleMaxTries {
		t.done[sess.ID] = true
		delete(t.prompts, sess.ID)
	}
	t.mu.Unlock()
	if again && (err != nil || title == "") {
		m.retryTitle(m.ctx, sess.ID)
	}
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
func (m *AgentsModule) requestTitle(ctx context.Context, sess *session.Session, content string, afterTurn bool) (string, error) {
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
	if afterTurn {
		// After a model call in auto mode Claude Code's side queries
		// carry the dangerous-tool-use beta too (probe 2026-12-17).
		if mode, _, err := m.s.PermissionMode(ctx, sess.ID); err == nil && mode == permissions.ModeAuto {
			req.AutoMode = true
		}
	}
	answer, err := m.s.helperComplete(ctx, sess, req)
	if err != nil {
		return "", err
	}
	return ccprompt.ParseSessionTitle(answer), nil
}

// titleModel is the model of a session's title and name requests: the
// small, fast model; behind a base URL the session's model unless the
// environment names a small one (Claude Code 2.1.354, live 2026-12-23).
func (s *Services) titleModel(ctx context.Context, sess *session.Session, ms agent.ModelSettings) string {
	return s.hookDefaultModel(ctx, sess, ms.Provider, ms.ProviderName, ms.Model)
}

// helperComplete makes one of Claude Code's helper requests (title,
// name) for a session: its provider and titleModel.
func (s *Services) helperComplete(ctx context.Context, sess *session.Session, req providers.Request) (string, error) {
	ms, err := s.modelSettingsNoCache(sess)
	if err != nil {
		return "", err
	}
	ctx = s.WithSessionEnv(ctx, sess)
	req.Model = s.titleModel(ctx, sess, ms)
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
