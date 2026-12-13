package application

import (
	"context"
	"path/filepath"

	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/sxhhome"
)

// envProjectDirName names the folder of a project under projects/
// (transcripts, session side files, the project's memory) in place of
// the name made from the project path. Claude Code 2.1.337 (Kat, hO)
// honours it only when CLAUDE_CONFIG_DIR is set, and only a value of 1
// to 64 letters, digits, "_" or "-" that is not a Windows device name;
// 2.1.346 still has the variable. sxh reads it from each session's own
// environment (owner decision OWN-039), since one sxh-daemon serves
// every project, and asks for SXH_CONFIG_DIR or CLAUDE_CONFIG_DIR there.
const envProjectDirName = "CLAUDE_CODE_PROJECT_DIR_NAME"

// ProjectDirName returns the folder name a session's environment gives
// its project, or "" when it gives none (or an invalid one). A subagent
// takes the name of the session it works for.
func (s *Services) ProjectDirName(ctx context.Context, sess *session.Session) string {
	if sess == nil {
		return ""
	}
	for i := 0; i < 32 && sess.Kind == session.KindSubagent && sess.ParentSessionID != ""; i++ {
		p, err := s.SessionGet(ctx, sess.ParentSessionID)
		if err != nil {
			break
		}
		sess = p
	}
	e := s.SessionNetEnv(ctx, sess)
	if e == nil || e.Lookup() == nil {
		return ""
	}
	lookup := e.Lookup()
	set := func(name string) bool { v, ok := lookup(name); return ok && v != "" }
	if !set("SXH_CONFIG_DIR") && !set("CLAUDE_CONFIG_DIR") {
		return ""
	}
	v, _ := lookup(envProjectDirName)
	return sxhhome.ProjectDirName(v)
}

// namedProjectMemoryDir is the memory folder of a session whose
// environment names its project folder ("" when it does not).
func (s *Services) namedProjectMemoryDir(ctx context.Context, sessionID string) string {
	if sessionID == "" {
		return ""
	}
	sess, err := s.SessionGet(ctx, sessionID)
	if err != nil {
		return ""
	}
	name := s.ProjectDirName(ctx, sess)
	if name == "" {
		return ""
	}
	return filepath.Join(s.cfg.DataDir, sxhhome.ProjectsDir, name, sxhhome.MemoryDir)
}
