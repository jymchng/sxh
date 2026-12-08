package workflow

import (
	"context"
	"errors"
	"sync"
)

// MaxUserRetries is how many times one agent() call may be restarted
// (Claude Code's Bs: the stall and user-retry budget).
const MaxUserRetries = 5

// Abort reasons of one agent (Claude Code's AbortController reasons).
var (
	errUserSkip  = errors.New("user-skip")
	errUserRetry = errors.New("user-retry")
)

// Control lets the host skip or restart one running agent of a run
// (Claude Code's Wvt and ixn, the /workflows dialog's x and r on an
// agent). The zero value is ready; pass it in Options.Control.
type Control struct {
	mu     sync.Mutex
	agents map[string]context.CancelCauseFunc // by agent id
}

func (c *Control) add(agentID string, cancel context.CancelCauseFunc) {
	if c == nil || agentID == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.agents == nil {
		c.agents = map[string]context.CancelCauseFunc{}
	}
	c.agents[agentID] = cancel
}

func (c *Control) remove(agentID string) {
	if c == nil || agentID == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.agents, agentID)
}

func (c *Control) abort(agentID string, cause error) bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	cancel := c.agents[agentID]
	delete(c.agents, agentID)
	c.mu.Unlock()
	if cancel == nil {
		return false
	}
	cancel(cause)
	return true
}

// SkipAgent stops a running agent: its agent() call returns null and
// the run goes on (journal "failed": a resume runs it again). false
// when the agent is not running.
func (c *Control) SkipAgent(agentID string) bool { return c.abort(agentID, errUserSkip) }

// RetryAgent stops a running agent and starts its agent() call again
// (attempt + 1, reason "user-retry"); after MaxUserRetries restarts the
// call fails. false when the agent is not running.
func (c *Control) RetryAgent(agentID string) bool { return c.abort(agentID, errUserRetry) }

// Running lists the agents that can be skipped or restarted.
func (c *Control) Running() []string {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]string, 0, len(c.agents))
	for id := range c.agents {
		out = append(out, id)
	}
	return out
}
