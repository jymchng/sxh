package config

import (
	"fmt"
	"time"
)

// Defaults of the agents area (applied when the field is 0).
const (
	// Claude Code 2.1.337: three levels below the main session
	// (CLAUDE_CODE_MAX_SUBAGENT_SPAWN_DEPTH); owner decision 2026-12-09,
	// question 13. Running subagents (CLAUDE_CODE_MAX_CONCURRENT_SUBAGENTS):
	// 64 since Claude Code 2.1.349, 32 on a machine with 4 GB of memory
	// or less (D349-44; DefaultParallel).
	DefaultAgentsMaxDepth        = 3
	DefaultAgentsMaxParallel     = 64
	DefaultAgentsMaxParallelLow  = 32
	DefaultAgentsMessageQueueCap = 50
	DefaultAgentsMessageHopLimit = 20
	DefaultAgentsMessageMaxBytes = 64 << 10
	DefaultAgentsMessageBurst    = 20
	DefaultAgentsMessageDedupe   = 30 * time.Second
	DefaultAgentsMessageTTL      = 7 * 24 * time.Hour
	DefaultAgentsIdleNoticeTTL   = 12 * time.Hour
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
		return DefaultParallel()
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

// MaxBytes returns the effective text cap of one message.
func (a Agents) MaxBytes() int {
	if a.MessageMaxBytes <= 0 {
		return DefaultAgentsMessageMaxBytes
	}
	return a.MessageMaxBytes
}

// Burst returns the messages one sender may store for one recipient per
// minute (0 = no limit).
func (a Agents) Burst() int {
	switch {
	case a.MessageBurst < 0:
		return 0
	case a.MessageBurst == 0:
		return DefaultAgentsMessageBurst
	}
	return a.MessageBurst
}

// DedupeWindow returns the duplicate-suppression window (0 = off).
func (a Agents) DedupeWindow() time.Duration {
	switch {
	case a.MessageDedupeSeconds < 0:
		return 0
	case a.MessageDedupeSeconds == 0:
		return DefaultAgentsMessageDedupe
	}
	return time.Duration(a.MessageDedupeSeconds) * time.Second
}

// MessageTTL returns how long an undelivered message waits before it
// expires (0 = never).
// AutoNameOn reports whether sessions get a generated title
// (agents.auto_name, default true).
func (a Agents) AutoNameOn() bool { return a.AutoName == nil || *a.AutoName }

// JobStateDetailOn reports whether the model writes the detail of a
// background session's state.json (agents.job_state_detail, default
// true).
func (a Agents) JobStateDetailOn() bool { return a.JobStateDetail == nil || *a.JobStateDetail }

// DefaultAgentsStallAfter is the default of agents.stall_after_seconds.
const DefaultAgentsStallAfter = 120 * time.Second

// StallAfter is the effective stall threshold (0 = stall detection off).
func (a Agents) StallAfter() time.Duration {
	switch {
	case a.StallAfterSeconds < 0:
		return 0
	case a.StallAfterSeconds == 0:
		return DefaultAgentsStallAfter
	}
	return time.Duration(a.StallAfterSeconds) * time.Second
}

// IdleNoticeTTL is how long a notify_when_idle request waits for its
// session to go idle (Claude Code: 12 hours).
func (a Agents) IdleNoticeTTL() time.Duration {
	if a.IdleNoticeTTLSeconds <= 0 {
		return DefaultAgentsIdleNoticeTTL
	}
	return time.Duration(a.IdleNoticeTTLSeconds) * time.Second
}

func (a Agents) MessageTTL() time.Duration {
	switch {
	case a.MessageTTLSeconds < 0:
		return 0
	case a.MessageTTLSeconds == 0:
		return DefaultAgentsMessageTTL
	}
	return time.Duration(a.MessageTTLSeconds) * time.Second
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
		if a.MessageMaxBytes < 0 || a.MessageMaxBytes > 16<<20 {
			return fmt.Errorf("message_max_bytes must be between 0 and 16777216")
		}
		if a.MessageBurst > 100000 {
			return fmt.Errorf("message_burst must be at most 100000")
		}
		return nil
	})
}

// lowMemory is Claude Code 2.1.349's threshold for the smaller default
// of running subagents.
const lowMemory = 4 << 30

// memoryTotal reads the machine's memory (tests replace it).
var memoryTotal = systemMemory

// DefaultParallel is the default limit of running subagents: 64, or 32
// with 4 GB of memory or less (Claude Code 2.1.349, D349-44).
func DefaultParallel() int {
	if m := memoryTotal(); m > 0 && m <= lowMemory {
		return DefaultAgentsMaxParallelLow
	}
	return DefaultAgentsMaxParallel
}
