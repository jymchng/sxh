package permissions

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// The answers a permission prompt offers are Claude Code 2.1.339's,
// measured on the live binary (the dialogs, and the permission_suggestions
// a PermissionRequest hook receives; docs/cc-parity/permission-prompts.md):
//
//   - a shell command: "Yes, and don’t ask again for: <prefix> *" writes
//     Bash(<prefix> *) to the project's local settings file; a compound
//     command writes one rule per part ("Yes, and don't ask again for A
//     and B commands in <cwd>"); a command with a variable offers no rule;
//   - a shell command that reads a path outside the working directories:
//     "Yes, allow reading from <dir> from this project", a Read rule on
//     the directory for the session;
//   - a shell command that creates, changes or removes a path: "Yes, and
//     always allow access to <dir> from this project" adds the directory
//     to the session's working directories;
//   - a shell command in a session that may switch to auto mode: "Yes,
//     and switch to auto mode";
//   - a file edit: "Yes, and switch to accept edits …" (then_modes); outside
//     the working directories the same answer also adds the directory;
//   - a read outside: "Yes, allow reading from <dir> during this session";
//   - WebFetch: "Yes, and don't ask again for <host>" writes
//     WebFetch(domain:<host>) to the local settings file;
//   - any other tool: "Yes, and don't ask again for <name> commands in
//     <cwd>" writes the tool's name there.
//
// A file edit of a protected path offers the settings-folder answer in a
// .sxh folder, else the answers of any edit; a protected shell write, the
// removal of a critical path or a high-risk command can only be approved
// once.

// Labels of the answers.
const (
	// AutoModeOptionLabel and AutoModeOptionHint: the answer that
	// switches the session to auto mode.
	AutoModeOptionLabel = "Yes, and switch to auto mode"
	AutoModeOptionHint  = "auto mode handles these prompts for you"
	// thenAcceptEdits is the answer that switches to acceptEdits, as the
	// client labels it (then_modes).
	thenAcceptEdits = "Yes, and switch to accept edits (auto-approve file edits and common file commands) for this session"
	// shiftTabHint ends the label of the answer Shift+Tab picks.
	shiftTabHint = " (shift+tab)"
)

// subcommandRe is Claude Code's test for a second word that names a
// subcommand ("commit", "run", "compose"), not a flag, a file, a path, a
// URL or a number.
var subcommandRe = regexp.MustCompile(`^[a-z][a-z0-9]*(-[a-z0-9]+)*$`)

// exactOnly are the commands whose rule is the whole command: shells and
// wrappers that run any other command ("bash *" or "sudo *" would allow
// everything).
var exactOnly = map[string]bool{
	"sh": true, "bash": true, "zsh": true, "fish": true, "csh": true, "tcsh": true, "ksh": true, "dash": true,
	"cmd": true, "powershell": true, "pwsh": true, "env": true, "xargs": true, "nice": true, "stdbuf": true,
	"nohup": true, "timeout": true, "time": true, "sudo": true, "doas": true, "pkexec": true,
}

// shellRuleFor returns the rule content Claude Code's prompt offers for
// one simple command: "<cmd> <subcommand> *" when the second word names
// a subcommand, else "<cmd> *"; leading VAR=value words stay in front; a
// shell or a wrapper gives the command itself.
func shellRuleFor(text string) string {
	text = strings.TrimSpace(text)
	words := strings.Fields(text)
	i := 0
	for i < len(words) && envAssignRe.MatchString(words[i]) {
		i++
	}
	if i >= len(words) {
		return text
	}
	if exactOnly[words[i]] {
		return text
	}
	n := i + 1
	if n < len(words) && subcommandRe.MatchString(words[n]) {
		n++
	}
	return strings.Join(words[:n], " ") + " *"
}

// splitCommands splits a command line into the texts of its simple
// commands (on ; && || | and newlines, outside quotes). ok is false when
// the line has a construct no rule is offered for: a variable or command
// substitution, a subshell, a redirection, a background job or an
// unbalanced quote.
func splitCommands(cmd string) (parts []string, ok bool) {
	var cur strings.Builder
	flush := func() {
		if t := strings.TrimSpace(cur.String()); t != "" {
			parts = append(parts, t)
		}
		cur.Reset()
	}
	rs := []rune(cmd)
	for i := 0; i < len(rs); i++ {
		c := rs[i]
		switch c {
		case '\'':
			j := i + 1
			for j < len(rs) && rs[j] != '\'' {
				j++
			}
			if j >= len(rs) {
				return nil, false
			}
			cur.WriteString(string(rs[i : j+1]))
			i = j
		case '"':
			j := i + 1
			for j < len(rs) && rs[j] != '"' {
				if rs[j] == '$' || rs[j] == '`' {
					return nil, false
				}
				if rs[j] == '\\' {
					j++
				}
				j++
			}
			if j >= len(rs) {
				return nil, false
			}
			cur.WriteString(string(rs[i : j+1]))
			i = j
		case '\\':
			cur.WriteRune(c)
			if i+1 < len(rs) {
				i++
				cur.WriteRune(rs[i])
			}
		case '$', '`', '(', ')', '<', '>', '#':
			return nil, false
		case ';', '\n':
			flush()
		case '|':
			flush()
			if i+1 < len(rs) && rs[i+1] == '|' {
				i++
			}
		case '&':
			if i+1 < len(rs) && rs[i+1] == '&' {
				flush()
				i++
				break
			}
			return nil, false
		default:
			cur.WriteRune(c)
		}
	}
	flush()
	return parts, len(parts) > 0
}

// commandList joins rule contents as Claude Code's prompt does: "A", "A
// and B", "A, B, and C"; "similar" when the list is longer than 50
// characters.
func commandList(cmds []string) string {
	if len(strings.Join(cmds, ", ")) > 50 {
		return "similar"
	}
	switch len(cmds) {
	case 1:
		return cmds[0]
	case 2:
		return cmds[0] + " and " + cmds[1]
	}
	return strings.Join(cmds[:len(cmds)-1], ", ") + ", and " + cmds[len(cmds)-1]
}

// dirOfPath is the directory an answer about a path covers: the path
// itself when it is a directory, else the directory it is in.
func dirOfPath(p string) string {
	if info, err := os.Stat(p); err == nil && info.IsDir() {
		return filepath.Clean(p)
	}
	return filepath.Dir(p)
}

// readDirRule is the session rule of "Yes, allow reading from <dir>":
// Claude Code's Read(//dir/**).
func readDirRule(dir string) *RuleSpec {
	return &RuleSpec{ToolPattern: "Read", ResourcePattern: EscapeGlob(filepath.ToSlash(dir)) + "/*"}
}

// GrantOptions lists the answers offered for a request beyond the plain
// refusal. See GrantOptionsWith.
func GrantOptions(q Query) []GrantOption { return GrantOptionsWith(q, RuleSet{}) }

// GrantOptionsWith lists the answers offered for a request: "Yes" first,
// then the one answer that changes what is asked later (a rule, a
// directory), then the switch to auto mode. rs are the session's rules:
// a part of a compound command that a rule allows already is left out of
// the rule offered.
func GrantOptionsWith(q Query, rs RuleSet) []GrantOption {
	out := []GrantOption{{Scope: ScopeOnce, Label: "Yes"}}
	if q.Tool == EnterPlanModeTool || q.Tool == WorktreeTrustTool || q.ManagedRulesOnly {
		// EnterPlanMode is asked every time (Evaluate); under
		// allowManagedPermissionRulesOnly no answer adds a rule.
		return out
	}
	if mcpSkillCall(q) {
		return mcpSkillGrantOptions(q, rs)
	}
	if q.Tool == SandboxNetworkTool {
		if o := sandboxHostOption(q.Resource); o != nil && !q.NoLocalRules {
			out = append(out, *o)
		}
		return out
	}
	floor := floorOf(q)
	// A protected-path file edit gets Claude Code 2.1.346's answers: the
	// settings-folder answer in a .sxh folder, else those of any edit
	// (the switch to accept edits, which keeps the protected path
	// asking; outside the working directories the directory answer).
	// Other protected or critical requests, and a high-risk command, are
	// approved once.
	once := criticalFloor(q) != "" || riskOf(q, floor) == RiskHigh || (floor != "" && !isFileEditTool(q.Tool))
	shell := isShellTool(q.Effects)
	if gitTopNote(q) != "" {
		// Claude Code 2.1.352 (live): "Yes", the switch to auto mode and
		// "No": no rule is offered for git below an untrusted top.
		once = true
	}
	if folder, home := settingsFolderOf(q); folder != "" && floor != "" && criticalFloor(q) == "" {
		once = true
		// Claude Code: "Yes, and allow Claude to edit files in this
		// project's .claude folder for this session" (a session rule
		// Edit(/.claude/**)), "in its ~/.claude folder" for the home's.
		label := "Yes, and allow sxh to edit files in this project's " + SettingsFolderName + " folder for this session"
		if home {
			label = "Yes, and allow sxh to edit files in its ~/" + SettingsFolderName + " folder for this session"
		}
		out = append(out, GrantOption{Scope: ScopeSession, Rule: settingsFolderRule(folder), Label: label})
	}
	if !once {
		switch {
		case outsidePath(q):
			out = append(out, outsideGrantOptions(q)...)
		case shell:
			if o := shellGrantOption(q, rs); o != nil {
				if cmd := strings.TrimSpace(q.Resource); q.PrintMode && o.AddDir != "" && cmd != "" {
					// Claude Code 2.1.351's permission_suggestions of a
					// command that writes a file (print mode, captures
					// cc-2.1.351/sdkctl probe2 and sdk3-allow): a rule
					// for the command itself in the local settings, then
					// the directory, then accept edits.
					out = append(out, GrantOption{Scope: ScopeLocal, SettingsRules: []string{q.Tool + "(" + cmd + ")"},
						Label: "Yes, and don’t ask again for: " + cmd})
					if q.Mode == ModeDefault {
						o.ThenMode = string(ModeAcceptEdits)
					}
				}
				out = append(out, *o)
			}
		case webDomainTools[q.Tool] && hostOf(q.Resource) != "":
			host := hostOf(q.Resource)
			out = append(out, GrantOption{Scope: ScopeLocal,
				SettingsRules: []string{q.Tool + "(" + domainGrantPrefix + host + ")"},
				Label:         "Yes, and don't ask again for " + host})
		case isFileEditTool(q.Tool):
			if q.Mode == ModeDefault && riskOf(q, floor) == RiskLow {
				out = append(out, GrantOption{Scope: ScopeOnce, ThenMode: string(ModeAcceptEdits), Label: thenAcceptEdits + shiftTabHint})
			}
		case q.SkillAsks != "":
			out = append(out, GrantOption{Scope: ScopeLocal, SettingsRules: []string{SkillTool + "(" + q.SkillAsks + ")"},
				Label: "Yes, and don't ask again for " + q.SkillAsks + " in " + q.WorkspaceRoot})
		default:
			out = append(out, GrantOption{Scope: ScopeLocal, SettingsRules: []string{q.Tool},
				Label: "Yes, and don't ask again for " + toolLabel(q) + " commands in " + q.WorkspaceRoot})
		}
	}
	if q.NoLocalRules {
		kept := out[:0]
		for _, o := range out {
			if o.Scope != ScopeLocal {
				kept = append(kept, o)
			}
		}
		out = kept
	}
	if shell && q.AutoAvailable && (q.Mode == ModeDefault || q.Mode == ModeAcceptEdits) {
		out = append(out, GrantOption{Scope: ScopeOnce, ThenMode: string(ModeAuto), Label: AutoModeOptionLabel, Hint: AutoModeOptionHint})
	}
	return out
}

// toolLabel is the tool's name in the prompt of q.
func toolLabel(q Query) string {
	if q.ToolLabel != "" {
		return q.ToolLabel
	}
	return ToolDisplayName(q.Tool)
}

// ToolDisplayName is a tool's name as a prompt shows it: "server — tool"
// for an MCP tool, "Web Search" for WebSearch, else the name.
func ToolDisplayName(tool string) string {
	if rest, ok := strings.CutPrefix(tool, "mcp__"); ok {
		if server, name, ok := strings.Cut(rest, "__"); ok && server != "" && name != "" {
			return server + " — " + name
		}
	}
	if tool == "WebSearch" {
		return "Web Search"
	}
	return tool
}

// shellGrantOption is the answer of a shell prompt that changes what is
// asked later (nil when there is none).
func shellGrantOption(q Query, rs RuleSet) *GrantOption {
	cmd := strings.TrimSpace(q.Resource)
	if cmd == "" {
		return nil
	}
	dirs := workingDirs(q)
	var write *shellPath
	for _, sp := range shellPaths(cmd, q.Home, shellCwd(q)) {
		sp := sp
		if !filepath.IsAbs(sp.Path) {
			continue
		}
		outside := !inWorkingDirs(dirs, sp.Path)
		switch {
		case sp.Write && (outside || q.Mode == ModeDefault):
			if write == nil || (outside && inWorkingDirs(dirs, write.Path)) {
				write = &sp
			}
		case !sp.Write && outside && !readRuleCovers(rs, q, sp.Path):
			if write == nil {
				dir := dirOfPath(sp.Path)
				return &GrantOption{Scope: ScopeSession, Rule: readDirRule(dir),
					Label: "Yes, allow reading from " + filepath.ToSlash(dir) + " from this project"}
			}
		}
	}
	parts, ok := splitCommands(cmd)
	// The folder answer of a command that writes. A compound command
	// whose writes all stay in the working directories gets the answer
	// about its commands instead (Claude Code 2.1.358, live: `cp a.txt
	// b.txt; touch c.txt` offers "Yes, and don't ask again for cp a.txt
	// b.txt and touch c.txt commands in <cwd>", `mkdir -p sub/dir` alone
	// "Yes, and always allow access to <cwd>/sub from this project").
	var folder *GrantOption
	if write != nil {
		dir := dirOfPath(write.Path)
		folder = &GrantOption{Scope: ScopeSession, AddDir: dir,
			Label: "Yes, and always allow access to " + filepath.ToSlash(dir) + " from this project"}
		if !ok || len(parts) < 2 || !inWorkingDirs(dirs, write.Path) || hasPipe(cmd) {
			return folder // a pipeline keeps the folder answer (live: `touch p.txt | tee log.txt`)
		}
	}
	if !ok {
		return nil // a variable in the command: nothing to remember
	}
	var rules, contents []string
	seen := map[string]bool{}
	for _, part := range parts {
		if len(parts) > 1 {
			pq := q
			pq.Resource = part
			if ReadOnlyShellCommand(part) && !quotedDollar(parseShell(part)) {
				continue
			}
			if r := bestMatch(rs.All(), pq, func(r PolicyRule) bool { return r.Effect == Allow && r.ResourcePattern != "" }); r != nil {
				continue // allowed already
			}
		}
		content := shellRuleFor(part)
		if folder != nil {
			// Live: the commands themselves, "cp a.txt b.txt and touch
			// c.txt", not their prefixes.
			content = part
		}
		if seen[content] {
			continue
		}
		seen[content] = true
		contents = append(contents, content)
		rules = append(rules, q.Tool+"("+content+")")
	}
	if folder != nil && len(rules) < 2 {
		return folder
	}
	switch len(rules) {
	case 0:
		return nil
	case 1:
		return &GrantOption{Scope: ScopeLocal, SettingsRules: rules, Label: "Yes, and don’t ask again for: " + contents[0]}
	}
	return &GrantOption{Scope: ScopeLocal, SettingsRules: rules,
		Label: "Yes, and don't ask again for " + commandList(contents) + " commands in " + q.WorkspaceRoot}
}

// outsideGrantOptions offers, for a file tool call outside the working
// directories whose resource is its path, the answer about the directory
// the path is in: for a read "Yes, allow reading from <dir> during this
// session" (a Read rule on the directory, for the session); for a write
// Claude Code's "Yes, and switch to accept edits … for this session; Yes,
// and always allow access to <dir> for this session", which adds the
// directory to the working directories and switches to acceptEdits (in
// acceptEdits only the second half is shown and done). A search outside,
// or a path whose links lead elsewhere, is approved once.
func outsideGrantOptions(q Query) []GrantOption {
	if !resourceIsPath(q) || q.Path.Real != q.Path.Abs || q.Path.Abs == "" {
		return nil
	}
	dir := filepath.Dir(q.Path.Abs)
	if dir == "/" || dir == "." {
		return nil
	}
	label := filepath.ToSlash(dir)
	if !q.Path.Write {
		return []GrantOption{{Scope: ScopeSession, Rule: &RuleSpec{ToolPattern: q.Tool, ResourcePattern: EscapeGlob(label) + "/*"},
			Label: "Yes, allow reading from " + label + " during this session"}}
	}
	o := GrantOption{Scope: ScopeSession, AddDir: dir, Label: "Yes, and always allow access to " + label + " for this session" + shiftTabHint}
	if q.Mode == ModeDefault {
		o.ThenMode = string(ModeAcceptEdits)
		o.Label = thenAcceptEdits + "; " + o.Label
	}
	return []GrantOption{o}
}

// hasPipe reports a "|" outside quotes that is not part of "||".
func hasPipe(cmd string) bool {
	quote := byte(0)
	for i := 0; i < len(cmd); i++ {
		c := cmd[i]
		switch {
		case quote != 0:
			if c == '\\' && quote == '"' {
				i++
			} else if c == quote {
				quote = 0
			}
		case c == '\\':
			i++
		case c == '\'' || c == '"':
			quote = c
		case c == '|':
			if i+1 < len(cmd) && cmd[i+1] == '|' {
				i++
				continue
			}
			return true
		}
	}
	return false
}
