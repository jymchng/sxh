package application

import "sync"

// The user's instructions as the auto mode classifier reads them
// (Claude Code's cachedClaudeMdContent: the claudeMd user context of
// the session's last model call, which holds the CLAUDE.md files and
// the auto-memory index; bundle 2.1.337 R2r/AEr/EWi). A go-ahead the
// user wrote there, or asked the agent to remember, can so count as
// authorization (D345-33, OWN-028).
var claudeMdBySession sync.Map // session id -> string

func rememberClaudeMd(sessionID, text string) {
	if sessionID == "" {
		return
	}
	if text == "" {
		claudeMdBySession.Delete(sessionID)
		return
	}
	claudeMdBySession.Store(sessionID, text)
}

func classifierClaudeMd(sessionID string) string {
	v, _ := claudeMdBySession.Load(sessionID)
	s, _ := v.(string)
	return s
}
