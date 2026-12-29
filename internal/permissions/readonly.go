package permissions

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/sxh-io/sxh/internal/tools"
)

// The read-only classifier: the shell commands Claude Code 2.1.339 runs
// without asking in every permission mode, once no deny or ask rule
// matched and every path the command names is inside the working
// directories (its src/tools/BashTool/readOnlyValidation.ts and
// src/utils/shell/readOnlyCommandValidation.ts, as its bundle lists
// them: READONLY_COMMANDS, READONLY_NOARGS, READONLY_EXACT,
// COMMAND_ALLOWLIST and the git, gh and docker read-only subcommands).
// The same classifier answers plan mode (a read-only command runs) and
// auto mode (it needs no classifier request).

// readOnlyAnyArgs are Claude Code's READONLY_COMMANDS: read-only with
// any arguments, as long as the arguments carry none of the characters
// `<>()$`|{}&;` (Claude Code's `^cmd(?:\s|$)[^<>()$`|{}&;\n\r]*$`).
var readOnlyAnyArgs = map[string]bool{
	"cal": true, "uptime": true, "cat": true, "head": true, "tail": true, "wc": true,
	"stat": true, "strings": true, "hexdump": true, "od": true, "nl": true, "id": true,
	"uname": true, "free": true, "df": true, "du": true, "locale": true, "groups": true,
	"nproc": true, "basename": true, "dirname": true, "realpath": true, "cut": true,
	"paste": true, "tr": true, "column": true, "tac": true, "rev": true, "fold": true,
	"expand": true, "unexpand": true, "fmt": true, "comm": true, "cmp": true,
	"numfmt": true, "readlink": true, "diff": true, "true": true, "false": true,
	"sleep": true, "type": true, "expr": true, "seq": true, "tsort": true, "pr": true,
	"echo": true, "ls": true, "cd": true,
}

// readOnlyNoArgs are Claude Code's READONLY_NOARGS: read-only alone.
var readOnlyNoArgs = map[string]bool{"pwd": true, "whoami": true, "alias": true}

// readOnlyExact are Claude Code's READONLY_EXACT, with "sxh" for the
// program's own name.
var readOnlyExact = map[string]bool{
	"sxh -h": true, "sxh --help": true, "node -v": true, "node --version": true,
	"python --version": true, "python3 --version": true, "ip addr": true,
}

// argKind is what a safe flag takes.
type argKind int

const (
	argNone     argKind = iota // a switch
	argString                  // any word
	argNumber                  // digits
	argChar                    // one character
	argPair                    // two words (jq --arg name value)
	argOptional                // a switch, or --flag=value (grep --color[=WHEN])
)

// roSpec is one entry of Claude Code's COMMAND_ALLOWLIST: the flags the
// command may carry, and an extra check of the whole argument list.
type roSpec struct {
	flags map[string]argKind
	// anyFlag accepts every flag except those in deny (a command whose
	// safe set is "all but these", as Claude Code's find).
	anyFlag bool
	deny    []string
	// noDoubleDash: "--" does not end the options.
	noDoubleDash bool
	extra        func(args []string) bool
}

func flagSet(kind argKind, names ...string) map[string]argKind {
	m := make(map[string]argKind, len(names))
	for _, n := range names {
		m[n] = kind
	}
	return m
}

func mergeFlags(sets ...map[string]argKind) map[string]argKind {
	m := map[string]argKind{}
	for _, s := range sets {
		for k, v := range s {
			m[k] = v
		}
	}
	return m
}

var (
	grepFlags = mergeFlags(
		flagSet(argNone, "-F", "--fixed-strings", "-G", "--basic-regexp", "-E", "--extended-regexp",
			"-P", "--perl-regexp", "-i", "--ignore-case", "--no-ignore-case", "-y", "-v", "--invert-match",
			"-w", "--word-regexp", "-x", "--line-regexp", "-c", "--count",
			"-L", "--files-without-match", "-l", "--files-with-matches", "-o", "--only-matching",
			"-q", "--quiet", "--silent", "-s", "--no-messages", "-b", "--byte-offset",
			"-H", "--with-filename", "-h", "--no-filename", "-n", "--line-number", "-T", "--initial-tab",
			"-u", "--unix-byte-offsets", "-Z", "--null", "-z", "--null-data", "-a", "--text",
			"-I", "-r", "--recursive", "-R", "--dereference-recursive", "--line-buffered",
			"-U", "--binary", "--help", "-V", "--version"),
		flagSet(argOptional, "--color", "--colour"),
		flagSet(argString, "-e", "--regexp", "-f", "--file", "--label", "--binary-files", "-D", "--devices",
			"-d", "--directories", "--exclude", "--exclude-from", "--exclude-dir", "--include",
			"--group-separator"),
		flagSet(argNumber, "-m", "--max-count", "-A", "--after-context", "-B", "--before-context",
			"-C", "--context"),
		flagSet(argNone, "--no-group-separator"),
	)
	rgFlags = mergeFlags(
		flagSet(argNone, "-i", "--ignore-case", "-S", "--smart-case", "-s", "--case-sensitive",
			"-F", "--fixed-strings", "-w", "--word-regexp", "-x", "--line-regexp", "-v", "--invert-match",
			"-c", "--count", "--count-matches", "-l", "--files-with-matches", "--files-without-match",
			"-n", "--line-number", "-N", "--no-line-number", "-o", "--only-matching", "-H", "--with-filename",
			"-I", "--no-filename", "--heading", "--no-heading", "-q", "--quiet", "--column", "--no-column",
			"--hidden", "--no-hidden", "--no-ignore", "--no-ignore-vcs", "--no-ignore-parent",
			"--no-ignore-dot", "--no-ignore-global", "--no-ignore-exclude", "-u", "-uu", "-uuu", "--unrestricted",
			"-a", "--text", "-z", "--search-zip", "-L", "--follow", "--json", "--stats", "--help", "-h",
			"-V", "--version", "--debug", "--trace", "-P", "--pcre2", "-U", "--multiline", "--multiline-dotall",
			"--no-messages", "--files", "--null", "-0", "--trim", "-p", "--pretty", "--vimgrep",
			"--type-list", "-b", "--byte-offset", "--passthru", "--no-config", "--one-file-system",
			"--crlf", "--no-unicode", "--line-buffered", "--block-buffered", "--sort-files",
			"--include-zero", "--no-require-git", "-.", "--binary", "--no-binary"),
		flagSet(argString, "-e", "--regexp", "-f", "--file", "-g", "--glob", "--iglob", "-t", "--type",
			"-T", "--type-not", "--type-add", "--color", "--colors", "-r", "--replace", "--sort", "--sortr",
			"-E", "--encoding", "--engine", "--path-separator", "--field-match-separator",
			"--field-context-separator", "--context-separator", "--ignore-file", "-j", "--threads",
			"-M", "--max-columns", "--max-filesize", "--regex-size-limit", "--dfa-size-limit"),
		flagSet(argNumber, "-m", "--max-count", "-d", "--max-depth", "--maxdepth", "-A", "--after-context",
			"-B", "--before-context", "-C", "--context"),
	)
	sortFlags = mergeFlags(
		flagSet(argNone, "-b", "--ignore-leading-blanks", "-d", "--dictionary-order", "-f", "--ignore-case",
			"-g", "--general-numeric-sort", "-h", "--human-numeric-sort", "-i", "--ignore-nonprinting",
			"-M", "--month-sort", "-n", "--numeric-sort", "-R", "--random-sort", "-r", "--reverse",
			"-s", "--stable", "-u", "--unique", "-V", "--version-sort", "-z", "--zero-terminated",
			"-c", "--check", "-C", "--merge", "-m", "--debug", "--help", "--version"),
		flagSet(argString, "--sort", "-k", "--key", "-t", "--field-separator", "-S", "--buffer-size",
			"--random-source", "-T", "--temporary-directory", "--check"),
		flagSet(argNumber, "--parallel", "--batch-size"),
	)
	uniqFlags = mergeFlags(
		flagSet(argNone, "-c", "--count", "-d", "--repeated", "-D", "-i", "--ignore-case", "-u", "--unique",
			"-z", "--zero-terminated", "--help", "--version"),
		flagSet(argString, "--all-repeated", "--group"),
		flagSet(argNumber, "-f", "--skip-fields", "-s", "--skip-chars", "-w", "--check-chars"),
	)
	checksumFlags = mergeFlags(
		flagSet(argNone, "-b", "--binary", "-t", "--text", "-c", "--check", "--ignore-missing", "--quiet",
			"--status", "--strict", "-w", "--warn", "-z", "--zero", "--tag", "--help", "--version"),
	)
	base64Flags = mergeFlags(
		flagSet(argNone, "-d", "--decode", "-i", "--ignore-garbage", "-D", "--help", "--version"),
		flagSet(argNumber, "-w", "--wrap", "-b", "--break"),
	)
	jqFlags = mergeFlags(
		flagSet(argNone, "-e", "--exit-status", "-r", "--raw-output", "--raw-output0", "-j", "--join-output",
			"-a", "--ascii-output", "-c", "--compact-output", "-C", "--color-output", "-M", "--monochrome-output",
			"-S", "--sort-keys", "--tab", "-n", "--null-input", "-s", "--slurp", "-R", "--raw-input",
			"--args", "--jsonargs", "--seq", "--stream", "--stream-errors", "-h", "--help", "-V", "--version",
			"--unbuffered"),
		flagSet(argString, "-f", "--from-file", "-L"),
		flagSet(argNumber, "--indent"),
		flagSet(argPair, "--arg", "--argjson", "--slurpfile", "--rawfile"),
	)
	fileFlags = mergeFlags(
		flagSet(argNone, "-b", "--brief", "-i", "--mime", "--mime-type", "--mime-encoding", "--apple",
			"-c", "--checking-printout", "-0", "--print0", "--help", "-v", "--version", "-h",
			"--no-dereference", "-L", "--dereference", "-k", "--keep-going", "-l", "--list", "-n",
			"--no-buffer", "-N", "--no-pad", "-p", "--preserve-date", "-r", "--raw", "-s",
			"--special-files", "-z", "--uncompress", "-Z", "--uncompress-noreport", "-E", "-S", "--no-sandbox"),
		flagSet(argString, "-e", "--exclude", "--exclude-quiet", "-f", "--files-from", "-F", "--separator",
			"-m", "--magic-file", "-P", "--parameter", "--extension"),
	)
	treeFlags = mergeFlags(
		flagSet(argNone, "-a", "-d", "-l", "-f", "-x", "-i", "-q", "-N", "-Q", "-p", "-u", "-g", "-s", "-h",
			"--si", "--du", "-D", "-F", "--inodes", "--device", "-v", "-t", "-c", "-U", "-r", "--dirsfirst",
			"--filesfirst", "-n", "-C", "-A", "-S", "--noreport", "--prune", "--gitignore", "--ignore-case",
			"--matchdirs", "--metafirst", "-J", "-X", "--help", "--version", "--fromfile", "--fromtabfile",
			"--condense", "--info", "--hyperlink"),
		flagSet(argString, "-P", "-I", "--gitfile", "--timefmt", "--sort", "--charset", "--hintro", "--houtro",
			"--infofile", "--scheme", "--authority"),
		flagSet(argNumber, "-L", "--filelimit"),
	)
	dateFlags = mergeFlags(
		flagSet(argNone, "-u", "--utc", "--universal", "-R", "--rfc-email", "--help", "--version", "--debug", "-j"),
		flagSet(argString, "-d", "--date", "-r", "--reference", "--rfc-3339", "-I", "--iso-8601", "-f", "--file", "-v", "-z"),
	)
	hostnameFlags = flagSet(argNone, "-f", "--fqdn", "--long", "-s", "--short", "-i", "--ip-address",
		"-I", "--all-ip-addresses", "-d", "--domain", "-a", "--alias", "-A", "--all-fqdns", "-y", "--yp", "--nis",
		"-v", "--verbose", "-h", "--help", "-V", "--version")
	whichFlags = flagSet(argNone, "-a", "-s", "--all", "--skip-alias", "--skip-functions", "--skip-dot",
		"--skip-tilde", "--show-dot", "--show-tilde", "--read-alias", "--read-functions", "--tty-only",
		"-v", "-V", "--version", "--help")
	sedFlags = mergeFlags(
		flagSet(argNone, "-n", "--quiet", "--silent", "-E", "-r", "--regexp-extended", "-s", "--separate",
			"-z", "--null-data", "-u", "--unbuffered", "--posix", "--debug", "--sandbox", "--help", "--version"),
		flagSet(argString, "-e", "--expression"),
		flagSet(argNumber, "-l", "--line-length"),
	)
)

// readOnlyFlagged are Claude Code's COMMAND_ALLOWLIST entries: commands
// that are read-only with the safe flags only.
var readOnlyFlagged = map[string]roSpec{
	"grep":      {flags: grepFlags},
	"egrep":     {flags: grepFlags},
	"fgrep":     {flags: grepFlags},
	"rg":        {flags: rgFlags},
	"sort":      {flags: sortFlags},
	"uniq":      {flags: uniqFlags, extra: func(a []string) bool { return len(positional(a)) <= 1 }},
	"sha256sum": {flags: checksumFlags},
	"sha1sum":   {flags: checksumFlags},
	"md5sum":    {flags: checksumFlags},
	"base64":    {flags: base64Flags},
	"jq":        {flags: jqFlags},
	"file":      {flags: fileFlags},
	"tree":      {flags: treeFlags},
	"which":     {flags: whichFlags},
	// date sets the clock with -s or with a bare MMDDhhmm operand: only a
	// +FORMAT operand is read-only.
	"date": {flags: dateFlags, extra: func(a []string) bool {
		for _, p := range positional(a) {
			if !strings.HasPrefix(p, "+") {
				return false
			}
		}
		return true
	}},
	// hostname NAME sets the host name.
	"hostname": {flags: hostnameFlags, extra: func(a []string) bool { return len(positional(a)) == 0 }},
	"sed":      {flags: sedFlags, extra: sedReadOnly},
	// find: every flag but the ones that run, delete or write.
	"find": {anyFlag: true, noDoubleDash: true, deny: []string{"-delete", "-exec", "-execdir", "-ok", "-okdir",
		"-fprint", "-fprint0", "-fprintf", "-fls", "-files0-from"}},
	// printf -v assigns a variable.
	"printf": {flags: map[string]argKind{}},
	"test":   {anyFlag: true, noDoubleDash: true, deny: []string{"-v", "-R", "-a", "-o"}},
	"fd":     {anyFlag: true, deny: []string{"-x", "--exec", "-X", "--exec-batch", "-l", "--list-details"}},
	"fdfind": {anyFlag: true, deny: []string{"-x", "--exec", "-X", "--exec-batch", "-l", "--list-details"}},
	"man":    {anyFlag: true, deny: []string{"-P", "--pager", "-H", "--html", "-X", "--gxditview", "-T", "--troff-device", "-Z", "--ditroff", "-t", "--troff", "-l", "--local-file"}},
	"help":   {anyFlag: true},
	"ps": {anyFlag: true, extra: func(a []string) bool {
		// BSD-style "e" prints every process's environment.
		for _, x := range a {
			if !strings.HasPrefix(x, "-") && strings.ContainsRune(x, 'e') {
				return false
			}
		}
		return true
	}},
	"netstat":  {anyFlag: true},
	"ss":       {anyFlag: true, deny: []string{"-K", "--kill", "-D", "--diag", "-F", "--filter"}},
	"lsof":     {anyFlag: true},
	"pgrep":    {anyFlag: true},
	"tput":     {anyFlag: true, deny: []string{"-S"}},
	"aki":      {anyFlag: true},
	"arch":     {flags: map[string]argKind{}, extra: func(a []string) bool { return len(a) == 0 }},
	"history":  {flags: map[string]argKind{}, extra: func(a []string) bool { return len(a) <= 1 && (len(a) == 0 || isDigits(a[0])) }},
	"ifconfig": {flags: flagSet(argNone, "-a", "-s", "-l", "-v", "-L"), extra: func(a []string) bool { return len(positional(a)) <= 1 }},
}

// validFlags checks every flag of args against spec. Operands are free.
func validFlags(args []string, spec roSpec) bool {
	val := func(k argKind, v string) bool {
		switch k {
		case argNumber:
			return isDigits(v)
		case argChar:
			return len([]rune(v)) == 1
		}
		return true
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" && !spec.noDoubleDash {
			return true
		}
		if !strings.HasPrefix(a, "-") || a == "-" {
			continue
		}
		if spec.anyFlag {
			name, _, _ := strings.Cut(a, "=")
			for _, d := range spec.deny {
				if name == d || strings.HasPrefix(d, "-fprint") && strings.HasPrefix(name, "-fprint") {
					return false
				}
			}
			continue
		}
		if strings.HasPrefix(a, "--") {
			name, v, has := strings.Cut(a, "=")
			k, ok := spec.flags[name]
			if !ok {
				return false
			}
			if k == argOptional {
				continue
			}
			if k == argNone {
				if has {
					return false
				}
				continue
			}
			if !has {
				if i+1 >= len(args) {
					return false
				}
				i++
				v = args[i]
			}
			if !val(k, v) {
				return false
			}
			if k == argPair {
				if i+1 >= len(args) {
					return false
				}
				i++
			}
			continue
		}
		if k, ok := spec.flags[a]; ok {
			if k != argNone && k != argOptional {
				if i+1 >= len(args) || !val(k, args[i+1]) {
					return false
				}
				i++
				if k == argPair {
					if i+1 >= len(args) {
						return false
					}
					i++
				}
			}
			continue
		}
		// A bundle of short switches, the last one possibly with its
		// value attached (-rn, -A3, -n5).
		for j := 1; j < len(a); j++ {
			k, ok := spec.flags["-"+string(a[j])]
			if !ok {
				return false
			}
			if k == argNone {
				continue
			}
			if k == argPair {
				return false
			}
			v := a[j+1:]
			if v == "" {
				if i+1 >= len(args) {
					return false
				}
				i++
				v = args[i]
			}
			if !val(k, v) {
				return false
			}
			break
		}
	}
	return true
}

// sedPrint and sedSubst are the sed scripts Claude Code allows: line
// printing (`p`, `5p`, `1,10p`, `$p`) and a substitution without the w
// (write) and e (execute) flags.
var (
	sedPrint = regexp.MustCompile(`^(?:(?:\d+|\$)(?:,(?:\d+|\$))?)?[pdq]$|^/[^/]*/(?:,/[^/]*/)?[pd]$`)
	sedSubst = regexp.MustCompile(`^s(.).*$`)
)

// sedScriptReadOnly checks one sed script.
func sedScriptReadOnly(script string) bool {
	for _, part := range strings.FieldsFunc(script, func(r rune) bool { return r == ';' || r == '\n' }) {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if sedPrint.MatchString(part) {
			continue
		}
		if !sedSubst.MatchString(part) {
			return false
		}
		delim := part[1:2]
		if delim == "\\" || delim == "\n" {
			return false
		}
		fields := strings.Split(part[2:], delim)
		if len(fields) != 3 {
			return false
		}
		for _, f := range fields[2] {
			if !strings.ContainsRune("gpiImM0123456789", f) {
				return false
			}
		}
	}
	return true
}

// sedReadOnly: sed prints only (no -i, every script a print or a
// substitution that neither writes nor executes).
func sedReadOnly(args []string) bool {
	scripted := false
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "-e" || a == "--expression":
			if i+1 >= len(args) || !sedScriptReadOnly(args[i+1]) {
				return false
			}
			scripted = true
			i++
		case strings.HasPrefix(a, "--expression="):
			if !sedScriptReadOnly(strings.TrimPrefix(a, "--expression=")) {
				return false
			}
			scripted = true
		case a == "-l" || a == "--line-length":
			i++
		case strings.HasPrefix(a, "-") && a != "-":
		default:
			if !scripted {
				if !sedScriptReadOnly(a) {
					return false
				}
				scripted = true
			}
		}
	}
	return scripted
}

// gitReadOnlySubcommands only observe the repository whatever their
// arguments (except the generic output-to-file flags checked separately).
var gitReadOnlySubcommands = map[string]bool{
	"status": true, "log": true, "diff": true, "show": true, "shortlog": true,
	"blame": true, "describe": true, "rev-parse": true, "rev-list": true,
	"ls-files": true, "ls-tree": true, "ls-remote": true, "cat-file": true, "merge-base": true,
	"grep": true, "whatchanged": true, "name-rev": true, "cherry": true,
	"count-objects": true, "show-ref": true, "for-each-ref": true,
	"diff-tree": true, "diff-files": true, "diff-index": true,
	"check-ignore": true, "version": true, "help": true, "--version": true,
}

var gitBranchListFlags = map[string]bool{
	"-a": true, "-r": true, "-v": true, "-vv": true, "--all": true, "--remotes": true,
	"--list": true, "-l": true, "--show-current": true, "--verbose": true,
	"--no-color": true, "--color": true, "--merged": true, "--no-merged": true,
	"--contains": true, "--no-contains": true, "--no-column": true, "--column": true,
}

func readOnlyGit(args []string) bool {
	// An option before the subcommand asks, -C and --no-pager included
	// (Claude Code 2.1.354, live: docs/cc-parity/captures/cc-2.1.354/
	// write-wildcards).
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		return false
	}
	sub, rest := args[0], args[1:]
	if anyArg(rest, func(a string) bool {
		return hasPrefixAny(a, "--output", "--exec", "--upload-pack", "--open-files-in-pager", "--ext-diff", "--textconv") || a == "-O"
	}) {
		return false
	}
	if gitReadOnlySubcommands[sub] {
		return true
	}
	switch sub {
	case "branch":
		listing := len(rest) == 0
		for _, a := range rest {
			if !strings.HasPrefix(a, "-") {
				continue
			}
			name := a
			if k := strings.IndexByte(a, '='); k > 0 {
				name = a[:k]
			}
			if !gitBranchListFlags[name] && name != "--sort" && name != "--format" {
				return false
			}
			listing = true
		}
		// "git branch <name>" creates a branch; a name is only a pattern
		// or commit next to a listing flag.
		return listing
	case "remote":
		return len(rest) == 0 || (len(rest) == 1 && oneOf(rest[0], "-v", "--verbose")) || rest[0] == "get-url" || (rest[0] == "show" && len(rest) <= 2)
	case "tag":
		if len(rest) == 0 {
			return true
		}
		return oneOf(rest[0], "-l", "--list", "-n")
	case "stash":
		return len(rest) > 0 && oneOf(rest[0], "list", "show")
	case "config":
		return len(rest) > 0 && oneOf(rest[0], "--get", "--get-all", "--get-regexp", "--list", "-l")
	case "reflog":
		return len(rest) == 0 || rest[0] == "show"
	case "worktree":
		return len(rest) >= 1 && rest[0] == "list"
	}
	return false
}

// ghReadOnly are Claude Code's GH_READ_ONLY_COMMANDS.
var ghReadOnly = map[string]map[string]bool{
	"pr":       {"view": true, "list": true, "diff": true, "checks": true, "status": true},
	"issue":    {"view": true, "list": true, "status": true},
	"run":      {"view": true, "list": true},
	"workflow": {"view": true, "list": true},
	"repo":     {"view": true},
	"release":  {"view": true, "list": true},
	"auth":     {"status": true},
}

func readOnlyGh(args []string) bool {
	if len(args) == 0 {
		return false
	}
	if anyArg(args, func(a string) bool { return a == "--web" || a == "-w" }) {
		return false
	}
	if args[0] == "api" {
		// GET only: a method other than GET, or a field or body (which
		// makes gh send a POST), is not read-only.
		for i := 1; i < len(args); i++ {
			a := args[i]
			switch {
			case a == "-X" || a == "--method":
				if i+1 >= len(args) || !strings.EqualFold(args[i+1], "GET") {
					return false
				}
				i++
			case strings.HasPrefix(a, "--method="):
				if !strings.EqualFold(strings.TrimPrefix(a, "--method="), "GET") {
					return false
				}
			case strings.HasPrefix(a, "-X") && len(a) > 2:
				if !strings.EqualFold(a[2:], "GET") {
					return false
				}
			case oneOf(a, "-f", "-F", "--field", "--raw-field", "--input") ||
				hasPrefixAny(a, "--field=", "--raw-field=", "--input="):
				return false
			}
		}
		return len(args) > 1
	}
	subs, ok := ghReadOnly[args[0]]
	return ok && len(args) > 1 && subs[args[1]]
}

// dockerReadOnly are Claude Code's DOCKER_READ_ONLY_COMMANDS.
var dockerReadOnly = map[string]bool{"ps": true, "images": true, "logs": true, "inspect": true}

// readOnlySegment reports whether one simple command is read-only.
func readOnlySegment(argv []string) bool {
	if prog := xargsProgram(argv); len(prog) > 0 && strings.ContainsAny(prog[0], "*?[") {
		// Claude Code 2.1.348: "Not a simple read-only command: xargs
		// could run a different program" (a wildcard names it).
		return false
	}
	argv = stripWrappers(argv)
	if len(argv) == 0 {
		return false
	}
	name, args := argv[0], argv[1:]
	if readOnlyExact[strings.Join(argv, " ")] {
		return true
	}
	if readOnlyNoArgs[name] {
		return len(args) == 0
	}
	if name == "echo" {
		// The callers know that its words are plain text, so they may hold
		// any character: a "$" in single quotes runs (Claude Code 2.1.354,
		// D354-78, live: docs/cc-parity/captures/cc-2.1.354/quoted-dollar).
		return true
	}
	if readOnlyAnyArgs[name] {
		return !anyArg(args, func(a string) bool { return strings.ContainsAny(a, "<>()$`|{}&;") })
	}
	switch name {
	case "git":
		return readOnlyGit(args)
	case "gh":
		return readOnlyGh(args)
	case "docker":
		return len(args) > 0 && dockerReadOnly[args[0]]
	}
	spec, ok := readOnlyFlagged[name]
	if !ok {
		return false
	}
	if !validFlags(args, spec) {
		return false
	}
	return spec.extra == nil || spec.extra(args)
}

// ReadOnlyShellCommand reports whether cmd is read-only as Claude Code
// classifies it: every simple command is read-only (ls, cat, grep with
// its safe flags, git status, ...), nothing is redirected to a file, the
// command line contains nothing that cannot be checked statically
// (expansions, substitutions, background jobs, assignments), there is at
// most one cd ("Multiple directory changes in one command require
// approval for clarity"), and a cd is not combined with git ("Compound
// commands with cd and git require permission checks for enhanced
// security"). The paths it names are checked by the caller.
func ReadOnlyShellCommand(cmd string) bool {
	return readOnlyParse(cmd, parseShell(cmd))
}

// readOnlyParse is ReadOnlyShellCommand of a command already read.
func readOnlyParse(cmd string, p shellParse) bool {
	// A plain variable whose value is known ($HOME) does not stop the
	// check where only echo prints it: Claude Code 2.1.351 runs
	// `echo $HOME` as a read-only command (live, -p: permission_decision
	// accept/subcommandResults). A command that reads files keeps asking:
	// its paths are checked as written.
	known := p.VarOnly && variableReason(cmd) == ""
	if (p.Opaque && !known) || len(p.Redirects) > 0 || len(p.Segments) == 0 {
		return false
	}
	cds, git := 0, false
	for _, seg := range p.Segments {
		if known && strings.Contains(strings.Join(seg, " "), "$") {
			if stripWrappers(seg)[0] != "echo" {
				return false
			}
			// The known variable stands for its value, plain text.
			plain := make([]string, len(seg))
			for i, w := range seg {
				plain[i] = strings.ReplaceAll(w, "$", "")
			}
			seg = plain
		}
		if !readOnlySegment(seg) {
			return false
		}
		switch stripWrappers(seg)[0] {
		case "cd":
			cds++
		case "git":
			git = true
		}
	}
	return cds <= 1 && !(cds == 1 && git)
}

// bareRepoIndicators reports whether dir looks like a git directory
// outside a .git folder (HEAD, objects and refs side by side): git run
// there would read its configuration and hooks, so Claude Code asks
// before a git command ("The current directory has bare-repo indicators
// (HEAD/objects/refs outside a .git/ directory)").
func bareRepoIndicators(dir string) bool {
	if dir == "" || filepath.Base(dir) == ".git" {
		return false
	}
	for _, name := range []string{"HEAD", "objects", "refs"} {
		if _, err := os.Lstat(filepath.Join(dir, name)); err != nil {
			return false
		}
	}
	return true
}

// runsGit reports whether a command line runs git.
func runsGit(cmd string) bool {
	for _, seg := range parseShell(cmd).Segments {
		if argv := stripWrappers(seg); len(argv) > 0 && argv[0] == "git" {
			return true
		}
	}
	return false
}

// readOnlyReason is the verdict reason of a read-only command allowed
// outside auto mode.
const readOnlyReason = tools.ReadOnlyAllowReason

// readOnlyShellCall reports whether q is a read-only shell command that
// runs without asking: read-only as Claude Code classifies it, naming no
// path outside the working directories, on no protected path, matched by
// no ask rule somebody wrote, not git in a directory with bare-repo
// indicators, and not under a daemon configuration that denies by
// default (sxh's own stricter policy).
func readOnlyShellCall(q Query, rs RuleSet, floor string) bool {
	p := parseShell(q.Resource)
	return ReadOnlyShellCommand(q.Resource) && !quotedDollar(p) && !(q.HostPrompts && p.Opaque && !ruledWithoutVars(q, rs)) && runsUnasked(q, rs, floor)
}

// ruledWithoutVars reports an allow rule for a command that echoes $HOME.
// Without one Claude Code 2.1.354 asks an SDK host about it, though it
// runs in the terminal and in plain -p (live: docs/cc-parity/captures/
// cc-2.1.354/quoted-dollar).
func ruledWithoutVars(q Query, rs RuleSet) bool {
	q.Resource = strings.ReplaceAll(q.Resource, "$", "")
	return bestMatch(rs.All(), q, func(r PolicyRule) bool { return r.Effect == Allow }) != nil
}

// quotedDollar reports a "$" or a backquote that is only text in an
// argument of a command other than echo. Claude Code 2.1.354 asks before
// such a command though it only reads (a grep for "a$" at a line's end).
func quotedDollar(p shellParse) bool {
	for _, seg := range p.Segments {
		argv := stripWrappers(seg)
		if len(argv) > 1 && argv[0] != "echo" && anyArg(argv[1:], func(a string) bool { return strings.ContainsAny(a, "$`") }) {
			return true
		}
	}
	return false
}

// redirectAllowed is the allow rule for a read-only command whose output
// is redirected to files, when Edit(path) allow rules cover every one of
// them, as written and where it leads: Claude Code 2.1.354 runs it
// (live: docs/cc-parity/captures/cc-2.1.354/edit-write-rules). A bare
// Edit rule covers no redirection, and neither do rules for a command
// with a variable in it.
func redirectAllowed(q Query, rs RuleSet, floor string) *PolicyRule {
	if !isShellTool(q.Effects) {
		return nil
	}
	p := parseShell(q.Resource)
	if p.Opaque || len(p.Redirects) == 0 {
		return nil
	}
	for _, seg := range p.Segments {
		if argv := simpleCommand(seg); len(argv) > 0 && argv[0] == "cd" {
			return nil // the file may lie elsewhere
		}
	}
	var rule *PolicyRule
	found := 0
	for _, sp := range shellPaths(q.Resource, q.Home, shellCwd(q)) {
		if sp.Cmd != ">" {
			continue
		}
		if sp.Glob || sp.Var || strings.ContainsAny(sp.Path, "{}") || climbs(sp.Given) || !sp.covered(rs, q) {
			return nil
		}
		found++
		if rule == nil {
			rule = pathRuleCovering(rs, q, "Edit", sp.Path)
		}
	}
	if found != len(p.Redirects) {
		return nil
	}
	p.Redirects = nil
	if !readOnlyParse(q.Resource, p) || quotedDollar(p) || !runsUnasked(q, rs, floor) {
		return nil
	}
	return rule
}

// runsUnasked are the conditions of readOnlyShellCall on the call around
// a command that only reads.
func runsUnasked(q Query, rs RuleSet, floor string) bool {
	if !isShellTool(q.Effects) || hasClass(q.Effects, EffectClassWrite) || floor != "" || rs.Default == Deny {
		return false
	}
	if shellOutsideReason(q, rs) != "" {
		return false
	}
	if runsGit(q.Resource) && bareRepoIndicators(shellCwd(q)) {
		return false
	}
	if q.GitTopUntrusted != "" && q.Mode != ModeAuto && runsGitTopRead(q.Resource) {
		return false
	}
	if bestMatch(rs.All(), q, func(r PolicyRule) bool { return explicitAsk(&r) }) != nil {
		return false
	}
	// An allow rule answers first, as in Claude Code (its allow rules
	// come before the read-only check); auto mode drops some of them, so
	// it keeps the fast path.
	if q.Mode != ModeAuto && bestMatch(rs.All(), q, func(r PolicyRule) bool { return r.Effect == Allow }) != nil {
		return false
	}
	return true
}

// ReadOnlyShellKind reports whether a result counts a Bash call of cmd
// as read_only (tool_calls of a -p result) as Claude Code 2.1.358 does:
// the command is read-only whatever paths it names, and nothing in it
// is left to the shell to expand. `echo $HOME` runs without a rule but
// counts as may_change; `ls /etc`, refused for its path, counts as
// read_only (live, parity scenario oddkinds).
//
// A command whose last single quote is not closed counts as it would
// with the quote closed at its end: Claude Code reads `echo 'unterminated`
// and `cat 'notes.txt` as read-only and runs them without a rule (the
// shell then refuses them: unexpected EOF). This is for the count alone:
// sxh asks before such a command.
func ReadOnlyShellKind(cmd string) bool {
	if parseError(cmd) {
		// "Parse error": Claude Code counts `echo hi \` and `cat
		// notes.txt \` as may_change (live, parity run oddguard).
		return false
	}
	if openSingleQuote(cmd) {
		cmd += "'"
	}
	p := parseShell(cmd)
	return !p.Opaque && readOnlyParse(cmd, p)
}

// openSingleQuote reports a command that ends inside a single-quoted
// string.
func openSingleQuote(cmd string) bool {
	const (
		plain = iota
		single
		double
	)
	state := plain
	for i := 0; i < len(cmd); i++ {
		switch c := cmd[i]; state {
		case single:
			if c == '\'' {
				state = plain
			}
		case double:
			switch c {
			case '\\':
				i++
			case '"':
				state = plain
			}
		default:
			switch c {
			case '\\':
				i++
			case '\'':
				state = single
			case '"':
				state = double
			}
		}
	}
	return state == single
}
