package application

// turn.step: a model request of a turn, raised through the mods'
// hooks as a stream. The engine's response streams as chunks (text,
// thinking, tool, input, stop); what leaves the outermost hook is what
// the loop records and shows.

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/sxh-io/sxh/internal/settings"
	"strings"

	"github.com/sxh-io/sxh/internal/mods/events"
	"github.com/sxh-io/sxh/internal/mods/host"
	"github.com/sxh-io/sxh/internal/providers"
)

// modsStepProvider wraps a turn's provider for one model call.
type modsStepProvider struct {
	providers.Provider
	h            *host.Host
	turnID       string
	index        int
	agentID      string
	resolveModel func(ctx context.Context, model string) string
	// lockedEffort: managed lockedEffortLevel fixes the effort; the
	// frame has none and a hook cannot change it (Claude Code 2.1.341).
	lockedEffort bool
}

func (p *modsStepProvider) CreateResponse(ctx context.Context, req providers.Request) (providers.Stream, error) {
	effort := req.Effort
	if p.lockedEffort {
		effort = ""
	}
	e := events.TurnStep(p.turnID, p.index, req.Model, effort, len(req.Messages), p.agentID)
	st, err := p.h.DispatchStream(ctx, host.Event{Name: "turn.step", Input: e, AgentID: p.agentID,
		CoreStream: func(ctx context.Context, e2 host.Value) (host.Stream, error) {
			r2 := req
			if m, _ := fieldString(e2, "model"); m != "" && m != req.Model {
				r2.Model = p.resolveModel(ctx, m)
			}
			if ef, ok := fieldString(e2, "effort"); ok && !p.lockedEffort {
				r2.Effort = ef
			}
			inner, err := p.Provider.CreateResponse(ctx, r2)
			if err != nil {
				return nil, err
			}
			return &providerChunks{s: inner, turnID: p.turnID, index: p.index}, nil
		}})
	if err != nil {
		return nil, err
	}
	return &chunkStream{st: st}, nil
}

func fieldString(v host.Value, k string) (string, bool) {
	m, ok := v.(interface{ Get(string) (any, bool) })
	if !ok {
		return "", false
	}
	x, ok := m.Get(k)
	s, isStr := x.(string)
	return s, ok && isStr
}

// providerChunks turns a provider stream into turn.step chunks.
type providerChunks struct {
	s         providers.Stream
	turnID    string
	index     int
	queue     []host.Value
	block     int
	lastKind  string
	announced map[string]int
	answer    strings.Builder
	msg       *providers.Message
	usage     *events.Usage
	ended     bool
}

func (c *providerChunks) blockFor(kind string) int {
	if c.lastKind != kind {
		if c.lastKind != "" {
			c.block++
		}
		c.lastKind = kind
	}
	return c.block
}

func (c *providerChunks) Next(ctx context.Context) (host.Value, bool, error) {
	for len(c.queue) == 0 {
		if c.ended {
			return c.result(), true, nil
		}
		ev, err := c.s.Next(ctx)
		if err != nil {
			if errors.Is(err, providers.ErrStreamClosed) {
				c.ended = true
				continue
			}
			return nil, false, err
		}
		switch ev.Kind {
		case providers.EventDelta:
			c.answer.WriteString(ev.Delta)
			c.queue = append(c.queue, events.TextChunk(c.blockFor("text"), ev.Delta))
		case providers.EventReasoningDelta:
			c.queue = append(c.queue, events.ThinkingChunk(c.blockFor("thinking"), ev.Delta))
		case providers.EventToolUseStart:
			if c.announced == nil {
				c.announced = map[string]int{}
			}
			if _, ok := c.announced[ev.CallID]; ev.CallID == "" || ok {
				continue
			}
			c.lastKind = ""
			i := c.blockFor("tool:" + ev.CallID)
			c.announced[ev.CallID] = i
			c.queue = append(c.queue, events.ToolChunk(i, ev.CallID, ev.ToolName))
		case providers.EventMessageComplete:
			if ev.Message != nil {
				m := *ev.Message
				c.msg = &m
				for _, u := range m.ToolUses() {
					i, ok := c.announced[u.CallID]
					if !ok {
						c.lastKind = ""
						i = c.blockFor("tool:" + u.CallID)
						if c.announced == nil {
							c.announced = map[string]int{}
						}
						c.announced[u.CallID] = i
						c.queue = append(c.queue, events.ToolChunk(i, u.CallID, u.Name))
					}
					in := string(u.Input)
					if in == "" {
						in = "{}"
					}
					c.queue = append(c.queue, events.InputChunk(i, in))
				}
			}
			if ev.Usage != nil {
				model := ""
				u := modsUsageOf(ev.Usage, model)
				c.usage = &u
			}
			stop := ""
			if c.msg != nil {
				stop = c.msg.StopReason
			}
			c.queue = append(c.queue, events.StopChunk(stop, c.usage))
		case providers.EventError:
			return nil, false, ev.Err
		}
	}
	v := c.queue[0]
	c.queue = c.queue[1:]
	return v, false, nil
}

func (c *providerChunks) result() host.Value {
	var uses []events.StepToolUse
	stop := ""
	if c.msg != nil {
		stop = c.msg.StopReason
		for _, u := range c.msg.ToolUses() {
			var in any
			_ = json.Unmarshal(u.Input, &in)
			uses = append(uses, events.StepToolUse{ID: u.CallID, Name: u.Name, Input: in})
		}
	}
	return events.TurnStepResult(c.turnID, c.index, c.answer.String(), uses, stop, c.usage)
}

func (c *providerChunks) Close() { _ = c.s.Close() }

// chunkStream turns the chunks that leave the chain back into a
// provider stream.
type chunkStream struct {
	st      host.Stream
	text    strings.Builder
	tools   []*providers.ToolUseBlock
	byIndex map[int]*providers.ToolUseBlock
	inputs  map[int]*strings.Builder
	stop    string
	usage   *events.Usage
	done    bool
}

func (s *chunkStream) Next(ctx context.Context) (providers.StreamEvent, error) {
	for {
		if s.done {
			return providers.StreamEvent{}, providers.ErrStreamClosed
		}
		v, done, err := s.st.Next(ctx)
		if err != nil {
			return providers.StreamEvent{Kind: providers.EventError, Err: err}, nil
		}
		if done {
			s.done = true
			if s.stop == "" {
				s.stop = stringField(v, "stopReason")
			}
			return providers.StreamEvent{Kind: providers.EventMessageComplete, Message: s.message(), Usage: s.providerUsage()}, nil
		}
		c, ok := events.ReadChunk(v)
		if !ok {
			continue
		}
		switch c.Kind {
		case "text":
			s.text.WriteString(c.Text)
			return providers.StreamEvent{Kind: providers.EventDelta, Delta: c.Text}, nil
		case "thinking":
			return providers.StreamEvent{Kind: providers.EventReasoningDelta, Delta: c.Text}, nil
		case "tool":
			b := &providers.ToolUseBlock{CallID: c.ID, Name: c.Name}
			if s.byIndex == nil {
				s.byIndex, s.inputs = map[int]*providers.ToolUseBlock{}, map[int]*strings.Builder{}
			}
			s.byIndex[c.Index] = b
			s.inputs[c.Index] = &strings.Builder{}
			s.tools = append(s.tools, b)
			return providers.StreamEvent{Kind: providers.EventToolUseStart, CallID: c.ID, ToolName: c.Name}, nil
		case "input":
			if in := s.inputs[c.Index]; in != nil {
				in.WriteString(c.JSON)
			}
		case "stop":
			s.stop = c.Stop
			if c.Usage != nil {
				u := *c.Usage
				s.usage = &u
			}
		}
	}
}

func stringField(v host.Value, k string) string {
	x, _ := fieldString(v, k)
	return x
}

func (s *chunkStream) message() *providers.Message {
	m := &providers.Message{Role: providers.RoleAssistant, StopReason: s.stop}
	if t := s.text.String(); t != "" {
		m.Blocks = append(m.Blocks, providers.TextBlock{Text: t})
	}
	for i, b := range s.tools {
		_ = i
		blk := *b
		for idx, x := range s.byIndex {
			if x == b {
				raw := s.inputs[idx].String()
				if raw != "" && json.Valid([]byte(raw)) {
					blk.Input = json.RawMessage(raw)
				}
			}
		}
		if blk.Input == nil {
			blk.Input = json.RawMessage(`{}`)
		}
		m.Blocks = append(m.Blocks, blk)
	}
	return m
}

func (s *chunkStream) providerUsage() *providers.Usage {
	if s.usage == nil {
		return nil
	}
	u := s.usage
	return &providers.Usage{InputTokens: u.Input, OutputTokens: u.Output, CacheReadTokens: u.CacheRead,
		CacheWriteTokens: u.CacheWrite, CacheWrite1hTokens: u.Write1h}
}

func (s *chunkStream) Close() error {
	s.st.Close()
	return nil
}

// effortLocked reports a session whose effort the managed
// lockedEffortLevel setting fixes.
func (s *Services) effortLocked(ctx context.Context, sessionID string) bool {
	m := s.settingsMod()
	sess, err := s.SessionGet(ctx, sessionID)
	if m == nil || err != nil {
		return false
	}
	v, scope := m.sessionSnapshot(ctx, sess.ID, sess.WorkspacePath).String("lockedEffortLevel")
	return v != "" && scope == settings.ScopeManaged
}
