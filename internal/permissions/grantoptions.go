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
//     and B commands in <cwd>"), with the directories its parts read or
//     its pipeline writes ("Yes, and allow access to /etc and exit 3
//     commands": compoundGrantOption); a command with a variable offers
//     no rule;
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

// numberWordRe: a second word that is a number is kept in the rule of a
// command alone (Claude Code 2.1.358, live: `kill 12345` offers "kill
// 12345 *", `exit 3` "exit 3 *", `make 7` "make 7 *").
var numberWordRe = regexp.MustCompile(`^[0-9]+$`)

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
	if n < len(words) && (subcommandRe.MatchString(words[n]) || numberWordRe.MatchString(words[n])) {
		n++
	}
	return strings.Join(words[:n], " ") + " *"
}

// cmdPart is one simple command of a command line.
type cmdPart struct {
	// Text is the command without the redirections a rule leaves out;
	// Raw has them.
	Text, Raw string
	// Piped: the command is a stage of a pipeline.
	Piped bool
	// Var: the command names a variable ($NAME, ${NAME}).
	Var bool
}

// splitCommands splits a command line into the texts of its simple
// commands (on ; && || | and newlines, outside quotes). ok is false when
// the line has a construct no rule is offered for: a variable or command
// substitution, a subshell, a redirection, a background job or an
// unbalanced quote.
func splitCommands(cmd string) (parts []string, ok bool) {
	ps, ok := splitParts(cmd, false)
	for _, p := range ps {
		parts = append(parts, p.Text)
	}
	return parts, ok
}

// splitParts is splitCommands with the stages of pipelines marked. With
// lenient it reads what Claude Code 2.1.358's prompt reads (live): the
// redirections `2>&1`, `2>/dev/null` and `< file` are left out of the
// command's text, and a command naming a variable is kept and marked.
func splitParts(cmd string, lenient bool) (parts []cmdPart, ok bool) {
	var cur, raw strings.Builder
	piped, hasVar := false, false
	flush := func(pipeAfter bool) {
		if t := strings.TrimSpace(cur.String()); t != "" {
			parts = append(parts, cmdPart{Text: strings.Join(strings.Fields(t), " "), Raw: strings.TrimSpace(raw.String()), Piped: piped || pipeAfter, Var: hasVar})
			if !lenient || t == strings.TrimSpace(raw.String()) {
				parts[len(parts)-1].Text = t
			}
		}
		cur.Reset()
		raw.Reset()
		piped, hasVar = pipeAfter, false
	}
	both := func(s string) {
		cur.WriteString(s)
		raw.WriteString(s)
	}
	rs := []rune(cmd)
	isEnd := func(i int) bool {
		return i >= len(rs) || strings.ContainsRune(" \t\n;|&", rs[i])
	}
	isVarStart := func(i int) bool {
		if i >= len(rs) {
			return false
		}
		c := rs[i]
		return c == '{' || c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
	}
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
			both(string(rs[i : j+1]))
			i = j
		case '"':
			j := i + 1
			for j < len(rs) && rs[j] != '"' {
				if rs[j] == '`' {
					return nil, false
				}
				if rs[j] == '$' {
					if !lenient || !isVarStart(j+1) {
						return nil, false
					}
					hasVar = true
				}
				if rs[j] == '\\' {
					j++
				}
				j++
			}
			if j >= len(rs) {
				return nil, false
			}
			both(string(rs[i : j+1]))
			i = j
		case '\\':
			both(string(c))
			if i+1 < len(rs) {
				i++
				both(string(rs[i]))
			}
		case '$':
			if !lenient || !isVarStart(i+1) {
				return nil, false
			}
			hasVar = true
			both(string(c))
		case '>':
			// Only `2>&1` and `2>/dev/null`.
			s := cur.String()
			n := len(s)
			if !lenient || n == 0 || s[n-1] != '2' || (n > 1 && s[n-2] != ' ' && s[n-2] != '\t') {
				return nil, false
			}
			j := i + 1
			switch {
			case j+1 < len(rs) && rs[j] == '&' && rs[j+1] == '1' && isEnd(j+2):
				j += 2
			default:
				for j < len(rs) && (rs[j] == ' ' || rs[j] == '\t') {
					j++
				}
				const null = "/dev/null"
				if string(rs[j:min(j+len(null), len(rs))]) != null || !isEnd(j+len(null)) {
					return nil, false
				}
				j += len(null)
			}
			cur.Reset()
			cur.WriteString(s[:n-1])
			raw.WriteString(string(rs[i:j]))
			i = j - 1
		case '<':
			// Only `< file`, the file a plain word.
			if !lenient {
				return nil, false
			}
			j := i + 1
			for j < len(rs) && (rs[j] == ' ' || rs[j] == '\t') {
				j++
			}
			k := j
			for k < len(rs) && !isEnd(k) {
				if strings.ContainsRune("<>()$`'\"\\*?[{~", rs[k]) {
					return nil, false
				}
				k++
			}
			if k == j {
				return nil, false
			}
			raw.WriteString(string(rs[i:k]))
			i = k - 1
		case '`', '(', ')', '#':
			return nil, false
		case ';', '\n':
			flush(false)
		case '|':
			if i+1 < len(rs) && rs[i+1] == '|' {
				flush(false)
				i++
				break
			}
			flush(true)
		case '&':
			if i+1 < len(rs) && rs[i+1] == '&' {
				flush(false)
				i++
				break
			}
			return nil, false
		default:
			both(string(c))
		}
	}
	flush(false)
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
	if shell && (parseError(q.Resource) || findAction(q.Resource) != "") {
		// Claude Code 2.1.358 (live, prompt screens): "Yes", the switch
		// to auto mode and "No" for a command that asks with "Parse
		// error" and for a find that runs commands or deletes: only a
		// rule on the whole tool would lift the question, so none is
		// offered.
		once = true
	}
	var why unchecked
	if shell {
		// No rule describes a command that cannot be read (Claude Code
		// 2.1.358, live: unchecked.go).
		if why = uncheckedReason(q); why.text != "" && !why.ruled {
			once = true
		}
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
		case shell && why.command != "":
			// `mkdir "d/$(echo x)"`: a rule for the command.
			out = append(out, GrantOption{Scope: ScopeLocal, SettingsRules: []string{q.Tool + "(" + why.command + " *)"},
				Label: "Yes, and don’t ask again for: " + why.command + " *"})
		case shell:
			if o := shellGrantOption(q, rs); o != nil {
				if cmd := strings.TrimSpace(q.Resource); q.PrintMode && o.AddDir != "" && o.Scope == ScopeSession && o.Rule == nil && cmd != "" {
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
	// A removal that cannot be checked has "Yes" and "No" alone (Claude
	// Code 2.1.358, live, prompt screens: `rm -rf $(echo x)`, `echo
	// $(date`, `rm -rf sub $(date`): auto mode would not lift it either.
	if shell && q.AutoAvailable && (q.Mode == ModeDefault || q.Mode == ModeAcceptEdits) && !uncheckedFloor(q) {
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

// compoundRuleFor is the rule content of one command of a compound
// command (Claude Code 2.1.358, live): "<cmd> <subcommand> *" when the
// second word names a subcommand, else the command itself (`make -C sub
// test | tail -5` offers "make -C sub test", `exit 3; exit 4` "exit 3"
// and "exit 4"), never the "<cmd> *" a command alone gets.
func compoundRuleFor(text string) string {
	text = strings.TrimSpace(text)
	words := strings.Fields(text)
	i := 0
	for i < len(words) && envAssignRe.MatchString(words[i]) {
		i++
	}
	if i+1 < len(words) && !exactOnly[words[i]] && subcommandRe.MatchString(words[i+1]) {
		return strings.Join(words[:i+2], " ") + " *"
	}
	return text
}

// joinAnd joins names as the prompt does: "A", "A and B", "A, B, and C".
func joinAnd(names []string) string {
	switch len(names) {
	case 0:
		return ""
	case 1:
		return names[0]
	case 2:
		return names[0] + " and " + names[1]
	}
	return strings.Join(names[:len(names)-1], ", ") + ", and " + names[len(names)-1]
}

// readSettingsRule is the rule Claude Code writes to the local settings
// for a directory a command reads: Read(//dir/**).
func readSettingsRule(dir string) string {
	return "Read(/" + EscapeGlob(filepath.ToSlash(dir)) + "/**)"
}

// shellGrantOption is the answer of a shell prompt that changes what is
// asked later (nil when there is none).
func shellGrantOption(q Query, rs RuleSet) *GrantOption {
	cmd := plainList(strings.TrimSpace(q.Resource))
	if cmd == "" {
		return nil
	}
	dirs := workingDirs(q)
	parts, ok := splitParts(cmd, true)
	if ok && len(parts) > 1 {
		if o, compound := compoundGrantOption(q, rs, parts, dirs); compound {
			return o
		}
	}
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
				if dir == "/" {
					// Claude Code 2.1.358 (live): `ls /nonexistent-dir-x`
					// and `cat /vmlinuz-x /etc/hostname` offer "Yes" and
					// "No" only; reading from / is never offered.
					return nil
				}
				return &GrantOption{Scope: ScopeSession, Rule: readDirRule(dir),
					Label: "Yes, allow reading from " + filepath.ToSlash(dir) + " from this project"}
			}
		}
	}
	// The folder answer of a command that writes.
	if write != nil {
		dir := dirOfPath(write.Path)
		return &GrantOption{Scope: ScopeSession, AddDir: dir,
			Label: "Yes, and always allow access to " + filepath.ToSlash(dir) + " from this project"}
	}
	if !ok {
		return nil // a substitution or a redirection to a file: nothing to remember
	}
	var rules, contents []string
	seen := map[string]bool{}
	for _, part := range parts {
		if len(parts) > 1 {
			pq := q
			pq.Resource = part.Text
			if ReadOnlyShellCommand(part.Text) && !quotedDollar(parseShell(part.Text)) {
				continue
			}
			if r := bestMatch(rs.All(), pq, func(r PolicyRule) bool { return r.Effect == Allow && r.ResourcePattern != "" }); r != nil {
				continue // allowed already
			}
		}
		if part.Var {
			return nil // a variable in the command: nothing to remember
		}
		content := shellRuleFor(part.Text)
		if len(parts) > 1 {
			content = compoundRuleFor(part.Text)
		}
		if seen[content] {
			continue
		}
		seen[content] = true
		contents = append(contents, content)
		rules = append(rules, q.Tool+"("+content+")")
	}
	return commandsOption(q, rules, contents)
}

// commandsOption is the answer that saves rules for commands: one rule
// "Yes, and don’t ask again for: <rule>", more "Yes, and don't ask again
// for A and B commands in <cwd>".
func commandsOption(q Query, rules, contents []string) *GrantOption {
	for _, c := range contents {
		if strings.Contains(c, docWord) || strings.Contains(c, outputWord) {
			return nil // no rule names what is not known
		}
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

// compoundGrantOption is the answer for a command of several parts, at
// least two of which need an answer; compound is false when fewer do
// (the command is then answered as its one part alone). Claude Code
// 2.1.358, measured live on some eighty commands
// (docs/cc-parity/captures/cc-2.1.358/terminal-3/bash-second-answer.txt):
//
//   - a part that only reads, in the working directories or under a
//     Read rule, needs nothing;
//   - a part that reads elsewhere gives the directory of its first such
//     path ("/etc"); when that directory is "/", the part's own text
//     ("ls /nonexistent-dir-x"), as a command;
//   - a stage of a pipeline that writes a path gives the path's
//     directory (`… | tee out.log`);
//   - any other part gives its command: "make test *", or the part's
//     text when its second word names no subcommand ("touch q.txt",
//     also for a path outside the working directories).
//
// Commands only: "Yes, and don't ask again for A and B commands in
// <cwd>". Directories only: "Yes, and always allow access to <written>
// and <read> from this project". Both: "Yes, and allow access to <dir>
// and <A> commands" for one of each, else "Yes, and allow <dirs> access
// and <A and B> commands"; the read directories are saved as
// Read(//dir/**) with the commands' rules in the local settings.
func compoundGrantOption(q Query, rs RuleSet, parts []cmdPart, dirs []string) (o *GrantOption, compound bool) {
	var addDirs, readDirs, contents []string
	add := func(list *[]string, v string) {
		for _, x := range *list {
			if x == v {
				return
			}
		}
		*list = append(*list, v)
	}
	n := 0
	for _, part := range parts {
		words := strings.Fields(part.Text)
		if words[0] == "cd" || words[0] == "pushd" || words[0] == "popd" {
			return nil, false // the later paths depend on it: answered as a whole
		}
		paths := shellPaths(part.Raw, q.Home, shellCwd(q))
		if ReadOnlyShellCommand(part.Text) && !quotedDollar(parseShell(part.Text)) {
			for _, sp := range paths {
				if !filepath.IsAbs(sp.Path) || sp.Write || inWorkingDirs(dirs, sp.Path) || readRuleCovers(rs, q, sp.Path) {
					continue
				}
				n++
				if dir := dirOfPath(sp.Path); dir != "/" {
					add(&readDirs, dir)
				} else {
					add(&contents, part.Text)
				}
				break
			}
			continue
		}
		pq := q
		pq.Resource = part.Text
		if r := bestMatch(rs.All(), pq, func(r PolicyRule) bool { return r.Effect == Allow && r.ResourcePattern != "" }); r != nil {
			continue // allowed already
		}
		n++
		if part.Var {
			return nil, true // a variable in a command that is not read-only: nothing to remember
		}
		wrote := false
		if part.Piped {
			for _, sp := range paths {
				if sp.Write && filepath.IsAbs(sp.Path) {
					dir := dirOfPath(sp.Path)
					if dir == "/" {
						return nil, true // not seen in Claude Code: nothing offered
					}
					add(&addDirs, dir)
					wrote = true
					break
				}
			}
		}
		if !wrote {
			add(&contents, compoundRuleFor(part.Text))
		}
	}
	if n < 2 {
		return nil, false
	}
	if len(addDirs) > 1 {
		return nil, true // one answer adds one directory
	}
	rules := make([]string, 0, len(contents))
	for _, c := range contents {
		rules = append(rules, q.Tool+"("+c+")")
	}
	allDirs := append(append([]string{}, addDirs...), readDirs...)
	for i := range allDirs {
		allDirs[i] = filepath.ToSlash(allDirs[i])
	}
	switch {
	case len(allDirs) == 0:
		return commandsOption(q, rules, contents), true
	case len(rules) == 0:
		o = &GrantOption{Scope: ScopeSession}
		switch {
		case len(addDirs) == 1 && len(readDirs) <= 1:
			o.AddDir = addDirs[0]
			if len(readDirs) == 1 {
				o.Rule = readDirRule(readDirs[0])
			}
			o.Label = "Yes, and always allow access to " + joinAnd(allDirs) + " from this project"
		case len(addDirs) == 1:
			// Several read directories with a written one were not
			// seen in Claude Code: the written one alone.
			o.AddDir = addDirs[0]
			o.Label = "Yes, and always allow access to " + allDirs[0] + " from this project"
		default:
			// Reads of several directories and nothing else were not
			// seen either: the first one, as for one command.
			o.Rule = readDirRule(readDirs[0])
			o.Label = "Yes, allow reading from " + allDirs[0] + " from this project"
		}
		return o, true
	}
	o = &GrantOption{Scope: ScopeLocal}
	for _, d := range readDirs {
		o.SettingsRules = append(o.SettingsRules, readSettingsRule(d))
	}
	o.SettingsRules = append(o.SettingsRules, rules...)
	if len(addDirs) == 1 {
		o.AddDir = addDirs[0]
	}
	if len(allDirs) == 1 && len(contents) == 1 {
		o.Label = "Yes, and allow access to " + allDirs[0] + " and " + contents[0] + " commands"
	} else {
		o.Label = "Yes, and allow " + joinAnd(allDirs) + " access and " + joinAnd(contents) + " commands"
	}
	return o, true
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
