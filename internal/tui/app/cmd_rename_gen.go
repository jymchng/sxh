package app

import (
	"encoding/json"
	"regexp"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
)

// /rename without a name (CMD-19): like Claude Code, sxh asks the model
// for a short kebab-case name from the conversation, here through
// session.side_query (answered from the session's context, nothing
// stored), then renames the session with it.

// renamePrompt is Claude Code's name-generation prompt.
const renamePrompt = `Generate a short kebab-case name (2-4 words) that captures the main topic of this conversation. Use lowercase words separated by hyphens. Examples: "fix-login-bug", "add-auth-feature", "refactor-api-client", "debug-test-failures". Return JSON with a "name" field.`

const renameNoConversation = "Couldn't generate a name: no conversation yet. Usage: /rename <name>"

func (m *Model) generateName() tea.Cmd {
	if len(m.s.Items()) == 0 {
		m.toast(renameNoConversation, 5*time.Second)
		return nil
	}
	m.toast("Generating a name…", 30*time.Second)
	p := map[string]any{"session_id": m.sid(), "question": renamePrompt, "query_id": "rename-" + newIdemKey()}
	return call(m, "session.side_query", p, func(m *Model, r struct {
		Answer string `json:"answer"`
	}, err error) tea.Cmd {
		if err != nil {
			m.toasts.Clear()
			return m.failed("generating a name", err)
		}
		name := parseGeneratedName(r.Answer)
		if name == "" {
			m.toast("Couldn't generate a name. Usage: /rename <name>", 5*time.Second)
			return nil
		}
		m.toasts.Clear()
		return m.renameSession(m.sid(), name)
	})
}

var (
	jsonObjRe = regexp.MustCompile(`(?s)\{.*\}`)
	nonKebab  = regexp.MustCompile(`[^a-z0-9]+`)
)

// parseGeneratedName reads {"name": …} from the answer (code fences and
// text around it allowed) and keeps it kebab-case, at most 60 bytes.
func parseGeneratedName(answer string) string {
	name := ""
	if obj := jsonObjRe.FindString(answer); obj != "" {
		var v struct {
			Name string `json:"name"`
		}
		if json.Unmarshal([]byte(obj), &v) == nil {
			name = v.Name
		}
	}
	name = strings.Trim(nonKebab.ReplaceAllString(strings.ToLower(name), "-"), "-")
	if len(name) > 60 {
		name = strings.TrimRight(name[:60], "-")
	}
	return name
}
