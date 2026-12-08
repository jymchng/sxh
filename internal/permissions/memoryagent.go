package permissions

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/sxh-io/sxh/internal/tools"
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

// MemoryWriteRule is Claude Code 2.1.337's pre-check of a background
// memory save (kjs): the rule that would refuse a write to file (the
// memory index) without asking anyone — a deny or ask rule on the whole
// Write or Edit tool, else a deny, then an ask rule covering the file
// for an edit. nil when no rule stands in the way.
func (s *Service) MemoryWriteRule(ctx context.Context, sessionID, workspace, file string) (*PolicyRule, error) {
	rs, _, err := s.RuleSetFor(ctx, s.db.SQL(), sessionID, workspace)
	if err != nil {
		return nil, err
	}
	layers := [][]PolicyRule{rs.Settings, rs.Config, rs.Session, rs.Workspace}
	for _, tool := range []string{"Write", "Edit"} {
		for _, eff := range []Effect{Deny, Ask} {
			for _, l := range layers {
				for i := range l {
					r := &l[i]
					if !r.NotInEffect && r.Effect == eff && r.ToolPattern == tool && r.ResourcePattern == "" {
						return r, nil
					}
				}
			}
		}
	}
	real := file
	if d, err := filepath.EvalSymlinks(filepath.Dir(file)); err == nil {
		real = filepath.Join(d, filepath.Base(file))
	}
	for _, eff := range []Effect{Deny, Ask} {
		for _, tool := range []string{"Edit", "Write"} {
			q := Query{Tool: tool, Resource: file, Effects: []string{"write"}, WorkspaceRoot: workspace,
				Path: &tools.PathInfo{Given: file, Abs: file, Real: real, Write: true}}
			for _, l := range layers {
				for i := range l {
					r := &l[i]
					if r.Effect == eff && r.ResourcePattern != "" && ruleMatches(*r, q) {
						return r, nil
					}
				}
			}
		}
	}
	return nil, nil
}

// MemoryWriteRuleNotice is Claude Code's notice of a background save
// a rule refused (wjs): "Claude isn't saving memories to <dir> in the
// background: the deny rule "Edit(...)" (from project local settings)
// blocks those writes. ..."
func MemoryWriteRuleNotice(r *PolicyRule, dir string) string {
	text := r.Text
	if text == "" {
		text = r.ToolPattern
		if r.ResourcePattern != "" {
			text += "(" + r.ResourcePattern + ")"
		}
	}
	source := settingsSourceName(r.Scope)
	switch {
	case r.Source == SourceSession:
		source = "current session"
	case source == "":
		source = "daemon configuration"
	}
	s := fmt.Sprintf("the %s rule %q (from %s)", r.Effect, text, source)
	g := s + " blocks those writes"
	if r.Effect != Deny {
		g = s + " needs your approval for each write, and background saving can't ask"
	}
	return "Claude isn't saving memories to " + dir + " in the background: " + g +
		". Saving resumes once that rule is removed or no longer covers that folder, and may then include what was skipped."
}
