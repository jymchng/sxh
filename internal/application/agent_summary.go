package application

// Progress labels of background subagents, as Claude Code 2.1.337 writes
// them (agent_summary): every 30 seconds while a background child runs,
// once its conversation has three messages and has changed since the
// last label, the child's last request is sent again (same system
// prompt, tools and model, so its prompt cache serves it) with Claude
// Code's question appended ("Describe your most recent action in 3-5
// words ..."), and the one-line answer becomes the child's label: the
// subagent.summary event to the parent and the overview's summary,
// which the rows show in place of the description. A reply that calls a
// tool, or is not one line of at most 100 characters, is dropped.
// CLAUDE_CODE_DISABLE_AGENT_PROGRESS_SUMMARIES turns it off.

import (
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/ccprompt"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/envx"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
)

// agentSummaryEvery is Claude Code's Pd: the time between labels.
var agentSummaryEvery = 30 * time.Second

// SetAgentSummaryEveryForTest changes the time between labels.
func SetAgentSummaryEveryForTest(d time.Duration) func() {
	old := agentSummaryEvery
	agentSummaryEvery = d
	return func() { agentSummaryEvery = old }
}

// agentSummaries is the labelling state, by child session.
type agentSummaries struct {
	mu   sync.Mutex
	runs map[string]*summaryRun
}

type summaryRun struct {
	prov providers.Provider
	req  providers.Request // the child's last request
	// done: the label was asked for this many messages.
	done     int
	label    string
	stop     chan struct{}
	inFlight bool
}

// summariesOff is CLAUDE_CODE_DISABLE_AGENT_PROGRESS_SUMMARIES.
func summariesOff() bool {
	v, ok := envx.Lookup("CLAUDE_CODE_DISABLE_AGENT_PROGRESS_SUMMARIES")
	return ok && v != "" && v != "0" && !strings.EqualFold(v, "false")
}

// summaryAfterCall records a background child's request and starts its
// labels.
func (m *AgentsModule) summaryAfterCall(ctx context.Context, cs *agent.CallState, _ *agent.ModelResult) {
	if summariesOff() || cs.Request == nil {
		return
	}
	sess, err := m.s.SessionGet(ctx, cs.SessionID)
	if err != nil || sess.Kind != session.KindSubagent {
		return
	}
	run, err := m.runs.GetRunTx(ctx, m.s.db.SQL(), cs.SessionID)
	if err != nil || run == nil || !run.Background || run.Status != sqlite.RunRunning {
		return
	}
	req := *cs.Request
	req.Messages = append([]providers.Message(nil), cs.Request.Messages...)
	t := &m.summaries
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.runs == nil {
		t.runs = map[string]*summaryRun{}
	}
	r := t.runs[cs.SessionID]
	if r == nil {
		if !m.track() {
			return // the daemon is closing
		}
		r = &summaryRun{stop: make(chan struct{})}
		t.runs[cs.SessionID] = r
		go m.summaryLoop(cs.SessionID, r)
	}
	r.prov, r.req = cs.Provider, req
}

// summaryLoop labels a child every agentSummaryEvery until its run ends.
func (m *AgentsModule) summaryLoop(id string, r *summaryRun) {
	defer m.wg.Done()
	tick := time.NewTicker(agentSummaryEvery)
	defer tick.Stop()
	for {
		select {
		case <-m.ctx.Done():
			return
		case <-r.stop:
			return
		case <-tick.C:
		}
		run, err := m.runs.GetRunTx(m.ctx, m.s.db.SQL(), id)
		if err != nil || run == nil || run.Status != sqlite.RunRunning || !run.Background {
			m.endSummaries(id)
			return
		}
		m.summarize(id, r)
	}
}

// endSummaries stops a child's labels.
func (m *AgentsModule) endSummaries(id string) {
	t := &m.summaries
	t.mu.Lock()
	if r := t.runs[id]; r != nil {
		delete(t.runs, id)
		select {
		case <-r.stop:
		default:
			close(r.stop)
		}
	}
	t.mu.Unlock()
}

// summary is a child's current label ("" when none).
func (m *AgentsModule) summary(id string) string {
	t := &m.summaries
	t.mu.Lock()
	defer t.mu.Unlock()
	if r := t.runs[id]; r != nil {
		return r.label
	}
	return ""
}

// summarize asks for one label.
func (m *AgentsModule) summarize(id string, r *summaryRun) {
	t := &m.summaries
	t.mu.Lock()
	n := len(r.req.Messages)
	if r.inFlight || r.prov == nil || n < 3 || n == r.done {
		t.mu.Unlock()
		return
	}
	r.inFlight, r.done = true, n
	req, prov, prev := r.req, r.prov, r.label
	t.mu.Unlock()
	defer func() {
		t.mu.Lock()
		r.inFlight = false
		t.mu.Unlock()
	}()

	q := providers.TextBlock{Text: ccprompt.AgentSummaryPrompt(prev)}
	// The question joins the last user message; after tool results it is
	// a user message of its own, which the Anthropic API joins to them as
	// Claude Code sends it.
	msgs := append([]providers.Message(nil), req.Messages...)
	if last := msgs[len(msgs)-1]; last.Role == providers.RoleUser {
		last.Blocks = append(append([]providers.ContentBlock(nil), last.Blocks...), q)
		msgs[len(msgs)-1] = last
	} else {
		msgs = append(msgs, providers.Message{Role: providers.RoleUser, Blocks: []providers.ContentBlock{q}})
	}
	req.Messages = msgs
	ctx, cancel := context.WithTimeout(m.ctx, 2*time.Minute)
	defer cancel()
	reply, err := replyWithoutTools(ctx, prov, req)
	if err != nil {
		if ctx.Err() == nil {
			m.s.log.Debug("agents: progress label", "session", id, "error", err.Error())
		}
		return
	}
	label := ccprompt.AgentSummaryLabel(reply)
	if label == "" {
		return
	}
	t.mu.Lock()
	if t.runs[id] != r {
		t.mu.Unlock()
		return
	}
	r.label = label
	t.mu.Unlock()
	if parent := m.subagentParent(m.ctx, id); parent != "" {
		m.s.events.Ephemeral(m.ctx, parent, event.SubagentSummary, map[string]any{"child_session_id": id, "summary": label})
	}
}

// errToolCall: the reply called a tool.
var errToolCall = errors.New("the reply called a tool")

// replyWithoutTools is the text of a reply, or errToolCall as soon as it
// starts a tool call (Claude Code aborts the request then).
func replyWithoutTools(ctx context.Context, prov providers.Provider, req providers.Request) (string, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stream, err := prov.CreateResponse(ctx, req)
	if err != nil {
		return "", err
	}
	defer stream.Close()
	var text strings.Builder
	for {
		ev, err := stream.Next(ctx)
		if errors.Is(err, providers.ErrStreamClosed) || errors.Is(err, io.EOF) {
			return text.String(), nil
		}
		if err != nil {
			return "", err
		}
		switch ev.Kind {
		case providers.EventToolUseStart:
			return "", errToolCall
		case providers.EventDelta:
			text.WriteString(ev.Delta)
		case providers.EventMessageComplete:
			if ev.Message != nil {
				if len(ev.Message.ToolUses()) > 0 {
					return "", errToolCall
				}
				return ev.Message.Text(), nil
			}
			return text.String(), nil
		case providers.EventError:
			return "", ev.Err
		}
	}
}
