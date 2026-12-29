package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/sxh-io/sxh/internal/envx"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/sxh-io/sxh/internal/cli/cmdline"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// launchFlags are Claude Code's launch options beyond the ones sxh had
// (docs/cli.md). Each takes one of three routes:
//
//   - session configuration: session.configure keys of sxh-daemon
//     (system_prompt, append_system_prompt, tools, extensions, ...);
//   - flag settings: the option becomes the settings key Claude Code
//     documents as its equivalent (permissions.allow, fallbackModel,
//     agent, verbose, ...) in the session's flag scope, with --settings;
//   - the client itself (print mode limits, --bg, --tmux, --debug).
type launchFlags struct {
	outputFormat string // text | json | stream-json
	inputFormat  string // text | stream-json

	allowedTools    []string
	disallowedTools []string
	// droppedAllow and droppedDeny are the rules of the two lists that
	// sxh-daemon refused as incomplete (profile.go warnCLIRules).
	droppedAllow, droppedDeny []string
	// cliRules sends --allowedTools and --disallowedTools (and
	// --restricted's denials) as session config cli_permission_rules,
	// Claude Code's command-line rule source, instead of flag settings
	// (feature cli_permission_rules; set by applySettingsFlags).
	cliRules bool
	tools    []string // --tools, resolved names
	toolsSet bool

	systemPrompt       string
	systemPromptSet    bool
	appendSystemPrompt string

	agent          string
	fallbackModels []string
	autocompact    string // "" | auto | tokens as given
	thinking       string
	maxThinking    string
	promptSuggest  *bool
	verbose        bool

	sessionID string // --session-id <uuid>
	noPersist bool

	maxTurns  float64 // 0 = no limit; as given (1.5, -1)
	maxBudget float64

	includePartial bool
	includeHooks   bool
	// sxhEvents is --include-sxh-events (-p, stream-json).
	sxhEvents  bool
	replayUser bool

	bare, restricted, safeMode bool
	// safeFlag: safe mode came from --safe-mode (not the environment);
	// the start screen's hint names how to leave it.
	safeFlag       bool
	background     bool
	tmux           bool
	tmuxClassic    bool
	permPrompts    string // host | none
	inheritMode    string
	trustWorkspace bool

	// mcpConfig is the --mcp-config values merged into one
	// {"mcpServers": {...}} object (JSON text, "" = none); strictMCP is
	// --strict-mcp-config. They go to the session as the config keys
	// mcp_config and strict_mcp_config.
	mcpConfig string
	// mcpSkipped are the --mcp-config entries left out because they are
	// not valid (print mode's init mcp_server_errors).
	mcpSkipped []mcpSkip
	strictMCP  bool
	// nonInteractive: a -p run, which nobody watches. The session gets
	// mcp_non_interactive, so the project's .mcp.json servers still
	// waiting for approval are used without asking, as in Claude Code.
	nonInteractive bool
	// betas are --betas, sent as session config "betas".
	betas []string
	// thinkingDisplay is --thinking-display (session config).
	thinkingDisplay string
	// fastMode is --fast-mode: "true", "false" or "" (session config
	// fast_mode).
	fastMode string
	// prefill is --prefill (or --prefill-b64 decoded): text put in the
	// prompt box of the terminal UI without being submitted.
	prefill string
	// ignoreTrust is --ignore-persisted-trust: no trust dialog, and the
	// session reads the folder as one nobody trusted (session config
	// ignore_persisted_trust).
	ignoreTrust bool
	// agentTeams is --agent-teams or CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS
	// in the client's environment: the session has agent teams (session
	// config agent_teams; the daemon leaves them out of -p).
	agentTeams bool
	// noSlash is --disable-slash-commands (session config
	// slash_commands "off").
	noSlash bool
	// planRequired and planInstructions are --plan-mode-required and
	// --plan-mode-instructions (session config plan_mode_required,
	// plan_mode_instructions).
	planRequired     bool
	planInstructions string
	// subagentAppend is --append-subagent-system-prompt[-file] (session
	// config subagent_append_system_prompt).
	subagentAppend string
	// forwardSub is --forward-subagent-text (-p, stream-json).
	forwardSub bool
	// excludeDynamic is --exclude-dynamic-system-prompt-sections (session
	// config exclude_dynamic_sections).
	excludeDynamic bool
	// jsonSchema is --json-schema (-p; session config json_schema).
	jsonSchema string
	// agents is --agents (session config agents): a JSON object, or with
	// --print a file holding one.
	agents string
	// pluginDirs and pluginDirsNoMCP are --plugin-dir (+ --plugin-url)
	// and --plugin-dir-no-mcp, resolved to directories (session config
	// plugin_dirs, plugin_dirs_no_mcp).
	pluginDirs, pluginDirsNoMCP []string
	// pluginDirsPerson are those of them that were named on the command
	// line (--plugin-dir, --plugin-dir-no-mcp, --plugin-url), not the
	// ones of CLAUDE_CODE_PLUGIN_DIRS: session config plugin_dirs_person,
	// sent when the daemon has the feature (personFeature) and no SDK
	// host drives the run. The daemon keeps it only from a client it
	// sees at a terminal.
	pluginDirsPerson []string
	personFeature    bool
	// userDenies: the user's own --settings carry
	// permissions.denyInsteadOfPrompting (flagSettings); denyFeature:
	// the daemon has deny_prompts_setting. A print run then says so in
	// its session configuration, as its flag settings carry the setting
	// in any case.
	userDenies  bool
	denyFeature bool
	// restrictFeature: the daemon takes restrict_personal_config.
	restrictFeature bool
	// promptTool is --permission-prompt-tool (-p; session config
	// permission_prompt_tool).
	promptTool string
	// init, initOnly and maintenance run the Setup hooks (--init,
	// --init-only, --maintenance).
	init, initOnly, maintenance bool
	// resumeAt, resumeDrops, rewindFiles and replyOnResume are
	// --resume-session-at, --resume-drops-turn, --rewind-files and
	// --reply-on-resume (resumeat.go).
	resumeAt, resumeDrops, rewindFiles string
	replyOnResume                      bool
	// promptSnapshot is --system-prompt-snapshot (session config
	// system_prompt_snapshot).
	promptSnapshot string
	// configRoot and instructionDirs are --project-config-root and
	// --instruction-dirs (absolute paths; session config
	// project_config_root, instruction_dirs as a JSON array).
	configRoot      string
	instructionDirs []string
	// brief and advisor are --brief and --advisor <model> (session
	// config brief, advisor_model).
	brief   bool
	advisor string
	// fromPR is --from-pr [value] (frompr.go).
	fromPR optValue
	// deepLink is the notice of a session opened by a deep link
	// (deeplink.go).
	deepLink string
	// channels is --channels plus --dangerously-load-development-channels
	// (session config mcp_channels).
	channels []string
	// devChannels are the entries of
	// --dangerously-load-development-channels: an interactive launch
	// confirms them (Claude Code's "WARNING: Loading development
	// channels"), and the start-up notice names the flag.
	devChannels []string

	// proactivity is --proactivity <level> (session config
	// proactivity_level), "" where levels are off; proactivityNote is
	// the start-up notice of that case (settleProactivity).
	proactivity, proactivityNote string

	debug *debugLog
}

// notYet are Claude Code options whose function sxh does not have: the
// name is accepted and answers with one line (exit status 1). They are
// not services of Anthropic's (see noService); each names what sxh
// offers instead. The text follows "sxh: --flag: ".
var notYet = map[string]string{}

// proactivityUnavailable is Claude Code's start-up notice for
// --proactivity ask where levels are off.
const proactivityUnavailable = "--proactivity ask isn't available here \u00b7 Started in manual mode"

// settleProactivity applies what Claude Code 2.1.337 does with
// --proactivity where levels are off (CLAUDE_CODE_DISABLE_PROACTIVITY,
// bare mode, CLAUDE_CODE_DISABLE_ATTACHMENTS): no level is sent, and
// ask, with no permission mode chosen on the command line, starts the
// session in manual mode and says so (bundle `kl`).
func (f *launchFlags) settleProactivity(o *options) {
	if f.proactivity == "" {
		return
	}
	if !f.levelsOff() {
		return
	}
	if f.proactivity == "ask" && o.permMode == "" && !o.skipPerms && f.inheritMode == "" {
		o.permMode, f.proactivityNote = "default", proactivityUnavailable
	}
	f.proactivity = ""
}

// levelsOff reports a start where proactivity levels cannot be on.
func (f *launchFlags) levelsOff() bool {
	return modeEnvOn("CLAUDE_CODE_DISABLE_PROACTIVITY") || f.bare || envx.Get("CLAUDE_CODE_DISABLE_ATTACHMENTS") != ""
}

// resumedInsteadOfAuto is Claude Code 2.1.337's note for a resumed
// session at the ask level whose stored auto mode is read as another
// mode because levels are off in this start (session restore, near
// byte 149257900).
func resumedInsteadOfAuto(mode string) string {
	if mode == "default" {
		mode = "manual"
	}
	return "Resumed in " + strings.ToLower(mode) + " mode instead of auto: this session is set to ask before each file edit, and auto mode alone would not. Press shift+tab to switch modes."
}

// launchNotices are the start-up notices of the launch flags.
func launchNotices(o *options) []string {
	out := deepLinkWarning(o)
	if o.launchFlags.proactivityNote != "" {
		out = append(out, o.launchFlags.proactivityNote)
	}
	return out
}

// read fills the launch flags from the parsed command line and applies
// Claude Code's validation (study 2.1). Errors are returned with their
// full text.
func (f *launchFlags) read(p *cmdline.Parsed) error {
	f.outputFormat, f.inputFormat = formatText, "text"
	if p.Has("output-format") {
		f.outputFormat = p.String("output-format")
	}
	if p.Has("input-format") {
		f.inputFormat = p.String("input-format")
	}
	print := p.Has("print")
	f.nonInteractive = print
	f.betas = splitToolList(p.Strings("betas"))
	f.thinkingDisplay = p.String("thinking-display")
	// --fast-mode on|off: the session's fast mode (session config
	// fast_mode, as /fast); another value leaves the settings' choice,
	// as Claude Code ignores it.
	switch p.String("fast-mode") {
	case "on":
		f.fastMode = "true"
	case "off":
		f.fastMode = "false"
	}
	f.prefill = p.String("prefill")
	f.noSlash = p.Has("disable-slash-commands")
	f.planRequired = p.Has("plan-mode-required")
	f.planInstructions = p.String("plan-mode-instructions")
	f.ignoreTrust = p.Has("ignore-persisted-trust") || modeEnvOn("CLAUDE_CODE_IGNORE_PERSISTED_TRUST")
	f.agentTeams = p.Has("agent-teams") || modeEnvOn("CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS")
	if p.Has("prefill-b64") {
		v := strings.TrimRight(p.String("prefill-b64"), "=")
		b, err := base64.RawURLEncoding.DecodeString(v)
		if err != nil {
			if b, err = base64.RawStdEncoding.DecodeString(v); err != nil {
				return usagef("Error: --prefill-b64 is not base64url: %v", err)
			}
		}
		f.prefill = string(b)
	}
	f.allowedTools = splitToolList(p.Strings("allowed-tools"))
	f.disallowedTools = splitToolList(p.Strings("disallowed-tools"))
	if p.Has("tools") {
		f.toolsSet = true
		f.tools = splitToolList(p.Strings("tools"))
	}

	// --system-prompt[-file], --append-system-prompt[-file].
	var err error
	if f.systemPrompt, f.systemPromptSet, err = promptOrFile(p, "system-prompt", "System prompt"); err != nil {
		return err
	}
	if f.appendSystemPrompt, _, err = promptOrFile(p, "append-system-prompt", "Append system prompt"); err != nil {
		return err
	}
	// --append-subagent-system-prompt[-file] only works with --print.
	if f.subagentAppend, _, err = promptOrFile(p, "append-subagent-system-prompt", "Append subagent system prompt"); err != nil {
		return err
	}
	if !print {
		f.subagentAppend = ""
	}
	if js := strings.TrimSpace(p.String("json-schema")); js != "" && print {
		if err := checkJSONSchemaFlag(js); err != nil {
			return err
		}
		f.jsonSchema = js
	}
	if a := strings.TrimSpace(p.String("agents")); a != "" {
		agents, err := agentsFlag(a, print)
		if err != nil {
			return err
		}
		f.agents = agents
	}
	// CLAUDE_CODE_PLUGIN_DIRS (SXH_PLUGIN_DIRS): more plugin folders, as
	// --plugin-dir, separated like PATH ("~" allowed), as
	// plugins.EnvPluginDirs reads them (cmd/sxh does not link the
	// daemon's packages); the user settings' env is read by the
	// daemon's mods (settingsPluginDirs).
	var envDirs []string
	for _, d := range filepath.SplitList(envx.Get("CLAUDE_CODE_PLUGIN_DIRS")) {
		if d = strings.TrimSpace(d); d == "" {
			continue
		}
		if d == "~" || strings.HasPrefix(d, "~/") {
			if home, err := os.UserHomeDir(); err == nil {
				d = filepath.Join(home, strings.TrimPrefix(d, "~"))
			}
		}
		envDirs = append(envDirs, d)
	}
	if f.pluginDirs, err = pluginDirs(p.Strings("plugin-dir")); err != nil {
		return err
	}
	f.pluginDirsPerson = append([]string(nil), f.pluginDirs...)
	fromEnv, err := pluginDirs(envDirs)
	if err != nil {
		return err
	}
	f.pluginDirs = append(f.pluginDirs, fromEnv...)
	urls, err := pluginURLs(p.Strings("plugin-url"))
	if err != nil {
		return err
	}
	f.pluginDirs = append(f.pluginDirs, urls...)
	if f.pluginDirsNoMCP, err = pluginDirs(p.Strings("plugin-dir-no-mcp")); err != nil {
		return err
	}
	f.pluginDirsPerson = append(append(f.pluginDirsPerson, urls...), f.pluginDirsNoMCP...)
	if print {
		f.promptTool = strings.TrimSpace(p.String("permission-prompt-tool"))
	}
	f.resumeAt, f.resumeDrops = strings.TrimSpace(p.String("resume-session-at")), strings.TrimSpace(p.String("resume-drops-turn"))
	f.rewindFiles, f.replyOnResume = strings.TrimSpace(p.String("rewind-files")), p.Has("reply-on-resume")
	f.promptSnapshot = p.String("system-prompt-snapshot")
	f.brief, f.advisor = p.Has("brief"), strings.TrimSpace(p.String("advisor"))
	f.proactivity = p.String("proactivity")
	f.devChannels = splitToolList(p.Strings("dangerously-load-development-channels"))
	f.channels = append(splitToolList(p.Strings("channels")), f.devChannels...)
	f.fromPR = optValue{set: p.Has("from-pr"), val: p.String("from-pr")}
	if v := strings.TrimSpace(p.String("project-config-root")); v != "" {
		if f.configRoot, err = filepath.Abs(v); err != nil {
			return err
		}
		if st, err := os.Stat(f.configRoot); err != nil || !st.IsDir() {
			return fmt.Errorf("Error: --project-config-root %s is not a directory", v)
		}
	}
	if v := strings.TrimSpace(p.String("instruction-dirs")); v != "" {
		var dirs []string
		if err := json.Unmarshal([]byte(v), &dirs); err != nil {
			return fmt.Errorf("Error: --instruction-dirs must be a JSON array of directories: %v", err)
		}
		for _, d := range dirs {
			abs, err := filepath.Abs(d)
			if err != nil {
				return err
			}
			f.instructionDirs = append(f.instructionDirs, abs)
		}
	}
	f.init, f.initOnly, f.maintenance = p.Has("init"), p.Has("init-only"), p.Has("maintenance")
	f.excludeDynamic = p.Has("exclude-dynamic-system-prompt-sections")
	// CLAUDE_CODE_FORWARD_SUBAGENT_TEXT turns it on as the flag does.
	f.forwardSub = (p.Has("forward-subagent-text") || forwardSubagentEnv()) && print && f.outputFormat == formatStreamJSON

	f.agent = p.String("agent")
	for _, m := range strings.Split(p.String("fallback-model"), ",") {
		if m = strings.TrimSpace(m); m != "" {
			f.fallbackModels = append(f.fallbackModels, m)
		}
	}
	if len(f.fallbackModels) > 3 {
		f.fallbackModels = f.fallbackModels[:3] // Claude Code tries at most three
	}
	f.autocompact = p.String("autocompact")
	f.thinking = p.String("thinking")
	f.maxThinking = strings.TrimSpace(p.String("max-thinking-tokens"))
	if p.Has("prompt-suggestions") {
		on := !p.Has("prompt-suggestions") || p.String("prompt-suggestions") == "" || truthy(p.String("prompt-suggestions"))
		f.promptSuggest = &on
	}
	f.verbose = p.Has("verbose")
	f.noPersist = p.Has("no-session-persistence")
	if p.Has("max-turns") {
		n, _ := strconv.ParseFloat(strings.TrimSpace(p.String("max-turns")), 64)
		f.maxTurns = n
	}
	if p.Has("max-budget-usd") {
		f.maxBudget, _ = strconv.ParseFloat(strings.TrimSpace(p.String("max-budget-usd")), 64)
	}
	f.includePartial = p.Has("include-partial-messages")
	f.includeHooks = p.Has("include-hook-events")
	f.sxhEvents = p.Has("include-sxh-events")
	f.replayUser = p.Has("replay-user-messages")
	// The reduced modes also start from the environment, as Claude
	// Code's CLAUDE_CODE_SIMPLE, CLAUDE_CODE_SAFE_MODE and
	// CLAUDE_CODE_RESTRICTED (SXH_SIMPLE, SXH_SAFE_MODE, SXH_RESTRICTED).
	f.bare = p.Has("bare") || modeEnvOn("CLAUDE_CODE_SIMPLE")
	f.safeMode, f.safeFlag = p.Has("safe-mode") || modeEnvOn("CLAUDE_CODE_SAFE_MODE"), p.Has("safe-mode")
	f.restricted = p.Has("restricted") || modeEnvOn("CLAUDE_CODE_RESTRICTED")
	f.background = p.Has("background")
	f.tmux = p.Has("tmux")
	f.tmuxClassic = p.String("tmux") == "classic"
	f.permPrompts = ""
	if p.Has("permission-prompts") {
		f.permPrompts = p.String("permission-prompts")
	}
	f.inheritMode = p.String("inherit-permission-mode")
	if f.inheritMode == "manual" {
		f.inheritMode = "default"
	}
	f.trustWorkspace = p.Has("trust-workspace")
	f.strictMCP = p.Has("strict-mcp-config")
	mcpValues := p.Strings("mcp-config")
	if ideAutoConnect(p.Has("ide"), print) {
		cwd, _ := os.Getwd()
		if v := ideMCPConfig(ideDirs(), filepath.Clean(cwd)); v != "" {
			mcpValues = append(mcpValues, v)
		}
	}
	if len(mcpValues) > 0 {
		cfg, skipped, err := mergeMCPConfigs(mcpValues)
		if err != nil {
			return err
		}
		f.mcpConfig, f.mcpSkipped = cfg, skipped
	}

	// Validation, with Claude Code's messages.
	if f.background && print {
		return usagef("%s", bgPrintConflict)
	}
	if p.Has("session-id") {
		f.sessionID = strings.ToLower(strings.TrimSpace(p.String("session-id")))
		if !uuidPattern.MatchString(f.sessionID) {
			return usagef("Error: Invalid session ID. Must be a valid UUID.")
		}
		if (p.Has("continue") || p.Has("resume")) && !p.Has("fork-session") {
			return usagef("Error: --session-id with --continue or --resume also needs --fork-session.")
		}
	}
	if f.tmux && !p.Has("worktree") {
		return usagef("Error: --tmux requires --worktree")
	}
	if p.Has("tmux") && p.String("tmux") != "" && !f.tmuxClassic {
		return usagef("Error: --tmux takes no value other than classic (--tmux=classic)")
	}
	if print {
		if f.inputFormat == formatStreamJSON && f.outputFormat != formatStreamJSON {
			return usagef("Error: --input-format=stream-json requires output-format=stream-json.")
		}
		if f.outputFormat == formatStreamJSON && !f.verbose {
			return usagef("Error: When using --print, --output-format=stream-json requires --verbose")
		}
	}
	if f.includePartial && (!print || f.outputFormat != formatStreamJSON) {
		return usagef("Error: --include-partial-messages requires --print and --output-format=stream-json.")
	}
	if f.replayUser && (f.inputFormat != formatStreamJSON || f.outputFormat != formatStreamJSON) {
		return usagef("Error: --replay-user-messages requires both --input-format=stream-json and --output-format=stream-json.")
	}
	if f.restricted && (p.Has("dangerously-skip-permissions") || p.String("permission-mode") == "bypassPermissions") {
		return usagef("Error: bypassPermissions not supported in restricted mode")
	}
	if p.Has("setting-sources") {
		if _, err := normalizeSources(p.String("setting-sources")); err != nil {
			return err
		}
	}
	if p.Has("settings") {
		if _, err := resolveSettings(p.String("settings")); err != nil {
			return err
		}
	}
	if p.Has("debug") || p.Has("debug-file") || p.Has("debug-to-stderr") {
		f.debug = &debugLog{filter: parseDebugFilter(p.String("debug")), path: p.String("debug-file"), stderr: p.Has("debug-to-stderr"),
			quiet: p.Has("print")}
	}
	return nil
}

// agentsFlag reads --agents: a JSON object of agent definitions, or with
// --print the path of a file that holds one (a value that does not parse
// as JSON). The errors are Claude Code's.
func agentsFlag(value string, print bool) (string, error) {
	if print && !strings.HasPrefix(value, "{") && !json.Valid([]byte(value)) {
		data, err := os.ReadFile(value)
		if err != nil {
			return "", usagef("Error: --agents file not found: %s (a value that is not a JSON object is read as a file path)", value)
		}
		value = strings.TrimSpace(string(data))
	}
	invalid := func(msg string) (string, error) {
		return "", usagef("Error: Invalid --agents configuration:\n%s", msg)
	}
	if msg := jsonParseError(value); msg != "" {
		return invalid("invalid JSON: " + msg)
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal([]byte(value), &obj); err != nil || obj == nil {
		return invalid("Invalid input: expected record, received " + jsonKind([]byte(value)))
	}
	names := make([]string, 0, len(obj))
	for name := range obj {
		names = append(names, name)
	}
	sort.Strings(names)
	var problems []string
	for _, name := range names {
		if k := jsonKind(obj[name]); k != "object" {
			return invalid(name + ": Invalid input: expected object, received " + k)
		}
		// description and prompt are required strings (Claude Code
		// 2.1.358, live, parity run oddcli/agents-bad).
		var def map[string]json.RawMessage
		_ = json.Unmarshal(obj[name], &def)
		for _, field := range []string{"description", "prompt"} {
			k := "undefined"
			if raw, ok := def[field]; ok {
				k = jsonKind(raw)
			}
			if k != "string" {
				problems = append(problems, name+"."+field+": Invalid input: expected string, received "+k)
			}
		}
	}
	if len(problems) > 0 {
		return invalid(strings.Join(problems, "\n"))
	}
	return value, nil
}

// promptOrFile reads --<name> or --<name>-file (hidden in Claude Code's
// help), which exclude each other.
func promptOrFile(p *cmdline.Parsed, name, label string) (text string, set bool, err error) {
	file := name + "-file"
	switch {
	case p.Has(name) && p.Has(file):
		// The file is looked for first (Claude Code 2.1.358, live,
		// parity run oddcli/append-both).
		if path, aerr := filepath.Abs(p.String(file)); aerr == nil {
			if _, serr := os.Stat(path); os.IsNotExist(serr) {
				return "", false, usagef("Error: %s file not found: %s", label, path)
			}
		}
		return "", false, usagef("Error: Cannot use both --%s and --%s. Please use only one.", name, file)
	case p.Has(name):
		return p.String(name), true, nil
	case p.Has(file):
		path := p.String(file)
		if abs, aerr := filepath.Abs(path); aerr == nil {
			path = abs
		}
		data, rerr := os.ReadFile(path)
		if rerr != nil {
			if os.IsNotExist(rerr) {
				return "", false, usagef("Error: %s file not found: %s", label, path)
			}
			return "", false, usagef("Error: Error reading %s file: %v", strings.ToLower(label), rerr)
		}
		return string(data), true, nil
	}
	return "", false, nil
}

// splitToolList splits the values of --allowedTools, --disallowedTools
// and --tools: a comma or space separated list in which a rule's
// parenthesis may itself hold spaces and commas ("Bash(git *) Edit").
func splitToolList(values []string) []string {
	var out []string
	for _, v := range values {
		depth, start := 0, 0
		flush := func(end int) {
			if s := strings.TrimSpace(v[start:end]); s != "" {
				out = append(out, s)
			}
		}
		for i, r := range v {
			switch {
			case r == '(':
				depth++
			case r == ')' && depth > 0:
				depth--
			case (r == ',' || r == ' ' || r == '\t' || r == '\n') && depth == 0:
				flush(i)
				start = i + 1
			}
		}
		flush(len(v))
	}
	return out
}

// before runs what needs no daemon: the options sxh cannot honour answer
// with their line, and the debug log opens. done ends the launch.
func (f *launchFlags) before(o *options) (code int, done bool) {
	for _, key := range o.parsed.Given() {
		if why, ok := notYet[key]; ok {
			fmt.Fprintf(launchStderr(), "sxh: --%s: %s\n", key, why)
			return exitError, true
		}
	}
	f.settleProactivity(o)
	if o.print {
		// Claude Code checks the print-mode input before it does
		// anything else: no daemon is started for a run that cannot go.
		if msg := resumeOptionsError(o); msg != "" {
			fmt.Fprintln(launchStderr(), msg)
			return exitError, true
		}
		if code, done := readPrintInput(o, os.Stdin, launchStderr()); done {
			return code, true
		}
	}
	cwd, err := deepLinkCwd(o.parsed)
	if err != nil {
		fmt.Fprintln(launchStderr(), err.Error())
		return exitError, true
	}
	if cwd != "" && o.workspace == "" {
		o.workspace = cwd
	}
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	f.deepLink = deepLinkNotice(o.parsed, cwd, len(f.prefill), time.Now())
	if o.permMode == "auto" {
		// The daemon decides: it refuses a mode it does not have.
		f.debug.logf("cli", "--permission-mode auto: sxh-daemon decides whether the mode exists")
	}
	if f.debug != nil {
		if err := f.debug.open(sxhConfigDir()); err != nil {
			fmt.Fprintln(launchStderr(), "sxh: --debug:", err)
			return exitError, true
		}
		f.debug.logf("cli", "sxh %s, arguments: %q", versionLine(), os.Args[1:])
	}
	return 0, false
}

// restrictedTools are the built-in tools --restricted removes unless
// --tools names them: the ones that run commands or code, and WebFetch.
var restrictedTools = []string{"Bash", "Monitor", "WebFetch", "CronCreate", "Workflow"}

// flagSettings builds the session's flag-scope settings: the --settings
// object with the settings keys that stand for other options.
// userSettings is the resolved --settings object ("" = none).
func (f *launchFlags) flagSettings(userSettings json.RawMessage) (json.RawMessage, error) {
	obj := map[string]json.RawMessage{}
	if len(userSettings) > 0 {
		if err := json.Unmarshal(userSettings, &obj); err != nil {
			return nil, err
		}
	}
	set := func(key string, v any) {
		b, _ := json.Marshal(v)
		obj[key] = b
	}
	sub := func(key string) map[string]json.RawMessage {
		m := map[string]json.RawMessage{}
		_ = json.Unmarshal(obj[key], &m)
		return m
	}
	perms := sub("permissions")
	if on := false; json.Unmarshal(perms["denyInsteadOfPrompting"], &on) == nil && on {
		f.userDenies = true
	}
	if f.restricted {
		perms["disableBypassPermissionsMode"] = json.RawMessage(`"disable"`)
		// Claude Code: "confines the file tools to the working
		// directories (--add-dir included)".
		perms["blockReadsOutsideWorkingDirectories"] = json.RawMessage(`true`)
		perms["blockWritesOutsideWorkingDirectories"] = json.RawMessage(`true`)
	}
	if f.nonInteractive && f.permPrompts != "host" && f.promptTool == "" {
		// Print mode: nobody answers a permission prompt, so a call that
		// would prompt is denied at once and the model is told (Claude
		// Code's print mode, and what --permission-prompts none says).
		perms["denyInsteadOfPrompting"] = json.RawMessage(`true`)
	}
	addRules := func(key string, rules []string) {
		if len(rules) == 0 {
			return
		}
		var have []string
		_ = json.Unmarshal(perms[key], &have)
		b, _ := json.Marshal(append(have, rules...))
		perms[key] = b
	}
	if !f.cliRules {
		addRules("allow", f.allowedTools)
		addRules("deny", f.cliDeny())
	}
	if len(perms) > 0 {
		set("permissions", perms)
	}
	if f.agent != "" {
		set("agent", f.agent)
	}
	if len(f.fallbackModels) > 0 {
		set("fallbackModel", f.fallbackModels)
	}
	if f.verbose {
		set("verbose", true)
	}
	if f.promptSuggest != nil {
		set("promptSuggestionEnabled", *f.promptSuggest)
	}
	if tokens, ok := autocompactTokens(f.autocompact); ok && f.autocompact != "" && tokens > 0 {
		set("autoCompactWindow", tokens)
	}
	switch f.thinking {
	case "disabled":
		set("alwaysThinkingEnabled", false)
	case "enabled", "adaptive":
		set("alwaysThinkingEnabled", true)
	}
	env := sub("env")
	if f.maxThinking != "" {
		env["MAX_THINKING_TOKENS"], _ = json.Marshal(f.maxThinking)
	}
	if f.bare {
		// Claude Code's bare mode: no hooks, no auto memory, no
		// background commands; SXH_SIMPLE also tells the daemon to
		// discover no instruction file.
		set("disableAllHooks", true)
		set("autoMemoryEnabled", false)
		env["SXH_SIMPLE"] = json.RawMessage(`"1"`)
		env["SXH_DISABLE_BACKGROUND_TASKS"] = json.RawMessage(`"1"`)
	}
	if f.safeMode {
		// Safe mode: no auto memory; SXH_SAFE_MODE tells the daemon to
		// load no instruction file.
		set("autoMemoryEnabled", false)
		env["SXH_SAFE_MODE"] = json.RawMessage(`"1"`)
	}
	if len(env) > 0 {
		set("env", env)
	}
	if len(obj) == 0 {
		return nil, nil
	}
	return json.Marshal(obj)
}

// derived reports whether any option other than --settings adds flag
// settings.
func (f *launchFlags) derived() bool {
	b, _ := f.flagSettings(nil)
	return len(b) > 0 || f.cliRuleSet() != nil
}

// cliDeny are the command line's deny rules: --disallowedTools and the
// tools --restricted removes.
func (f *launchFlags) cliDeny() []string {
	deny := append([]string(nil), f.disallowedTools...)
	if f.restricted {
		named := map[string]bool{}
		for _, t := range f.tools {
			named[t] = true
		}
		for _, t := range restrictedTools {
			if !named[t] {
				deny = append(deny, t)
			}
		}
	}
	return deny
}

// cliRuleSet is session config cli_permission_rules: {"allow": […],
// "deny": […]} (nil without rules or without cliRules).
func (f *launchFlags) cliRuleSet() json.RawMessage {
	if !f.cliRules {
		return nil
	}
	allow, deny := f.allowedTools, f.cliDeny()
	if len(allow) == 0 && len(deny) == 0 {
		return nil
	}
	m := map[string][]string{}
	if len(allow) > 0 {
		m["allow"] = allow
	}
	if len(deny) > 0 {
		m["deny"] = deny
	}
	b, _ := json.Marshal(m)
	return b
}

// sessionConfig are the session.configure keys the launch flags set.
// contextWindow is the session model's window (0 = unknown), which
// --autocompact <tokens> needs to turn tokens into the daemon's ratio.
func (f *launchFlags) sessionConfig(contextWindow int) map[string]any {
	c := map[string]any{}
	if f.systemPromptSet {
		c["system_prompt"] = f.systemPrompt
		c["system_prompt_replace"] = "true"
	}
	if f.appendSystemPrompt != "" {
		c["append_system_prompt"] = f.appendSystemPrompt
	}
	if f.toolsSet {
		switch {
		case len(f.tools) == 0:
			c["tools"] = "none"
		case len(f.tools) == 1 && f.tools[0] == "default":
			c["tools"] = "default"
		default:
			c["tools"] = strings.Join(f.tools, ",")
		}
	}
	// The reduced modes (session config reduced_mode): the daemon loads
	// what Claude Code loads in each.
	switch {
	case f.safeMode:
		c["reduced_mode"] = "safe"
	case f.bare:
		c["reduced_mode"] = "bare"
		if !f.toolsSet {
			// Claude Code's bare tool set (live, 2.1.339).
			c["tools"] = "Bash,Edit,Read"
		}
	}
	if f.mcpConfig != "" {
		c["mcp_config"] = f.mcpConfig
	}
	if f.strictMCP {
		c["strict_mcp_config"] = "true"
	}
	if f.nonInteractive {
		c["mcp_non_interactive"] = "true"
		// Claude Code's sdk-cli entrypoint: the system prompt's SDK
		// identity line and no "!" guidance.
		c["entrypoint"] = "sdk-cli"
		if f.userDenies && f.denyFeature {
			c["deny_prompts_setting"] = "true"
		}
	}
	if len(f.betas) > 0 {
		c["betas"] = strings.Join(f.betas, ",")
	}
	if f.thinkingDisplay != "" {
		c["thinking_display"] = f.thinkingDisplay
	} else if f.nonInteractive && (f.outputFormat == formatStreamJSON || f.outputFormat == formatJSON && f.verbose) {
		// Claude Code 2.1.339 sends thinking.display "updates" when the
		// output shows thinking (stream-json, and json with --verbose,
		// which prints the messages: 2.1.358, live, parity run
		// oddcli/verbose-json), "omitted" otherwise.
		c["thinking_display"] = "updates"
	}
	if f.fastMode != "" {
		c["fast_mode"] = f.fastMode
	}
	if f.ignoreTrust {
		c["ignore_persisted_trust"] = "true"
	}
	if f.agentTeams {
		c["agent_teams"] = "true"
	}
	if f.noSlash {
		c["slash_commands"] = "off"
	}
	if f.planRequired {
		c["plan_mode_required"] = "true"
	}
	if f.planInstructions != "" {
		c["plan_mode_instructions"] = f.planInstructions
	}
	if f.subagentAppend != "" {
		c["subagent_append_system_prompt"] = f.subagentAppend
	}
	if f.excludeDynamic {
		c["exclude_dynamic_sections"] = "true"
	}
	if f.jsonSchema != "" {
		c["json_schema"] = f.jsonSchema
	}
	if f.agents != "" {
		c["agents"] = f.agents
	}
	if f.promptTool != "" {
		// "stdio": the SDK host answers with can_use_tool (headless_sdk.go);
		// the daemon leaves those prompts to this client.
		c["permission_prompt_tool"] = f.promptTool
	}
	if f.promptSnapshot != "" {
		c["system_prompt_snapshot"] = f.promptSnapshot
	}
	if f.configRoot != "" {
		c["project_config_root"] = f.configRoot
	}
	if f.brief {
		c["brief"] = "true"
	}
	if f.proactivity != "" {
		c["proactivity_level"] = f.proactivity
	}
	if len(f.channels) > 0 {
		c["mcp_channels"] = strings.Join(f.channels, "\n")
	}
	if f.advisor != "" {
		c["advisor_model"] = f.advisor
	}
	if len(f.instructionDirs) > 0 {
		b, _ := json.Marshal(f.instructionDirs)
		c["instruction_dirs"] = string(b)
	}
	if len(f.pluginDirs) > 0 {
		c["plugin_dirs"] = strings.Join(f.pluginDirs, "\n")
	}
	if len(f.pluginDirsNoMCP) > 0 {
		c["plugin_dirs_no_mcp"] = strings.Join(f.pluginDirsNoMCP, "\n")
	}
	if f.restrictFeature && envx.Truthy("CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG") {
		// The shell that started sxh restricts the person's own
		// configuration: the session keeps that (it cannot be cleared).
		c["restrict_personal_config"] = "true"
		// What the program that started sxh says about the person's
		// own files (words only; the daemon checks them again).
		if fix := personalConfigFix(envx.Get("CLAUDE_CODE_PERSONAL_CONFIG_FIX")); fix != "" {
			c["personal_config_fix"] = fix
		}
		if off := personalHooksOff(envx.Get("CLAUDE_CODE_PERSONAL_HOOKS_OFF")); off != "" {
			c["personal_hooks_off"] = off
		}
	}
	if len(f.pluginDirsPerson) > 0 && f.personFeature && !f.sdkHosted() {
		c["plugin_dirs_person"] = strings.Join(f.pluginDirsPerson, "\n")
	}
	if f.autocompact != "" {
		c["auto_compact"] = "true"
		tokens, _ := autocompactTokens(f.autocompact)
		switch {
		case tokens == 0:
			c["auto_compact_ratio"] = "" // auto: the daemon's default
		case contextWindow > 0:
			ratio := float64(tokens) / float64(contextWindow)
			if ratio > 1 {
				ratio = 1
			}
			c["auto_compact_ratio"] = strconv.FormatFloat(ratio, 'f', 4, 64)
		}
	}
	return c
}

// personalConfigFix is Claude Code's reading of
// CLAUDE_CODE_PERSONAL_CONFIG_FIX: trimmed, at most 300 characters, no
// control characters ("" otherwise).
func personalConfigFix(v string) string {
	v = strings.TrimSpace(v)
	if len(v) > 300 {
		return ""
	}
	for _, r := range v {
		if unicode.Is(unicode.Cc, r) || unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Zl, r) || unicode.Is(unicode.Zp, r) {
			return ""
		}
	}
	return v
}

// personalHooksOff is Claude Code's reading of
// CLAUDE_CODE_PERSONAL_HOOKS_OFF: "" for unset and the "no" values,
// "retry", "fix" or "launch" as written, "host" for anything else.
func personalHooksOff(v string) string {
	switch v = strings.ToLower(strings.TrimSpace(v)); v {
	case "", "none", "0", "false", "no", "off":
		return ""
	case "retry", "fix", "launch":
		return v
	}
	return "host"
}

// sdkHosted reports a run that another program drives over the SDK
// protocol (stream-json input, or permission prompts answered over
// stdio): its plugin directories are the host's choice, not a person's.
func (f *launchFlags) sdkHosted() bool {
	return f.inputFormat == formatStreamJSON || f.promptTool == "stdio"
}

// needs lists the daemon features the session configuration relies on.
func (f *launchFlags) needs() map[string]string {
	n := map[string]string{}
	if f.systemPromptSet {
		n["--system-prompt"] = "system_prompt_flags"
	}
	if f.appendSystemPrompt != "" {
		n["--append-system-prompt"] = "system_prompt_flags"
	}
	if f.toolsSet {
		n["--tools"] = "session_tools"
	}
	if f.safeMode {
		n["--safe-mode"] = "reduced_mode"
	}
	if f.bare {
		n["--bare"] = "reduced_mode"
	}
	if len(f.betas) > 0 {
		n["--betas"] = "session_betas"
	}
	if f.thinkingDisplay != "" {
		n["--thinking-display"] = "thinking_display"
	}
	if f.fastMode != "" {
		n["--fast-mode"] = "fast_mode"
	}
	if f.ignoreTrust {
		n["--ignore-persisted-trust"] = "ignore_persisted_trust"
	}
	if f.noSlash {
		n["--disable-slash-commands"] = "disable_slash_commands"
	}
	if f.planRequired {
		n["--plan-mode-required"] = "plan_mode_flags"
	}
	if f.planInstructions != "" {
		n["--plan-mode-instructions"] = "plan_mode_flags"
	}
	if f.subagentAppend != "" {
		n["--append-subagent-system-prompt"] = "subagent_system_prompt"
	}
	if f.excludeDynamic {
		n["--exclude-dynamic-system-prompt-sections"] = "exclude_dynamic_sections"
	}
	if f.jsonSchema != "" {
		n["--json-schema"] = "structured_output"
	}
	if f.agents != "" {
		n["--agents"] = "session_agents"
	}
	if len(f.pluginDirs) > 0 {
		n["--plugin-dir"] = "session_plugins"
	}
	if f.promptTool != "" {
		n["--permission-prompt-tool"] = "permission_prompt_tool"
	}
	if f.promptSnapshot != "" {
		n["--system-prompt-snapshot"] = "system_prompt_snapshot"
	}
	if f.configRoot != "" {
		n["--project-config-root"] = "project_config_flags"
	}
	if f.brief {
		n["--brief"] = "brief_mode"
	}
	if f.proactivity != "" {
		n["--proactivity"] = "proactivity_level"
	}
	if len(f.channels) > 0 {
		n["--channels"] = "session_channels"
	}
	if f.advisor != "" {
		n["--advisor"] = "advisor"
	}
	if len(f.instructionDirs) > 0 {
		n["--instruction-dirs"] = "project_config_flags"
	}
	if len(f.pluginDirsNoMCP) > 0 {
		n["--plugin-dir-no-mcp"] = "session_plugins"
	}
	return n
}

// applyLaunchConfig sends the launch flags' session configuration. The
// user asked for these explicitly, so a refusal ends the launch (the
// exit code; 0 = go on).
func applyLaunchConfig(ctx context.Context, link daemonlink.Link, caps daemonlink.Capabilities, sid string, o *options, stderr io.Writer) int {
	f := &o.launchFlags
	f.betas = allowedBetas(f.betas, stderr)
	for flag, feature := range f.needs() {
		if !caps.Gate(daemonlink.Gate(feature)) {
			fmt.Fprintf(stderr, "sxh: %s needs a newer sxh-daemon (feature %s): restart it with `sxh daemon restart`\n", flag, feature)
			return exitError
		}
	}
	window := 0
	if tokens, _ := autocompactTokens(f.autocompact); tokens > 0 {
		var l struct {
			Session *struct {
				ContextWindow int `json:"context_window"`
			} `json:"session"`
		}
		if err := link.Call(ctx, "model.list", map[string]any{"session_id": sid}, &l); err == nil && l.Session != nil {
			window = l.Session.ContextWindow
		}
	}
	f.personFeature, f.restrictFeature = caps.Features["plugin_dirs_person"], caps.Features["restrict_personal_config"]
	f.denyFeature = caps.Features["deny_prompts_setting"]
	changes := f.sessionConfig(window)
	if o.permMode == "" && !o.skipPerms && f.inheritMode != "" && !o.cont && !o.resume.set {
		// --inherit-permission-mode: only when nothing else configures one.
		if !settingsSetMode(ctx, link, sid) {
			changes["permission_mode"] = f.inheritMode
		}
	}
	if len(changes) == 0 {
		return 0
	}
	f.debug.logf("session", "session.configure %s: %v", sid, keysOf(changes))
	var err error
	role := launchConfigRole(o, changes)
	if err = daemonlink.AttachOnly(ctx, link, sid, role); err == nil {
		_, err = link.Configure(ctx, sid, changes)
	}
	if err != nil {
		fmt.Fprintf(stderr, "sxh: %s: %s\n", flagNames(changes), withDetail(err))
		return exitError
	}
	return 0
}

// launchConfigRole is the role the launch configuration is sent with.
// Two keys need the approver role, which the client has unless --role
// lowered it: mcp_non_interactive approves the project's pending
// servers (dropped for a lower role), and mcp_config gives the session
// servers the daemon starts (--mcp-config; a lower role is refused by
// sxh-daemon, with its reason). An interactive `sxh --mcp-config <file>`
// sent it as a controller and ended with `sxh: --mcp-config: denied`.
func launchConfigRole(o *options, changes map[string]any) daemonlink.Role {
	approver := o.role == string(daemonlink.RoleApprover)
	role := daemonlink.RoleController
	if _, ok := changes["mcp_non_interactive"]; ok {
		if !approver {
			delete(changes, "mcp_non_interactive")
		} else {
			role = daemonlink.RoleApprover
		}
	}
	if _, ok := changes["mcp_config"]; ok && approver {
		role = daemonlink.RoleApprover
	}
	return role
}

// supportedBetas are the --betas values Claude Code lets through
// (2.1.337 bundle: Cv, used by ctl; 2.1.358 live, parity run
// oddcli/betas: the only one is the 1M context window's).
var supportedBetas = []string{"context-1m-2025-08-07"}

// allowedBetas is betas without the values Claude Code does not send,
// each with its warning.
func allowedBetas(betas []string, stderr io.Writer) []string {
	var kept []string
	for _, b := range betas {
		if contains(supportedBetas, b) {
			kept = append(kept, b)
			continue
		}
		fmt.Fprintf(stderr, "Warning: Beta header '%s' is not allowed. Only the following betas are supported: %s\n", b, strings.Join(supportedBetas, ", "))
	}
	return kept
}

// withDetail is an error's text with the reason sxh-daemon gave for a
// refusal ("denied: approver role required to …").
func withDetail(err error) string {
	var re *daemonlink.RPCError
	if errors.As(err, &re) {
		if d, ok := re.Data.(string); ok && strings.TrimSpace(d) != "" && !strings.Contains(re.Error(), d) {
			return re.Error() + ": " + strings.TrimSpace(d)
		}
	}
	return err.Error()
}

// configFlags names the options behind session.configure keys.
var configFlags = map[string]string{
	"system_prompt": "--system-prompt", "system_prompt_replace": "--system-prompt", "append_system_prompt": "--append-system-prompt",
	"tools": "--tools", "extensions": "--safe-mode", "reduced_mode": "--bare, --safe-mode", "auto_compact": "--autocompact", "auto_compact_ratio": "--autocompact",
	"permission_mode": "--inherit-permission-mode", "mcp_config": "--mcp-config", "strict_mcp_config": "--strict-mcp-config",
	"mcp_non_interactive": "--print", "deny_prompts_setting": "--settings", "betas": "--betas", "thinking_display": "--thinking-display", "fast_mode": "--fast-mode", "ignore_persisted_trust": "--ignore-persisted-trust", "slash_commands": "--disable-slash-commands",
	"plan_mode_required": "--plan-mode-required", "plan_mode_instructions": "--plan-mode-instructions",
	"subagent_append_system_prompt": "--append-subagent-system-prompt",
	"exclude_dynamic_sections":      "--exclude-dynamic-system-prompt-sections",
	"json_schema":                   "--json-schema",
	"agents":                        "--agents",
	"mcp_channels":                  "--channels",
	"brief":                         "--brief", "advisor_model": "--advisor",
	"proactivity_level":   "--proactivity",
	"project_config_root": "--project-config-root", "instruction_dirs": "--instruction-dirs",
	"system_prompt_snapshot": "--system-prompt-snapshot",
	"permission_prompt_tool": "--permission-prompt-tool",
	"plugin_dirs":            "--plugin-dir", "plugin_dirs_no_mcp": "--plugin-dir-no-mcp",
	"plugin_dirs_person":       "--plugin-dir",
	"restrict_personal_config": "CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG",
	"personal_config_fix":      "CLAUDE_CODE_PERSONAL_CONFIG_FIX",
	"personal_hooks_off":       "CLAUDE_CODE_PERSONAL_HOOKS_OFF",
}

// flagNames lists the options of a configuration change, for errors.
func flagNames(changes map[string]any) string {
	seen := map[string]bool{}
	var out []string
	for _, k := range keysOf(changes) {
		n := configFlags[k]
		if n == "" {
			n = k
		}
		if !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	return strings.Join(out, ", ")
}

// settingsSetMode reports whether the session's settings name a default
// permission mode.
func settingsSetMode(ctx context.Context, link daemonlink.Link, sid string) bool {
	var view struct {
		Settings []struct {
			Key string `json:"key"`
			Set bool   `json:"set"`
		} `json:"settings"`
	}
	if err := link.Call(ctx, "settings.get", map[string]any{"session_id": sid}, &view); err != nil {
		return false
	}
	for _, s := range view.Settings {
		if s.Key == "permissions.defaultMode" {
			return s.Set
		}
	}
	return false
}

func keysOf(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sortStrings(out)
	return out
}

// mergeMCPConfigs reads the values of --mcp-config, as Claude Code
// does: a value that parses as JSON is the configuration itself,
// anything else the path of a file holding it; each must be an object
// with an "mcpServers" object. Later servers replace earlier ones of the
// same name. The errors are Claude Code's. A server entry that is not
// valid is left out and reported (skipped), as Claude Code 2.1.346 does
// (live): the other servers load.
func mergeMCPConfigs(values []string) (string, []mcpSkip, error) {
	servers := map[string]json.RawMessage{}
	var order []string
	// As Claude Code, every value is checked and the errors of all of
	// them are listed, one per line.
	var problems []string
	for _, v := range values {
		data := []byte(v)
		if !json.Valid(data) {
			path := v
			if abs, err := filepath.Abs(path); err == nil {
				path = abs
			}
			b, err := os.ReadFile(path)
			if err != nil {
				problems = append(problems, "MCP config file not found: "+path)
				continue
			}
			if !json.Valid(b) {
				problems = append(problems, "MCP config is not a valid JSON")
				continue
			}
			data = b
		}
		var obj map[string]json.RawMessage
		if err := json.Unmarshal(data, &obj); err != nil || obj == nil {
			problems = append(problems, "Invalid input: expected object, received "+jsonKind(data))
			continue
		}
		raw, ok := obj["mcpServers"]
		var m map[string]json.RawMessage
		if !ok {
			problems = append(problems, "mcpServers: Invalid input: expected record, received undefined")
			continue
		}
		if err := json.Unmarshal(raw, &m); err != nil || m == nil {
			problems = append(problems, "mcpServers: Invalid input: expected record, received "+jsonKind(raw))
			continue
		}
		// The servers keep the order they are written in (Claude Code's
		// init lists them so; 2.1.358, live, case in1).
		for _, name := range jsonObjectKeys(raw) {
			if _, seen := servers[name]; !seen {
				order = append(order, name)
			}
		}
		for name, srv := range m {
			servers[name] = srv
		}
	}
	if len(problems) > 0 {
		return "", nil, usagef("Error: Invalid MCP configuration:\n%s", strings.Join(problems, "\n"))
	}
	var skipped []mcpSkip
	names := make([]string, 0, len(servers))
	for name := range servers {
		names = append(names, name)
	}
	sortStrings(names)
	for _, name := range names {
		if skip, bad := checkMCPEntry(name, servers[name]); bad {
			skipped = append(skipped, skip)
			delete(servers, name)
		}
	}
	var b strings.Builder
	b.WriteString(`{"mcpServers":{`)
	n := 0
	for _, name := range order {
		srv, ok := servers[name]
		if !ok {
			continue
		}
		delete(servers, name) // a name is written once
		if n++; n > 1 {
			b.WriteByte(',')
		}
		k, _ := json.Marshal(name)
		b.Write(k)
		b.WriteByte(':')
		b.Write(srv)
	}
	b.WriteString(`}}`)
	return b.String(), skipped, nil
}

// jsonObjectKeys lists the keys of a JSON object in the order they are
// written (a key written twice is listed twice).
func jsonObjectKeys(raw json.RawMessage) []string {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return nil
	}
	var keys []string
	for dec.More() {
		t, err := dec.Token()
		k, ok := t.(string)
		if err != nil || !ok {
			return keys
		}
		keys = append(keys, k)
		var v json.RawMessage
		if dec.Decode(&v) != nil {
			return keys
		}
	}
	return keys
}

// mcpSkip is one --mcp-config entry that was left out: an entry of
// Claude Code's init mcp_server_errors ({name, type, message}; type is
// unknown_type, url_missing_type, invalid_config or reserved_name).
type mcpSkip struct {
	Name    string `json:"name"`
	Type    string `json:"type"`
	Message string `json:"message"`
}

// mcpReservedNames are the server names Claude Code keeps for itself
// (live 2.1.346: claude-in-chrome; 2.1.337 sye(): the names of
// Object.prototype's members).
var mcpReservedNames = map[string]bool{
	"claude-in-chrome": true, "constructor": true, "__proto__": true, "hasOwnProperty": true, "isPrototypeOf": true,
	"propertyIsEnumerable": true, "toLocaleString": true, "toString": true, "valueOf": true,
	"__defineGetter__": true, "__defineSetter__": true, "__lookupGetter__": true, "__lookupSetter__": true,
}

// checkMCPEntry is Claude Code 2.1.337's check of one mcpServers entry
// (JWt), with its messages (live 2.1.346).
func checkMCPEntry(name string, raw json.RawMessage) (mcpSkip, bool) {
	skip := func(typ, msg string) (mcpSkip, bool) { return mcpSkip{Name: name, Type: typ, Message: msg}, true }
	if mcpReservedNames[name] {
		return skip("reserved_name", `"`+name+`" is a reserved MCP server name and was not loaded`)
	}
	var obj map[string]json.RawMessage
	isObj := json.Unmarshal(raw, &obj) == nil && obj != nil
	typ := "stdio"
	if t, ok := obj["type"]; ok {
		var v string
		if json.Unmarshal(t, &v) == nil {
			typ = v
		}
	}
	kind := func(key string) string {
		v, ok := obj[key]
		if !ok {
			return "undefined"
		}
		return jsonKind(v)
	}
	var issues []string
	want := func(key, kindWanted string, optional bool) {
		got := kind(key)
		if got == "object" && kindWanted == "record" {
			return
		}
		if got == kindWanted || (optional && got == "undefined") {
			return
		}
		issues = append(issues, key+": expected "+kindWanted+", received "+got)
	}
	switch typ {
	case "stdio":
		want("command", "string", false)
		want("args", "array", true)
		want("env", "record", true)
	case "sse", "http", "streamable-http", "ws":
		want("url", "string", false)
		want("headers", "record", true)
	case "sdk":
		return skip("invalid_config", `Skipped — MCP server "`+name+`" declares type "sdk", which only an SDK host application can register`)
	case "claudeai-proxy":
		return skip("invalid_config", `Skipped — MCP server "`+name+`" declares type "claudeai-proxy", which only claude.ai connectors use`)
	default:
		return skip("unknown_type", `Skipped — unknown MCP server type "`+typ+`" for server "`+name+`"`)
	}
	if !isObj {
		issues = []string{"(root): expected object, received " + jsonKind(raw)}
	}
	if len(issues) == 0 {
		return mcpSkip{}, false
	}
	_, hasType := obj["type"]
	_, hasURL := obj["url"]
	_, hasCommand := obj["command"]
	if isObj && !hasType && hasURL && !hasCommand {
		return skip("url_missing_type", `Skipped — MCP server "`+name+`" has a "url" but no "type"; add "type": "http" (or "sse" / "ws") to this entry`)
	}
	return skip("invalid_config", `Skipped — invalid MCP server config for "`+name+`": `+strings.Join(issues, "; "))
}

// jsonKind names a JSON value's type in Claude Code's (zod's) words.
func jsonKind(data []byte) string {
	t := strings.TrimSpace(string(data))
	switch {
	case t == "null":
		return "null"
	case strings.HasPrefix(t, "["):
		return "array"
	case strings.HasPrefix(t, "\""):
		return "string"
	case t == "true" || t == "false":
		return "boolean"
	case strings.HasPrefix(t, "{"):
		return "object"
	}
	return "number"
}

// modeEnvOn reads a switch variable of Claude Code (by either name, envx):
// set to a true value.
func modeEnvOn(name string) bool {
	switch strings.ToLower(strings.TrimSpace(envx.Get(name))) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

// forwardSubagentEnv reads CLAUDE_CODE_FORWARD_SUBAGENT_TEXT.
func forwardSubagentEnv() bool {
	on, _ := envOn(envx.Get, "CLAUDE_CODE_FORWARD_SUBAGENT_TEXT")
	return on
}
