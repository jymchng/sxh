package application

import (
	"context"
	"path/filepath"

	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/envx"
	"github.com/sxh-io/sxh/internal/settings"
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
//
// Claude Code does not take the variable from a settings file's "env"
// (it is in its list of names a settings file may not set, Mcl). A
// session's environment in sxh is the daemon's own plus the "env" of
// the session's settings, so sxh takes it from the user, profile, flag
// and managed settings and from the daemon's environment, and not from
// the project's own files (project and local settings): a checked-out
// repository must not be able to send a session's transcripts and
// memory into another project's folder.
const envProjectDirName = "CLAUDE_CODE_PROJECT_DIR_NAME"

// projectEnvLabels are the settings layers a repository controls.
var projectEnvLabels = map[string]bool{
	string(settings.ScopeProject): true, string(settings.ScopeLocal): true,
	"claude-project": true, "claude-local": true,
}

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
	_, from := e.Overlay()
	for _, n := range append([]string{envProjectDirName}, envx.Names(envProjectDirName)...) {
		if projectEnvLabels[from[n]] {
			return ""
		}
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

// NamedToolResultsDir is the folder of a session's saved tool output:
// <project folder>/<session>/tool-results, the project folder named by
// the session's environment when it names one.
func (s *Services) NamedToolResultsDir(ctx context.Context, sess *session.Session) string {
	home := sxhhome.For(s.cfg.DataDir)
	return filepath.Join(home.ProjectNamed(sess.WorkspacePath, s.ProjectDirName(ctx, sess)), sess.ID, sxhhome.ToolResultsDir)
}
