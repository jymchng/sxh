package application

import (
	"context"
	"time"

	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/tools/builtin"
)

// EnvEnableChapters is Claude Code's CLAUDE_CODE_ENABLE_CHAPTERS
// (settings "env" or the process environment): a true value offers the
// MarkChapter tool to the main conversation, in the terminal and under
// -p. Off by default. Whether Claude Code offers it to subagents was
// not seen; sxh does not.
const EnvEnableChapters = "CLAUDE_CODE_ENABLE_CHAPTERS"

// chapterTools offers MarkChapter to a session that gets it.
func (s *Services) chapterTools(info builtin.SessionInfo) []tools.Tool {
	if info.SessionID == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	sess, err := s.SessionGet(ctx, info.SessionID)
	if err != nil || sess.Kind == session.KindSubagent || !providers.EnvTruthy(s.sessionLookup(ctx, sess), EnvEnableChapters) {
		return nil
	}
	return []tools.Tool{builtin.NewMarkChapterTool()}
}
