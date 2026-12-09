package envx

// scrubbed are the credential variables CLAUDE_CODE_SUBPROCESS_ENV_SCRUB
// removes (every name also under its SXH_ form). The names are data, not
// reads: the alias scan skips this file.
var scrubbed = map[string]bool{
	"ANTHROPIC_API_KEY": true, "ANTHROPIC_AUTH_TOKEN": true, "ANTHROPIC_CUSTOM_HEADERS": true,
	"ANTHROPIC_FOUNDRY_API_KEY": true, "ANTHROPIC_FOUNDRY_AUTH_TOKEN": true, "ANTHROPIC_AWS_API_KEY": true,
	"CLAUDE_CODE_OAUTH_TOKEN": true, "CLAUDE_CODE_OAUTH_REFRESH_TOKEN": true,
	"AWS_ACCESS_KEY_ID": true, "AWS_SECRET_ACCESS_KEY": true, "AWS_SESSION_TOKEN": true, "AWS_BEARER_TOKEN_BEDROCK": true,
	"GOOGLE_APPLICATION_CREDENTIALS": true, "GOOGLE_API_KEY": true, "GEMINI_API_KEY": true,
	"AZURE_CLIENT_SECRET": true, "AZURE_CLIENT_CERTIFICATE_PATH": true, "AZURE_OPENAI_API_KEY": true,
	"OPENAI_API_KEY": true, "OPENROUTER_API_KEY": true,
}
