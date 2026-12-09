package config

import "fmt"

// History configures the history area (BE-B): automatic compaction,
// context accounting, file pre-image snapshots and live tool-output
// tails. Zero values select the defaults (see the Effective* methods).
type History struct {
	// AutoCompact enables automatic compaction (default true). Sessions
	// can override it with the session config key auto_compact.
	AutoCompact *bool `json:"auto_compact,omitempty"`
	// AutoCompactRatio is the share of the context window at which a
	// model call triggers automatic compaction (default 0.9).
	AutoCompactRatio float64 `json:"auto_compact_ratio,omitempty"`
	// DefaultContextWindow is used for models without a configured
	// context_window (default 1000000 tokens: Claude Code 2.1.337 gives an
	// unknown model a 1M window).
	DefaultContextWindow int64 `json:"default_context_window,omitempty"`
	// SummaryMaxTokens bounds the compaction summary (0 = provider
	// default).
	SummaryMaxTokens int `json:"summary_max_tokens,omitempty"`
	// SnapshotMaxFileBytes caps one file pre-image (default 8 MiB).
	SnapshotMaxFileBytes int64 `json:"snapshot_max_file_bytes,omitempty"`
	// SnapshotRetention is the number of checkpoints kept per session:
	// the file pre-images of the newest N turns (default 100, Claude
	// Code's limit; those of older turns are dropped and their files can
	// no longer be restored).
	SnapshotRetention int `json:"snapshot_retention,omitempty"`
	// TailBytes and TailCalls bound the in-memory live output tails
	// (defaults 64 KiB per call, 256 calls).
	TailBytes int `json:"tail_bytes,omitempty"`
	TailCalls int `json:"tail_calls,omitempty"`
}

// History defaults.
const (
	DefaultAutoCompactRatio     = 0.9
	DefaultContextWindow        = 1000000
	DefaultSnapshotMaxFileBytes = 8 << 20
	// DefaultSnapshotRetention is Claude Code's rewind limit: 100
	// checkpoints per session (one per prompt).
	DefaultSnapshotRetention = 100
)

// AutoCompactEnabled reports the daemon-wide automatic compaction switch.
func (h History) AutoCompactEnabled() bool { return h.AutoCompact == nil || *h.AutoCompact }

// EffectiveRatio returns the automatic compaction ratio.
func (h History) EffectiveRatio() float64 {
	if h.AutoCompactRatio > 0 {
		return h.AutoCompactRatio
	}
	return DefaultAutoCompactRatio
}

// EffectiveContextWindow returns the fallback context window.
func (h History) EffectiveContextWindow() int64 {
	if h.DefaultContextWindow > 0 {
		return h.DefaultContextWindow
	}
	return DefaultContextWindow
}

// EffectiveSnapshotMaxFileBytes returns the pre-image cap.
func (h History) EffectiveSnapshotMaxFileBytes() int64 {
	if h.SnapshotMaxFileBytes > 0 {
		return h.SnapshotMaxFileBytes
	}
	return DefaultSnapshotMaxFileBytes
}

// EffectiveSnapshotRetention returns the checkpoints kept per session.
func (h History) EffectiveSnapshotRetention() int {
	if h.SnapshotRetention > 0 {
		return h.SnapshotRetention
	}
	return DefaultSnapshotRetention
}

func init() {
	RegisterValidator("history", func(c *Config) error {
		h := c.History
		if h.AutoCompactRatio < 0 || h.AutoCompactRatio > 1 {
			return fmt.Errorf("config: history.auto_compact_ratio must be within (0, 1]")
		}
		if h.DefaultContextWindow < 0 || h.SummaryMaxTokens < 0 || h.SnapshotMaxFileBytes < 0 ||
			h.SnapshotRetention < 0 || h.TailBytes < 0 || h.TailCalls < 0 {
			return fmt.Errorf("config: history limits must not be negative")
		}
		return nil
	})
}
