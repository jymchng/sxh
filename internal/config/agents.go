package config

import "fmt"

// Defaults of the agents area (applied when the field is 0).
const (
	DefaultAgentsMaxDepth        = 1
	DefaultAgentsMaxParallel     = 8
	DefaultAgentsMessageQueueCap = 50
	DefaultAgentsMessageHopLimit = 20
)

// Depth returns the effective task nesting limit (0 = subagents off).
func (a Agents) Depth() int {
	switch {
	case a.MaxDepth < 0:
		return 0
	case a.MaxDepth == 0:
		return DefaultAgentsMaxDepth
	}
	return a.MaxDepth
}

// Parallel returns the effective limit of running children per tree.
func (a Agents) Parallel() int {
	if a.MaxParallel <= 0 {
		return DefaultAgentsMaxParallel
	}
	return a.MaxParallel
}

// QueueCap returns the effective per-recipient message queue cap.
func (a Agents) QueueCap() int {
	if a.MessageQueueCap <= 0 {
		return DefaultAgentsMessageQueueCap
	}
	return a.MessageQueueCap
}

// HopLimit returns the effective agent-to-agent message hop limit.
func (a Agents) HopLimit() int {
	if a.MessageHopLimit <= 0 {
		return DefaultAgentsMessageHopLimit
	}
	return a.MessageHopLimit
}

func init() {
	RegisterValidator("agents", func(c *Config) error {
		a := c.Agents
		if a.MaxDepth > 8 {
			return fmt.Errorf("max_depth must be at most 8")
		}
		if a.MaxParallel < 0 || a.MaxParallel > 256 {
			return fmt.Errorf("max_parallel must be between 0 and 256")
		}
		if a.MessageQueueCap < 0 || a.MessageQueueCap > 10000 {
			return fmt.Errorf("message_queue_cap must be between 0 and 10000")
		}
		if a.MessageHopLimit < 0 || a.MessageHopLimit > 1000 {
			return fmt.Errorf("message_hop_limit must be between 0 and 1000")
		}
		return nil
	})
}
