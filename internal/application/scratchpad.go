package application

import (
	"context"
	"path/filepath"
	"strings"

	"github.com/sxh-io/sxh/internal/netx"
)

// EnvScratchpadDir is Claude Code's CLAUDE_CODE_SCRATCHPAD_DIR (also
// SXH_SCRATCHPAD_DIR): the session's scratchpad directory.
const EnvScratchpadDir = "CLAUDE_CODE_SCRATCHPAD_DIR"

// ScratchpadDir is the session's scratchpad directory, as Claude Code
// fills a hook input's scratchpad_dir: the directory
// CLAUDE_CODE_SCRATCHPAD_DIR names in the session's environment (an
// absolute path), "" when the session has none. Claude Code gives a
// session a scratchpad only behind a feature switch (its captures with
// an API key have none, scratchpad_dir null); sxh has no scratchpad of
// its own, so only the variable gives one.
func (s *Services) ScratchpadDir(ctx context.Context, sessionID string) string {
	v, ok := netx.Aliased(s.SessionEnvLookup(ctx, sessionID))(EnvScratchpadDir)
	v = strings.TrimSpace(v)
	if !ok || v == "" || !filepath.IsAbs(v) {
		return ""
	}
	return filepath.Clean(v)
}
