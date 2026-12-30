package permissions

import (
	"path"
	"path/filepath"
	"strings"

	"github.com/sxh-io/sxh/internal/shellenv"
)

// Protected paths ("sensitive" in Claude Code 2.1.346, its `Am`, with
// its lists `Uyi`, `Xu` and `ocs`; docs/cc-parity/protected-paths-2.1.346.md):
// a write to repository state, sxh configuration, editor, build-tool and
// hook configuration and shell start-up files asks in default and
// acceptEdits mode, goes to the classifier in auto mode, is refused in
// dontAsk mode and runs in bypassPermissions mode. Only an allow rule
// naming the exact path lifts the prompt. sxh's .sxh plays Claude Code's
// .claude (the owner keeps .claude itself out, TOOL-74), .sxh.json its
// .claude.json. Names compare case-insensitively, and every component of
// the absolute path counts (OWN-066).
var (
	protectedDirs = map[string]bool{
		".git": true, ".sxh": true, ".vscode": true, ".idea": true, ".husky": true,
		".cargo": true, ".devcontainer": true, ".yarn": true, ".mvn": true, ".lefthook": true,
	}
	// protectedSeqs are runs of components (Claude Code's Xu).
	protectedSeqs = [][]string{
		{".config", "git"}, {".docker", "config.json"}, {".docker", "contexts"}, {".docker", "cli-plugins"},
	}
	protectedFiles = map[string]bool{
		".gitconfig": true, ".gitmodules": true, ".bashrc": true, ".bash_profile": true,
		".zshrc": true, ".zprofile": true, ".profile": true, ".zshenv": true, ".zlogin": true,
		".zlogout": true, ".bash_login": true, ".bash_aliases": true, ".bash_logout": true,
		".envrc": true, ".ripgreprc": true, ".mcp.json": true, ".sxh.json": true, ".npmrc": true,
		".yarnrc": true, ".yarnrc.yml": true, ".pnp.cjs": true, ".pnp.loader.mjs": true,
		".pnp.js": true, ".pnp.data.json": true, ".pnpmfile.cjs": true, "bunfig.toml": true,
		".bunfig.toml": true, ".bazelrc": true, ".bazelversion": true, ".bazeliskrc": true,
		".pre-commit-config.yaml": true, "lefthook.yml": true, ".lefthook.yml": true,
		"lefthook.yaml": true, ".lefthook.yaml": true, "gradle-wrapper.properties": true,
		"maven-wrapper.properties": true, ".devcontainer.json": true, "pyrightconfig.json": true,
	}
)

// ProtectedPath reports why a file path is protected ("" when it is not):
// one of its components is a protected directory (.git, .sxh, ...), a run
// of its components is a protected sequence (.config/git, ...), or its
// base name is a protected file (shell rc files, .gitconfig, ...). Give
// it the absolute path: every component counts, as in Claude Code.
func ProtectedPath(p string) string {
	if p == "" {
		return ""
	}
	clean := path.Clean(filepath.ToSlash(p))
	parts := strings.Split(clean, "/")
	for i, part := range parts {
		if strings.EqualFold(part, SettingsFolderName) && i+1 < len(parts) && strings.EqualFold(parts[i+1], "worktrees") {
			// The worktrees of `sxh -w` are kept in ~/.sxh/worktrees,
			// Claude Code's in .claude/worktrees, which it exempts
			// (OWN-132). What lies in one is judged by its own folders.
			continue
		}
		if protectedDirs[strings.ToLower(part)] {
			return part + "/ is a protected directory"
		}
	}
	for _, seq := range protectedSeqs {
		for i := 0; i+len(seq) <= len(parts); i++ {
			match := true
			for j, name := range seq {
				match = match && strings.ToLower(parts[i+j]) == name
			}
			if match {
				return strings.Join(seq, "/") + " is protected"
			}
		}
	}
	if base := parts[len(parts)-1]; protectedFiles[strings.ToLower(base)] {
		return base + " is a protected file"
	}
	return ""
}

// ProtectedPaths lists the protected directory and file names (for
// permission.rules.list and documentation); the sequences are listed
// with the directories.
func ProtectedPaths() (dirs, files []string) {
	for d := range protectedDirs {
		dirs = append(dirs, d)
	}
	for _, seq := range protectedSeqs {
		dirs = append(dirs, strings.Join(seq, "/"))
	}
	for f := range protectedFiles {
		files = append(files, f)
	}
	sortStrings(dirs)
	sortStrings(files)
	return dirs, files
}

// sensitiveText and configText are Claude Code 2.1.346's texts of a
// protected-path ask (its `vn`): a settings file and the project's
// .sxh/skills, agents and commands get the plain one, every other
// protected path the sensitive one.
func sensitiveText(p string) string {
	return "sxh requested permissions to edit " + p + " which is a sensitive file."
}

func configText(p string) string {
	return "sxh requested permissions to write to " + p + ", but you haven't granted it yet."
}

// protectedText is the ask of a write to the protected path abs.
func protectedText(abs, root, home string) string {
	if configPath(abs, root, home) {
		return configText(abs)
	}
	return sensitiveText(abs)
}

// configPath reports an sxh settings file (settings.json or
// settings.local.json in the project's or the home's .sxh) or a path in
// the project's .sxh/skills, .sxh/agents or .sxh/commands (Claude Code's
// `tl` and `rm`).
func configPath(abs, root, home string) bool {
	abs = filepath.Clean(abs)
	for _, base := range []string{root, home} {
		if base == "" {
			continue
		}
		dir := filepath.Join(base, SettingsFolderName)
		if filepath.Dir(abs) == dir && oneOf(filepath.Base(abs), "settings.json", "settings.local.json") {
			return true
		}
	}
	if root != "" {
		for _, sub := range []string{"skills", "agents", "commands"} {
			if strings.HasPrefix(abs, filepath.Join(root, SettingsFolderName, sub)+sep) {
				return true
			}
		}
	}
	return false
}

// Risk grades a request for the approval prompt: high-risk requests
// default the prompt focus to "No" and show a destructive-action warning.
type Risk string

const (
	RiskLow    Risk = "low"
	RiskMedium Risk = "medium"
	RiskHigh   Risk = "high"
)

// floorOf returns the reason a request must always ask, whatever the mode
// and the allow rules say: a write to a protected path or the removal of a
// critical path. "" means no floor.
//
// In bypassPermissions mode only the removal of a critical path keeps its
// floor, as in Claude Code: its "dangerous removal" check is the one that
// survives the mode, while writes to .git, .sxh and the other protected
// paths run without a prompt there (2.1.346 live,
// docs/cc-parity/protected-paths-2.1.346.md §2).
func floorOf(q Query) string {
	if why := criticalFloor(q); why != "" || q.Mode == ModeBypass {
		return why
	}
	return protectedFloor(q)
}

// protectedFloor is the ask of a write to a protected path ("" when the
// call writes none).
func protectedFloor(q Query) string {
	switch {
	case isShellTool(q.Effects):
		if t := protectedShellTarget(q.Resource, shellCwd(q), q.Home); t != "" {
			return protectedText(t, q.WorkspaceRoot, q.Home)
		}
	case isFileEditTool(q.Tool):
		if p := protectedFileOf(q); p != "" {
			return protectedText(p, q.WorkspaceRoot, q.Home)
		}
	case q.Tool == enterWorktreeTool:
		return worktreeMoveText(q)
	}
	return ""
}

// protectedShellTarget finds a protected path among the output
// redirections and file-command arguments of a shell command, and
// returns it absolute (as written when it cannot be made absolute).
func protectedShellTarget(cmd, cwd, home string) string {
	check := func(t string) string {
		a := absFrom(t, cwd, home)
		if a == "" {
			a = t
		}
		if ProtectedPath(a) != "" {
			return a
		}
		return ""
	}
	p := parseShell(cmd)
	for _, t := range p.Redirects {
		if a := check(t); a != "" {
			return a
		}
	}
	for _, seg := range p.Segments {
		argv := stripWrappers(seg)
		if len(argv) < 2 || !(fileCommands[argv[0]] || oneOf(argv[0], "tee", "sed", "ln", "chmod", "chown", "truncate", "install")) {
			continue
		}
		for _, a := range writeOperands(argv) {
			if r := check(a); r != "" {
				return r
			}
		}
		if argv[0] == "cp" {
			// A source asks too, but for the files of a skill, an agent
			// or a command (Claude Code 2.1.346 and 2.1.354, live).
			read, _ := cpOperands(argv[1:])
			for _, a := range read {
				if r := check(a); r != "" && !readableConfig(r) {
					return r
				}
			}
		}
	}
	return ""
}

// sedInPlace reports whether a sed call edits its files (-i, -Ei,
// --in-place, --in-place=.bak).
func sedInPlace(args []string) bool {
	for _, a := range args {
		if a == "--" {
			return false
		}
		if a == "--in-place" || strings.HasPrefix(a, "--in-place=") ||
			(strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "--") && strings.ContainsRune(a, 'i')) {
			return true
		}
	}
	return false
}

// cpOperands splits the operands of a cp call into what it reads and
// what it writes: the last operand is the destination, unless -t (or
// --target-directory) names it. A call it cannot split (one operand,
// a target option without its value) has every operand as written.
func cpOperands(args []string) (read, written []string) {
	var ops []string
	target, flags := "", true
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case flags && a == "--":
			flags = false
		case flags && (a == "-t" || a == "--target-directory"):
			if i+1 >= len(args) {
				return nil, positional(args)
			}
			i++
			target = args[i]
		case flags && strings.HasPrefix(a, "--target-directory="):
			target = strings.TrimPrefix(a, "--target-directory=")
		case flags && strings.HasPrefix(a, "-t") && !strings.HasPrefix(a, "--") && len(a) > 2:
			target = a[2:]
		case flags && strings.HasPrefix(a, "-") && a != "-":
		default:
			ops = append(ops, a)
		}
	}
	if target != "" {
		return ops, []string{target}
	}
	if len(ops) < 2 {
		return nil, ops
	}
	return ops[:len(ops)-1], ops[len(ops)-1:]
}

// writeOperands lists the operands a file command creates, changes or
// removes. cp only reads its sources and sed without -i only reads its
// files (Claude Code 2.1.346: "Fixed cp and sed asking for permission
// to edit files in skill, agent, command and --plugin-dir folders when
// they only read them"), so those are not write targets.
func writeOperands(argv []string) []string {
	if len(argv) < 2 {
		return nil
	}
	switch argv[0] {
	case "cp":
		_, written := cpOperands(argv[1:])
		return written
	case "sed":
		if !sedInPlace(argv[1:]) {
			return nil
		}
	}
	var out []string
	for _, a := range argv[1:] {
		if !strings.HasPrefix(a, "-") {
			out = append(out, a)
		}
	}
	return out
}

// riskOf grades a request (see Risk). Only the removal of a critical
// path and a dangerous command are high risk: a protected-path write is
// graded as any edit, as Claude Code's prompt shows it (no warning, focus
// on Yes; OWN-066).
func riskOf(q Query, floor string) Risk {
	if criticalFloor(q) != "" {
		return RiskHigh
	}
	switch {
	case isShellTool(q.Effects):
		if dangerousShell(q.Resource) {
			return RiskHigh
		}
		if ReadOnlyShellCommand(q.Resource) {
			return RiskLow
		}
		return RiskMedium
	case isFileEditTool(q.Tool):
		if outsidePath(q) {
			return RiskMedium // outside the working directories
		}
		return RiskLow
	case len(q.Effects) == 0, hasClass(q.Effects, EffectClassWrite), hasClass(q.Effects, EffectClassNetwork):
		return RiskMedium
	}
	return RiskLow
}

// criticalFloor is the floor of a shell command that removes a critical
// path (the file system root, the home directory, the workspace itself).
func criticalFloor(q Query) string {
	if !isShellTool(q.Effects) {
		return ""
	}
	_, kind := criticalRemoval(q.Resource, q.WorkspaceRoot, q.Cwd, q.Home)
	return criticalText(kind)
}

// Claude Code's texts for a removal that always asks. The working
// directory's is 2.1.348's, the drive's 2.1.346's; the home folder's
// first sentence is the 2.1.347 rm guard's (shellenv/rmguard.go).
const (
	removalWorkDirText = "This command could remove the working directory, the directory sxh was started in, or one of their parent directories. This requires explicit approval and cannot be auto-allowed by permission rules.\n\nIf you meant to remove only a link, run rm on the link with no trailing slash."
	removalDriveText   = "This command would remove a mounted drive, the folder that holds mounted drives, or a file or folder at the top level of a drive. This requires explicit approval and cannot be auto-allowed by permission rules.\n\nIf you meant something deeper inside, name it by its full path."
	removalHomeText    = shellenv.RmGuardRefusal + " This requires explicit approval and cannot be auto-allowed by permission rules."
)

func criticalText(kind string) string {
	switch kind {
	case removalWorkDir:
		return removalWorkDirText
	case removalDrive:
		return removalDriveText
	case removalHome:
		return removalHomeText
	case removalSubst:
		return removalSubstText
	case removalUnread:
		return removalUnreadText
	case removalUnreadRm:
		return removalUnreadRmText
	}
	return ""
}
