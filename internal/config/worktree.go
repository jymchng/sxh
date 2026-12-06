package config

import "fmt"

// Worktree configures the worktrees the agent creates.
type Worktree struct {
	// BaseRef is where a new worktree branch starts, as Claude Code's
	// worktree.baseRef: "fresh" (default) branches from
	// origin/<default branch>, fetching it when stale, and falls back to
	// HEAD without an origin; "head" branches from the local HEAD.
	BaseRef string `json:"base_ref,omitempty"`
}

func init() { RegisterValidator("worktree", func(c *Config) error { return c.Worktree.validate() }) }

func (w Worktree) validate() error {
	switch w.BaseRef {
	case "", "fresh", "head":
		return nil
	}
	return fmt.Errorf("config: worktree.base_ref %q: want \"fresh\" or \"head\"", w.BaseRef)
}
