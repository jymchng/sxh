package repl

import (
	_ "embed"
	"fmt"
	"sort"
	"strings"
)

// globalsDTS is Claude Code 2.1.346's declarations of a script's globals
// (captures/cc-2.1.346/code-mode/repl-globals.bash.d.ts, with "sxh" for
// "Claude Code").
//
//go:embed globals.d.ts
var globalsDTS string

// PromptOptions shape the system prompt section of Code Mode.
type PromptOptions struct {
	// Agent: the prompt of a subagent (its other tools are also
	// callable from a script).
	Agent bool
	// Own are the tools offered beside REPL (Poll in the background
	// lane).
	Own []string
	// Tools are the tools a script can call.
	Tools []ToolInfo
	// Background: scripts may outlive their call (auto and bypass
	// modes).
	Background bool
	// Windows: the shell is Git Bash.
	Windows bool
}

// Prompt is the system prompt section of a Code Mode session: Claude
// Code's framing, the declarations of the globals and of the tools, and
// the tips (sxh's own wording where the 2.1.346 string table has only
// fragments; owner decision O7).
func Prompt(o PromptOptions) string {
	var b strings.Builder
	b.WriteString("# Code Mode\n\n")
	switch {
	case len(o.Own) == 0:
		b.WriteString("Your one tool is `REPL`")
	default:
		b.WriteString(fmt.Sprintf("Your %s tools are `REPL` and `%s`", countWord(len(o.Own)+1), strings.Join(o.Own, "` and `")))
	}
	if o.Agent {
		b.WriteString(". Everything you do to investigate — shell commands, file reads, code search — happens as JavaScript inside a `REPL` call, through the globals below; the other tools in your list are also callable from a script, by name.\n")
	} else {
		b.WriteString("; there are no other tools. Everything you do — shell commands, file reads and edits, code search, web fetches, MCP calls — happens as JavaScript inside a `REPL` call, through the globals below.\n")
	}
	b.WriteString(`
A script runs as the body of an async function: use await at the top level, and return or end with an expression to give the result. Top-level const, let, function and class declarations become globals that later REPL calls read. The user sees each tool call a script makes, as if you had made it yourself; they do not see the code unless they open the transcript.

## Declarations

` + "```ts\n")
	b.WriteString(strings.TrimSpace(globalsDTS))
	b.WriteString("\n\n/** Each tool is a global function of its name, and tools[name] (tools.list() lists the names). A built-in tool resolves {error} when the call fails; an MCP tool throws an McpToolError (message, detail). */\n")
	b.WriteString("declare const tools: Record<string, (input: object) => Promise<any>> & { list(): string[] };\n")
	b.WriteString("declare class McpToolError extends Error { detail?: unknown }\n")
	list := append([]ToolInfo(nil), o.Tools...)
	sort.Slice(list, func(i, j int) bool { return list[i].Name < list[j].Name })
	for _, t := range list {
		about := firstSentence(t.Description)
		if about != "" {
			b.WriteString("/** " + strings.ReplaceAll(about, "*/", "* /") + " */\n")
		}
		b.WriteString(fmt.Sprintf("declare function %s(input: %s): Promise<%s>;\n", t.Name, TSType(t.InputSchema), resultType(t.Name)))
	}
	b.WriteString("```\n")
	b.WriteString(`
## Tips

- ` + "`import`/`require`" + ` don't work here — the vm context is sealed. For filesystem access use ` + "`Read`/`Write`/`Glob`" + ` (or ` + "`file`, `write`, `edit`" + `); for shell use ` + "`$`" + ` or ` + "`Bash`" + `.
- Use ` + "`Promise.all()`" + ` for parallel operations.
- Variables persist across REPL calls.
- Last expression is returned as the result.
- Don't write a temp file just to feed a shell command — pipe via heredoc.
- Generic temp paths get clobbered by parallel agents: put a unique name in them.
- To look at a picture, a screenshot or a PDF, call ` + "`await Read({file_path})`" + ` on it: the image comes back with the result.
- ` + "`log()`" + ` lines come back with the result; ` + "`console`" + ` lines do not (read them with ` + "`console.tail()`" + `).

Example:

` + "```js" + `
const { filenames } = await Glob({ pattern: '*.ts' })
const { file } = await Read({ file_path: 'config.json' })
await Edit({ file_path: 'foo.ts', old_string: 'old', new_string: 'new' })
const { stdout } = await Bash({ command: 'git status' })
` + "```" + `

## How output arrives

The REPL result is a <repl-output> block: a <log> line per log() call, then <result> (the last expression, as JSON) or <error> (what the script threw). Calls the permission system refused are listed after it. A script that throws partway leaves the statements before the failing one done.

## How scripts run

A script's own running time is limited by its timeout (30 s by default, at most 600 s; time spent awaiting tools does not count); a script that waits stops after 10 minutes, not counting time at permission prompts. Timers are cleared when the script ends. eval and new Function are off.
`)
	if o.Background {
		b.WriteString(`
## Waiting

In this permission mode a script that runs long is dispatched: the REPL call returns "(dispatched #N)" and the script runs on (for up to 2 hours). Its result arrives later as an <event kind="repl-eval" eval="N"> message. Call ` + "`Poll`" + ` to wait for background work instead of starting another script to check on it.
`)
	}
	if o.Windows {
		b.WriteString("\nRuns Git Bash, and so does $. Use Unix shell syntax.\n")
	}
	return b.String()
}

func countWord(n int) string {
	switch n {
	case 2:
		return "two"
	case 3:
		return "three"
	}
	return fmt.Sprint(n)
}

func firstSentence(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if i := strings.Index(s, ". "); i >= 0 {
		s = s[:i+1]
	}
	if r := []rune(s); len(r) > 200 {
		s = string(r[:200]) + "…"
	}
	return s
}

// resultType is the TypeScript type of a tool's shaped result (shape).
func resultType(name string) string {
	switch name {
	case "Bash":
		return "{stdout: string, stderr: string, interrupted: boolean, exitCode: number | null, backgroundTaskId?: string, returnCodeInterpretation?: string} | {error: string}"
	case "Read":
		return "{type: 'text', file: {filePath: string, content: string, numLines: number, startLine: number, totalLines: number}} | {error: string}"
	case "Glob":
		return "{filenames: string[], numFiles: number, truncated: boolean} | {error: string}"
	case "Grep":
		return "{filenames: string[], content: string, numFiles: number} | {error: string}"
	}
	if strings.HasPrefix(name, "mcp__") {
		return "unknown"
	}
	return "{output: string, filePath?: string} | {error: string}"
}
