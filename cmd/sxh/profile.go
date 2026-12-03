package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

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
}

// registerSettingsFlags adds the settings flags to the launcher's set.
func registerSettingsFlags(fs *flag.FlagSet, f *settingsFlags) {
	fs.Func("profile", "settings profile for the session (also "+EnvProfile+" for new sessions; \"\" = none)", func(s string) error {
		f.profile, f.profileSet = strings.TrimSpace(s), true
		return nil
	})
	fs.StringVar(&f.settings, "settings", "", "extra settings for this session: a JSON object or the path of a settings JSON file")
	fs.Func("setting-sources", "comma-separated settings sources to load: user, project, local", func(s string) error {
		f.sources, f.sourcesSet = s, true
		return nil
	})
}

// given reports whether any settings flag (or SXH_PROFILE for a new
// session) asks for something.
func (f *settingsFlags) changes(newSession bool, getenv func(string) string) (map[string]any, error) {
	changes := map[string]any{}
	switch {
	case f.profileSet:
		changes["profile"] = f.profile
	case newSession:
		if p := strings.TrimSpace(getenv(EnvProfile)); p != "" {
			changes["profile"] = p
		}
	}
	if f.settings != "" {
		obj, err := resolveSettings(f.settings)
		if err != nil {
			return nil, err
		}
		changes["settings"] = obj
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

// resolveSettings turns a --settings value into a JSON object: the value
// itself when it is JSON (it starts with "{"), else the content of the
// file it names.
func resolveSettings(value string) (json.RawMessage, error) {
	text := strings.TrimSpace(value)
	from := "--settings"
	if !strings.HasPrefix(text, "{") {
		data, err := os.ReadFile(value)
		if err != nil {
			return nil, fmt.Errorf("--settings: %w", err)
		}
		text, from = string(bytes.TrimSpace(data)), "--settings "+value
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal([]byte(text), &obj); err != nil || obj == nil {
		if err == nil {
			err = errors.New("not a JSON object")
		}
		return nil, fmt.Errorf("%s: not a settings object: %v", from, err)
	}
	return json.RawMessage(text), nil
}

// normalizeSources validates a --setting-sources value and returns what
// session.configure takes: "" when user, project and local all load (the
// default), "none" for an empty list, else the names in the order user,
// project, local.
func normalizeSources(value string) (string, error) {
	seen := map[string]bool{}
	for _, part := range strings.Split(value, ",") {
		part = strings.TrimSpace(part)
		switch part {
		case "":
		case "user", "project", "local":
			seen[part] = true
		default:
			return "", fmt.Errorf("--setting-sources: unknown source %q (user, project, local)", part)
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
	changes, err := o.settingsFlags.changes(newSession, os.Getenv)
	if err != nil {
		fmt.Fprintln(stderr, "sxh:", err)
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
	for _, k := range []string{"settings", "setting_sources"} {
		if _, ok := changes[k]; ok {
			names = append(names, "--"+strings.ReplaceAll(k, "_", "-"))
		}
	}
	what := strings.Join(names, ", ")
	if !caps.Gate(daemonlink.GateProfiles) {
		fmt.Fprintf(stderr, "sxh: %s: needs daemon support for profiles (sxh-daemon is too old)\n", what)
		return fail()
	}
	if _, err = link.Attach(ctx, sid, daemonlink.RoleApprover); err == nil {
		_, err = link.Configure(ctx, sid, changes)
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

// discardSession removes the empty session the launcher just created
// for a launch that failed before it started (best effort: archiving and
// deleting need the admin role).
func discardSession(ctx context.Context, link daemonlink.Link, sid string) {
	ctx = context.WithoutCancel(ctx)
	if _, err := link.Attach(ctx, sid, daemonlink.RoleAdmin); err != nil {
		return
	}
	if err := link.Call(ctx, "session.archive", map[string]any{"session_id": sid}, nil); err == nil {
		_ = link.Call(ctx, "session.delete", map[string]any{"session_id": sid}, nil)
	}
}
