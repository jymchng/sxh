package application

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/sxhhome"
)

// System prompt snapshot (Claude Code's --system-prompt-snapshot): the
// system prompt of the session's first model call is recorded and every
// later call (and every call after a resume or a daemon restart) sends
// the record as is, even when the session's configuration would render
// another text, until the conversation is compacted; the next call then
// records again. As in Claude Code 2.1.339 the snapshot is on by
// default and off in bare mode (reduced_mode "bare"); session config
// system_prompt_snapshot "on" or "off" decides otherwise. The record is
// a file under <data_dir>/system-prompts. Feature
// "system_prompt_snapshot".
//
// What sxh tells the model through a system prompt section that follows
// the session's state, such as the brief mode section, is not frozen: the record keeps the place of each such section and
// every call fills it with the section's current text. (Claude Code
// sends the same information in messages, outside its system prompt.)
// The total tokens line is as in the first call, also after a change of
// the model (2.1.354, live, zhk): only records of older versions have a
// place for it.

// ConfigSystemPromptSnapshot is "on" or "off" ("" = on, off in bare
// mode).
const ConfigSystemPromptSnapshot = "system_prompt_snapshot"

// PromptSnapshotModuleName is the module's name.
const PromptSnapshotModuleName = "prompt_snapshot"

func init() {
	RegisterModule(PromptSnapshotModuleName, func() Module { return &promptSnapshotModule{} })
}

type promptSnapshotModule struct {
	s *Services

	mu sync.Mutex
	// pending holds, per session, the state sections of a call that
	// found no record: the call's prompt is recorded when it succeeds.
	pending map[string][]string
}

// promptRecord is a recorded system prompt. In System and in the block
// texts, the state sections are replaced by their markers.
type promptRecord struct {
	System string        `json:"system"`
	Blocks []recordBlock `json:"blocks,omitempty"`
}

type recordBlock struct {
	Text  string `json:"text"`
	Cache bool   `json:"cache,omitempty"`
	Kind  string `json:"kind,omitempty"`
}

func (*promptSnapshotModule) Name() string                  { return PromptSnapshotModuleName }
func (*promptSnapshotModule) Recover(context.Context) error { return nil }
func (*promptSnapshotModule) Close(context.Context) error   { return nil }

func (m *promptSnapshotModule) Init(s *Services) error {
	m.s = s
	m.pending = map[string][]string{}
	s.RegisterConfigValidator(ConfigSystemPromptSnapshot, func(_ context.Context, c ConfigCheck) error {
		switch c.Value {
		case "", "on", "off":
			return nil
		}
		return fmt.Errorf(`system_prompt_snapshot must be "on" or "off"`)
	})
	s.AddHooks(&agent.Hooks{
		BeforeModelCall: []func(context.Context, *agent.CallState) error{m.beforeModel},
		AfterModelCall:  []func(context.Context, *agent.CallState, *agent.ModelResult){m.afterModel},
	})
	s.OnEvent(event.SessionCompacted, func(_ context.Context, env events.Envelope) {
		m.forget(env.SessionID)
	})
	// The snapshot is on by default, so every session has a record: it
	// goes with the session.
	s.RegisterSessionDeleteObserver(func(_ context.Context, sess *session.Session) {
		m.forget(sess.ID)
		m.mu.Lock()
		delete(m.pending, sess.ID)
		m.mu.Unlock()
	})
	return nil
}

// SystemPromptSnapshotOn reports whether the session records its system
// prompt: Claude Code's default is on, except in bare mode.
func (s *Services) SystemPromptSnapshotOn(ctx context.Context, sess *session.Session) bool {
	switch sess.Config[ConfigSystemPromptSnapshot] {
	case "on":
		return true
	case "off":
		return false
	}
	return s.inheritedConfig(ctx, sess, ConfigReducedMode) != ReducedBare
}

func (m *promptSnapshotModule) path(sessionID string) string {
	return filepath.Join(m.s.cfg.DataDir, "system-prompts", sessionID+".json")
}

// legacyPath is the record of a version that kept the plain text.
func (m *promptSnapshotModule) legacyPath(sessionID string) string {
	return filepath.Join(m.s.cfg.DataDir, "system-prompts", sessionID+".txt")
}

func (m *promptSnapshotModule) forget(sessionID string) {
	_ = os.Remove(m.path(sessionID))
	_ = os.Remove(m.legacyPath(sessionID))
}

func (m *promptSnapshotModule) load(sessionID string) (promptRecord, bool) {
	var rec promptRecord
	if data, err := os.ReadFile(m.path(sessionID)); err == nil {
		if json.Unmarshal(data, &rec) == nil && rec.System != "" {
			return rec, true
		}
		return rec, false
	}
	if data, err := os.ReadFile(m.legacyPath(sessionID)); err == nil && len(data) > 0 {
		return promptRecord{System: string(data)}, true
	}
	return rec, false
}

// stateSections are the texts of the system prompt sections that follow
// the session's state, in a fixed order ("" for a section that is not
// in the prompt now).
func (m *promptSnapshotModule) stateSections(ctx context.Context, info agent.TurnInfo) []string {
	// Slot 0 was the auto mode section, a notice since 2026-12-17.
	builders := []agent.ContextBuilder{nil, m.s.briefContext, nil, nil}
	if tr, ok := m.s.Module(TokenReminderModuleName).(*tokenReminderModule); ok {
		builders[3] = tr.section
	}
	out := make([]string, len(builders))
	for i, b := range builders {
		if b == nil {
			continue
		}
		if text, err := b(ctx, info); err == nil {
			out[i] = strings.TrimRight(text, "\n")
		}
	}
	return out
}

// tokensSection is the slot of the total tokens reminder.
const tokensSection = 3

func stateMarker(i int) string { return "\x00sxh-state-section-" + strconv.Itoa(i) + "\x00" }

// markState replaces each state section of text by its marker.
func markState(text string, sections []string) string {
	for i, sec := range sections {
		if sec != "" && strings.Count(text, sec) == 1 {
			text = strings.Replace(text, sec, stateMarker(i), 1)
		}
	}
	return text
}

// fillState puts the current state sections at their markers; a section
// that is empty now leaves with the blank lines before it. placed
// reports the sections that had a marker.
func fillState(text string, sections []string, placed []bool) string {
	for i, sec := range sections {
		mark := stateMarker(i)
		at := strings.Index(text, mark)
		if at < 0 {
			continue
		}
		placed[i] = true
		if sec != "" {
			text = text[:at] + sec + text[at+len(mark):]
			continue
		}
		left, right := strings.TrimRight(text[:at], "\n"), text[at+len(mark):]
		if left == "" {
			right = strings.TrimLeft(right, "\n")
		}
		text = left + right
	}
	return text
}

// appendState adds a section the record has no place for.
func appendState(text, sec string) string {
	body := strings.TrimRight(text, "\n")
	return body + "\n\n" + sec + text[len(body):]
}

func (m *promptSnapshotModule) beforeModel(ctx context.Context, cs *agent.CallState) error {
	sess, err := m.s.SessionGet(ctx, cs.SessionID)
	if err != nil || m.s.cfg.DataDir == "" || !m.s.SystemPromptSnapshotOn(ctx, sess) {
		return nil
	}
	if cs.ReloadHistory {
		m.forget(cs.SessionID) // compacted just now: record again
	}
	sections := m.stateSections(ctx, cs.TurnInfo)
	rec, ok := m.load(cs.SessionID)
	if !ok {
		m.mu.Lock()
		m.pending[cs.SessionID] = sections[:tokensSection]
		m.mu.Unlock()
		return nil
	}
	placed := make([]bool, len(sections))
	system := fillState(rec.System, sections, placed)
	blocks := make([]providers.SystemBlock, 0, len(rec.Blocks))
	for _, b := range rec.Blocks {
		blocks = append(blocks, providers.SystemBlock{Text: fillState(b.Text, sections, make([]bool, len(sections))), Cache: b.Cache, Kind: b.Kind})
	}
	for i, sec := range sections {
		if sec == "" || placed[i] || i == tokensSection {
			continue
		}
		system = appendState(system, sec)
		if n := len(blocks); n > 0 {
			blocks[n-1].Text = appendState(blocks[n-1].Text, sec)
		}
	}
	cs.Request.System = system
	cs.Request.SystemBlocks = nil
	if len(blocks) > 0 && providers.JoinSystem(blocks) == system {
		cs.Request.SystemBlocks = blocks
	}
	return nil
}

// afterModel records the prompt of the first call that succeeded.
func (m *promptSnapshotModule) afterModel(_ context.Context, cs *agent.CallState, _ *agent.ModelResult) {
	m.mu.Lock()
	sections, ok := m.pending[cs.SessionID]
	delete(m.pending, cs.SessionID)
	m.mu.Unlock()
	if !ok || cs.Request == nil || cs.Request.System == "" {
		return
	}
	rec := promptRecord{System: markState(cs.Request.System, sections)}
	if providers.JoinSystem(cs.Request.SystemBlocks) == cs.Request.System {
		for _, b := range cs.Request.SystemBlocks {
			rec.Blocks = append(rec.Blocks, recordBlock{Text: markState(b.Text, sections), Cache: b.Cache, Kind: b.Kind})
		}
	}
	data, err := json.Marshal(rec)
	if err != nil {
		return
	}
	p := m.path(cs.SessionID)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return
	}
	_ = sxhhome.WriteFileAtomic(p, data, 0o600)
}
