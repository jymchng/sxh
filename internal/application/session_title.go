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
// agents.auto_name false turns it off.

import (
	"context"
	"encoding/json"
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
	// complete replaces the model call (tests).
	complete func(ctx context.Context, sessionID string, req providers.Request) (string, error)
}

type titleText struct {
	text string
	left int
}

// SetTitleForTest replaces the title request's model call.
func (m *AgentsModule) SetTitleForTest(fn func(ctx context.Context, sessionID string, req providers.Request) (string, error)) {
	m.titles.mu.Lock()
	m.titles.complete = fn
	m.titles.mu.Unlock()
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
	if kind != session.KindPrimary || session.Named(sess.Metadata) || sess.Metadata[session.MetaHubHolder] != "" || sess.Metadata[session.MetaShellJob] != "" {
		t.mu.Lock()
		t.done[env.SessionID] = true
		t.mu.Unlock()
		return
	}
	tr, err := m.s.repos.Turns.GetTx(ctx, m.s.db.SQL(), p.TurnID)
	if err != nil {
		return
	}
	if src := tr.Metadata["source"]; src != "" && src != "user" {
		return
	}
	prose := titleProse(tr.Input)
	if prose == "" {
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
	req := providers.Request{
		System:       ccprompt.SessionTitleSystem,
		Messages:     []providers.Message{{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.TextBlock{Text: ccprompt.SessionTitleUser(content, lang)}}}},
		OutputSchema: json.RawMessage(ccprompt.SessionTitleSchema),
		Thinking:     providers.ThinkingDisabled,
	}
	m.titles.mu.Lock()
	fn := m.titles.complete
	m.titles.mu.Unlock()
	if fn != nil {
		answer, err := fn(ctx, sess.ID, req)
		if err != nil {
			return "", err
		}
		return ccprompt.ParseSessionTitle(answer), nil
	}
	ms, err := m.s.modelSettingsNoCache(sess)
	if err != nil {
		return "", err
	}
	ctx = m.s.WithSessionEnv(ctx, sess)
	req.Model = m.s.smallFastModel(ctx, ms.Provider, ms.ProviderName, ms.Model)
	answer, err := completeText(ctx, ms.Provider, req)
	if err != nil {
		return "", err
	}
	return ccprompt.ParseSessionTitle(answer), nil
}
