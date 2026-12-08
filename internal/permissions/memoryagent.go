package permissions

import (
	"path/filepath"
	"strings"
)

// The memory agent (Claude Code 2.1.337's auto-dream fork): besides the
// memory directory's file tools, it may delete .md files of the memory
// directory with a plain rm (no flags but -f, no globs, absolute paths,
// not in a protected subdirectory such as .git or agents) without being
// asked; the application's gate refuses everything else it may not do.

// MemoryAgentDirFunc returns the memory directory of a memory-agent
// session ("" for any other session).
type MemoryAgentDirFunc func(sessionID string) string

// SetMemoryAgentDir installs the memory-agent lookup.
func (s *Service) SetMemoryAgentDir(fn MemoryAgentDirFunc) {
	s.planMu.Lock()
	defer s.planMu.Unlock()
	s.memoryAgentDir = fn
}

func (s *Service) memoryAgentDirOf(sessionID string) string {
	s.planMu.RLock()
	defer s.planMu.RUnlock()
	if s.memoryAgentDir == nil || sessionID == "" {
		return ""
	}
	return s.memoryAgentDir(sessionID)
}

// MemoryMarkdown reports whether p is a .md file inside dir, outside its
// protected subdirectories (Claude Code's BEt and pR).
func MemoryMarkdown(p, dir string) bool {
	if !filepath.IsAbs(p) || !strings.HasSuffix(p, ".md") || dir == "" {
		return false
	}
	rel, err := filepath.Rel(filepath.Clean(dir), filepath.Clean(p))
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") || strings.Contains(rel, ":") {
		return false
	}
	first := strings.SplitN(filepath.ToSlash(rel), "/", 2)[0]
	return !(strings.Contains(rel, "/") && (first == ".git" || first == "agents"))
}

// MemoryAgentRemoval reports whether a shell command is a plain rm of
// memory .md files (Claude Code's Ro).
func MemoryAgentRemoval(cmd, dir string) bool {
	if strings.ContainsAny(cmd, ";|&<>$`'\"\\\n(){}*?[") {
		return false
	}
	argv := strings.Fields(cmd)
	if len(argv) < 2 || argv[0] != "rm" {
		return false
	}
	n, flags := 0, true
	for _, a := range argv[1:] {
		if flags {
			if a == "--" {
				flags = false
				continue
			}
			if strings.HasPrefix(a, "-") {
				if a == "-f" || a == "--force" {
					continue
				}
				return false
			}
		}
		if !MemoryMarkdown(a, dir) {
			return false
		}
		n++
	}
	return n > 0
}
