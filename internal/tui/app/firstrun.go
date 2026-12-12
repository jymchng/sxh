package app

import "strings"

// FirstRunNotice is the message shown under the welcome header when the
// daemon has no model provider configured (its default provider has type
// "unconfigured"). configPath is the user settings file as shown to the
// user (home-relative). The daemon rejects prompts in this state;
// the notice says what to set and that the daemon must be restarted to
// pick it up.
func FirstRunNotice(configPath string) string {
	return strings.Join([]string{
		"No model provider is configured, so sxh cannot answer prompts yet.",
		"",
		"Set an API key, then restart the daemon:",
		"  export ANTHROPIC_API_KEY=...    (or OPENAI_API_KEY=...)",
		"  sxh daemon stop && sxh",
		"",
		"Or run `sxh config init`, or describe a provider in " + configPath + ",",
		"for example an OpenAI-compatible endpoint:",
		`  {"model": "main/your-model",`,
		`   "providers": {"main": {`,
		`     "type": "openai",`,
		`     "baseUrl": "http://localhost:4000/v1",`,
		`     "model": "your-model",`,
		`     "apiKeyEnv": "OPENAI_API_KEY"}}}`,
		"",
		`"type" is "anthropic" or "openai"; a provider names its "model" (or`,
		`lists "models", or sets "discoverModels": true). The key is read`,
		`from the variable named by "apiKeyEnv" and is never written to disk.`,
	}, "\n")
}

// NoKeyNotice is the message shown under the welcome header when the
// default provider has no API key: none in sxh-daemon's environment
// (env, its apiKeyEnv), no apiKeyHelper and none stored (AUTH-05).
func NoKeyNotice(provider, env string) string {
	lines := []string{"sxh-daemon has no API key for " + provider + ", the default provider.", ""}
	if env != "" {
		lines = append(lines,
			"Store one (no restart needed):  sxh auth set "+provider,
			"or export "+env+"=... in a terminal, then:  sxh daemon restart")
	} else {
		lines = append(lines, "Store one (no restart needed):  sxh auth set "+provider)
	}
	return strings.Join(append(lines, "Check with sxh auth status."), "\n")
}
