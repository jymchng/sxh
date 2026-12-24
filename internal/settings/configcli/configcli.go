// Package configcli is `sxh config …`: reading and changing the
// settings files from the shell (plan.md D22, CFG-18..23). It is an sxh
// addition: Claude Code 2.1.339 has no `claude config` and reads the
// word as a prompt (docs/differences-from-cc.md).
//
// It runs inside the sxh-daemon binary (`sxh-daemon config …`), as `sxh
// plugin` and `sxh mcp` do, because it reads and writes the files with
// the daemon's settings package; the sxh client execs it so that the
// client links no daemon package (ARCH-01). It needs no running daemon:
// the files are read and written directly, with the loader's
// validation, and a running daemon notices a change as it notices any
// edit of a settings file.
package configcli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/mattn/go-isatty"

	"github.com/sxh-io/sxh/internal/cli/cmdline"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/runtimedir"
	"github.com/sxh-io/sxh/internal/settings"
)

// EnvSxhBinary names the sxh binary that started the command: `sxh
// config … --restart` runs its `daemon restart`.
const EnvSxhBinary = "SXH_CONFIG_SXH_BINARY"

// Env is what the command reads from its process, replaceable in tests.
type Env struct {
	Stdin          io.Reader
	Stdout, Stderr io.Writer
	// Getenv reads an environment variable (provider detection, the
	// editor).
	Getenv func(string) string
	// Cwd is the current directory: the workspace of the project and
	// local scopes unless --cwd names another.
	Cwd string
	// Home is the home directory: "~/" in rules and in printed paths.
	Home string
	// Paths are the user and managed files.
	Paths settings.Paths
	// Interactive: a person can answer a question on Stdin.
	Interactive bool
	// DaemonRunning reports whether an sxh-daemon answers on the
	// configured socket.
	DaemonRunning func() bool
	// Restart runs `sxh daemon restart`.
	Restart func(stdout, stderr io.Writer) error
	// Edit opens a file in the user's editor and waits for it.
	Edit func(editor, file string) error
}

// DefaultEnv is the environment of the real command.
func DefaultEnv() *Env {
	cwd, _ := os.Getwd()
	home, _ := os.UserHomeDir()
	return &Env{
		Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr,
		Getenv: os.Getenv, Cwd: cwd, Home: home,
		Paths:         settings.ResolvePaths(),
		Interactive:   isatty.IsTerminal(os.Stdin.Fd()) || isatty.IsCygwinTerminal(os.Stdin.Fd()),
		DaemonRunning: daemonRunning,
		Restart:       restartDaemon,
		Edit: func(editor, file string) error {
			cmd := exec.Command("sh", "-c", editor+` "$1"`, "sxh-config-edit", file)
			cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
			return cmd.Run()
		},
	}
}

// daemonRunning reports whether something listens on the daemon's
// socket (the one `sxh` would connect to).
func daemonRunning() bool {
	cfg, err := config.LoadRuntime("", nil)
	if err != nil {
		return false
	}
	runtimedir.ForClient(cfg)
	return runtimedir.Live(cfg.Socket.Path)
}

// restartDaemon runs `sxh daemon restart` with the sxh binary that
// started this command (else the one next to this binary, else PATH's).
func restartDaemon(stdout, stderr io.Writer) error {
	bin := os.Getenv(EnvSxhBinary)
	if bin == "" {
		if exe, err := os.Executable(); err == nil {
			if cand := filepath.Join(filepath.Dir(exe), "sxh"); isExecutable(cand) {
				bin = cand
			}
		}
	}
	if bin == "" {
		p, err := exec.LookPath("sxh")
		if err != nil {
			return errors.New("sxh was not found next to sxh-daemon or on PATH: run `sxh daemon restart`")
		}
		bin = p
	}
	cmd := exec.Command(bin, "daemon", "restart")
	cmd.Stdout, cmd.Stderr = stdout, stderr
	return cmd.Run()
}

func isExecutable(path string) bool {
	st, err := os.Stat(path)
	return err == nil && !st.IsDir() && st.Mode()&0o111 != 0
}

// Run runs `sxh config <args>` and returns the exit status: 0 on
// success, 1 for a failure, a wrong command line, a key that is not set
// (get) or a file with errors (validate, edit).
func Run(args []string, env *Env) int {
	r := &run{Env: env}
	root := &cmdline.Command{Name: "sxh", Commands: []*cmdline.Command{r.tree()}}
	p, err := root.Parse(append([]string{"config"}, args...))
	if err != nil {
		fmt.Fprintln(env.Stderr, err.Error())
		return 1
	}
	if p.Help {
		fmt.Fprint(env.Stdout, p.Command.Help(0))
		return 0
	}
	if p.Command.Run == nil {
		// A command that only has subcommands, given none: its help on
		// stderr and status 1, as sxh's other commands (commander).
		fmt.Fprint(env.Stderr, p.Command.Help(0))
		return 1
	}
	return p.Command.Run(p)
}

// run is one invocation.
type run struct {
	*Env
	st *settings.Store
}

func (r *run) store() *settings.Store {
	if r.st == nil {
		r.st = settings.NewStore(r.Paths, nil, r.Home)
	}
	return r.st
}

// fail is an error whose text is printed as it stands after "sxh
// config: ".
type fail string

func (e fail) Error() string { return string(e) }

func failf(format string, args ...any) error { return fail(fmt.Sprintf(format, args...)) }

// silent is a failure whose message was printed already.
var errSilent = errors.New("exit status 1")

// verb makes the Run of a subcommand.
func (r *run) verb(fn func(p *cmdline.Parsed) error) func(*cmdline.Parsed) int {
	return func(p *cmdline.Parsed) int {
		err := fn(p)
		switch {
		case err == nil:
			return 0
		case errors.Is(err, errSilent):
		default:
			fmt.Fprintln(r.Stderr, "sxh config:", r.errorText(err))
		}
		return 1
	}
}

// errorText words the settings package's errors for a person at a shell.
func (r *run) errorText(err error) string {
	msg := err.Error()
	switch {
	case errors.Is(err, settings.ErrReadOnly):
		return "the managed settings are read-only: they are set by the machine's administrator" + managedHint(r.Paths.Managed)
	case errors.Is(err, settings.ErrBrokenFile):
		msg = strings.TrimPrefix(msg, settings.ErrBrokenFile.Error()+": ")
		return "the file has errors and was left as it is: " + msg + "\nFix it with `sxh config edit` (or see `sxh config validate`), then retry."
	case errors.Is(err, settings.ErrUnknownKey):
		msg = strings.TrimPrefix(msg, settings.ErrUnknownKey.Error()+" ")
		if i := strings.Index(msg, " (the settings reference"); i > 0 {
			msg = msg[:i]
		}
		return "unknown key " + msg + " (list the keys with `sxh config keys [pattern]`)"
	case errors.Is(err, settings.ErrInvalid):
		return strings.TrimPrefix(msg, settings.ErrInvalid.Error()+": ")
	case errors.Is(err, settings.ErrNoScope):
		return "this scope has no settings file here"
	}
	return strings.TrimPrefix(msg, "settings: ")
}

func managedHint(path string) string {
	if path == "" {
		return ""
	}
	return " in " + path
}

// ---- scopes ----

var scopeChoices = []string{"user", "project", "local", "managed"}

// scopeOptions are the options that select a settings file.
func scopeOptions(what string) []*cmdline.Option {
	return []*cmdline.Option{
		{Flags: "--scope <scope>", Desc: "The settings file " + what, Choices: scopeChoices},
		{Flags: "-g, --global", Desc: "Same as --scope user (~/.sxh/settings.json)"},
		{Flags: "--user", Desc: "Same as --scope user (~/.sxh/settings.json)"},
		{Flags: "--project", Desc: "Same as --scope project (<project>/.sxh/settings.json, checked in)"},
		{Flags: "--local", Desc: "Same as --scope local (<project>/.sxh/settings.local.json, not checked in)"},
		{Flags: "--cwd <dir>", Desc: "The project directory of the project and local scopes (default: the current directory)"},
	}
}

// target is the file a command reads or writes.
type target struct {
	scope settings.Scope
	// given: the command line named the scope.
	given     bool
	workspace string
	path      string
}

// target resolves the scope options. def is the scope when none is
// given ("" for the commands that then read the merged settings).
func (r *run) target(p *cmdline.Parsed, def settings.Scope) (target, error) {
	var t target
	var named []string
	if p.Has("scope") {
		named = append(named, p.String("scope"))
	}
	for _, s := range []struct{ flag, scope string }{{"global", "user"}, {"user", "user"}, {"project", "project"}, {"local", "local"}} {
		if p.Has(s.flag) {
			named = append(named, s.scope)
		}
	}
	for _, n := range named {
		if n != named[0] {
			return t, failf("the options name two scopes (%s and %s): give one", named[0], n)
		}
	}
	t.scope = def
	if len(named) > 0 {
		t.scope, t.given = settings.Scope(named[0]), true
	}
	ws, err := r.workspace(p)
	if err != nil {
		return t, err
	}
	t.workspace = ws
	if t.scope != "" {
		t.path = r.store().PathFor(t.scope, ws)
		if t.path == "" {
			if t.scope == settings.ScopeManaged {
				return t, failf("there is no managed settings file on this machine")
			}
			return t, failf("the %s scope has no settings file here", t.scope)
		}
	}
	return t, nil
}

// workspace is the project directory: --cwd, else the current directory.
func (r *run) workspace(p *cmdline.Parsed) (string, error) {
	ws := r.Cwd
	if p.Has("cwd") {
		ws = p.String("cwd")
		if !filepath.IsAbs(ws) {
			ws = filepath.Join(r.Cwd, ws)
		}
		if st, err := os.Stat(ws); err != nil || !st.IsDir() {
			return "", failf("--cwd %s: not a directory", p.String("cwd"))
		}
	}
	if ws == "" {
		return "", nil
	}
	return filepath.Clean(ws), nil
}

// snapshot is the merged settings of a workspace as a session there
// reads them once the folder is trusted: the command was typed in that
// folder by its user, and nothing of the files runs, so they are read
// without a trust decision, as `sxh doctor` reads them.
func (r *run) snapshot(ws string) *settings.Snapshot {
	return r.store().SnapshotFor(settings.Request{Workspace: ws, Trusted: true})
}

// show is a path as printed: "~/…" inside the home directory, relative
// to the project for its own files.
func (r *run) show(path, ws string) string {
	if ws != "" && ws != r.Home {
		if rel, err := filepath.Rel(ws, path); err == nil && rel != "." && !strings.HasPrefix(rel, "..") && strings.HasPrefix(rel, settings.ProjectDir+string(filepath.Separator)) {
			return rel
		}
	}
	if r.Home != "" {
		if rel, err := filepath.Rel(r.Home, path); err == nil && rel != "." && !strings.HasPrefix(rel, "..") {
			return "~/" + filepath.ToSlash(rel)
		}
	}
	return path
}

// where is "<file> (<scope>)" for the messages after a write.
func (r *run) where(t target) string {
	return r.show(t.path, t.workspace) + " (" + string(t.scope) + ")"
}

func opt(flags, desc string) *cmdline.Option { return &cmdline.Option{Flags: flags, Desc: desc} }

// tree is the `config` command with its verbs.
func (r *run) tree() *cmdline.Command {
	withScope := func(what string, more ...*cmdline.Option) []*cmdline.Option {
		return append(more, scopeOptions(what)...)
	}
	restart := opt("--restart", "Run `sxh daemon restart` now when the change needs it (providers, daemon, apiKeyHelper, …); without it sxh-daemon restarts itself once no turn runs")
	return &cmdline.Command{
		Name: "config", HelpCommand: true,
		Summary: "path|init|get|set|unset|add|remove|list|keys|describe|edit|validate: read and change the settings files (sxh only)",
		Desc: "Read and change sxh's settings files from the shell (sxh only: Claude Code has no config command). " +
			"The files are read and written directly, with the checks sxh applies when it loads them; sxh-daemon does not have to run, and a running one picks the change up.\n\n" +
			"Scopes: user (~/.sxh/settings.json, the default for a change), project (<project>/.sxh/settings.json, checked in), " +
			"local (<project>/.sxh/settings.local.json, yours), managed (the administrator's, read-only). " +
			"Without a scope, get and list show the merged settings of the current directory: managed > local > project > user.",
		After: configExamples,
		Commands: []*cmdline.Command{
			{
				Name: "path", StrictArgs: true, Summary: "Print the path of a settings file (the user file by default)",
				Options: withScope("to name (default: user)", opt("--all", "List every settings file with its scope and state")),
				After:   "Examples:\n  sxh config path                 ~/.sxh/settings.json, as an absolute path\n  sxh config path --project       this project's checked-in file\n  sxh config path --all           every file, whether it exists and whether it is valid\n  $EDITOR \"$(sxh config path)\"\n",
				Run:     r.verb(r.cmdPath),
			},
			{
				Name: "init", StrictArgs: true, Summary: "Write a starter settings.json and the annotated settings.example.jsonc",
				Desc: "Write a working starter settings file: $schema, the model provider your environment shows (ANTHROPIC_API_KEY, else OPENAI_API_KEY, with OPENAI_BASE_URL when it is set) or the one the options describe, " +
					"deny rules that keep secrets from being read, and empty permissions, env and hooks blocks to fill in. The API key is never written: the file names its environment variable (apiKeyEnv). " +
					"No setting is pinned to its current default (the top-level model, permissions.defaultMode, cleanupPeriodDays, …), so later defaults still apply. " +
					"The provider entry alone names a model, because a provider without one does not load: the one --model gives, else the provider type's default; with a base URL it takes its models from the endpoint instead.\n\n" +
					"With the user scope it also writes settings.example.jsonc beside it: every key with a comment. sxh never reads that file; init rewrites it at each run.\n\n" +
					"An existing settings file is left alone unless --force is given, which keeps the old file as settings.json.bak (then .bak.1, .bak.2, …).",
				Options: withScope("to write (default: user)",
					opt("--force", "Replace an existing settings file (the old one is kept as <file>.bak)"),
					opt("--minimal", "Write $schema and the provider only"),
					opt("--provider <name>", "Name of the provider entry (default: its type)"),
					&cmdline.Option{Flags: "--provider-type <type>", Desc: "Provider API", Choices: []string{"anthropic", "openai"}},
					opt("--provider-url <url>", "Base URL of the provider (an OpenAI-compatible endpoint: http://localhost:4000/v1)"),
					opt("--api-key-env <NAME>", "Environment variable that holds the provider's API key (the key itself is never written)"),
					opt("--model <model>", "Default model"),
					restart,
				),
				After: "Examples:\n  sxh config init\n  sxh config init --provider-type openai --provider-url http://localhost:4000/v1 --api-key-env LLM_KEY --model gpt-6-luna\n  sxh config init --project       a team file: .sxh/settings.json\n  sxh config init --force         start over; the old file becomes settings.json.bak\n",
				Run:   r.verb(r.cmdInit),
			},
			{
				Name: "get", StrictArgs: true, Args: []cmdline.Arg{{Name: "<key>", Desc: "A settings key: model, permissions.allow, env.NAME, providers.<name>.baseUrl (sxh config keys)"}},
				Summary: "Print the value of a key; exit status 1 when it is not set",
				Desc: "Print the value of a key: the effective one (the settings files merged as a session in this directory reads them), or one file's with a scope option. " +
					"A string prints as it is, a list of strings one entry per line, anything else as JSON. The exit status is 1 when the key is not set.",
				Options: withScope("to read (default: all, merged)",
					opt("--json", "Print the value as JSON"),
					opt("--show-origin", "Print each file that sets the key instead: scope, file and value, highest precedence first"),
				),
				After: "Examples:\n  sxh config get model\n  sxh config get model --show-origin\n  sxh config get permissions.allow --project\n  sxh config get env.GOFLAGS\n  sxh config get providers --json\n",
				Run:   r.verb(r.cmdGet),
			},
			{
				Name: "set", StrictArgs: true, Args: []cmdline.Arg{{Name: "<key>", Desc: "A settings key (sxh config keys)"}, {Name: "<value>", Desc: "The value, as the key's type reads it"}},
				Summary: "Set a key in a settings file (the user file by default)",
				Desc: "Set one key. The value is read as the key's type expects: true, 90, [\"a\",\"b\"] and {\"k\":1} are JSON when that is valid for the key; otherwise the value is a string, so plain words work. " +
					"--json and --string force one reading. The value is checked as sxh checks the file when it loads it, and nothing is written when it is refused. " +
					"The other keys of the file, their order and the keys sxh does not know are kept.\n\n" +
					"Write a value that starts with a dash after --: sxh config set -- cleanupPeriodDays -1",
				Options: withScope("to write (default: user)",
					opt("--json", "Read the value as JSON"),
					opt("--string", "Read the value as a string"),
					restart,
				),
				After: "Examples:\n  sxh config set model gpt-6-luna\n  sxh config set permissions.defaultMode acceptEdits\n  sxh config set cleanupPeriodDays 90\n  sxh config set env.GOFLAGS -- -mod=mod\n  sxh config set model sonnet --local              for this project, for you only\n  sxh config set providers.work.baseUrl https://llm.example.com/v1\n  sxh config set providers.work '{\"type\":\"openai\",\"baseUrl\":\"https://llm.example.com/v1\",\"apiKeyEnv\":\"WORK_KEY\",\"model\":\"gpt-6-luna\"}'\n  sxh config set statusLine '{\"type\":\"command\",\"command\":\"~/.sxh/statusline.sh\"}'\n",
				Run:   r.verb(r.cmdSet),
			},
			{
				Name: "unset", Aliases: []string{"rm"}, StrictArgs: true, Args: []cmdline.Arg{{Name: "<key>", Desc: "A settings key (sxh config keys)"}},
				Summary: "Remove a key from a settings file (the user file by default)",
				Options: withScope("to write (default: user)", restart),
				After:   "Examples:\n  sxh config unset model\n  sxh config unset env.GOFLAGS\n  sxh config rm permissions.defaultMode --project\n",
				Run:     r.verb(r.cmdUnset),
			},
			{
				Name: "add", Args: []cmdline.Arg{{Name: "<key>", Desc: "A key that holds a list of strings: permissions.allow, permissions.deny, availableModels, …"}, {Name: "<values...>", Desc: "The entries to add"}},
				Summary: "Add entries to a list key (permissions.allow, …), each once",
				Desc:    "Add entries to a key that holds a list of strings. An entry already in the list is left where it is. Permission rules are checked as sxh checks them when it loads the file. Quote a rule so that the shell leaves its parentheses and stars alone.",
				Options: withScope("to write (default: user)", restart),
				After:   "Examples:\n  sxh config add permissions.allow 'Bash(git status)' 'Bash(git diff:*)'\n  sxh config add permissions.deny 'Read(./.env)' --project\n  sxh config add permissions.additionalDirectories ~/notes\n",
				Run:     r.verb(r.cmdAdd),
			},
			{
				Name: "remove", Args: []cmdline.Arg{{Name: "<key>", Desc: "A key that holds a list of strings"}, {Name: "<values...>", Desc: "The entries to remove"}},
				Summary: "Remove entries from a list key",
				Desc:    "Remove entries from a key that holds a list of strings. The key is removed with its last entry.",
				Options: withScope("to write (default: user)", restart),
				After:   "Examples:\n  sxh config remove permissions.allow 'Bash(git diff:*)'\n  sxh config remove permissions.deny 'Read(./.env)' --project\n",
				Run:     r.verb(r.cmdRemove),
			},
			{
				Name: "list", Aliases: []string{"ls"}, StrictArgs: true, Summary: "Print the settings in effect, or one file's",
				Desc: "Print the settings as `key = value` lines sorted by key, values as JSON: the effective settings (the files merged as a session in this directory reads them), or one file's with a scope option.",
				Options: withScope("to read (default: all, merged)",
					opt("--json", "Print one JSON object"),
					opt("--show-origin", "Add the scope and file each value comes from"),
				),
				After: "Examples:\n  sxh config list\n  sxh config list --show-origin\n  sxh config list --project\n  sxh config list --json | jq .permissions\n",
				Run:   r.verb(r.cmdList),
			},
			{
				Name: "keys", StrictArgs: true, Args: []cmdline.Arg{{Name: "[pattern]", Desc: "A prefix (perm), a part of the name, or a glob (*Mode*)"}},
				Summary: "List the known settings keys with their type",
				Desc:    "List the settings keys sxh knows: name, type and choices, whether sxh acts on the key (applied) or only keeps it (stored), the files that may set it, and the first sentence of its description.",
				Options: []*cmdline.Option{opt("--json", "Print a JSON array with every field")},
				After:   "Examples:\n  sxh config keys\n  sxh config keys permissions\n  sxh config keys '*Model*'\n  sxh config keys --json | jq '.[] | select(.origin == \"sxh\") | .name'\n",
				Run:     r.verb(r.cmdKeys),
			},
			{
				Name: "describe", StrictArgs: true, Args: []cmdline.Arg{{Name: "<key>", Desc: "A settings key (sxh config keys)"}},
				Summary: "Print what sxh knows about a key: type, choices, where it may be set, its value now",
				Options: []*cmdline.Option{opt("--cwd <dir>", "The project directory whose settings give the current value (default: the current directory)")},
				After:   "Examples:\n  sxh config describe permissions.defaultMode\n  sxh config describe providers\n  sxh config describe env.HTTP_PROXY\n",
				Run:     r.verb(r.cmdDescribe),
			},
			{
				Name: "edit", StrictArgs: true, Summary: "Open a settings file in $VISUAL or $EDITOR and check it afterwards",
				Desc:    "Open a settings file in your editor ($VISUAL, then $EDITOR, then vi) and check it when the editor exits. A file that does not exist yet starts from the content `sxh config init` writes. When the file has errors they are printed, and at a terminal you are asked whether to open it again; otherwise the exit status is 1.",
				Options: withScope("to edit (default: user)", restart),
				After:   "Examples:\n  sxh config edit\n  sxh config edit --project\n  EDITOR='code --wait' sxh config edit\n",
				Run:     r.verb(r.cmdEdit),
			},
			{
				Name: "validate", Args: []cmdline.Arg{{Name: "[files...]", Desc: "Settings files to check instead of the ones sxh reads here"}},
				Summary: "Check the settings files; exit status 1 when one has errors",
				Desc: "Check the settings files sxh reads in this directory (or one scope's, or the files named) and print the problems as `sxh doctor` does: `- <file> › <key>: <message>`. " +
					"The exit status is 1 when a file has an error, so the command fits a CI job or a git hook. Nothing has to run: no daemon, no network.\n\n" +
					"A named file is checked with the rules of its scope: --scope, else `local` for settings.local.json, `managed` for managed-settings*.json, `project` for another file in a .sxh directory outside your home, else `user`.",
				Options: scopeOptions("to check (default: all)"),
				After:   "Examples:\n  sxh config validate\n  sxh config validate --project\n  sxh config validate .sxh/settings.json\n  sxh config validate --scope user ./candidate.json\n",
				Run:     r.verb(r.cmdValidate),
			},
		},
	}
}

const configExamples = `Examples:
  sxh config init                                    a starter ~/.sxh/settings.json
  sxh config set model gpt-6-luna                    one key, in your user file
  sxh config add permissions.allow 'Bash(git status)'
  sxh config get model --show-origin                 which file sets it
  sxh config list                                    the settings in effect here
  sxh config keys permissions                        the keys there are
  sxh config describe permissions.defaultMode        what a key does
  sxh config edit                                    the file in $EDITOR, checked afterwards
  sxh config validate                                check the files (exit status 1 on errors)

Guide: docs/configuration.md. Every key: docs/config.md, docs/daemon-settings.md.
`
