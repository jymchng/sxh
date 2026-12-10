package plugincli

import (
	"fmt"
	"io"
	"os"

	"github.com/sxh-io/sxh/internal/cli/cmdline"
	"github.com/sxh-io/sxh/internal/plugins"
	"github.com/sxh-io/sxh/internal/plugins/market"
	"github.com/sxh-io/sxh/internal/settings"
)

// Tree is `sxh plugin|plugins` as Claude Code 2.1.339's commander
// declares `claude plugin`: its subcommands, options, arguments and help
// pages, with sxh's names. Parsing, help (-h on stdout, a command given
// without its subcommand on stderr) and errors (commander's texts,
// status 1) are the cmdline package's; the commands then run with their
// arguments rebuilt for the handlers below (argv).
func Tree() *cmdline.Command {
	return tree(nil)
}

// tree builds the command tree; run receives the selected handler and
// its rebuilt arguments (nil: the tree only describes, for help and
// tests).
func tree(run func(handler string, args []string) int) *cmdline.Command {
	cmd := func(handler string) func(*cmdline.Parsed) int {
		return func(p *cmdline.Parsed) int {
			if run == nil {
				return 0
			}
			return run(handler, argv(p))
		}
	}
	o := func(flags, desc string) *cmdline.Option { return &cmdline.Option{Flags: flags, Desc: desc} }
	hidden := func(flags string) *cmdline.Option { return &cmdline.Option{Flags: flags, Hidden: true} }
	jsonLine := o("--json", "Print one machine-readable result line on stdout instead of the human message (same exit codes)")
	jsonLast := o("--json", "Print one machine-readable result line as the last line on stdout (same exit codes)")
	acceptCommand := o("--accept-command <sha256>", "Accept the marketplace-declared command (a command-source install, or the headersHelper that fetches the archive) whose sha256 a previous --json run reported as shownCommand.sha256; counts as -y for exactly that command, for that plugin and marketplace catalog, and nothing else. If either changed (a refresh that moved the catalog counts), the run refuses and reports the command again, to be shown to a person again")
	marketplace := &cmdline.Command{
		Name: "marketplace", Summary: "Manage sxh marketplaces", HelpCommand: true,
		Commands: []*cmdline.Command{
			{
				Name: "add", Args: []cmdline.Arg{{Name: "<source>"}},
				Summary: "Add a marketplace from a URL, path, or GitHub repo",
				Options: []*cmdline.Option{
					o("--claudeai", "Not available in sxh (there are no claude.ai marketplaces)"),
					jsonLast,
					o("--scope <scope>", "Where to declare the marketplace: user (default), project, or local"),
					o("--sparse <paths...>", "Limit checkout to specific directories via git sparse-checkout (for monorepos). Example: --sparse .claude-plugin plugins"),
				},
				Run: cmd("marketplace add"),
			},
			{
				Name: "list", Summary: "List all configured marketplaces",
				Options: []*cmdline.Option{o("--json", "Output as JSON")},
				Run:     cmd("marketplace list"),
			},
			{
				Name: "remove", Aliases: []string{"rm"}, Args: []cmdline.Arg{{Name: "<name>"}},
				Summary: "Remove a configured marketplace",
				Options: []*cmdline.Option{
					jsonLast,
					o("--scope <scope>", "Remove the marketplace declaration from a specific settings scope: user, project, or local. Omit to remove it from every scope."),
				},
				Run: cmd("marketplace remove"),
			},
			{
				Name: "update", Args: []cmdline.Arg{{Name: "[name]"}},
				Summary: "Update marketplace(s) from their source - updates all if no name specified",
				Options: []*cmdline.Option{o("--json", "With a marketplace name: print one machine-readable result line as the last line on stdout (same exit codes)")},
				Run:     cmd("marketplace update"),
			},
		},
	}
	evalInit := &cmdline.Command{
		Name: "init", Args: []cmdline.Arg{{Name: "[name]"}},
		Summary: "Author an eval suite under the eval dir (evals/ unless --eval-dir or the manifest says otherwise) via an interview that sources inputs and designs graders. Use --bare <name> for a blank single-case template.",
		Options: []*cmdline.Option{
			o("--bare", "Write a blank template (prompt.md + graders/criteria.md) instead of running the interview"),
			o("--eval-dir <dir>", "Directory (below the current directory) to write cases into (default: experimental.evals from the plugin.json in the current directory, else evals/)"),
			o("-i, --interactive", "Run the authoring interview (already the default in a terminal); requires an interactive terminal"),
			hidden("--interview"),
		},
		Run: cmd("eval init"),
	}
	eval := &cmdline.Command{
		Name: "eval", Args: []cmdline.Arg{{Name: "[target]"}},
		Summary: "Run eval cases (<eval dir>/**/case.yaml or prompt.md + graders/*.md; the eval dir is evals/ unless --eval-dir or the manifest says otherwise) against a plugin and report scored results. Target is a path, a plugin name, or a `plugin@marketplace` id — installed and skills-dir plugins both resolve (and add a no-plugin baseline arm). It loads the plugin and runs its eval suite (prompts, graders; scaffold scripts and real MCP servers only when you opt in) on your machine, as you: only evaluate plugins you trust — the run's sandboxing limits what a malicious plugin can reach but is not a guarantee, and a bundled suite passing is not a security vetting. The first run in an untrusted plugin directory asks you to confirm (--trust-plugin answers for CI)",
		Options: []*cmdline.Option{
			o("--ablation <mode>", "Run a no-plugin baseline arm and report the score delta (none | with-without; default: with-without whenever a plugin resolves — by name, or from the target path — and none when nothing does; under with-without, graders marked with-only, incl. `tool_used: Skill`, are a plugin-fired indicator rather than part of the score)"),
			o("--allow-real-servers", "With --mocks record: also start the plugin's REAL MCP server processes for servers that have no mock (they run as you, outside the OS sandbox that confines shell tools; use only on plugins you trust)"),
			o("--allow-tools <tools...>", "Operator grant for gated tools (Bash, Write, Edit, WebFetch, mcp__*). Supports Tool(pattern:*) syntax"),
			o("--case <glob>", "Filter cases by name glob"),
			o("-j, --concurrency <n>", "Run up to <n> agent runs at once (1-8; default 1). Each run is a full sxh child on your own credential, so they share one rate limit; results and the report keep case order"),
			o("--disallow-tools <tools...>", "Built-in tools to keep from sxh in every case, even if granted (e.g. Agent TaskStop)"),
			o("--eval-dir <dir>", "Directory name (below the plugin) that holds the eval cases; results go to <plugin>/<dir>/results/ — for an installed-plugin target, ./<dir>/results/ with this flag, else ./evals/results/ (default dir: the manifest's experimental.evals value, else evals/)"),
			o("--json [path]", "Print the full run result (prompts, graders, per-run scores) as JSON to stdout, or write it to this .json file"),
			o("--judge-model <model>", "Override LLM-grader model (default: haiku)"),
			o("--keep-temp", "Keep scaffold directories for debugging"),
			o("--max-cost-usd <usd>", "Optional hard cost ceiling; abort and report partial results if hit (exit 2). The ceiling is checked before each run launches, so overrun is bounded to the runs in flight (one, or up to --concurrency) — when a run breaches, paid graders (llm/baseline) are skipped while free graders still score it. Runs are already bounded by max_turns and timeout_seconds — only set this when you need a strict budget"),
			o("--mocks <mode>", "Mock stand-ins for MCP servers, from <eval dir>/mocks/ (record | off; default: record). record: a plugin server with no mock is NOT started (see --allow-real-servers); off: no stand-ins, every real server starts (as you, outside the OS sandbox), its tools gated by --allow-tools"),
			o("--model <model>", "Override model for all cases"),
			o("--no-publish", "Keep the HTML report local only (sxh never publishes it)"),
			o("--no-scaffold", "Explicitly skip scaffold_script"),
			o("--output-dir <dir>", "Directory for aggregate-result.json (default: ./<eval dir>/results/<timestamp>/)"),
			o("--publish-report", "Not available in sxh (reports are never published)"),
			o("--report <path>", "Write the self-contained HTML report (scores, prompts, grader verdicts) to <path> instead of the results dir"),
			o("--runs <n>", "Override per-case runs (default: case.runs ?? 3)"),
			o("--scaffold", "Run each case's scaffold_script (runs author-supplied bash as you; off by default — only use on case files you authored)"),
			o("--tag <tag...>", "Filter cases by tag (repeatable)"),
			o("--threshold <0..1>", "Exit 1 if any case score is below this threshold (default: 1.0)"),
			o("--trust-plugin", "Assert that you trust this plugin's code and eval suite, and skip the first-run trust prompt (for CI; like --dangerously-skip-permissions, only pass it for plugins you would run yourself). Does not imply --scaffold, --allow-tools or --mocks off"),
			o("--verbose", "Print each run's progress on stderr"),
			// The stand-in MCP server an eval run starts (this binary).
			hidden("--mock-server <config>"),
		},
		Commands: []*cmdline.Command{evalInit},
		Run:      cmd("eval"),
	}
	return &cmdline.Command{
		Name: "plugin", Aliases: []string{"plugins"}, Summary: "Manage sxh plugins", HelpCommand: true,
		Commands: []*cmdline.Command{
			{
				Name: "configure", Args: []cmdline.Arg{{Name: "<plugin>"}},
				Summary: "Show a plugin's options and which are unset, or save values from stdin with --values-stdin",
				Options: []*cmdline.Option{
					o("--json", "Output as JSON"),
					o("--values-stdin", "Read option values from stdin as a JSON object of single-line strings; options left out keep their values"),
				},
				Run: cmd("configure"),
			},
			{
				Name: "details", Args: []cmdline.Arg{{Name: "<name>"}},
				Summary:     "Show a plugin's component inventory and projected token cost",
				OptionsTerm: true,
				Run:         cmd("details"),
			},
			{
				Name: "disable", Args: []cmdline.Arg{{Name: "[plugin]"}},
				Summary: "Disable an enabled plugin",
				Options: []*cmdline.Option{
					o("-a, --all", "Disable all enabled plugins"),
					jsonLine,
					o("-s, --scope <scope>", "Installation scope: user, project, local (default: auto-detect)"),
				},
				Run: cmd("disable"),
			},
			{
				Name: "enable", Args: []cmdline.Arg{{Name: "<plugin>"}},
				Summary: "Enable a disabled plugin",
				Options: []*cmdline.Option{
					jsonLine,
					o("-s, --scope <scope>", "Installation scope: user, project, local (default: auto-detect)"),
				},
				Run: cmd("enable"),
			},
			eval,
			{
				Name: "init", Aliases: []string{"new"}, Args: []cmdline.Arg{{Name: "<name>"}},
				Summary: "Scaffold a new plugin at ~/.sxh/skills/<name>/ (auto-loads next session as <name>@skills-dir)",
				Options: []*cmdline.Option{
					o("--author <name>", "Author name (default: git config user.name)"),
					o("--author-email <email>", "Author email (default: git config user.email)"),
					o("--description <text>", "Manifest description"),
					o("-f, --force", "Overwrite an existing .claude-plugin/ at the target"),
					o("--with <components...>", "Also scaffold: skills, agents, hooks, mcp, lsp, output-style, channel"),
				},
				Run: cmd("init"),
			},
			{
				Name: "install", Aliases: []string{"i"}, Args: []cmdline.Arg{{Name: "<plugin>"}},
				Summary: "Install a plugin from available marketplaces (use plugin@marketplace for specific marketplace)",
				Options: []*cmdline.Option{
					acceptCommand,
					o("--config <key=value>", "Set a userConfig option declared in the plugin's manifest, or a bundled .mcpb server's own user_config field as <server>.<key>=<value> (a bare key works when only one bundled server declares it). Repeatable. Values are validated against the schema and stored via the same path as the interactive /plugin configure flow."),
					o("--json", "Print one machine-readable result line on stdout instead of the human message (same exit codes; a marketplace-declared command is still shown and must be confirmed — pass -y when not interactive)"),
					o("--marketplace <source>", "Install <plugin> (its bare name) from the marketplace at this source: owner/repo, a git or https URL, or a path. A marketplace not added yet is added first, in user settings, under the same checks as 'plugin marketplace add'"),
					{Flags: "-s, --scope <scope>", Desc: "Installation scope: user, project, or local", Extra: `default: "user"`},
					o("-y, --yes", "Accept the displayed marketplace-declared command without the confirmation prompt — a plugin installed by running a command, or one whose archive is fetched through a headersHelper command (required when stdin or stdout is not a TTY)"),
				},
				Run: cmd("install"),
			},
			{
				Name: "list", Summary: "List installed plugins",
				Options: []*cmdline.Option{
					o("--available", "Include available plugins from marketplaces (requires --json)"),
					o("--data-size [plugin]", "Measure each installed plugin's saved data directory, or only the named plugin's (requires --json)"),
					o("--json", "Output as JSON"),
				},
				Run: cmd("list"),
			},
			marketplace,
			{
				Name: "prune", Aliases: []string{"autoremove"},
				Summary: "Remove auto-installed dependencies that are no longer needed",
				Options: []*cmdline.Option{
					o("--dry-run", "List what would be removed without removing"),
					{Flags: "-s, --scope <scope>", Desc: "Prune at scope: user, project, or local", Extra: `default: "user"`},
					o("-y, --yes", "Skip the confirmation prompt (required when input or output is piped or redirected)"),
				},
				Run: cmd("prune"),
			},
			{
				Name: "restore-set-aside", Args: []cmdline.Arg{{Name: "<plugin>"}},
				Summary: "Give a plugin id back the options and secrets set aside when a marketplace your organization declares replaced another source",
				Options: []*cmdline.Option{o("--discard", "Delete what is set aside instead of restoring it")},
				Run:     cmd("restore-set-aside"),
			},
			{
				Name: "tag", Args: []cmdline.Arg{{Name: "[path]"}},
				Summary: "Create a {name}--v{version} git tag for a plugin release, validating that plugin.json and any enclosing marketplace entry agree",
				Options: []*cmdline.Option{
					o("--dry-run", "Print what would be tagged without creating it"),
					o("-f, --force", "Skip the dirty-working-tree and tag-already-exists checks"),
					o("-m, --message <msg>", "Tag annotation message (use %s for the version)"),
					o("--push", "Push the tag to --remote after creating it"),
					{Flags: "--remote <name>", Desc: "Remote to push to with --push", Extra: `default: "origin"`},
				},
				Run: cmd("tag"),
			},
			{
				Name: "test", Args: []cmdline.Arg{{Name: "[dir]", Desc: "The mod's folder (default: the current folder)"}},
				Summary: "Run a mod's tests", Usage: "[dir]",
				After: "Runs every *.test.ts and *.test.tsx under dir, each file in a child of this\nbinary, in an environment like the one the mod's hooks run in. A test file\nimports its kit from 'claude-code/testing'. Exits 1 when a test fails.\n\nTo test a folder whose name starts with a dash, put -- first, or ./ in front\nof it.\n",
				Run:   cmd("test"),
			},
			{
				Name: "uninstall", Aliases: []string{"remove"}, Args: []cmdline.Arg{{Name: "<plugin>"}},
				Summary: "Uninstall an installed plugin",
				Options: []*cmdline.Option{
					o("--json", "Print one machine-readable result line on stdout instead of the human message (same exit codes; not with --prune)"),
					o("--keep-data", "Preserve the plugin's persistent data directory (~/.sxh/plugins/data/{id}/)"),
					o("--prune", "Also remove auto-installed dependencies that are no longer needed (requires -y in non-interactive contexts)"),
					{Flags: "-s, --scope <scope>", Desc: "Uninstall from scope: user, project, or local", Extra: `default: "user"`},
					o("-y, --yes", "Skip the --prune confirmation prompt (required when input or output is piped or redirected)"),
				},
				Run: cmd("uninstall"),
			},
			{
				Name: "update", Args: []cmdline.Arg{{Name: "<plugin>"}},
				Summary: "Update a plugin to the latest version (restart required to apply)",
				Options: []*cmdline.Option{
					acceptCommand,
					o("--json", "Print one machine-readable result line on stdout instead of the human message (same exit codes; a marketplace-declared command is still shown and must be confirmed — pass -y when not interactive)"),
					o("-s, --scope <scope>", "Installation scope: user, project, local, managed (default: auto-detect)"),
					o("-y, --yes", "Accept the displayed marketplace-declared command without the confirmation prompt — a changed install command, or the headersHelper command that fetches its archive (required when stdin or stdout is not a TTY)"),
				},
				Run: cmd("update"),
			},
			{
				Name: "validate", Args: []cmdline.Arg{{Name: "<path>"}},
				Summary: "Validate a plugin or marketplace manifest, or the skills, agents, and commands in a directory",
				Options: []*cmdline.Option{
					o("--json", "Output the validation report as JSON (same exit codes)"),
					{Flags: "--profile <name>", Desc: "Also exit 1 when the plugin directory (the catalog that plugins are submitted to) would refuse a submission of the plugin on a check this command runs, such as a missing README, or when such a check could not be made: plugin.json lists more than 16 files for MCP servers or for hooks (16 of each are checked), or an MCP or hooks file is one these checks cannot use, such as one that is not valid JSON. With --strict, also fail on its warnings. The directory runs more checks.", Choices: []string{"directory"}},
					o("--strict", "Treat warnings as errors (exit 1). Use in CI to fail on unrecognized fields, missing metadata, and other issues that the runtime tolerates."),
				},
				Run: cmd("validate"),
			},
		},
	}
}

// argv rebuilds a parsed command's arguments in the form the handlers
// read (manage.go parse): every option as --name or --name=value, then
// the operands after "--".
func argv(p *cmdline.Parsed) []string {
	var out []string
	for _, key := range p.Given() {
		values := p.Strings(key)
		if len(values) == 0 {
			out = append(out, "--"+key)
			continue
		}
		for _, v := range values {
			out = append(out, "--"+key+"="+v)
		}
	}
	return append(append(out, "--"), p.Args...)
}

// runTree parses `sxh plugin <args>` and runs the command selected.
func runTree(args []string, stdout, stderr io.Writer) int {
	c := &cli{out: stdout, err: stderr, userDir: settings.UserConfigDir()}
	t := tree(func(handler string, args []string) int { return c.dispatch(handler, args) })
	root := &cmdline.Command{Name: "sxh", Commands: []*cmdline.Command{t}}
	p, err := root.Parse(append([]string{"plugin"}, args...))
	if err != nil {
		fmt.Fprintln(stderr, err.Error())
		return 1
	}
	if p.Help {
		fmt.Fprint(stdout, p.Command.Help(0))
		return 0
	}
	if p.Command.Run == nil {
		fmt.Fprint(stderr, p.Command.Help(0))
		return 1
	}
	return p.Command.Run(p)
}

// dispatch runs a handler with its rebuilt arguments.
func (c *cli) dispatch(handler string, args []string) int {
	if handler == "validate" {
		return runValidate(args, c.out, c.err)
	}
	if handler == "test" {
		fmt.Fprintln(c.err, "sxh plugin test: sxh has no mods (TypeScript modules with a 'claude-code/testing' kit); a plugin's hooks are commands, run them as you would any script")
		return 1
	}
	if err := c.setup(); err != nil {
		return c.fail("%v", err)
	}
	switch handler {
	case "marketplace list":
		return c.marketplace(append([]string{"list"}, args...))
	case "marketplace add", "marketplace remove", "marketplace update":
		verb := handler[len("marketplace "):]
		return c.jsonResult("marketplace-"+verb, args, false, func(a []string) int { return c.marketplace(append([]string{verb}, a...)) })
	case "install":
		return c.jsonResult(handler, args, true, c.install)
	case "uninstall":
		return c.jsonResult(handler, args, true, c.uninstall)
	case "enable":
		return c.jsonResult(handler, args, true, func(a []string) int { return c.setEnabled(a, true) })
	case "disable":
		return c.jsonResult(handler, args, true, func(a []string) int { return c.setEnabled(a, false) })
	case "update":
		return c.jsonResult(handler, args, true, c.update)
	case "list":
		return c.list(args)
	case "details":
		return c.details(args)
	case "prune":
		return c.prune(args)
	case "init":
		return c.init(args)
	case "eval":
		return c.eval(args)
	case "eval init":
		return c.evalInit(args)
	case "tag":
		return c.tag(args)
	case "configure":
		return c.configure(args)
	case "restore-set-aside":
		return c.restoreSetAside(args)
	}
	return c.fail("unknown command %q", handler)
}

// setup reads the working directory and opens the user's marketplaces.
func (c *cli) setup() error {
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	c.cwd = cwd
	if c.userDir == "" {
		return fmt.Errorf("The user directory is unknown: set SXH_CONFIG_DIR or HOME")
	}
	c.mk = &market.Market{Dir: plugins.UserPluginsDir(c.userDir), Settings: market.NewFileSettings(cwd), Project: cwd}
	return nil
}
