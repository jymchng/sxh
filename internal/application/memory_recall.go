package application

import (
	"context"
	"encoding/json"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/memory"
	"github.com/sxh-io/sxh/internal/netx"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/tools/builtin"
)

// Memory recall (Claude Code 2.1.337's relevant-memory sidecar: HEa,
// wYt, KKi, JVi). When a regular prompt of more than one word starts a
// turn of a main session, a selector call (Claude Code's Sonnet, with
// structured output) picks up to five memory files that clearly help;
// it runs beside the turn and never delays it. Once it has answered,
// the picked files (their first 200 lines within 4096 bytes) join the
// conversation at the next tool-round boundary, each in a system
// reminder headed by "Memory: <path>:" (with the age sentence for an old
// one). A file the session has read, or that was recalled before, is not
// recalled again; a session recalls at most 61440 bytes. A turn that
// ends before the selector answered recalls nothing.
//
// Claude Code turns recall on with a server flag (tengu_moth_copse,
// false without Anthropic's servers), together with not loading the
// MEMORY.md index. sxh has no such server: recall is on when
// SXH_MEMORY_RECALL is true in the session's environment, and the index
// is then left out of the instructions as in Claude Code.

// ContextSourceRecall is the context item source of a recalled memory.
const ContextSourceRecall = "relevant_memories"

// envMemoryRecall turns memory recall on.
const envMemoryRecall = "SXH_MEMORY_RECALL"

// recallTimeout bounds the selector call.
const recallTimeout = 60 * time.Second

// firstPartySonnet is Claude Code's default Sonnet (the selector model).
const firstPartySonnet = "claude-sonnet-4-6"

// recallState is a session's recall state.
type recallState struct {
	mu sync.Mutex
	// manifest is the list the selector was shown; history its earlier
	// questions and answers (Claude Code keeps them so the selector's
	// prompt stays cached and it does not pick a file twice).
	manifest string
	history  []providers.Message
	surfaced map[string]bool
	bytes    int
	run      *recallRun
}

// recallRun is the selector call of one turn.
type recallRun struct {
	turnID string
	done   chan struct{}
	picked []memory.Candidate
	cancel context.CancelFunc
	used   bool
}

// memoryRecallOn reports whether a session recalls memories.
func (s *Services) memoryRecallOn(ctx context.Context, sess *session.Session) bool {
	if s.cfg.Memory.Disabled || sess.Kind == session.KindSubagent || sess.Metadata[MetaAutoDream] != "" {
		return false
	}
	if !providers.EnvTruthy(s.sessionLookup(ctx, sess), envMemoryRecall) {
		return false
	}
	return s.autoMemoryEnabled(ctx, sess.ID, sess.WorkspacePath)
}

func (m *workspaceModule) recallOf(sessionID string) *recallState {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.recalls == nil {
		m.recalls = map[string]*recallState{}
	}
	st := m.recalls[sessionID]
	if st == nil {
		st = &recallState{surfaced: map[string]bool{}}
		m.recalls[sessionID] = st
	}
	return st
}

// recallModel is the selector's model: for an anthropic provider
// ANTHROPIC_DEFAULT_SONNET_MODEL, else Claude Code's Sonnet on the
// Anthropic API itself; otherwise the session's model.
func (s *Services) recallModel(ctx context.Context, prov providers.Provider, provName, model string) string {
	if providerKind(prov) != "anthropic" {
		return model
	}
	lookup := netx.LookupFor(ctx)
	if v, ok := lookup("SXH_ANTHROPIC_DEFAULT_SONNET_MODEL"); ok && strings.TrimSpace(v) != "" {
		return strings.TrimSpace(v)
	}
	if pc, ok := s.cfg.Providers.Registry[provName]; ok {
		base := strings.TrimSpace(pc.BaseURLFrom(lookup))
		if base == "" {
			return firstPartySonnet
		}
		if u, err := url.Parse(base); err == nil && strings.EqualFold(u.Hostname(), "api.anthropic.com") {
			return firstPartySonnet
		}
	}
	return model
}

// promptOf is the text of the prompt that started the call's turn: the
// last user message without its system reminders.
func promptOf(req *providers.Request) string {
	if req == nil {
		return ""
	}
	for i := len(req.Messages) - 1; i >= 0; i-- {
		if req.Messages[i].Role != providers.RoleUser {
			continue
		}
		var parts []string
		for _, b := range req.Messages[i].Blocks {
			if t, ok := b.(providers.TextBlock); ok && !strings.HasPrefix(strings.TrimSpace(t.Text), "<system-reminder>") {
				parts = append(parts, t.Text)
			}
		}
		return strings.TrimSpace(strings.Join(parts, "\n"))
	}
	return ""
}

// recallBoundary is the AtToolRoundBoundary hook of memory recall.
func (m *workspaceModule) recallBoundary(ctx context.Context, cs *agent.CallState) ([]providers.Message, error) {
	s := m.s
	sess, err := s.SessionGet(ctx, cs.SessionID)
	if err != nil || !s.memoryRecallOn(ctx, sess) {
		return nil, nil
	}
	st := m.recallOf(cs.SessionID)
	if cs.Iteration == 1 {
		m.startRecall(ctx, sess, st, cs)
		return nil, nil
	}
	st.mu.Lock()
	run := st.run
	if run == nil || run.turnID != cs.TurnID || run.used {
		st.mu.Unlock()
		return nil, nil
	}
	select {
	case <-run.done:
	default:
		st.mu.Unlock()
		return nil, nil // not answered yet: a later boundary takes it
	}
	run.used = true
	picked := run.picked
	st.mu.Unlock()

	var texts []string
	now := time.Now()
	for _, c := range picked {
		real := c.Path
		if r, err := filepath.EvalSymlinks(real); err == nil {
			real = r
		}
		st.mu.Lock()
		skip := st.surfaced[c.Path] || st.bytes >= memory.RecallSessionBytes
		st.mu.Unlock()
		if skip || builtin.FileWasRead(cs.SessionID, real) {
			continue
		}
		content, ok := memory.RecallText(c.Path)
		if !ok {
			continue
		}
		intro := ""
		if len(texts) == 0 {
			intro = memory.RecallIntro
		}
		texts = append(texts, "<system-reminder>\n"+intro+memory.RecallHeader(c.Path, c.Mtime, now)+"\n\n"+content+"\n</system-reminder>")
		st.mu.Lock()
		st.surfaced[c.Path] = true
		st.bytes += len(content)
		st.mu.Unlock()
	}
	if len(texts) == 0 {
		return nil, nil
	}
	// One item for the recall (the transcript shows "Recalled N
	// memories"); the model reads a reminder per memory.
	text := strings.Join(texts, "\n")
	item, err := conversation.NewContext(cs.SessionID, cs.TurnID, text, ContextSourceRecall)
	if err != nil {
		return nil, err
	}
	if _, err := s.events.Commit(ctx, cs.SessionID, func(tx *sqlTx) error {
		return s.repos.Items.AppendTx(ctx, tx, item)
	}, evm(event.MessageCreated, map[string]any{"item_id": item.ID, "turn_id": cs.TurnID, "type": string(item.Type)})); err != nil {
		return nil, err
	}
	return []providers.Message{{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.TextBlock{Text: text}}}}, nil
}

// startRecall starts the selector call of a turn, beside it.
func (m *workspaceModule) startRecall(ctx context.Context, sess *session.Session, st *recallState, cs *agent.CallState) {
	s := m.s
	tr, err := s.TurnLookup(ctx, cs.TurnID)
	if err != nil || tr.Kind() != turn.KindAgent {
		return
	}
	if src := tr.Metadata[turn.MetaSource]; src != "" && src != SourceUser {
		return
	}
	prompt := promptOf(cs.Request)
	if prompt == "" || !strings.ContainsAny(prompt, " \t\n\r") {
		return
	}
	dir := m.storeForSession(ctx, sess.ID, sess.WorkspacePath).Root(memory.ScopeProject)
	if dir == "" {
		return
	}
	st.mu.Lock()
	if st.run != nil && st.run.cancel != nil {
		st.run.cancel() // an earlier turn's call nobody took
	}
	if st.bytes >= memory.RecallSessionBytes {
		st.run = nil
		st.mu.Unlock()
		return
	}
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), recallTimeout)
	run := &recallRun{turnID: cs.TurnID, done: make(chan struct{}), cancel: cancel}
	st.run = run
	st.mu.Unlock()

	go func() {
		defer close(run.done)
		defer cancel()
		cands := memory.RecallCandidates(dir)
		st.mu.Lock()
		fresh := false
		for _, c := range cands {
			if !st.surfaced[c.Path] {
				fresh = true
			}
		}
		manifest := memory.RecallManifest(cands)
		if manifest != st.manifest {
			st.manifest, st.history = manifest, nil
		}
		history := append([]providers.Message(nil), st.history...)
		st.mu.Unlock()
		if !fresh {
			return
		}
		ms, err := s.modelSettingsNoCache(sess)
		if err != nil {
			return
		}
		rctx := s.WithSessionEnv(rctx, sess)
		user := func(text string) providers.Message {
			return providers.Message{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.TextBlock{Text: text}}}
		}
		query := memory.RecallQuery(prompt)
		msgs := append([]providers.Message{user(manifest)}, history...)
		msgs = append(msgs, user(query))
		answer, err := completeText(rctx, ms.Provider, providers.Request{
			Model:        s.recallModel(rctx, ms.Provider, ms.ProviderName, ms.Model),
			System:       memory.RecallSelectorSystem,
			Messages:     msgs,
			MaxTokens:    memory.RecallSelectorMaxTokens,
			OutputSchema: json.RawMessage(memory.RecallSelectorSchema),
			Thinking:     providers.ThinkingDisabled,
			Interactive:  !ms.Headless,
			Metadata:     s.RequestMetadata(sess),
		})
		if err != nil {
			s.log.Warn("memory recall: selector", "session", sess.ID, "error", err.Error())
			return
		}
		var sel struct {
			Selected []string `json:"selected_memories"`
		}
		if json.Unmarshal([]byte(jsonObject(answer)), &sel) != nil {
			return
		}
		byName := map[string]memory.Candidate{}
		for _, c := range cands {
			byName[c.Filename] = c
		}
		st.mu.Lock()
		defer st.mu.Unlock()
		if st.manifest == manifest {
			st.history = append(st.history, user(query), providers.Message{Role: providers.RoleAssistant, Blocks: []providers.ContentBlock{providers.TextBlock{Text: answer}}})
		}
		for _, name := range sel.Selected {
			// The selector may repeat the "[type] " tag of the list.
			c, ok := byName[name]
			if !ok {
				if i := strings.Index(name, "] "); strings.HasPrefix(name, "[") && i > 0 {
					c, ok = byName[strings.TrimSpace(name[i+2:])]
				}
			}
			if ok && !st.surfaced[c.Path] && len(run.picked) < memory.RecallMaxPicks {
				run.picked = append(run.picked, c)
			}
		}
	}()
}

// jsonObject is the JSON object of a model's answer (code fences and
// text around it left out).
func jsonObject(answer string) string {
	i, j := strings.Index(answer, "{"), strings.LastIndex(answer, "}")
	if i < 0 || j < i {
		return answer
	}
	return answer[i : j+1]
}
