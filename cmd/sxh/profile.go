package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/tui/app"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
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
			if rule, ok := badCLIRule(err); ok && o.launchFlags.dropCLIRule(rule, stderr) {
			} else if own.settings != "" && invalidSettings(err) {
				o.debug.logf("settings", "--settings ignored: %v", withDetail(err))
				settingsNotLoaded(stderr, own.settings, err)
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
	var problems []string
	for _, line := range strings.Split(withDetail(err), "\n") {
		i := strings.Index(line, "settings: "+flagSettingsFile)
		if i < 0 {
			continue
		}
		rest := strings.TrimPrefix(line[i+len("settings: "+flagSettingsFile):], ": ")
		if key, msg, ok := strings.Cut(rest, ": "); ok && !strings.ContainsAny(key, " ") {
			problems = append(problems, "  "+source+" ("+key+"): "+msg)
		} else {
			problems = append(problems, "  "+source+": "+strings.TrimLeft(rest, ":0123456789 "))
		}
	}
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
// --disallowedTools with Claude Code's warning (2.1.358, live, parity
// run oddcli/allowed-bad); false when neither list has it.
func (f *launchFlags) dropCLIRule(rule string, w io.Writer) bool {
	for _, l := range []struct {
		flag string
		list *[]string
	}{{"--allowedTools", &f.allowedTools}, {"--disallowedTools", &f.disallowedTools}} {
		for i, r := range *l.list {
			if r != rule {
				continue
			}
			*l.list = append(append([]string(nil), (*l.list)[:i]...), (*l.list)[i+1:]...)
			fmt.Fprintf(w, "%s: %q doesn't look like a complete rule, so this list may allow more or less than you meant. A rule looks like Bash or Bash(git *). "+
				"Check for a missing \")\", a space before \"(\", or text after \")\". If a \")\" belongs inside your rule, the list may have split there and the quoted text is only part of it: "+
				"move the whole rule to permissions.allow in settings this session reads.\n", l.flag, rule)
			return true
		}
	}
	return false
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
