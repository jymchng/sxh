package app

import "strings"

// FirstRunNotice is the message shown under the welcome header when the
// daemon has no model provider configured (its default provider has type
// "unconfigured"). configPath is the daemon's configuration file as shown
// to the user (home-relative). The daemon rejects prompts in this state;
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
		"Or describe a provider in " + configPath + ", for example an",
		"OpenAI-compatible endpoint:",
		`  {"providers": {"default": "main", "registry": {"main": {`,
		`    "type": "openai", "model": "your-model",`,
		`    "base_url": "http://localhost:4000/v1",`,
		`    "api_key_env": "OPENAI_API_KEY"}}}}`,
		"",
		`"type" is "anthropic" or "openai"; the key is read from the variable`,
		`named by "api_key_env" and is never written to disk.`,
	}, "\n")
}
