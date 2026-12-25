package config

import (
	"encoding/json"
	"strings"

	"github.com/sxh-io/sxh/internal/envx"
)

// restrictPersonalEnv reports CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG
// (SXH_RESTRICT_PERSONAL_CONFIG) in this process's environment.
func restrictPersonalEnv() bool {
	switch strings.ToLower(strings.TrimSpace(envx.Get("CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG"))) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

// KeyProcessWrapper is Claude Code's processWrapper setting: the
// corporate launcher's argv prefix (internal/procwrap). It is equivalent
// to the CLAUDE_CODE_PROCESS_WRAPPER environment variable, which takes
// precedence when set.
const KeyProcessWrapper = "processWrapper"

// processWrapperOf picks the setting from the sources (lowest
// precedence first, as RuntimeSources lists them), as Claude Code
// 2.1.337 does: managed settings, then the --settings file, then user
// settings; an empty or non-string value is passed over. Project and
// local settings are never among the sources.
func processWrapperOf(sources []Source) string {
	labels := []string{SourceManaged, SourceFlag, SourceUser}
	if restrictPersonalEnv() {
		// Claude Code 2.1.337 passes the user settings' processWrapper
		// over under CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG.
		labels = labels[:2]
	}
	for _, label := range labels {
		for i := len(sources) - 1; i >= 0; i-- {
			if sources[i].Label != label {
				continue
			}
			var top struct {
				ProcessWrapper any `json:"processWrapper"`
			}
			if json.Unmarshal(sources[i].Doc, &top) != nil {
				continue
			}
			if v, ok := top.ProcessWrapper.(string); ok && v != "" {
				return v
			}
		}
	}
	return ""
}

// ProcessWrapperSetting reads the processWrapper setting for a client
// that is about to start sxh-daemon: the user file, the --settings
// value (a path or a JSON object, "" = none) and the managed file with
// its drop-ins. Unlike RuntimeSources it runs no policy helper and
// reports no error: a file that cannot be read sets nothing, and
// sxh-daemon reads its own configuration again when it starts.
func ProcessWrapperSetting(flag string) string {
	var out []Source
	add := func(s *Source, err error) {
		if err == nil && s != nil {
			out = append(out, *s)
		}
	}
	if p := UserSettingsPath(); p != "" {
		add(readSource(SourceUser, p, false))
	}
	if flag = strings.TrimSpace(flag); flag != "" {
		if strings.HasPrefix(flag, "{") {
			add(parseSource(SourceFlag, "", []byte(flag)))
		} else {
			add(readSource(SourceFlag, flag, false))
		}
	}
	if p := ManagedSettingsPath(); p != "" {
		add(readSource(SourceManaged, p, false))
		for _, d := range ManagedDropIns(p) {
			add(readSource(SourceManaged, d, false))
		}
	}
	return processWrapperOf(out)
}
