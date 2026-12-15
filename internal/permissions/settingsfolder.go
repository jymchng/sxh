package permissions

import (
	"path/filepath"
	"strings"
)

// SettingsFolderName is sxh's settings folder in a project and in the
// home directory (Claude Code's .claude).
const SettingsFolderName = ".sxh"

// settingsFolderOf returns the settings folder a file edit is in: the
// project's (<workspace>/.sxh) or the home's (~/.sxh, home true). "" for
// any other call, and for a path one of whose spellings (as written,
// where links land) is outside the folder.
func settingsFolderOf(q Query) (folder string, home bool) {
	if !isFileEditTool(q.Tool) {
		return "", false
	}
	paths := pathSpellings(q)
	if len(paths) == 0 {
		if p := absResource(q.WorkspaceRoot, q.Resource); p != "" {
			paths = []string{p}
		}
	}
	if len(paths) == 0 {
		return "", false
	}
	for _, c := range []struct {
		root string
		home bool
	}{{q.WorkspaceRoot, false}, {q.Home, true}} {
		if c.root == "" {
			continue
		}
		dir := filepath.ToSlash(filepath.Join(c.root, SettingsFolderName))
		all := true
		for _, p := range paths {
			p = filepath.ToSlash(filepath.Clean(p))
			all = all && strings.HasPrefix(p, dir+"/")
		}
		if all {
			return dir, c.home
		}
	}
	return "", false
}

// settingsFolderRule is the session rule of the settings-folder answer.
func settingsFolderRule(folder string) *RuleSpec {
	return &RuleSpec{ToolPattern: "Edit", ResourcePattern: EscapeGlob(folder) + "/*"}
}

// settingsFolderGrant finds, among the session's rules, the one a
// settings-folder answer left for the folder this edit is in. It covers
// every edit tool, as Claude Code's Edit(/.claude/**) does.
func settingsFolderGrant(session []PolicyRule, q Query) *PolicyRule {
	folder, _ := settingsFolderOf(q)
	// Claude Code 2.1.346 applies the session's edit rules outside plan
	// mode only (`d$`).
	if folder == "" || q.Mode == ModePlan {
		return nil
	}
	want := settingsFolderRule(folder)
	for i := range session {
		r := &session[i]
		if r.Effect == Allow && !r.NotInEffect && r.Match == "" && r.ToolPattern == want.ToolPattern && r.ResourcePattern == want.ResourcePattern {
			return r
		}
	}
	return nil
}
