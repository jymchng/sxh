package hooks

// credentialVars are never put into an http hook's headers. The names are
// data, not reads: the envx alias scan skips this file.
var credentialVars = map[string]bool{
	"ANTHROPIC_API_KEY": true, "ANTHROPIC_AUTH_TOKEN": true,
	"SXH_ANTHROPIC_API_KEY": true, "SXH_ANTHROPIC_AUTH_TOKEN": true,
	"AWS_SECRET_ACCESS_KEY": true, "AWS_SESSION_TOKEN": true,
}
