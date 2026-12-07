package application

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/sxh-io/sxh/internal/domain/session"
)

// Claude Code's --project-config-root and --instruction-dirs (feature
// "project_config_flags"):
//
//   - project_config_root: the directory whose project configuration
//     the session reads (settings, instruction files, commands, skills,
//     hooks, plugins, .mcp.json) in place of its workspace. Tools still
//     work in the workspace.
//   - instruction_dirs: a JSON array of more directories whose
//     instruction files load as project files.
//
// A subagent uses its nearest ancestor's values.
const (
	ConfigProjectConfigRoot = "project_config_root"
	ConfigInstructionDirs   = "instruction_dirs"
)

// registerConfigRoot registers the validators; changed runs on every
// accepted check (the settings module drops its cached selections).
func (s *Services) registerConfigRoot(changed func()) {
	s.RegisterConfigValidator(ConfigProjectConfigRoot, func(_ context.Context, c ConfigCheck) error {
		changed()
		if c.Value == "" {
			return nil
		}
		return absDir(c.Value)
	})
	s.RegisterConfigValidator(ConfigInstructionDirs, func(_ context.Context, c ConfigCheck) error {
		if c.Value == "" {
			return nil
		}
		dirs, err := ParseInstructionDirs(c.Value)
		if err != nil {
			return err
		}
		for _, d := range dirs {
			if err := absDir(d); err != nil {
				return err
			}
		}
		return nil
	})
}

func absDir(d string) error {
	if !filepath.IsAbs(d) {
		return fmt.Errorf("%q is not an absolute path", d)
	}
	if st, err := os.Stat(d); err != nil || !st.IsDir() {
		return fmt.Errorf("%s is not a directory", d)
	}
	return nil
}

// ParseInstructionDirs reads an instruction_dirs value: a JSON array of
// paths.
func ParseInstructionDirs(v string) ([]string, error) {
	var dirs []string
	if err := json.Unmarshal([]byte(strings.TrimSpace(v)), &dirs); err != nil {
		return nil, fmt.Errorf("instruction_dirs must be a JSON array of directories: %v", err)
	}
	return dirs, nil
}

// inheritedConfig is the session's value of key, else its nearest
// ancestor's.
func (s *Services) inheritedConfig(ctx context.Context, sess *session.Session, key string) string {
	for depth := 0; sess != nil && depth < 16; depth++ {
		if v := sess.Config[key]; v != "" {
			return v
		}
		if sess.ParentSessionID == "" {
			return ""
		}
		parent, err := s.repos.Sessions.GetTx(ctx, s.db.SQL(), sess.ParentSessionID)
		if err != nil {
			return ""
		}
		sess = parent
	}
	return ""
}

// ConfigRoot is the directory a session reads its project configuration
// from: its project_config_root, else its workspace.
func (s *Services) ConfigRoot(ctx context.Context, sessionID, workspace string) string {
	if sessionID == "" {
		return workspace
	}
	sess, err := s.repos.Sessions.GetTx(ctx, s.db.SQL(), sessionID)
	if err != nil {
		return workspace
	}
	if root := s.inheritedConfig(ctx, sess, ConfigProjectConfigRoot); root != "" {
		return root
	}
	return workspace
}
