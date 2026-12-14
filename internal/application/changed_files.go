package application

import (
	"context"
	"strings"
	"sync"

	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/tools/builtin"
)

// NoticeChangedFiles carries Claude Code's changed_files attachment
// (edited_text_file): before every model call, the files Claude wrote
// (or showed with `cat`) that changed on disk since, with the new side of
// a diff (builtin.ChangedFileNotes; live 2.1.346, capture
// cc-2.1.346/changed-files). Claude Code builds it after the MCP
// instructions and before the nested memory.
const NoticeChangedFiles = "changed_files"

// changedFilesNotice is the NoticeChangedFiles builder. A file a deny
// rule keeps from Read is not reported (Claude Code checks Read's input
// first).
func (m *workspaceModule) changedFilesNotice(ctx context.Context, info agent.TurnInfo, announced string) (string, string, error) {
	s := m.s
	var once sync.Once
	var ex *tools.Executor
	allowed := func(path string) bool {
		once.Do(func() {
			sess, err := s.repos.Sessions.GetTx(ctx, s.db.SQL(), info.SessionID)
			if err != nil {
				return
			}
			if reg, _, err := s.sessionExecutor(sess, info.TurnID); err == nil {
				ex = tools.NewExecutor(reg, peekGate{s.perms}, s.toolTimeout, s.log, nil)
			}
		})
		return ex != nil && ex.Allowed(ctx, readCall(info.SessionID, info.TurnID, path))
	}
	notes := builtin.ChangedFileNotes(info.SessionID, allowed)
	if len(notes) == 0 {
		return "", announced, nil
	}
	return strings.Join(notes, providers.SystemSeparator), "", nil
}
