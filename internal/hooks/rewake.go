package hooks

import (
	"encoding/json"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

// The wake-up of an asyncRewake hook that exited with code 2, as Claude
// Code 2.1.337 builds it (f4t; the names are unchanged in 2.1.341):
//
//   - the model's text is "<prefix> <output>", where the prefix is the
//     hook's rewakeMessage, else `Stop hook blocking error from command
//     "<hook name>":`; the summary the user sees is the rewakeSummary an
//     official plugin's hook printed in its JSON output, else the hook's
//     rewakeSummary, else "Stop hook feedback";
//   - a hook whose command only failed to open its own script (a broken
//     installation) is reported once, in other words (BrokenScript);
//   - hooks that wake the model again and again are held after
//     CLAUDE_CODE_STOP_HOOK_BLOCK_CAP wakes (WakeLimiter).

// Default texts of a wake-up.
const (
	RewakeSummaryDefault = "Stop hook feedback"
	// RewakeHeldSuffix follows the summary of a wake-up that started no
	// turn.
	RewakeHeldSuffix = " (started no turn: hook wake limit reached)"
)

// RewakePrefix is the default prefix of the model's text.
func RewakePrefix(hookName string) string {
	return `Stop hook blocking error from command "` + hookName + `":`
}

// rewakeSummaryMax bounds a summary a hook printed (Claude Code's KYi).
const rewakeSummaryMax = 300

// CleanRewakeSummary is Claude Code's E4t: one line, at most 300
// characters.
func CleanRewakeSummary(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > rewakeSummaryMax {
		s = string(r[:rewakeSummaryMax])
	}
	return s
}

// officialMarketplaces are the marketplace names Claude Code 2.1.337
// keeps for Anthropic's own plugins (Y8t): only a hook of a plugin from
// one of them may set the summary of its wake-up in its output.
var officialMarketplaces = map[string]bool{
	"claude-code-marketplace": true, "claude-code-plugins": true, "claude-plugins-official": true,
	"anthropic-marketplace": true, "anthropic-plugins": true, "agent-skills": true,
	"anthropic-agent-skills": true, "life-sciences": true, "knowledge-work-plugins": true,
	"claude-for-legal": true, "claude-for-financial-services": true, "financial-services-plugins": true,
	"first-party-plugins": true, "claude-tag-plugins": true,
}

// OfficialMarketplace reports whether name is one of Claude Code's own
// marketplaces.
func OfficialMarketplace(name string) bool {
	return name != "" && officialMarketplaces[strings.ToLower(name)]
}

// OutputRewakeSummary is the rewakeSummary of the first JSON line a
// plugin hook printed ("" when none): the line must be an object and
// not an {"async": …} answer.
func OutputRewakeSummary(stdout string) string {
	for _, line := range strings.Split(stdout, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var doc map[string]json.RawMessage
		if json.Unmarshal([]byte(line), &doc) != nil {
			continue
		}
		if _, async := doc["async"]; async {
			continue
		}
		var s string
		if json.Unmarshal(doc["rewakeSummary"], &s) == nil && strings.TrimSpace(s) != "" {
			return CleanRewakeSummary(s)
		}
		return ""
	}
	return ""
}

// ScriptPath is a script file a command hook names. CutFrom is set when
// the path is what a shell made of a longer, unquoted path with a space
// in it (the hook's command passes CutFrom without quotes).
type ScriptPath struct {
	Path    string
	CutFrom string
}

var (
	scriptExtRE = regexp.MustCompile(`\.[A-Za-z][A-Za-z0-9]*$`)
	redirArgRE  = regexp.MustCompile(`^(?:\d*|&)[<>]`)
	redirOpRE   = regexp.MustCompile(`^(?:\d*|&)[<>]{1,2}$`)
	// unquotedVarRE: an interpreter run on a path that starts with an
	// unquoted variable (Claude Code's gNr).
	unquotedVarRE = regexp.MustCompile(`^\s*(?:/(?:[\w.-]+/)*)?(?:python[\d.]*|perl|sh|bash|dash)[ \t]+(\$(?:\{(?:CLAUDE_PLUGIN_ROOT|CLAUDE_PROJECT_DIR|HOME)\}|(?:CLAUDE_PLUGIN_ROOT|CLAUDE_PROJECT_DIR|HOME)\b)[\w./-]*)(?:[ \t]+[\w./=:@%+,-]+)*\s*$`)
	homeVarRE     = regexp.MustCompile(`^(?:\$HOME\b|\$\{HOME\})`)
	projectVarRE  = regexp.MustCompile(`\$CLAUDE_PROJECT_DIR\b`)
	pluginVarRE   = regexp.MustCompile(`\$CLAUDE_PLUGIN_ROOT\b`)
	// cantOpenRE is an interpreter's "can't open <file>" line (Claude
	// Code's spt; the quoted path is group 1 or 2, the bare one group 3).
	cantOpenRE = regexp.MustCompile(`^(?:(?:[A-Za-z]:\\[^:]*|[^\s:]+): )?(?:\d+: )?(?:[Cc]an't|cannot) open (?:file |perl script )?(?:'(.+?)'[:( ]|"(.+?)"[:( ]|([^'"]+?): )`)
)

// commandWords splits a shell command into words the way Claude Code's
// hNr does (quotes and backslashes, no expansion), without redirections
// and their targets.
func commandWords(command string) []string {
	var words []string
	var cur strings.Builder
	has := false
	var quote rune
	rs := []rune(command)
	for i := 0; i < len(rs); i++ {
		c := rs[i]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			} else {
				cur.WriteRune(c)
			}
		case c == '"' || c == '\'':
			quote, has = c, true
		case c == '\\' && i+1 < len(rs):
			i++
			cur.WriteRune(rs[i])
			has = true
		case c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == '\v':
			if has {
				words = append(words, cur.String())
				cur.Reset()
				has = false
			}
		default:
			cur.WriteRune(c)
			has = true
		}
	}
	if has {
		words = append(words, cur.String())
	}
	var out []string
	for i, w := range words {
		prev := ""
		if i > 0 {
			prev = words[i-1]
		}
		if redirArgRE.MatchString(w) || redirOpRE.MatchString(prev) {
			continue
		}
		out = append(out, w)
	}
	return out
}

// ScriptPaths lists the script files a command hook names (Claude
// Code's ioi): the words that end in a file extension and are absolute
// paths once ${CLAUDE_PROJECT_DIR}, ${CLAUDE_PLUGIN_ROOT} and, in the
// shell form (args nil), ~/, $HOME, $CLAUDE_PROJECT_DIR and
// $CLAUDE_PLUGIN_ROOT are replaced. pluginRoot is "" for a hook of no
// plugin.
func ScriptPaths(command string, args []string, pluginRoot, projectDir, homeDir string) []ScriptPath {
	shellForm := args == nil
	words := append([]string{command}, args...)
	unquoted := ""
	if shellForm {
		words = commandWords(command)
		if m := unquotedVarRE.FindStringSubmatch(command); m != nil {
			unquoted = m[1]
		}
	}
	var out []ScriptPath
	for _, w := range words {
		if !scriptExtRE.MatchString(w) {
			continue
		}
		p := strings.ReplaceAll(w, "${CLAUDE_PROJECT_DIR}", projectDir)
		if pluginRoot != "" {
			p = strings.ReplaceAll(p, "${CLAUDE_PLUGIN_ROOT}", pluginRoot)
		}
		if shellForm {
			if strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
				p = homeDir + p[1:]
			} else if loc := homeVarRE.FindStringIndex(p); loc != nil {
				p = homeDir + p[loc[1]:]
			}
			p = projectVarRE.ReplaceAllLiteralString(p, projectDir)
			if pluginRoot != "" {
				p = pluginVarRE.ReplaceAllLiteralString(p, pluginRoot)
			}
		}
		if strings.ContainsAny(p, "$`*?[") || !filepath.IsAbs(p) {
			continue
		}
		out = append(out, ScriptPath{Path: p})
		if unquoted != "" && w == unquoted {
			// The shell splits the unquoted value at its first space.
			if i := strings.IndexAny(p, " \t\n"); i > 0 && p[i] == ' ' {
				out = append(out, ScriptPath{Path: p[:i], CutFrom: p})
			}
		}
	}
	return out
}

// normalPath is how two spellings of a path are compared (Claude Code's
// XTn).
func normalPath(p string) string {
	p = regexp.MustCompile(`[\\/]+`).ReplaceAllString(p, "/")
	if len(p) >= 3 && p[1] == ':' && p[2] == '/' {
		return strings.ToLower(p)
	}
	return p
}

// BrokenScript reads the output of a hook that exited with code 2 as a
// broken installation (Claude Code's t3o): every line is an
// interpreter's "can't open" line about one of the hook's own script
// paths, and none of the scripts named can be read. It returns the
// first such script and the output; ok is false when the output is
// anything else (a real answer of the hook). readable reports whether a
// file can be opened for reading.
func BrokenScript(stdout, stderr string, paths []ScriptPath, readable func(string) bool) (script ScriptPath, output string, ok bool) {
	if len(paths) == 0 || strings.TrimSpace(stdout) != "" && strings.TrimSpace(stderr) != "" {
		return ScriptPath{}, "", false
	}
	output = stdout
	if strings.TrimSpace(stderr) != "" {
		output = stderr
	}
	byPath := map[string]ScriptPath{}
	for _, p := range paths {
		byPath[normalPath(p.Path)] = p
	}
	var named []ScriptPath
	seen := map[string]bool{}
	lines := 0
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		lines++
		m := cantOpenRE.FindStringSubmatch(line)
		if m == nil {
			return ScriptPath{}, "", false
		}
		name := m[1]
		if name == "" {
			name = m[2]
		}
		if name == "" {
			name = m[3]
		}
		p, known := byPath[normalPath(name)]
		if !known {
			return ScriptPath{}, "", false
		}
		if !seen[p.Path] {
			seen[p.Path] = true
			named = append(named, p)
		}
	}
	if lines == 0 || len(named) == 0 {
		return ScriptPath{}, "", false
	}
	for _, p := range named {
		if readable(p.Path) {
			return ScriptPath{}, "", false
		}
	}
	return named[0], output, true
}

// BrokenScriptTexts are the prefix of the model's text and the summary
// of a wake-up read as a broken installation.
func BrokenScriptTexts(event, hookName string, script ScriptPath) (prefix, summary string) {
	cut := ""
	summary = event + " hook could not open " + filepath.Base(script.Path)
	if script.CutFrom != "" {
		cut = " (the hook's command passes " + script.CutFrom + " without quotes, so the shell split it at the space)"
		summary = event + " hook needs quotes around a path with a space (" + filepath.Base(script.CutFrom) + ")"
	}
	prefix = hookName + " hook could not run: " + script.Path + " cannot be opened" + cut +
		", so its command exited with code 2 without doing any work. This is a broken hook installation, not feedback on your work; it is reported this once and identical repeats are dropped. Interpreter output:"
	return prefix, summary
}

// repeatsMax bounds the hooks RepeatGuard remembers (Claude Code's yNr).
const repeatsMax = 64

// RepeatGuard drops the identical repeats of a broken-installation
// report (Claude Code's n3o). The zero value is ready to use.
type RepeatGuard struct {
	mu    sync.Mutex
	last  map[string]string
	order []string
}

// Repeat records the report of a hook (key: its name and command) and
// reports whether it repeats the last one. broken false (the hook's
// exit was not a broken installation) forgets the hook.
func (g *RepeatGuard) Repeat(key, output string, broken bool) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.last == nil {
		g.last = map[string]string{}
	}
	prev, had := g.last[key]
	if had {
		delete(g.last, key)
		for i, k := range g.order {
			if k == key {
				g.order = append(g.order[:i], g.order[i+1:]...)
				break
			}
		}
	}
	if !broken {
		return false
	}
	if had && prev == output {
		g.last[key] = output
		g.order = append(g.order, key)
		return true
	}
	g.last[key] = output
	g.order = append(g.order, key)
	if len(g.order) > repeatsMax {
		delete(g.last, g.order[0])
		g.order = g.order[1:]
	}
	return false
}

// Wake limit (Claude Code's JTn). A hook that ran for under two seconds
// and woke the model counts one wake; a slower one resets its count.
// Once the wakes of a session add up to more than the cap, a wake-up
// starts no turn (its text waits for the next one) unless its hook ran
// for a minute or more.
const (
	wakeSlow = 2 * time.Second
	wakeLong = time.Minute
)

// wakeEvents are the events whose asyncRewake hooks count (Claude
// Code's TNr); a hook of another event always wakes.
var wakeEvents = map[string]bool{
	UserPromptSubmit: true, SessionStart: true, "InstructionsLoaded": true, "PreCompact": true,
	"PostCompact": true, SubagentStop: true, "MessageDisplay": true, Stop: true, "StopFailure": true,
}

// WakeLimiter counts the wakes of one session. The zero value is ready
// to use.
type WakeLimiter struct {
	mu      sync.Mutex
	wakes   map[string]int
	holding bool
}

// Reset forgets the wakes: a turn that no hook started has begun.
func (w *WakeLimiter) Reset() {
	w.mu.Lock()
	w.wakes, w.holding = nil, false
	w.mu.Unlock()
}

// Allow records the wake-up of a hook (its event and command) that ran
// for d and reports whether it may start a turn. announce is true the
// first time a wake-up is held: the user is then told why. limit is the
// cap (0 or less: none).
func (w *WakeLimiter) Allow(event, command string, d time.Duration, limit int) (wake, announce bool) {
	if limit <= 0 || !wakeEvents[event] {
		return true, false
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.wakes == nil {
		w.wakes = map[string]int{}
	}
	key := event + " " + command
	if d >= wakeSlow {
		w.wakes[key] = 0
	} else {
		w.wakes[key]++
	}
	sum := 0
	for _, n := range w.wakes {
		sum += n
	}
	if sum <= limit {
		w.holding = false
		return true, false
	}
	if d >= wakeLong {
		return true, false
	}
	announce = !w.holding
	w.holding = true
	return false, announce
}
