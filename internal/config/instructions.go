package config

import "fmt"

// Instructions configures instruction-file loading (AGENTS.md, CLAUDE.md,
// rules) and the user directory shared with output styles.
type Instructions struct {
	// Disabled loads no instruction files.
	Disabled bool `json:"disabled"`
	// ReadClaudeUser also reads <claude_user_dir>/CLAUDE.md.
	ReadClaudeUser bool `json:"read_claude_user"`
	// UserDir holds the user's AGENTS.md and output-styles/ ("" =
	// $XDG_CONFIG_HOME/sxh, normally ~/.config/sxh).
	UserDir string `json:"user_dir"`
	// ClaudeUserDir holds the user's CLAUDE.md ("" = ~/.claude).
	ClaudeUserDir string `json:"claude_user_dir"`
	// MaxFileBytes caps one instruction file (0 = 64 KiB).
	MaxFileBytes int `json:"max_file_bytes"`
	// MaxTotalBytes caps the whole instruction bundle (0 = 256 KiB).
	MaxTotalBytes int `json:"max_total_bytes"`
}

// Memory configures the daemon-managed memory files.
type Memory struct {
	// Disabled removes the memory tool and the memory prompt section and
	// makes the memory.* methods answer "unavailable".
	Disabled bool `json:"disabled"`
}

func init() {
	RegisterValidator("instructions", func(c *Config) error {
		i := c.Instructions
		if i.MaxFileBytes < 0 || i.MaxTotalBytes < 0 {
			return fmt.Errorf("max_file_bytes and max_total_bytes must not be negative")
		}
		if i.MaxFileBytes > 4<<20 || i.MaxTotalBytes > 16<<20 {
			return fmt.Errorf("max_file_bytes is limited to 4 MiB and max_total_bytes to 16 MiB")
		}
		return nil
	})
}
