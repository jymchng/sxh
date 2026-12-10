package events

// Plain types the mod nouns of area 3 (internal/mods/nouns: session,
// turn, prompt, model, agent, mcp) and their daemon backend
// (internal/application/mods_nouns.go) share: the application package
// cannot import the nouns (nouns → render → protocol/dto → application).

import (
	"regexp"
)

// Facts is what $.session's getters read of a session.
type Facts struct {
	ID, Cwd, Root, Model string
	// Turns counts the user prompts of the transcript.
	Turns int
	// Surfaces is ["terminal"] for a session a terminal draws, [] for a
	// -p run.
	Surfaces []string
	// StartedAt is when the session began (ms since the epoch).
	StartedAt int64
	// Context is the context window's fill (tokens of the last request)
	// and size.
	ContextTokens, ContextWindow int64
	TranscriptPath, ConfigRoot   string
	AgentType                    string
	// Repo: the repository root, its origin remote ("" none); RepoRoot ""
	// outside one.
	RepoRoot, RepoRemote string
}

// CompleteRequest is $.model.complete's request, read.
type CompleteRequest struct {
	Model     string
	System    string
	Prompt    string // a text prompt (one user message)
	Messages  []Message
	MaxTokens int
	Effort    string
	// FromAgentID and Fork: $.model.fork runs over the session's own
	// transcript (or an agent's).
	Fork        bool
	FromAgentID string
}

// CompleteResult is $.model.complete's answer.
type CompleteResult struct {
	Answered bool
	Text     string
	Model    string
	Usage    Usage
	// Reason and Status when not answered: api-error with the HTTP
	// status (0 unknown), nothing-to-fork.
	Reason  string
	Status  int
	Message string
}

// AgentInfo is one agent of $.agent.list.
type AgentInfo struct {
	ID, Description, Type, Status, ParentID, Name string
}

var redactRules = []*regexp.Regexp{
	regexp.MustCompile(`sk-ant-[A-Za-z0-9_\-]{8,}`),
	regexp.MustCompile(`sk-[A-Za-z0-9_\-]{16,}`),
	regexp.MustCompile(`gh[pousr]_[A-Za-z0-9]{20,}`),
	regexp.MustCompile(`github_pat_[A-Za-z0-9_]{20,}`),
	regexp.MustCompile(`AKIA[0-9A-Z]{16}`),
	regexp.MustCompile(`xox[abposr]-[A-Za-z0-9\-]{10,}`),
	regexp.MustCompile(`AIza[0-9A-Za-z_\-]{35}`),
	regexp.MustCompile(`eyJ[A-Za-z0-9_\-]{10,}\.[A-Za-z0-9_\-]{10,}\.[A-Za-z0-9_\-]{10,}`),
	regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----[\s\S]*?-----END [A-Z ]*PRIVATE KEY-----`),
}

var redactPairs = regexp.MustCompile(`(?i)((?:password|passwd|secret|token|api[_-]?key|authorization)\s*[:=]\s*["']?)([^\s"'&]{4,})`)
var redactBearer = regexp.MustCompile(`(?i)(bearer\s+)([A-Za-z0-9._\-]{8,})`)
var redactURLUser = regexp.MustCompile(`(://[^/\s:@]+:)([^@\s/]+)(@)`)

// Redact masks the credentials found in text ($.session.redact):
// API keys and tokens, private keys, passwords in URLs and assignments.
func Redact(text string) string {
	for _, r := range redactRules {
		text = r.ReplaceAllString(text, "[REDACTED]")
	}
	text = redactPairs.ReplaceAllString(text, "${1}[REDACTED]")
	text = redactBearer.ReplaceAllString(text, "${1}[REDACTED]")
	return redactURLUser.ReplaceAllString(text, "${1}[REDACTED]${3}")
}
