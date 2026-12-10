package bundledskills

import (
	"os"
	"path"
	"path/filepath"
	"strings"
)

// Claude Code 2.1.339's keybindings-help, claude-api and
// plugin-authoring skills.

func keybindingsHelp() Skill {
	return Skill{
		Name:        "keybindings-help",
		Description: "Use when the user wants to customize keyboard shortcuts, rebind keys, add chord bindings, or modify ~/.sxh/keybindings.json. Examples: \"rebind ctrl+s\", \"add a chord shortcut\", \"change the submit key\", \"customize keybindings\".",
		// Claude Code registers it with userInvocable: false.
		ModelOnly: true,
		// Claude Code's body is generated from its own keybinding table;
		// sxh's tables are sxh's keymap (keybindings_test.go keeps them
		// in step).
		Prompt: func(e Env) string { return withRequest(text("keybindings-help/prompt.md"), e.Args) },
	}
}

// ClaudeAPIName is the claude-api skill, which
// CLAUDE_CODE_DISABLE_CLAUDE_API_SKILL turns off.
const ClaudeAPIName = "claude-api"

func claudeAPI() Skill {
	return Skill{
		Name:            ClaudeAPIName,
		MenuDescription: "Build and debug apps that use the Claude API",
		Description: "Reference for the Claude API / Anthropic SDK — model ids, pricing, params, streaming, tool use, MCP, agents, caching, token counting, model migration.\n" +
			"TRIGGER — read FIRST, before you answer, run a command or open a file (already started? read it now); don't skip because it \"looks like a one-liner\" — whenever: the prompt names Claude/Anthropic in any form (Claude, Anthropic, Fable, Opus, Sonnet, Haiku, `anthropic`, `@anthropic-ai`, `claude-*`, `us.anthropic.*`, `[1m]`, `agent_01…`); the user asks about an LLM (pricing/model choice/limits/caching) — never answer from memory; OR the task is LLM-shaped with provider unstated (agent/MCP/tool-definition/multi-agent/RAG/LLM-judge/computer-use; generate/summarize/extract/classify/rewrite/converse over NL; debugging refusals/cutoffs/streaming/tool-calls/tokens).\n" +
			"SKIP only when another provider is being worked on (overrides all triggers): OpenAI/GPT/Gemini/Llama/Mistral/Cohere/Ollama named in the query; OR `grep -rE 'openai|langchain_openai|google.generativeai|genai|mistralai|cohere|ollama'` over the project hits (run this grep FIRST if no provider named — don't Read the file; if nothing hits, load this skill).",
		Files:  "claude-api/files",
		Prompt: claudeAPIPrompt,
	}
}

// claudeAPIPrompt is the skill's text, then (as Claude Code does) the
// detected language's README inline, or the request to ask for one.
func claudeAPIPrompt(e Env) string {
	body := text("claude-api/prompt.md")
	ws := ""
	if e.Facts != nil {
		ws = e.Facts.Workspace()
	}
	lang := DetectAPILanguage(ws)
	var readme []byte
	if lang != "" {
		readme, _ = texts.ReadFile(path.Join("skills", "claude-api", "files", lang, "claude-api", "README.md"))
	}
	if len(readme) == 0 {
		body += "No project language was auto-detected. If the request is to compare a Managed Agents deployment with the published security guide, none is needed: follow the `managed-agents-secure` row in the Managed Agents section above. Otherwise, ask the user which language they are using (see Language Detection above), then Read the matching `{lang}/claude-api/README.md` (or `curl/examples.md` for cURL/raw HTTP or an unsupported language) from the base directory before anything else."
		return withRequest(body, e.Args)
	}
	doc := lang + "/claude-api/README.md"
	body += "## Detected Language: " + lang + "\n\n`" + doc + "` is included below since every task starts there. Read the other referenced files from the base directory on demand. That directory is session-scoped — after resuming a session, or if a Read under it ever fails, re-invoke this skill to re-extract.\n\n" +
		"<doc path=\"" + doc + "\">\n" + string(readme) + "</doc>"
	return withRequest(body, e.Args)
}

// apiLanguages are Claude Code 2.1.339's language markers for
// claude-api, in its order of precedence: names of entries at the top
// of the workspace (files or folders, hidden ones included), exact or
// by extension. Kotlin, Scala, build.gradle.kts and plain JavaScript
// detect nothing there, as in Claude Code.
var apiLanguages = []struct {
	lang  string
	names []string
	exts  []string
}{
	{"python", []string{"requirements.txt", "pyproject.toml", "setup.py", "Pipfile"}, []string{".py"}},
	{"typescript", []string{"package.json", "tsconfig.json"}, []string{".ts", ".tsx"}},
	{"java", []string{"pom.xml", "build.gradle"}, []string{".java"}},
	{"go", []string{"go.mod"}, []string{".go"}},
	{"ruby", []string{"Gemfile"}, []string{".rb"}},
	{"csharp", nil, []string{".cs", ".csproj"}},
	{"php", []string{"composer.json"}, []string{".php"}},
}

// DetectAPILanguage returns the claude-api language folder of a
// workspace ("" when none is detected).
func DetectAPILanguage(workspace string) string {
	if workspace == "" {
		return ""
	}
	entries, err := os.ReadDir(workspace)
	if err != nil {
		return ""
	}
	for _, l := range apiLanguages {
		for _, en := range entries {
			name := en.Name()
			for _, n := range l.names {
				if name == n {
					return l.lang
				}
			}
			ext := filepath.Ext(name)
			for _, x := range l.exts {
				if ext == x {
					return l.lang
				}
			}
		}
	}
	return ""
}

// SessionFacts is the optional session identity of Facts (the
// plugin-authoring mods folder is per session).
type SessionFacts interface {
	SessionID() string
}

func pluginAuthoring() Skill {
	return Skill{
		Name:            "plugin-authoring",
		MenuDescription: "Write a mod: a live pane, view or behaviour change in sxh",
		Description:     "Make a mod: a change to Claude's own interface or behaviour, such as a theme, a panel or pane that stays beside the chat and updates, a band, status line, toast, slash command, or hook on tool calls. Use to make, change or debug a mod or its hooks module.",
		Files:           "plugin-authoring/files",
		Prompt:          pluginAuthoringPrompt,
	}
}

// pluginAuthoringPrompt is Claude Code's text with the skill's folder
// and the session's mods folder (<user dir>/dev-mods/<session>). Claude
// Code words one paragraph by the session's surface; sxh, which has no
// mod engine, always uses the one for a session no terminal draws (the
// print-mode text).
func pluginAuthoringPrompt(e Env) string {
	mods, sid := "~/.sxh", ""
	if e.Facts != nil {
		if d := e.Facts.UserDir(); d != "" {
			mods = d
		}
		if s, ok := e.Facts.(SessionFacts); ok {
			sid = s.SessionID()
		}
	}
	mods = filepath.Join(mods, "dev-mods", sid)
	dir := e.Dir
	if dir == "" {
		dir = "plugin-authoring"
	}
	r := strings.NewReplacer("{{MODS}}", mods, "{{DIR}}", dir)
	return withRequest(r.Replace(text("plugin-authoring/prompt.md")), e.Args)
}
