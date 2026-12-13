package application

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

// The scripts of the PreToolUse and PermissionRequest hooks (Claude
// Code 2.1.346: auto mode checks the model's edits to them;
// permissions/hookscripts.go). The settings' hooks are read here; hooks
// that come from elsewhere (plugins, skills) are added by their owner
// through SetAutoHookScripts.

// hookScriptEvents are the events whose hooks decide what may run.
var hookScriptEvents = []string{"PreToolUse", "PermissionRequest"}

// AutoHookScriptsFunc lists further hook script files of a session
// (absolute paths).
type AutoHookScriptsFunc func(ctx context.Context, sessionID string) []string

var autoHookScripts struct {
	sync.RWMutex
	byServices map[*Services]AutoHookScriptsFunc
}

// SetAutoHookScripts registers the source of the hook scripts that are
// not in the settings (the extensions module: plugin and skill hooks).
func (s *Services) SetAutoHookScripts(f AutoHookScriptsFunc) {
	autoHookScripts.Lock()
	defer autoHookScripts.Unlock()
	if autoHookScripts.byServices == nil {
		autoHookScripts.byServices = map[*Services]AutoHookScriptsFunc{}
	}
	if f == nil {
		delete(autoHookScripts.byServices, s)
		return
	}
	autoHookScripts.byServices[s] = f
}

func (s *Services) extraHookScripts(ctx context.Context, sessionID string) []string {
	autoHookScripts.RLock()
	f := autoHookScripts.byServices[s]
	autoHookScripts.RUnlock()
	if f == nil {
		return nil
	}
	return f(ctx, sessionID)
}

// settingsHookScripts returns the files the command hooks of the given
// settings "hooks" value name for the events in hookScriptEvents:
// every word of a command (and every args entry) that, with
// $CLAUDE_PROJECT_DIR, $SXH_PROJECT_DIR, ~ and $HOME replaced and a
// relative path read from the project, is an existing regular file
// outside the system's program folders. Sorted, each once.
func settingsHookScripts(hooksValue any, project, home string) []string {
	byEvent, _ := hooksValue.(map[string]any)
	if len(byEvent) == 0 {
		return nil
	}
	seen := map[string]bool{}
	word := func(w string) {
		w = strings.NewReplacer(`"`, "", "'", "").Replace(w)
		for _, v := range []string{"CLAUDE_PROJECT_DIR", "SXH_PROJECT_DIR"} {
			w = strings.ReplaceAll(strings.ReplaceAll(w, "${"+v+"}", project), "$"+v, project)
		}
		if home != "" {
			w = strings.ReplaceAll(strings.ReplaceAll(w, "${HOME}", home), "$HOME", home)
			if w == "~" || strings.HasPrefix(w, "~/") {
				w = home + w[1:]
			}
		}
		if w == "" || strings.ContainsAny(w, "$`*?") {
			return
		}
		if !filepath.IsAbs(w) {
			if project == "" || !strings.ContainsRune(w, '/') && !strings.ContainsRune(w, '.') {
				return
			}
			w = filepath.Join(project, w)
		}
		w = filepath.Clean(w)
		for _, sys := range []string{"/usr/", "/bin/", "/sbin/", "/opt/", "/nix/", "/System/", "/Library/"} {
			if strings.HasPrefix(w, sys) {
				return
			}
		}
		if fi, err := os.Stat(w); err != nil || !fi.Mode().IsRegular() {
			return
		}
		seen[w] = true
		if real, err := filepath.EvalSymlinks(w); err == nil && real != w {
			seen[real] = true
		}
	}
	for _, ev := range hookScriptEvents {
		groups, _ := byEvent[ev].([]any)
		for _, g := range groups {
			group, _ := g.(map[string]any)
			list, _ := group["hooks"].([]any)
			for _, h := range list {
				hook, _ := h.(map[string]any)
				if t, _ := hook["type"].(string); t != "" && t != "command" {
					continue
				}
				if c, _ := hook["command"].(string); c != "" {
					for _, w := range strings.FieldsFunc(c, func(r rune) bool {
						return r == ' ' || r == '\t' || r == '\n' || r == ';' || r == '|' || r == '&' || r == '(' || r == ')' || r == '<' || r == '>' || r == '='
					}) {
						word(w)
					}
				}
				args, _ := hook["args"].([]any)
				for _, a := range args {
					if s, ok := a.(string); ok {
						word(s)
					}
				}
			}
		}
	}
	out := make([]string, 0, len(seen))
	for p := range seen {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}
