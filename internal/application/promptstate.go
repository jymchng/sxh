package application

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/runtime/agent"
)

// The request preview of a session (PERF-DMN-10): the system prompt, the
// tool definitions (RegistryForSession and every tool filter), the user
// context and the mapped history the session's next model call would
// send, and the context estimate session.context derives from it, are
// kept in the session's SessionState and built again only when one of
// their inputs changed. The inputs are summed up in a key (promptKey),
// made of generation counters bumped by their writers and of the
// answers of the inputs that have none yet:
//
//   - the session and trust rows, the approvals and interactions lists
//     (DB.RowsGen), the settings snapshot (settingsModule.gen, bumped by
//     the settings poll, settings.update, trust writes, the
//     ConfigChange hold and its release, a selection dropped);
//   - the session's conversation and every other durable fact of it: the
//     last event and item sequences of the session (one SQL read);
//   - the instruction activations (SessionState.actGen);
//   - the inputs modules register (RegisterPromptInput): the extensions
//     module's workspace snapshot (renewed every snapshotTTL, as the
//     views read it), its held skill, command, agent and style folders,
//     session skills and hooks, plugin agents, and the MCP pool
//     (mcp.Pool.Generation: servers registered, connected, failed,
//     stopped, their tool, prompt and resource lists);
//   - the files read at every request without a cache: CLAUDE.md, rules
//     and imports, the auto-memory index, the git status snapshot and
//     the mods' prompt.context (the user context, read as the preview
//     reads it), and the workflow folders (fingerprinted by the
//     workflow package): fileInputs, the one function to switch to the
//     workspace fact cache's generation (internal/workspace/facts,
//     PERF-DMN-15) once it is there;
//   - the date, and promptGen, which modules bump for in-memory state
//     that has no counter of its own (BumpPromptState).
//
// A session whose mods hook the tool list, the tool descriptions or the
// prompt has no cached preview (a mod's answer may change at any time).
// Edits take effect exactly when they did: a value is used only while
// every input is the one it was built from.
//
// Under "go test" every cached answer is compared with a fresh one
// (verifyPromptState): a difference with an unchanged key means an
// input this key misses, and panics (SXH_PROMPT_STATE_VERIFY=0 turns
// the check off, for benchmarks).

// PromptInput is a module's part of a session's preview key: a string
// that changes whenever what the module contributes to the session's
// request preview may have changed; ok false when the module cannot
// tell now (the preview is then built from scratch).
type PromptInput func(ctx context.Context, sess *session.Session) (key string, ok bool)

// RegisterPromptInput adds a module's preview input (see PromptInput).
func (s *Services) RegisterPromptInput(f PromptInput) {
	if f == nil {
		return
	}
	s.states.mu.Lock()
	s.states.inputs = append(s.states.inputs, f)
	s.states.mu.Unlock()
}

// BumpPromptState records a change of in-memory state that a session's
// request preview reads and that has no generation counter of its own.
func (s *Services) BumpPromptState() { s.states.promptGen.Add(1) }

// promptCounters counts the previews and context reports served from
// SessionState (hits) and built (misses), and the verification
// mismatches (tests).
var promptHits, promptMisses atomic.Int64

// PromptStateCounters returns the preview cache counters since the
// process started: Hits answered from SessionState, Builds made from
// scratch.
func PromptStateCounters() (hits, builds int64) { return promptHits.Load(), promptMisses.Load() }

// promptKey sums up every input of a session's request preview (see
// above); ok is false when one of them cannot be told.
func (s *Services) promptKey(ctx context.Context, sess *session.Session) (string, bool) {
	if sess == nil || s.modsHookPrompt(ctx, sess.ID) {
		return "", false
	}
	h := sha256.New()
	var buf [8]byte
	num := func(v uint64) {
		binary.LittleEndian.PutUint64(buf[:], v)
		h.Write(buf[:])
	}
	str := func(v string) {
		num(uint64(len(v)))
		h.Write([]byte(v))
	}
	g := s.stateGen()
	num(g.rows)
	num(g.settings)
	num(s.states.promptGen.Load())
	st := s.sessionState(sess.ID)
	st.mu.Lock()
	num(st.actGen)
	st.mu.Unlock()
	var evt, itm int64
	if err := s.db.SQL().QueryRowContext(ctx, `SELECT
		COALESCE((SELECT last FROM sequences WHERE scope = ?), 0),
		COALESCE((SELECT last FROM sequences WHERE scope = ?), 0)`,
		"evt:"+sess.ID, "itm:"+sess.ID).Scan(&evt, &itm); err != nil {
		return "", false
	}
	num(uint64(evt))
	num(uint64(itm))
	str(time.Now().Format(time.DateOnly))
	// The daemon's environment (variables such as
	// CLAUDE_AUTOCOMPACT_PCT_OVERRIDE are read at every report).
	for _, kv := range os.Environ() {
		str(kv)
	}
	s.states.mu.Lock()
	inputs := slices.Clone(s.states.inputs)
	s.states.mu.Unlock()
	for _, in := range inputs {
		k, ok := in(ctx, sess)
		if !ok {
			return "", false
		}
		str(k)
	}
	files, ok := s.fileInputs(ctx, sess)
	if !ok {
		return "", false
	}
	str(files)
	return hex.EncodeToString(h.Sum(nil)), true
}

// fileInputs is the part of the preview key that comes from files read
// at every request (CLAUDE.md and rules, the auto-memory index, the git
// status, the workflow folders): today their answers themselves, as the
// preview reads them. This is the seam for the workspace fact cache
// (PERF-DMN-15): its generation will stand for all of them.
func (s *Services) fileInputs(ctx context.Context, sess *session.Session) (string, bool) {
	ms, err := s.modelSettings(sess)
	if err != nil {
		return "", false
	}
	info := agent.TurnInfo{
		SessionID: sess.ID, TurnID: sess.CurrentTurnID, WorkspacePath: sess.WorkspacePath,
		ProviderName: ms.ProviderName, Model: ms.Model,
	}
	user, err := s.loopHooks().UserContextOf(ctx, info)
	if err != nil {
		return "", false
	}
	h := sha256.New()
	for _, u := range user {
		fmt.Fprintf(h, "%d:%s", len(u), u)
	}
	if named, bundled, ok := s.WorkflowExtras(ctx, sess.ID); ok {
		fmt.Fprintf(h, "workflows %t\n", bundled)
		for _, w := range named {
			fmt.Fprintf(h, "%q %q %q %q %q %d %t %d\n", w.Source, w.Name, w.FilePath, w.Description, w.WhenToUse, len(w.Script), w.DisableModelInvocation, len(w.Phases))
			for _, p := range w.Phases {
				fmt.Fprintf(h, "%+v\n", p)
			}
			h.Write([]byte(w.Script))
		}
	}
	if a := s.Agents(); a != nil && sess.WorkspacePath != "" {
		fmt.Fprintf(h, "trusted %t", a.trusted(ctx, s.ConfigRoot(ctx, sess.ID, sess.WorkspacePath)))
	}
	return hex.EncodeToString(h.Sum(nil)), true
}

// modsHookPrompt reports whether the session's mods may change its
// request preview at any time (tool list, offer, description, prompt
// sections, context or composition hooks, or tools of their own): any
// session with a mod loaded.
func (s *Services) modsHookPrompt(ctx context.Context, sessionID string) bool {
	r, _ := s.modRoot(ctx, sessionID, false)
	if r == nil || r.h == nil {
		return false
	}
	return len(r.h.Mods()) > 0
}

// promptEntry is a session's cached preview or context report.
type promptEntry struct {
	key     string
	preview *agent.Preview
	report  any
}

// cachedPreview returns the session's preview built under key.
func (st *SessionState) cachedPreview(key string) *agent.Preview {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.prompt == nil || st.prompt.key != key || st.prompt.preview == nil {
		return nil
	}
	return st.prompt.preview
}

func (st *SessionState) storePreview(key string, p *agent.Preview) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.prompt == nil || st.prompt.key != key {
		st.prompt = &promptEntry{key: key}
	}
	st.prompt.preview = p
}

// CachedReport returns the context report (session.context) stored for
// a session under key, if any (history module, PERF-DMN-10).
func (s *Services) CachedReport(sessionID, key string) any {
	st := s.existingState(sessionID)
	if st == nil || key == "" {
		return nil
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.prompt == nil || st.prompt.key != key {
		return nil
	}
	return st.prompt.report
}

// StoreReport keeps a session's context report under key.
func (s *Services) StoreReport(sessionID, key string, rep any) {
	if key == "" {
		return
	}
	st := s.sessionState(sessionID)
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.prompt == nil || st.prompt.key != key {
		st.prompt = &promptEntry{key: key}
	}
	st.prompt.report = rep
}

// PromptKey returns the key of a session's request preview inputs ("",
// false when the preview cannot be kept): the history module keys its
// context report with it.
func (s *Services) PromptKey(ctx context.Context, sessionID string) (string, bool) {
	sess, err := s.SessionGet(ctx, sessionID)
	if err != nil {
		return "", false
	}
	return s.promptKey(ctx, sess)
}

// VerifyPromptState reports whether cached previews and reports are
// compared with fresh ones (tests).
func VerifyPromptState() bool {
	return testing.Testing() && os.Getenv("SXH_PROMPT_STATE_VERIFY") != "0"
}

// PromptStateMismatch reports a cached answer that differs from a fresh
// one built under the same key: an input the key misses (tests only).
func PromptStateMismatch(what, sessionID string, cached, fresh any) {
	a, _ := json.Marshal(cached)
	b, _ := json.Marshal(fresh)
	panic(fmt.Sprintf("prompt state (PERF-DMN-10): the cached %s of session %s differs from a fresh one under the same inputs: an input of the key is missing\ncached %s\nfresh  %s", what, sessionID, a, b))
}

// previewView is what a preview's equality compares.
func previewView(p *agent.Preview) any {
	if p == nil {
		return nil
	}
	return struct {
		ProviderName, Model, Effort string
		System                      string
		SystemParts                 []agent.SystemPart
		SystemBlocks                any
		Cache                       any
		Tools                       any
		Messages                    any
		Items                       int
	}{p.ProviderName, p.Model, p.Effort, p.System, p.SystemParts, p.SystemBlocks, p.Cache, p.Tools, p.Messages, len(p.Items)}
}

// SamePreview reports whether two previews send the same request.
func SamePreview(a, b *agent.Preview) bool {
	x, _ := json.Marshal(previewView(a))
	y, _ := json.Marshal(previewView(b))
	return string(x) == string(y)
}

// clonePreview returns a copy whose slices a caller may append to.
func clonePreview(p *agent.Preview) *agent.Preview {
	cp := *p
	cp.SystemParts = slices.Clip(p.SystemParts)
	cp.SystemBlocks = slices.Clip(p.SystemBlocks)
	cp.Tools = slices.Clip(p.Tools)
	cp.Messages = slices.Clip(p.Messages)
	cp.Items = slices.Clip(p.Items)
	return &cp
}

type noPromptCacheKey struct{}

// WithoutPromptCache returns ctx asking for previews built from scratch
// (the verification of a cached context report).
func WithoutPromptCache(ctx context.Context) context.Context {
	return context.WithValue(ctx, noPromptCacheKey{}, true)
}

func noPromptCache(ctx context.Context) bool { return ctx.Value(noPromptCacheKey{}) != nil }

// WithPreviewScope returns ctx carrying one call scope of the session
// (PERF-DMN-11): the reads of a context report share its session row
// and settings snapshot.
func WithPreviewScope(ctx context.Context, sessionID string) context.Context {
	return withLocalScope(ctx, sessionID)
}
