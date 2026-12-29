package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/tui/app"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/term"
)

// Settings flags of the launcher (docs/config.md, "Profiles";
// docs/protocol/profiles.md):
//
//	--profile <name>            the session's settings profile (SXH_PROFILE
//	                            for new sessions)
//	--settings <file-or-json>   extra settings for this session, as Claude
//	                            Code's flag: a JSON object, or the path of
//	                            a JSON file
//	--setting-sources <list>    which of user, project and local load, as
//	                            Claude Code's flag (comma-separated)
//
// sxh-daemon stores all three with the session and applies them; the
// launcher only resolves the file and sends the values.

// EnvProfile names the profile of new sessions when --profile is absent.
const EnvProfile = "SXH_PROFILE"

// settingsFlags are the parsed settings flags.
type settingsFlags struct {
	profile    string
	profileSet bool
	settings   string
	sources    string
	sourcesSet bool
	// managed is --managed-settings: a JSON object, the session's
	// policy-tier settings from a parent process (session config
	// managed_settings).
	managed string
}

// given reports whether any settings flag (or SXH_PROFILE for a new
// session) asks for something.
func (f *settingsFlags) changes(newSession bool, getenv func(string) string) (map[string]any, error) {
	return f.changesWith(nil, newSession, getenv)
}

// changesWith is changes with the launch flags that become flag
// settings (launchflags.go) merged into the --settings object.
func (f *settingsFlags) changesWith(lf *launchFlags, newSession bool, getenv func(string) string) (map[string]any, error) {
	changes := map[string]any{}
	switch {
	case f.profileSet:
		changes["profile"] = f.profile
	case newSession:
		if p := strings.TrimSpace(getenv(EnvProfile)); p != "" {
			changes["profile"] = p
		}
	}
	var obj json.RawMessage
	if f.settings != "" {
		var err error
		if obj, err = resolveSettings(f.settings); err != nil {
			return nil, err
		}
	}
	if lf != nil {
		merged, err := lf.flagSettings(obj)
		if err != nil {
			return nil, err
		}
		obj = merged
	}
	if len(obj) > 0 {
		changes["settings"] = obj
	}
	if lf != nil {
		if r := lf.cliRuleSet(); r != nil {
			changes["cli_permission_rules"] = r
		}
	}
	if lf != nil && (lf.restricted) && !f.sourcesSet {
		// --restricted ignores the user, project and local settings files.
		changes["setting_sources"] = "none"
	}
	if f.managed != "" {
		var m map[string]json.RawMessage
		if json.Unmarshal([]byte(f.managed), &m) != nil || m == nil {
			return nil, usagef("Error: Invalid JSON provided to --managed-settings")
		}
		changes["managed_settings"] = json.RawMessage(f.managed)
	}
	if f.sourcesSet {
		src, err := normalizeSources(f.sources)
		if err != nil {
			return nil, err
		}
		changes["setting_sources"] = src
	}
	return changes, nil
}

// resolveSettings turns a --settings value into a JSON object, as
// Claude Code does (study 2.1, finding 9): the value is JSON when, after
// trimming, it starts with "{" and ends with "}", and malformed JSON is
// then an error; anything else is a path (relative to the current
// directory), which must exist. A file whose content is not a JSON
// object is ignored without a message (nil), as Claude Code ignores a
// settings file that does not parse.
func resolveSettings(value string) (json.RawMessage, error) {
	text := strings.TrimSpace(value)
	if strings.HasPrefix(text, "{") && strings.HasSuffix(text, "}") {
		var obj map[string]json.RawMessage
		if err := json.Unmarshal([]byte(text), &obj); err != nil || obj == nil {
			return nil, usagef("Error: Invalid JSON provided to --settings")
		}
		return json.RawMessage(text), nil
	}
	path := value
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, usagef("Error: Settings file not found: %s", path)
		}
		return nil, usagef("Error: Failed to read settings file: %v", err)
	}
	if len(data) > maxSettingsFile {
		return nil, usagef("Error: Settings file exceeds the 2MiB limit: %s", path)
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(bytes.TrimSpace(data), &obj); err != nil || obj == nil {
		return nil, nil
	}
	return json.RawMessage(bytes.TrimSpace(data)), nil
}

// normalizeSources validates a --setting-sources value and returns what
// session.configure takes: "" when user, project and local all load (the
// default), "none" for an empty list, else the names in the order user,
// project, local. The error is Claude Code's.
func normalizeSources(value string) (string, error) {
	seen := map[string]bool{}
	for _, part := range strings.Split(value, ",") {
		part = strings.TrimSpace(part)
		switch part {
		case "":
		case "user", "project", "local":
			seen[part] = true
		default:
			return "", usagef("Error processing --setting-sources: Invalid setting source: %s. Valid options are: user, project, local", part)
		}
	}
	var out []string
	for _, s := range []string{"user", "project", "local"} {
		if seen[s] {
			out = append(out, s)
		}
	}
	switch len(out) {
	case 0:
		return "none", nil
	case 3:
		return "", nil
	}
	return strings.Join(out, ","), nil
}

// applySettingsFlags sends the settings flags to the selected session
// (session.configure as approver: they can change the permission rules).
// The user asked for them explicitly, so a refusal ends the launch: the
// exit code is returned (0 = go on).
func applySettingsFlags(ctx context.Context, link daemonlink.Link, caps daemonlink.Capabilities, sid string, o *options, stderr io.Writer) int {
	newSession := !o.cont && !o.resume.set
	// A failed launch does not leave the session it just created behind.
	fail := func() int {
		if newSession {
			discardSession(ctx, link, sid)
		}
		return exitError
	}
	o.launchFlags.cliRules = caps.Features["cli_permission_rules"]
	denyGiven := append([]string(nil), o.launchFlags.disallowedTools...)
	defer func() {
		lines, listed := o.launchFlags.settingsRuleLines(ctx, link, sid)
		o.launchFlags.warnCLIRules(stderr, denyGiven, lines, listed)
		o.launchFlags.warnSkippedRules(ctx, link, sid, o.settingsFlags.settings, stderr)
	}()
	changes, err := o.settingsFlags.changesWith(&o.launchFlags, newSession, os.Getenv)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return fail()
	}
	if len(changes) == 0 {
		return 0
	}
	// what names the flags in errors; the profile with its name.
	var names []string
	if p, ok := changes["profile"].(string); ok {
		flagName := "--profile"
		if !o.profileSet {
			flagName = EnvProfile
		}
		names = append(names, fmt.Sprintf("%s %q", flagName, p))
	}
	for _, k := range []string{"settings", "setting_sources", "managed_settings"} {
		if _, ok := changes[k]; ok {
			names = append(names, "--"+strings.ReplaceAll(k, "_", "-"))
		}
	}
	if _, ok := changes["cli_permission_rules"]; ok {
		names = append(names, "--allowedTools/--disallowedTools")
	}
	o.debug.logf("settings", "session.configure %s: %s", sid, strings.Join(names, ", "))
	what := strings.Join(names, ", ")
	if !caps.Gate(daemonlink.GateProfiles) {
		fmt.Fprintf(stderr, "sxh: %s: needs daemon support for profiles (sxh-daemon is too old)\n", what)
		return fail()
	}
	if err = daemonlink.AttachOnly(ctx, link, sid, daemonlink.RoleApprover); err == nil {
		_, err = link.Configure(ctx, sid, changes)
		own := o.settingsFlags
		for tries := 0; err != nil && tries < 64; tries++ {
			// What Claude Code 2.1.358 warns about and goes on without
			// (live, parity runs oddcli/settings-bad-type, allowed-bad):
			// a --settings object that fails validation is ignored
			// whole (the settings that stand for other options still
			// apply), and so is a rule of --allowedTools or
			// --disallowedTools that is not one.
			if rule, ok := badCLIRule(err); ok && o.launchFlags.dropCLIRule(rule) {
			} else if own.settings != "" && invalidSettings(err) {
				o.debug.logf("settings", "--settings ignored: %v", withDetail(err))
				if !o.launchFlags.quietOutput() || guardsSomething(own.settings) {
					settingsNotLoaded(stderr, own.settings, err)
				}
				own.settings = ""
			} else {
				break
			}
			if changes, err = own.changesWith(&o.launchFlags, newSession, os.Getenv); err == nil && len(changes) > 0 {
				_, err = link.Configure(ctx, sid, changes)
			}
		}
	}
	if err != nil {
		fmt.Fprintf(stderr, "sxh: %s: %v\n", what, err)
		switch {
		case untrusted(err):
			fmt.Fprintln(stderr, "sxh: hint: project profiles load only in trusted workspaces")
		case changes["profile"] != nil && strings.Contains(err.Error(), "not found"):
			fmt.Fprintln(stderr, "sxh: hint: list the profiles with: sxh profile list")
		}
		return fail()
	}
	return 0
}

// invalidSettings reports sxh-daemon's refusal of session settings that
// do not validate (application.checkInline).
func invalidSettings(err error) bool {
	if err == nil {
		return false
	}
	text := withDetail(err)
	return strings.Contains(text, "settings: ") || strings.Contains(text, "settings must be a JSON object")
}

// flagSettingsFile is the name sxh-daemon gives the --settings object
// in its problems (settings.FlagPath).
const flagSettingsFile = "session settings (--settings)"

// settingsPlaceRE is the line and column sxh-daemon puts after the
// settings' name.
var settingsPlaceRE = regexp.MustCompile(`^:\d+:\d+`)

// settingsKeyOrder is the order Claude Code 2.1.358 reports the keys
// of one settings object in (live; only the keys seen).
var settingsKeyOrder = []string{"apiKeyHelper", "cleanupPeriodDays", "env", "permissions.allow", "permissions.deny",
	"permissions.defaultMode", "model", "outputStyle"}

func settingsKeyRank(key string) int {
	for i, k := range settingsKeyOrder {
		if key == k || strings.HasPrefix(key, k+".") {
			return i
		}
	}
	return len(settingsKeyOrder)
}

// quietOutput reports -p with json or stream-json output: Claude Code
// 2.1.358 prints its notes about settings and rules on the standard
// error stream with text output only (live: a --settings file or
// object with a wrong type gives the "These settings did not load"
// lines with text output, nothing with json).
func (f *launchFlags) quietOutput() bool {
	return f.nonInteractive && f.outputFormat != formatText
}

// guardsSomething reports a --settings value (a file or an object)
// whose loss makes the session less safe: one with sandbox settings or
// with permission rules that deny or ask. sxh tells the user that such
// settings did not load whatever the output format
// (docs/differences-from-cc.md). A value that cannot be read counts.
func guardsSomething(value string) bool {
	text := strings.TrimSpace(value)
	if !strings.HasPrefix(text, "{") {
		b, err := os.ReadFile(text)
		if err != nil {
			return true
		}
		text = string(b)
	}
	var doc map[string]json.RawMessage
	if json.Unmarshal([]byte(text), &doc) != nil {
		return true
	}
	if _, ok := doc["sandbox"]; ok {
		return true
	}
	var perms map[string]json.RawMessage
	if raw, ok := doc["permissions"]; ok && json.Unmarshal(raw, &perms) != nil {
		return string(bytes.TrimSpace(raw)) != "null"
	}
	for _, k := range []string{"deny", "ask"} {
		if v := string(bytes.TrimSpace(perms[k])); v != "" && v != "null" && v != "[]" {
			return true
		}
	}
	return false
}

// settingsNotLoaded writes Claude Code's lines about a --settings value
// that did not validate (2.1.358, live, parity run
// oddcli/settings-bad-type).
func settingsNotLoaded(w io.Writer, value string, err error) {
	source := "--settings (inline JSON)"
	if t := strings.TrimSpace(value); !strings.HasPrefix(t, "{") {
		source = t
		if abs, aerr := filepath.Abs(t); aerr == nil {
			source = abs
		}
	}
	var problems, keys []string
	for _, line := range strings.Split(withDetail(err), "\n") {
		i := strings.Index(line, "settings: "+flagSettingsFile)
		if i < 0 {
			continue
		}
		// The daemon names the place in the text first (":1:17: ").
		rest := settingsPlaceRE.ReplaceAllString(line[i+len("settings: "+flagSettingsFile):], "")
		rest = strings.TrimPrefix(rest, ": ")
		if key, msg, ok := strings.Cut(rest, ": "); ok && !strings.ContainsAny(key, " ") {
			problems = append(problems, "  "+source+" ("+key+"): "+msg)
			keys = append(keys, key)
		} else {
			problems = append(problems, "  "+source+": "+strings.TrimLeft(rest, ":0123456789 "))
			keys = append(keys, "")
		}
	}
	// Claude Code lists the problems in its schema's order, not the
	// text's (live 2.1.358: apiKeyHelper, cleanupPeriodDays, env,
	// permissions.allow, .deny, .defaultMode, model, outputStyle for
	// one object that had them in another order). The keys not
	// measured keep the daemon's order, after the known ones.
	order := make([]int, len(problems))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool { return settingsKeyRank(keys[order[a]]) < settingsKeyRank(keys[order[b]]) })
	sorted := make([]string, len(problems))
	for i, j := range order {
		sorted[i] = problems[j]
	}
	problems = sorted
	if len(problems) == 0 {
		return // not a problem of the settings' values (their size, …)
	}
	fmt.Fprintln(w, "These settings did not load, so nothing in them is in effect, including hooks, permission rules and sandbox settings, though environment variables they already set can stay:")
	for _, p := range problems {
		fmt.Fprintln(w, p)
	}
	fmt.Fprintln(w, "Fix each problem listed, then start sxh again. For settings sent with applyFlagSettings, shown as SDK inline settings, send them again instead.")
}

// badCLIRule is the rule sxh-daemon refused in cli_permission_rules.
func badCLIRule(err error) (string, bool) {
	const lead = "cli_permission_rules: "
	text := withDetail(err)
	i := strings.Index(text, lead+`"`)
	if i < 0 {
		return "", false
	}
	q, qerr := strconv.QuotedPrefix(text[i+len(lead):])
	if qerr != nil {
		return "", false
	}
	rule, uerr := strconv.Unquote(q)
	return rule, uerr == nil
}

// dropCLIRule takes a rule that is not one out of --allowedTools or
// --disallowedTools and remembers it for warnCLIRules; false when
// neither list has it.
func (f *launchFlags) dropCLIRule(rule string) bool {
	for _, l := range []struct {
		list, dropped *[]string
	}{{&f.allowedTools, &f.droppedAllow}, {&f.disallowedTools, &f.droppedDeny}} {
		for i, r := range *l.list {
			if r != rule {
				continue
			}
			*l.list = append(append([]string(nil), (*l.list)[:i]...), (*l.list)[i+1:]...)
			*l.dropped = append(*l.dropped, rule)
			return true
		}
	}
	return false
}

// warnCLIRules writes Claude Code's warnings about --allowedTools and
// --disallowedTools (2.1.358, live, parity runs oddcli/allowed-bad and
// allowed-bad2 and probes): first one line for every deny rule, as
// given, whose tool is not a known one (an incomplete rule never is),
// then one line a list that had incomplete rules, naming the first and
// counting the others. deny is --disallowedTools as given.
//
// settings are the lines for the rules of the settings files
// (settingsRuleLines): they come first. All of it is for a reader: a -p
// run with json or stream-json output prints none of these lines (live:
// the same flags and settings with --output-format json and
// stream-json leave stderr empty), except, in sxh, the line of the
// --disallowedTools rules that are not applied.
//
// listed says that settings came from the daemon's rule list, which
// holds the command line's rules too, in Claude Code's order (settings
// files, then the flags): only a rule the daemon refused is then told
// from deny (live, parity run oddcli2/deny-settings-cli).
func (f *launchFlags) warnCLIRules(w io.Writer, deny []string, settings []string, listed bool) {
	// quiet: json or stream-json output. One line is still written
	// there, unlike Claude Code: the one for --disallowedTools rules
	// sxh could not read. Such a rule is not applied (dropCLIRule took
	// it out of the list sent to sxh-daemon), so the user lost a guard
	// and is told in every output format (docs/differences-from-cc.md).
	quiet := f.nonInteractive && f.outputFormat != "" && f.outputFormat != formatText
	if !quiet {
		for _, l := range settings {
			fmt.Fprintln(w, l)
		}
		for _, r := range deny {
			if listed && !slices.Contains(f.droppedDeny, r) {
				continue
			}
			if !knownRuleTool(r, f.droppedDeny) {
				fmt.Fprintf(w, "Permission deny rule %q matches no known tool — check for typos.\n", r)
			}
		}
	}
	for _, l := range []struct {
		flag, risk, key string
		dropped         []string
		guard           bool
	}{{"--allowedTools", "this list may allow more or less than you meant", "allow", f.droppedAllow, false},
		{"--disallowedTools", "a tool you meant to block may still run", "deny", f.droppedDeny, true}} {
		if len(l.dropped) == 0 || quiet && !l.guard {
			continue
		}
		more := ""
		if n := len(l.dropped) - 1; n > 0 {
			more = fmt.Sprintf(" This list has %d more like it.", n)
		}
		fmt.Fprintf(w, "%s: %q doesn't look like a complete rule, so %s. A rule looks like Bash or Bash(git *). "+
			"Check for a missing \")\", a space before \"(\", or text after \")\". If a \")\" belongs inside your rule, the list may have split there and the quoted text is only part of it: "+
			"move the whole rule to permissions.%s in settings this session reads.%s\n", l.flag, l.dropped[0], l.risk, l.key, more)
	}
	f.droppedAllow, f.droppedDeny = nil, nil
}

// parentSettingsFile is how the daemon names --managed-settings in
// settings.get (internal/settings ParentPath; the client does not
// import it).
const parentSettingsFile = "session managed settings (--managed-settings)"

// skippedEntry is a settings entry sxh-daemon skipped (settings.get
// validation_errors with severity "warning").
type skippedEntry struct {
	File     string `json:"file"`
	Path     string `json:"path"`
	Message  string `json:"message"`
	Severity string `json:"severity"`
	Scope    string `json:"scope"`
}

// warnSkippedRules writes Claude Code's lines about the settings
// entries that were skipped, a malformed permission rule above all
// (2.1.358, live, -p with text output: user, project and local files
// and --settings; one line an entry, the sources lowest first):
//
//	These settings entries were skipped; the rest of each source is in effect:
//	  <file> (permissions.deny): Invalid permission rule "Bash(" was skipped: …
//	Fix each problem listed, then start Claude Code again. …
//
// With json or stream-json output Claude Code prints nothing. sxh
// still names the skipped deny and ask rules there: each was a guard
// the user asked for and does not have (docs/differences-from-cc.md).
func (f *launchFlags) warnSkippedRules(ctx context.Context, link daemonlink.Link, sid, flagValue string, w io.Writer) {
	if !f.nonInteractive || link == nil {
		return
	}
	var got struct {
		ValidationErrors []skippedEntry `json:"validation_errors"`
	}
	if link.Call(ctx, "settings.get", map[string]any{"session_id": sid}, &got) != nil {
		return
	}
	writeSkippedEntries(w, got.ValidationErrors, f.quietOutput(), flagValue)
}

// writeSkippedEntries writes the block of warnSkippedRules; guardsOnly
// keeps the deny and ask rules alone. flagValue is --settings as given
// (its entries are named as Claude Code names them).
func writeSkippedEntries(w io.Writer, entries []skippedEntry, guardsOnly bool, flagValue string) {
	// Claude Code's order: the sources as they come, and in each the
	// allow rules, then deny, then ask (live: --settings with deny and
	// ask rules, a user file with all three).
	rank := func(path string) int {
		switch path {
		case "permissions.allow":
			return 0
		case "permissions.deny":
			return 1
		case "permissions.ask":
			return 2
		}
		return 3
	}
	// A list that could not be read at all, then what was withheld for
	// it, come after the source's skipped rules (managed sources).
	stage := func(message string) int {
		switch {
		case strings.Contains(message, `" was present but invalid`):
			return 1
		case strings.Contains(message, `" was withheld because `):
			return 2
		}
		return 0
	}
	first := map[string]int{}
	for i, e := range entries {
		if _, ok := first[e.File]; !ok {
			first[e.File] = i
		}
	}
	entries = append([]skippedEntry(nil), entries...)
	sort.SliceStable(entries, func(a, b int) bool {
		if fa, fb := first[entries[a].File], first[entries[b].File]; fa != fb {
			return fa < fb
		}
		if sa, sb := stage(entries[a].Message), stage(entries[b].Message); sa != sb {
			return sa < sb
		}
		return rank(entries[a].Path) < rank(entries[b].Path)
	})
	var lines, managed []string
	for _, e := range entries {
		if e.Severity != "warning" {
			continue
		}
		if e.Scope == "managed" {
			source := e.File
			if source == parentSettingsFile {
				source = "parent managed settings"
			}
			line := "  " + source
			if e.Path != "" {
				line += " (" + e.Path + ")"
			}
			managed = append(managed, line+": "+e.Message)
			continue
		}
		if guardsOnly && e.Path != "permissions.deny" && e.Path != "permissions.ask" {
			continue
		}
		source := e.File
		if source == flagSettingsFile {
			source = "--settings (inline JSON)"
			if t := strings.TrimSpace(flagValue); t != "" && !strings.HasPrefix(t, "{") {
				source = t
				if abs, err := filepath.Abs(t); err == nil {
					source = abs
				}
			}
		}
		line := "  " + source
		if e.Path != "" {
			line += " (" + e.Path + ")"
		}
		lines = append(lines, line+": "+e.Message)
	}
	// The managed sources first, under their own heading and with no
	// closing line, in every output format (Claude Code 2.1.358, live
	// with --managed-settings, text, json and stream-json; the label
	// of a managed file was not seen: sxh names the file).
	if len(managed) > 0 {
		fmt.Fprintln(w, "Managed settings contain invalid entries (remaining valid policies are still enforced):")
		for _, l := range managed {
			fmt.Fprintln(w, term.Sanitize(l, term.Prose))
		}
	}
	if len(lines) == 0 {
		return
	}
	fmt.Fprintln(w, "These settings entries were skipped; the rest of each source is in effect:")
	for _, l := range lines {
		fmt.Fprintln(w, term.Sanitize(l, term.Prose))
	}
	fmt.Fprintln(w, "Fix each problem listed, then start sxh again. For settings sent with applyFlagSettings, shown as SDK inline settings, send them again instead.")
}

// knownRuleTools are the tool names Claude Code 2.1.358 knows in a deny
// rule (live: of these, none drew "matches no known tool"; LS,
// MultiEdit, NotebookRead, StructuredOutput, SubagentHandback, an
// agent's name and a name in another case did).
var knownRuleTools = map[string]bool{}

func init() {
	for _, n := range strings.Fields(`Bash Read Task Agent KillShell TodoWrite Glob Grep BashOutput TaskOutput TaskStop Monitor
		Workflow ToolSearch SendMessage ExitPlanMode EnterPlanMode AskUserQuestion TaskCreate TaskList TaskGet TaskUpdate
		ListAgents CronCreate CronDelete CronList ReportFindings ScheduleWakeup EnterWorktree ExitWorktree NotebookEdit
		WebFetch WebSearch Edit Write LSP ListMcpResourcesTool ReadMcpResourceTool McpTaskCheck Artifact Skill`) {
		knownRuleTools[n] = true
	}
}

// knownRuleTool reports whether a deny rule names a known tool: a
// built-in one, an MCP name, or a pattern with "*". A rule that was
// dropped as incomplete names none.
func knownRuleTool(rule string, dropped []string) bool {
	for _, d := range dropped {
		if d == rule {
			return false
		}
	}
	name, _, _ := strings.Cut(rule, "(")
	return knownRuleTools[name] || strings.HasPrefix(name, "mcp__") || strings.Contains(name, "*")
}

// startAsAgent makes the session sid, just created by the agents view
// for a task "@name ...", run as that agent (app.Options.StartAs,
// OWN-129). It is the launch of `sxh --agent name` and nothing else:
// the options hold that one flag, whatever this sxh was started with
// (its own --settings, --dangerously-skip-permissions, allowed tools or
// managed settings are not passed on), and applySettingsFlags and
// unknownAgentFlag do the rest as they do for the launcher. So the
// daemon checks the change as it checks the launcher's, and the session
// gets the settings of its folder, the managed settings and the
// person's rules as any new session does. A failure removes the session.
func startAsAgent(ctx context.Context, link daemonlink.Link, caps daemonlink.Capabilities, sid, agent string) error {
	o := &options{}
	o.agent = agent
	var out strings.Builder
	if code := applySettingsFlags(ctx, link, caps, sid, o, &out); code != 0 {
		msg := strings.TrimSpace(strings.SplitN(strings.TrimSpace(out.String()), "\n", 2)[0])
		if msg == "" {
			msg = "sxh: --agent: the session could not be configured"
		}
		return errors.New(strings.TrimPrefix(msg, "sxh: "))
	}
	if msg := unknownAgentFlag(ctx, link, sid, agent); msg != "" {
		discardSession(ctx, link, sid)
		return errors.New(msg)
	}
	return nil
}

// discardSession removes the empty session the launcher just created
// for a launch that failed before it started (best effort: archiving and
// deleting need the admin role).
func discardSession(ctx context.Context, link daemonlink.Link, sid string) {
	ctx = context.WithoutCancel(ctx)
	if err := daemonlink.AttachOnly(ctx, link, sid, daemonlink.RoleAdmin); err != nil {
		return
	}
	if err := link.Call(ctx, "session.archive", map[string]any{"session_id": sid}, nil); err == nil {
		_ = link.Call(ctx, "session.delete", map[string]any{"session_id": sid}, nil)
	}
}

// envSkipPromptHistory is Claude Code's variable that saves neither the
// prompts nor the sessions of a run, in any mode (D354-97).
const envSkipPromptHistory = "CLAUDE_CODE_SKIP_PROMPT_HISTORY"

func skipPromptHistory(getenv func(string) string) bool {
	switch strings.ToLower(strings.TrimSpace(getenv(envSkipPromptHistory))) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

// discardUnsaved deletes the sessions an interactive run created without
// saving them (CLAUDE_CODE_SKIP_PROMPT_HISTORY), what still runs in them
// included, but the one /background handed to sxh-daemon. It reports
// whether the session the run ended in is one of them.
func discardUnsaved(link *daemonlink.Client, info app.ExitInfo) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	last := false
	for _, id := range link.Unsaved() {
		if id == info.SessionID {
			if info.Backgrounded {
				continue
			}
			last = true
		}
		discardSession(ctx, link, id)
	}
	return last
}

// maxSettingsFile is Claude Code's size limit of a --settings file.
const maxSettingsFile = 2 << 20

// settingsRuleLines are Claude Code 2.1.358's lines for the deny and
// ask rules of the settings files (and of --settings) whose tool is not
// a known one: `Permission deny rule "NoSuch" matches no known tool —
// check for typos.`, every deny rule first, then the ask rules; an
// allow rule draws none (live, -p with text output: user settings with
// deny NoSuch, LS, ask Zed, allow Nope). Only a -p run with text output
// prints them.
func (f *launchFlags) settingsRuleLines(ctx context.Context, link daemonlink.Link, sid string) (lines []string, listed bool) {
	if !f.nonInteractive || (f.outputFormat != "" && f.outputFormat != formatText) || link == nil {
		return nil, false
	}
	var l struct {
		Rules []settingsRule `json:"rules"`
	}
	if link.Call(ctx, "permission.rules.list", map[string]any{"session_id": sid}, &l) != nil {
		return nil, false
	}
	return unknownToolLines(l.Rules), true
}

// settingsRule is a rule of permission.rules.list: for a settings rule,
// Rule is the rule as written.
type settingsRule struct {
	Source string `json:"source"`
	Effect string `json:"effect"`
	Rule   string `json:"rule"`
}

func unknownToolLines(rules []settingsRule) []string {
	var out []string
	for _, effect := range []string{"deny", "ask"} {
		for _, r := range rules {
			if r.Source == "settings" && r.Effect == effect && r.Rule != "" && !knownRuleTool(r.Rule, nil) {
				out = append(out, fmt.Sprintf("Permission %s rule %q matches no known tool — check for typos.", effect, r.Rule))
			}
		}
	}
	return out
}
